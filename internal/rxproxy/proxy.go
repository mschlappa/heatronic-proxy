// Package rxproxy verteilt die Daten einer Quelle auf mehrere Leser.
// Jeder Leser bekommt ab der Anmeldung alle neuen Bytes.
// Der Proxy speichert keinen Verlauf.
// Die Quelle bietet diesem Paket nur Lesen und Schließen an.
package rxproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxReaders  = 9
	batchWindow = 50 * time.Millisecond
	readSize    = 2048
)

type Stats struct {
	Bytes, Blocks              int64
	Readers, Dropped, Rejected int64
}

// Jeder Leser hat eine eigene Warteschlange. Wenn ein Leser kurz stockt,
// sollen der Pitiny und die übrigen Leser davon nichts merken.
type link struct {
	conn       net.Conn
	queue      chan []byte
	registered bool
}
type hub struct {
	mu                         sync.Mutex
	batch                      []byte
	timer                      *time.Timer
	links                      [maxReaders]*link
	closed                     bool
	notify                     chan struct{}
	wg                         sync.WaitGroup
	readers, dropped, rejected atomic.Int64
}

func (h *hub) serve(c net.Conn) {
	defer h.wg.Done()
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	// Das bisherige HT3-Protokoll beginnt mit den zwei Buchstaben RX.
	// Die Antwort ist genau eine Ziffer (1 bis 9), direkt danach folgen
	// die Binärdaten. Ein Zeilenumbruch würde schon als Messdatum gelten.
	var command [2]byte
	if _, err := io.ReadFull(c, command[:]); err != nil || string(command[:]) != "RX" {
		h.rejected.Add(1)
		return
	}
	// Wir reservieren die Warteschlange vor der Antwort. So können Daten
	// eintreffen, während die Anmeldeziffer noch unterwegs ist.
	client := &link{conn: c, queue: make(chan []byte, 128)}
	id := -1
	h.mu.Lock()
	if !h.closed {
		for i, s := range h.links {
			if s == nil {
				// Was vor der Anmeldung ankam, gehört nur den bisherigen Lesern.
				h.flushLocked()
				id = i
				h.links[i] = client
				break
			}
		}
	}
	h.mu.Unlock()
	if id < 0 {
		h.rejected.Add(1)
		return
	}
	writeFailed := false
	defer func() {
		h.mu.Lock()
		if h.links[id] == client {
			h.links[id] = nil
			// Bei voller Warteschlange hat flushLocked den Leser bereits
			// entfernt und gezählt. Der Platz kann sogar neu vergeben sein.
			if writeFailed {
				h.dropped.Add(1)
			}
		}
		h.mu.Unlock()
	}()
	if n, err := c.Write([]byte{byte('1' + id)}); err != nil || n != 1 {
		return
	}
	c.SetDeadline(time.Time{})
	h.mu.Lock()
	client.registered = true
	h.readers.Add(1)
	h.mu.Unlock()
	select {
	case h.notify <- struct{}{}:
	default:
	}
	// Nach der Anmeldung darf der Leser nur noch empfangen. Das parallele
	// Lesen erkennt eine geschlossene Verbindung oder unerwartete Eingaben.
	// Auch solche Eingaben gelangen nie auf den Heizungsbus.
	done := make(chan struct{})
	go func() {
		defer close(done)
		var extra [1]byte
		if n, _ := c.Read(extra[:]); n != 0 {
			h.rejected.Add(1)
		}
	}()
	defer func() { c.Close(); <-done }()
	for {
		select {
		case <-done:
			return
		case b, ok := <-client.queue:
			if !ok {
				return
			}
			c.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if n, err := c.Write(b); err != nil || n != len(b) {
				writeFailed = true
				return
			}
		}
	}
}

// Erst hier bündeln wir die oft nur ein oder zwei Bytes vom Pitiny.
// WW-Sofort hat sie in source.Read bereits ohne Wartezeit erhalten.
func (h *hub) collect(b []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// Der nächste Lesevorgang darf den Eingangspuffer sofort überschreiben.
	h.batch = append(h.batch, b...)
	if len(h.batch) >= readSize {
		h.flushLocked()
	} else if h.timer == nil {
		// Das erste Byte startet die Frist. Weitere Bytes verlängern sie
		// nicht. Bei einer Buspause kommt auch das letzte einzelne Byte an.
		h.timer = time.AfterFunc(batchWindow, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.timer = nil
			h.flushLocked()
		})
	}
}

// Aufrufer halten h.mu. Alle Leser teilen sich dieselbe unveränderliche Kopie.
func (h *hub) flushLocked() {
	b := h.batch
	if len(b) == 0 {
		return
	}
	h.batch = nil
	for i, c := range h.links {
		if c == nil {
			continue
		}
		select {
		case c.queue <- b:
		default:
			// Puffer voll. Nur diesen Leser trennen. Beim Neuverbinden kann
			// er die Lücke erkennen, statt unbemerkt einzelne Bytes zu verlieren.
			h.links[i] = nil
			c.conn.Close()
			close(c.queue)
			h.dropped.Add(1)
		}
	}
}
func (h *hub) finish(drain bool) {
	h.mu.Lock()
	h.closed = true
	if h.timer != nil {
		h.timer.Stop()
	}
	if drain {
		h.flushLocked()
	} else {
		// Ein bereits angelaufener Timer kann noch auf die Sperre warten.
		h.batch = nil
	}
	for _, c := range h.links {
		if c != nil {
			if !drain {
				c.conn.Close()
			}
			close(c.queue)
		}
	}
	h.mu.Unlock()
	h.wg.Wait()
}
func (h *hub) ready() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.links {
		if c != nil && c.registered {
			n++
		}
	}
	return n
}

// Serve spielt im Labor eine Aufnahme ab. Erst wenn die gewünschte Zahl
// an Lesern verbunden ist, beginnt die Wiedergabe. Am Dateiende erhalten
// die Leser auch die letzten gepufferten Bytes.
func Serve(ctx context.Context, ln net.Listener, src io.ReadCloser, minimum int) (out Stats, err error) {

	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() || minimum < 1 || minimum > maxReaders {
		src.Close()
		ln.Close()
		return out, errors.New("nur Loopback und 1 bis 9 Leser")
	}
	return serve(ctx, []net.Listener{ln}, src, minimum)
}

// ServeLive liest ab dem Start vom Pitiny, auch wenn gerade niemand im
// Netzwerk zuhört. So kann WW-Sofort bereits die Geräteliste erkennen.
func ServeLive(ctx context.Context, listeners []net.Listener, src io.ReadCloser) (Stats, error) {
	if len(listeners) == 0 {
		src.Close()
		return Stats{}, errors.New("kein RX-Listener")
	}
	return serve(ctx, listeners, src, 0)
}

func serve(ctx context.Context, listeners []net.Listener, src io.ReadCloser, minimum int) (out Stats, err error) {
	h := &hub{notify: make(chan struct{}, 1)}
	var stopOnce sync.Once
	// Ein Abbruch allein weckt ein wartendes Accept oder Read nicht auf.
	// Durch Schließen der Anschlüsse beenden wir diese Wartevorgänge.
	// Ein Fehler beim Annehmen einer Verbindung schließt auch die Platine.
	// Für die Diagnose zählt dann der Netzfehler, nicht der Folgefehler
	// beim Lesen. Beim normalen Beenden passiert das Schließen umgekehrt.
	fail := make(chan error, 1)
	shutdown := func(cause error) {
		stopOnce.Do(func() {
			if cause != nil {
				fail <- cause
			}
			for _, ln := range listeners {
				ln.Close()
			}
			src.Close()
		})
	}
	stop := context.AfterFunc(ctx, func() { shutdown(nil) })
	defer stop()
	var accepting sync.WaitGroup
	pending := make(chan struct{}, 16)
	for _, ln := range listeners {
		accepting.Add(1)
		go func() {
			defer accepting.Done()
			for {
				c, e := ln.Accept()
				if e != nil {
					shutdown(fmt.Errorf("RX-Verbindung annehmen: %w", e))
					return
				}
				select {
				case pending <- struct{}{}:
					h.wg.Add(1)
					go func() { defer func() { <-pending }(); h.serve(c) }()
				default:
					h.rejected.Add(1)
					c.Close()
				}
			}
		}()
	}
	defer func() {
		shutdown(nil)
		accepting.Wait()
		select {
		case err = <-fail:
		default:
		}
		h.finish(minimum > 0 && ctx.Err() == nil)
		out.Readers = h.readers.Load()
		out.Dropped = h.dropped.Load()
		out.Rejected = h.rejected.Load()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	for h.ready() < minimum {
		select {
		case <-h.notify:
		case <-ctx.Done():
			return out, ctx.Err()
		case e := <-fail:
			return out, e
		}
	}
	buf := make([]byte, readSize)
	for {
		n, e := src.Read(buf)
		if n > 0 {
			h.collect(buf[:n])
			out.Bytes += int64(n)
			out.Blocks++
		}
		if errors.Is(e, io.EOF) {
			// Ein Dateiende ist im Labor normal. Beim Pitiny bedeutet es,
			// dass die Verbindung abgerissen ist und der Dienst neu starten soll.
			if minimum == 0 {
				return out, io.ErrUnexpectedEOF
			}
			return out, nil
		}
		if e != nil {
			return out, fmt.Errorf("Eingang: %w", e)
		}
		if n == 0 {
			return out, io.ErrNoProgress
		}
	}
}

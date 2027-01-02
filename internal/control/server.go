// Package control führt fest definierte Aufträge am FW100 aus. Alle
// Verbindungen teilen sich dieselbe Bus-Sperre und denselben Empfänger.
package control

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

// Config gilt für alle Steuerverbindungen. Ohne Clock bleiben beide
// Uhraufträge gesperrt. Eine nicht synchronisierte Uhr liefert die Nullzeit.
type Config struct {
	Client    string
	Clock     func() time.Time
	AutoClock bool
}

func New(key []byte, send func([]byte) error, cfg Config) (*Bus, error) {
	if len(key) != 32 || send == nil {
		return nil, errors.New("Steuerung benötigt 32 Schlüsselbytes und einen seriellen Sender")
	}
	b := &Bus{
		client: cfg.Client, clock: cfg.Clock, key: [32]byte(key), send: send,
		changed: make(chan struct{}, 1), slots: make(chan struct{}, 4), delays: normalDelays,
	}
	if cfg.AutoClock {
		if cfg.Clock == nil {
			return nil, errors.New("Uhrautomatik benötigt eine Zeitquelle")
		}
		b.auto = &clockWatch{wake: make(chan struct{}, 1)}
	}
	return b, nil
}

// Serve nimmt Verbindungen an. Maximal vier dürfen gleichzeitig die
// Anmeldung durchlaufen. Am Heizungsbus selbst arbeitet immer nur eine.
func (b *Bus) Serve(ctx context.Context, ln net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	var clients sync.WaitGroup
	defer clients.Wait()
	defer cancel()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	defer ln.Close()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		peer, ok := c.RemoteAddr().(*net.TCPAddr)
		if !ok || !b.allowed(peer.IP.String(), "PROBE") {
			c.Close()
			continue
		}
		select {
		case b.slots <- struct{}{}:
			clients.Add(1)
			go func() {
				defer clients.Done()
				defer func() { <-b.slots }()
				defer c.Close()
				stop := context.AfterFunc(ctx, func() { c.Close() })
				defer stop()
				b.handle(ctx, c, peer.IP.String())
			}()
		default:
			c.Close()
		}
	}
}

func (b *Bus) allowed(ip, op string) bool {
	local := ip == "127.0.0.1"
	if !local && (b.client == "" || ip != b.client) {
		return false
	}
	if op == "PROBE" {
		return true
	}
	run, lan := b.command(op)
	return run != nil && (local || lan)
}

func (b *Bus) tag(text string) string {
	mac := hmac.New(sha256.New, b.key[:])
	mac.Write([]byte(text))
	return hex.EncodeToString(mac.Sum(nil))
}

// TCP kann einen Auftrag auf mehrere Stücke aufteilen. Bis zum Zeilenende
// sammeln wir höchstens 160 Bytes. Pro Verbindung wird nur eine Zeile
// ausgewertet. Ein unvollständiger Auftrag wird verworfen.
func line(c net.Conn) string {
	var buf [160]byte
	for pos := 0; pos < len(buf); {
		n, err := c.Read(buf[pos:])
		pos += n
		if idx := bytes.IndexByte(buf[:pos], '\n'); idx >= 0 {
			if idx != pos-1 {
				return ""
			}
			return string(buf[:idx])
		}
		if err != nil || n == 0 {
			return ""
		}
	}
	return ""
}

func (b *Bus) handle(ctx context.Context, c net.Conn, ip string) {
	if c.SetDeadline(time.Now().Add(3*time.Second)) != nil {
		return
	}
	// Der Pi stellt für jede Verbindung eine neue Zufallszahl bereit.
	// Der Client berechnet aus Zahl, Auftrag und gemeinsamem Schlüssel
	// einen Prüfwert (HMAC). Ein alter Prüfwert passt zur neuen Zahl nicht.
	var nonce [32]byte
	rand.Read(nonce[:])
	challenge := "HT3-WWS-1 " + hex.EncodeToString(nonce[:])
	if _, err := io.WriteString(c, challenge+"\n"); err != nil {
		return
	}
	request := line(c)
	op, sig, ok := strings.Cut(request, " ")
	if !ok || !b.allowed(ip, op) {
		return
	}
	signed := challenge + " " + op
	if !hmac.Equal([]byte(sig), []byte(b.tag(signed))) {
		return
	}
	// Erst hier ist der Auftrag geprüft. Auch die Antwort erhält einen
	// Prüfwert, damit der Client sie genau dieser Anfrage zuordnen kann.
	result := b.request(ctx, op)
	// Bestehende Auswertungen suchen im Protokoll nach „WWS START“.
	switch op {
	case "PROBE", "START", "STATUS":
		log.Printf("WWS %s %s", op, result)
	default:
		// Zeitprogramme gehören nur in die signierte Antwort.
		status := result
		if strings.HasPrefix(result, "DATA_") {
			status = "OK"
		}
		log.Printf("FW100 %s %s", op, status)
	}
	if c.SetWriteDeadline(time.Now().Add(2*time.Second)) != nil {
		return
	}
	io.WriteString(c, result+" "+b.tag(signed+" "+result)+"\n")
}

package rxproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

type result struct {
	s Stats
	e error
}

func start(t *testing.T, minimum int) (string, *io.PipeWriter, context.CancelFunc, chan result) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r, w := io.Pipe()
	ctx, stop := context.WithTimeout(context.Background(), 4*time.Second)
	done := make(chan result, 1)
	t.Cleanup(func() { stop(); w.Close() })
	go func() { s, e := Serve(ctx, l, r, minimum); done <- result{s, e} }()
	return l.Addr().String(), w, stop, done
}
func connect(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, e := net.DialTimeout("tcp4", addr, time.Second)
	if e != nil {
		t.Fatal(e)
	}
	c.SetDeadline(time.Now().Add(4 * time.Second))
	t.Cleanup(func() { c.Close() })
	return c
}
func join(t *testing.T, addr string) net.Conn {
	t.Helper()
	c := connect(t, addr)
	c.Write([]byte("R"))
	c.Write([]byte("X"))
	var id [1]byte
	if _, e := io.ReadFull(c, id[:]); e != nil || id[0] < '1' || id[0] > '9' {
		t.Fatal(e, id)
	}
	return c
}

// Synthetische Daten mit allen Bytewerten, verschiedenen Blockgrenzen
// und einem unvollständigen letzten Bündel. Kein Mitschnitt erforderlich.
func TestTwoReadersAndFinalBytes(t *testing.T) {
	for _, size := range []int{1, 47, readSize - 1, readSize, readSize + 1, 9*readSize + 17} {
		src := make([]byte, size)
		for i := range src {
			src[i] = byte(i*37 + 55)
		}
		addr, w, _, done := start(t, 2)
		a, b := join(t, addr), join(t, addr)
		if _, err := w.Write(src); err != nil {
			t.Fatal(err)
		}
		w.Close()
		for _, c := range []net.Conn{a, b} {
			out, err := io.ReadAll(c)
			if err != nil || !bytes.Equal(src, out) {
				t.Fatalf("size=%d received=%d err=%v", size, len(out), err)
			}
		}
		if r := <-done; r.e != nil || r.s.Bytes != int64(size) || r.s.Readers != 2 || r.s.Dropped != 0 {
			t.Fatal(r)
		}
	}
}

func TestRefuseAndReconnect(t *testing.T) {
	addr, w, _, done := start(t, 1)
	invalid := connect(t, addr)
	invalid.Write([]byte("TX"))
	var first [1]byte
	if n, e := invalid.Read(first[:]); n != 0 || e == nil {
		t.Fatal("TX accepted")
	}
	a := join(t, addr)
	w.Write([]byte{7})
	if _, e := io.ReadFull(a, first[:]); e != nil || first[0] != 7 {
		t.Fatal(e)
	}
	a.Write([]byte("more"))
	if n, e := a.Read(first[:]); n != 0 || e == nil {
		t.Fatal("accepted additional input")
	}
	b := join(t, addr)
	// Sobald ein Leser seine Ziffer erhält, muss auch das allererste
	// unmittelbar folgende Datenbyte bei ihm ankommen.
	w.Write([]byte{42})
	w.Close()
	got, err := io.ReadAll(b)
	if err != nil || !bytes.Equal(got, []byte{42}) {
		t.Fatal(got, err)
	}
	if r := <-done; r.s.Rejected != 2 || r.s.Readers != 2 || r.e != nil {
		t.Fatal(r)
	}
}
func TestCancelAndFailedSource(t *testing.T) {
	addr, w, _, done := start(t, 1)
	join(t, addr)
	marker := errors.New("source removed")
	w.CloseWithError(marker)
	if r := <-done; !errors.Is(r.e, marker) {
		t.Fatal(r)
	}
	_, _, stop, done := start(t, 2)
	stop()
	if r := <-done; !errors.Is(r.e, context.Canceled) {
		t.Fatal(r)
	}
}

type brokenListener struct {
	net.Listener
	err error
}

func (l brokenListener) Accept() (net.Conn, error) { return nil, l.err }

func TestLiveErrorSource(t *testing.T) {
	for _, network := range []bool{false, true} {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		r, w := io.Pipe()
		defer w.Close()
		var listener net.Listener = ln
		marker := errors.New("test error")
		if network {
			listener = brokenListener{ln, marker}
		} else {
			w.CloseWithError(marker)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, got := ServeLive(ctx, []net.Listener{listener}, r)
		cancel()
		if !errors.Is(got, marker) {
			t.Fatalf("network=%v: got %v, want %v", network, got, marker)
		}
	}
}

func TestBatchEndsDuringSilence(t *testing.T) {
	q := make(chan []byte, 3)
	h := &hub{}
	h.links[0] = &link{queue: q}
	defer h.finish(true)

	started := time.Now()
	input := []byte{1, 2}
	h.collect(input)
	input[0] = 3 // Der serielle Leser verwendet seinen Puffer wieder.
	h.collect(input[:1])
	select {
	case got := <-q:
		if !bytes.Equal(got, []byte{1, 2, 3}) || time.Since(started) < batchWindow {
			t.Fatalf("unerwartetes Bündel %x nach %v", got, time.Since(started))
		}
	case <-time.After(time.Second):
		t.Fatal("letzte Bytes fehlen bei Buspause")
	}
}

func TestReaderJoinsDuringBatch(t *testing.T) {
	h := &hub{}
	h.collect([]byte{1, 2})
	c, server := net.Pipe()
	defer h.finish(false)
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	h.wg.Add(1)
	go h.serve(server)
	if _, err := io.WriteString(c, "RX"); err != nil {
		t.Fatal(err)
	}
	var got [1]byte
	if _, err := io.ReadFull(c, got[:]); err != nil || got[0] != '1' {
		t.Fatal(got, err)
	}
	h.collect([]byte{3})
	if _, err := io.ReadFull(c, got[:]); err != nil || got[0] != 3 {
		t.Fatal("Daten vor der Anmeldung erhalten oder neues Byte fehlt", got, err)
	}
}

func TestSlowClientIsolated(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	h := &hub{}
	slow := &link{a, make(chan []byte, 1), true}
	fast := &link{nil, make(chan []byte, 3), true}
	h.links[0] = slow
	h.links[1] = fast
	for i := range 3 {
		h.collect(bytes.Repeat([]byte{byte(i)}, readSize))
	}
	if h.dropped.Load() != 1 || h.ready() != 1 || len(fast.queue) != 3 {
		t.Fatal("backpressure")
	}
	for i := range 3 {
		if (<-fast.queue)[0] != byte(i) {
			t.Fatal("ordering")
		}
	}
}

// Nach der einstelligen Anmeldung das erste Schreiben der Nutzdaten melden.
// So können wir die Warteschlange gezielt während dieses Schreibens füllen.
type blockedReader struct {
	net.Conn
	writing chan struct{}
}

func (c blockedReader) Write(p []byte) (int, error) {
	if len(p) > 1 {
		close(c.writing)
	}
	return c.Conn.Write(p)
}

func TestCountDroppedReaderOnce(t *testing.T) {
	for _, cause := range []string{"write error", "queue overflow"} {
		t.Run(cause, func(t *testing.T) {
			h := &hub{}
			a, b := net.Pipe()
			defer b.Close()
			b.SetDeadline(time.Now().Add(2 * time.Second))
			writing := make(chan struct{})
			h.wg.Add(1)
			go h.serve(blockedReader{a, writing})
			if _, err := io.WriteString(b, "RX"); err != nil {
				t.Fatal(err)
			}
			var id [1]byte
			if _, err := io.ReadFull(b, id[:]); err != nil || id[0] != '1' {
				t.Fatal(id, err)
			}
			h.collect(make([]byte, readSize))
			select {
			case <-writing:
			case <-time.After(2 * time.Second):
				t.Fatal("reader never received a write")
			}
			if cause == "write error" {
				b.Close()
			} else {
				h.mu.Lock()
				for range cap(h.links[0].queue) + 1 {
					h.batch = []byte{1}
					h.flushLocked()
				}
				h.mu.Unlock()
			}
			h.wg.Wait()
			if got := h.dropped.Load(); got != 1 {
				t.Fatalf("one reader, counted %d drops", got)
			}
		})
	}
}

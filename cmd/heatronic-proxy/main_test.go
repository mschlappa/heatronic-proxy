package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mschlappa/heatronic-proxy/internal/control"
	"github.com/mschlappa/heatronic-proxy/internal/ht"
)

func TestKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "control.key")
	for _, tc := range []struct {
		mode os.FileMode
		size int
		ok   bool
	}{{0400, 32, true}, {0600, 32, true}, {0640, 32, false}, {0600, 31, false}, {0600, 33, false}} {
		key := bytes.Repeat([]byte{0, 255, 1, 2}, 9)[:tc.size]
		if err := os.WriteFile(path, key, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, tc.mode); err != nil {
			t.Fatal(err)
		}
		got, err := readKey(path)
		if (err == nil) != tc.ok || tc.ok && !bytes.Equal(got, key) || !tc.ok && got != nil {
			t.Fatalf("mode %o size %d: %v", tc.mode, tc.size, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.WriteFile(path, make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, dir, filepath.Join(dir, "missing")} {
		if got, err := readKey(path); got != nil || err == nil {
			t.Fatalf("accepted %q", path)
		}
	}
}

type dummyPort struct {
	*io.PipeReader
	writes atomic.Int32
}

func (p *dummyPort) send([]byte) error {
	p.writes.Add(1)
	return errors.New("unexpected UART write")
}

func listeners(t *testing.T, n int) []net.Listener {
	t.Helper()
	var result []net.Listener
	for range n {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		result = append(result, l)
	}
	return result
}
func dial(t *testing.T, ln net.Listener) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(2 * time.Second))
	return c
}

func probe(t *testing.T, ln net.Listener, key []byte, want string) {
	t.Helper()
	c := dial(t, ln)
	lines := bufio.NewReader(c)
	challenge, err := lines.ReadString('\n')
	if err != nil || !strings.HasPrefix(challenge, "HT3-WWS-1 ") {
		t.Fatalf("challenge %q: %v", challenge, err)
	}
	sign := func(text string) string {
		mac := hmac.New(sha256.New, key)
		io.WriteString(mac, text)
		return hex.EncodeToString(mac.Sum(nil))
	}
	signed := strings.TrimSpace(challenge) + " PROBE"
	if _, err := io.WriteString(c, "PROBE "+sign(signed)+"\n"); err != nil {
		t.Fatal(err)
	}
	if got, err := lines.ReadString('\n'); err != nil || got != want+" "+sign(signed+" "+want)+"\n" {
		t.Fatalf("want %s, got %q: %v", want, got, err)
	}
}

func TestLive(t *testing.T) {
	// Zwei lokale Anschlüsse bilden Heimnetz und Pi-interne Anfragen nach.
	rx, ctrl := listeners(t, 2), listeners(t, 2)
	pr, pw := io.Pipe()
	defer pw.Close()
	p := &dummyPort{PipeReader: pr}
	key := bytes.Repeat([]byte{44}, 32)
	ctx, stop := context.WithTimeout(context.Background(), 4*time.Second)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- serve(ctx, p, rx, ctrl, key, control.Config{}) }()
	probe(t, ctrl[0], key, "WAIT_BUS")
	// Die Geräteliste kommt stückweise, noch bevor sich der erste Leser
	// anmeldet. Die Bereitschaft muss sie trotzdem berücksichtigen.
	frame := make([]byte, 21)
	copy(frame, []byte{0x88, 0, 7, 0, 0x21, 1})
	frame[19] = ht.Checksum(frame[:19])
	for _, b := range [][]byte{frame[:6], frame[6:], {0}} {
		if _, err := pw.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	probe(t, ctrl[1], key, "READY")
	var clients []net.Conn
	for i, ln := range rx {
		c := dial(t, ln)
		io.WriteString(c, "RX")
		var id [1]byte
		if _, err := io.ReadFull(c, id[:]); err != nil || int(id[0]-'1') != i {
			t.Fatalf("reader %q: %v", id, err)
		}
		clients = append(clients, c)
	}
	bad := dial(t, rx[1])
	io.WriteString(bad, "TX")
	var tmp [1]byte
	if n, err := bad.Read(tmp[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("TX: %d %v", n, err)
	}
	payload := []byte{0, 1, 0x0d, 0x0a, 0xff, 0x11, 0x13}
	if _, err := pw.Write(payload); err != nil {
		t.Fatal(err)
	}
	for _, c := range clients {
		b := make([]byte, len(payload))
		if _, err := io.ReadFull(c, b); err != nil || !bytes.Equal(payload, b) {
			t.Fatalf("RX: %x %v", b, err)
		}
	}
	io.WriteString(clients[0], "START")
	if n, err := clients[0].Read(tmp[:]); n != 0 || !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("unexpected RX input: %d %v", n, err)
	}
	probe(t, ctrl[0], key, "READY")
	stop()
	select {
	case err := <-done:
		if err != nil || p.writes.Load() != 0 {
			t.Fatal(err, p.writes.Load())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("proxy did not stop")
	}
}

func TestUARTEOFRestartsService(t *testing.T) {
	rx := listeners(t, 1)
	pr, pw := io.Pipe()
	p := &dummyPort{PipeReader: pr}
	pw.Close()
	if err := serve(context.Background(), p, rx, nil, nil, control.Config{}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Ein Pseudo-Terminal ist ein von Linux bereitgestelltes Paar virtueller
// Anschlüsse. Damit prüfen wir Sperre, Datenübertragung und Schließen
// ohne Zugriff auf die echte Pitiny-Platine oder das Heimnetz.
func TestLinuxPTY(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	var id, unlock uint32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&id))); e != 0 {
		t.Fatal(e)
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		t.Fatal(e)
	}
	path := fmt.Sprintf("/dev/pts/%d", id)
	for _, tx := range []bool{false, true} {
		t.Run(fmt.Sprintf("tx=%t", tx), func(t *testing.T) {
			p, err := openPort(path, tx)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if other, err := openPort(path, true); err == nil {
				other.Close()
				t.Fatal("UART claimed twice")
			}
			flags, _, e := syscall.Syscall(syscall.SYS_FCNTL, p.(*uart).file.Fd(), syscall.F_GETFL, 0)
			if e != 0 || flags&syscall.O_NONBLOCK == 0 || (flags&syscall.O_ACCMODE == syscall.O_RDWR) != tx {
				t.Fatalf("unexpected open flags %#x: %v", flags, e)
			}
			data := []byte{0xff, 0x0a, 0x0d, 0, 0x11, 0x13, 0x03}
			if _, err := master.Write(data); err != nil {
				t.Fatal(err)
			}
			check := func(r io.Reader) {
				t.Helper()
				got := make([]byte, len(data))
				if _, err := io.ReadFull(r, got); err != nil || !bytes.Equal(data, got) {
					t.Fatalf("raw bytes %x: %v", got, err)
				}
			}
			check(p)
			var buf [1]byte
			if n, err := syscall.Read(int(master.Fd()), buf[:]); n > 0 || !errors.Is(err, syscall.EAGAIN) {
				t.Fatalf("unexpected serial output %d %v", n, err)
			}
			started := time.Now()
			if err := p.send(data); (err == nil) != tx {
				t.Fatalf("tx=%v: %v", tx, err)
			}
			if tx {
				if time.Since(started) < time.Duration(len(data)-1)*7*time.Millisecond {
					t.Fatal("missing inter-byte delay")
				}
				check(master)
			}
			done := make(chan error, 1)
			go func() { _, err := p.Read(buf[:]); done <- err }()
			time.Sleep(10 * time.Millisecond)
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if !errors.Is(err, os.ErrClosed) {
					t.Fatalf("unexpected Read shutdown: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("blocked Read")
			}
		})
	}
}

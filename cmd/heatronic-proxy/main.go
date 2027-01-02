package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"syscall"

	"github.com/mschlappa/heatronic-proxy/internal/control"
	"github.com/mschlappa/heatronic-proxy/internal/rxproxy"
)

// Der gemeinsame Schlüssel besteht aus genau 32 Binärbytes. Der Prozess
// soll nur seine eigene, geschützte Datei lesen. Ein 33. Byte würde etwa
// einen versehentlich angehängten Zeilenumbruch verraten.
func readKey(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() || (info.Mode() != 0400 && info.Mode() != 0600) {
		return nil, errors.New("reguläre Schlüsseldatei des Dienstbenutzers mit Modus 0400 oder 0600 erforderlich")
	}
	key, err := io.ReadAll(io.LimitReader(file, 33))
	if err != nil || len(key) != 32 {
		return nil, errors.New("32 Schlüsselbytes erforderlich")
	}
	return key, nil
}

type port interface {
	io.ReadCloser
	send([]byte) error
}

// Genau ein Leser holt die Bytes vom Pitiny. Ein zweiter Leser am Gerät
// würde einen Teil der Antworten abfangen. Deshalb beobachtet die Steuerung
// hier denselben Datenstrom, den wir anschließend an alle Leser verteilen.
type source struct {
	io.ReadCloser
	bus *control.Bus
}

func (s source) Read(b []byte) (int, error) {
	n, err := s.ReadCloser.Read(b)
	if n > 0 && s.bus != nil {
		s.bus.Feed(b[:n])
	}
	return n, err
}

func serve(parent context.Context, p port, rx, ctrl []net.Listener, key []byte, cfg control.Config) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	src := source{ReadCloser: p}
	var servers sync.WaitGroup
	if len(ctrl) > 0 {
		// Nur die Steuerung bekommt p.send. Alle Clients verwenden
		// dasselbe Bus-Objekt, damit nie zwei Aufträge gleichzeitig laufen.
		bus, err := control.New(key, p.send, cfg)
		if err != nil {
			p.Close()
			return err
		}
		src.bus = bus
		if cfg.AutoClock {
			servers.Add(1)
			go func() { defer servers.Done(); bus.RunAutoClock(ctx) }()
		}
		for _, ln := range ctrl {
			servers.Add(1)
			go func() {
				defer servers.Done()
				if err := bus.Serve(ctx, ln); err != nil {
					cancel(fmt.Errorf("Steuerkanal: %w", err))
				}
			}()
		}
	}
	// Diese Funktion läuft bis zum Stopp oder einem Fehler. Fällt ein
	// Kanal aus, beenden wir beide, damit systemd sauber neu starten kann.
	stats, err := rxproxy.ServeLive(ctx, rx, src)
	cancel(err)
	servers.Wait()
	log.Printf("RX beendet, %d Bytes, %d Leser, %d abgewiesen, %d getrennt", stats.Bytes, stats.Readers, stats.Rejected, stats.Dropped)
	if parent.Err() != nil {
		return nil
	}
	return context.Cause(ctx)
}

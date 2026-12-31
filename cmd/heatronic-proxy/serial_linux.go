package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

type uart struct {
	file *os.File
	mu   sync.Mutex // Schließen erst nach dem letzten Byte eines laufenden Schreibvorgangs.
	tx   bool
}

// Der UART ist der serielle Anschluss zur Pitiny-Platine. Ohne Freigabe
// öffnet schon Linux das Gerät ausschließlich zum Lesen.
func openPort(path string, tx bool) (port, error) {
	// Einige Systeme verwenden einen Link wie /dev/serial0. Nur ein
	// Gerät unter /dev darf geöffnet werden, niemals eine normale Datei.
	device, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(device, "/dev/") {
		return nil, errors.New("expected a serial device under /dev")
	}
	mode := os.O_RDONLY
	if tx {
		mode = os.O_RDWR
	}
	f, err := os.OpenFile(device, mode|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		f.Close()
		return nil, errors.New("expected a character device")
	}
	// Die erste Sperre koordiniert Programme, die ebenfalls flock verwenden.
	// TIOCEXCL hält weitere normale Öffnungsversuche ab. Bereits offene
	// Zugriffe bleiben bestehen, daher den alten Proxy vorher beenden.
	fd := f.Fd()
	if err := syscall.Flock(int(fd), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("UART-Sperre: %w", err)
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCEXCL, 0); e != 0 {
		f.Close()
		return nil, fmt.Errorf("UART exklusiv öffnen: %w", e)
	}
	p := &uart{file: f, tx: tx}
	// 19.200 Baud, acht Datenbits, keine Parität, ein Stoppbit.
	// Jedes Byte hat eine Bedeutung. Ein Terminal würde etwa Zeilenenden
	// umwandeln oder Zeichen zurücksenden. Beides ist hier abgeschaltet.
	t := syscall.Termios{Iflag: syscall.IGNBRK, Cflag: syscall.B19200 | syscall.CS8 | syscall.CREAD | syscall.CLOCAL}
	t.Cc[syscall.VMIN] = 1
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCSETS, uintptr(unsafe.Pointer(&t))); e != 0 {
		p.Close()
		return nil, fmt.Errorf("UART einstellen: %w", e)
	}
	if err := p.check(); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

// Nach dem Öffnen und vor jedem Senden lesen wir die tatsächlichen
// Einstellungen zurück. Bei Abweichungen bleibt der Auftrag gesperrt.
func (p *uart) check() error {
	var t syscall.Termios
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, p.file.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&t))); e != 0 {
		return fmt.Errorf("UART prüfen: %w", e)
	}
	const mask = 0x100f | syscall.CSIZE | syscall.PARENB | syscall.CSTOPB | syscall.CREAD | 0x80000000 // Baudrate, Datenformat, Empfänger und Flusssteuerung
	if t.Cflag&mask != syscall.B19200|syscall.CS8|syscall.CREAD || t.Iflag != syscall.IGNBRK || t.Oflag != 0 || t.Lflag != 0 {
		return errors.New("erwartet UART 19200 8N1, raw")
	}
	return nil
}

func (p *uart) Read(buf []byte) (int, error) {
	return p.file.Read(buf)
}

func (p *uart) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tx = false
	syscall.Syscall(syscall.SYS_IOCTL, p.file.Fd(), syscall.TIOCNXCL, 0)
	return p.file.Close()
}

func (p *uart) send(packet []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.tx {
		return errors.New("UART nur für RX geöffnet")
	}
	if err := p.check(); err != nil {
		return err
	}
	// Wie der bisherige Treiber senden wir einzeln und warten nach jedem
	// übertragenen Byte 7 ms. TCSBRK mit Argument 1 wartet, bis der UART
	// gesendet hat. Mit 0 würde Linux ein zusätzliches BREAK-Signal erzeugen.
	const tcsbrk = 0x5409
	for i := range packet {
		n, err := p.file.Write(packet[i : i+1])
		if err != nil {
			return err
		}
		if n != 1 {
			return io.ErrShortWrite
		}
		for {
			_, _, e := syscall.Syscall(syscall.SYS_IOCTL, p.file.Fd(), tcsbrk, 1)
			if e == syscall.EINTR {
				continue
			}
			if e != 0 {
				return e
			}
			break
		}
		time.Sleep(7 * time.Millisecond)
	}
	return nil
}

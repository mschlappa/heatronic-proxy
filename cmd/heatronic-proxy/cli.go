// Command heatronic-proxy forwards a Pitiny serial stream to RX clients.
// It opens the serial device read-only unless a valid WW-Sofort key is supplied.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mschlappa/heatronic-proxy/internal/control"
)

const (
	local       = "127.0.0.1"
	rxPort      = "8088"
	controlPort = "8089"
)

var version = "dev"

type options struct {
	device, listen, keyFile, client, clockZone string
	demo, check, autoClock                     bool
}

func main() {
	var o options
	flag.StringVar(&o.device, "device", "/dev/ttyAMA0", "Pitiny serial device (Linux)")
	flag.StringVar(&o.listen, "listen", local, "additional private IPv4 address on this computer for RX")
	flag.StringVar(&o.keyFile, "wws-key", "", "opt in to experimental FW100 control with a 32-byte key file")
	flag.StringVar(&o.client, "wws-client", "", "allow one private IPv4 control client in addition to loopback")
	flag.StringVar(&o.clockZone, "clock-sync-zone", "", "opt in to local manual FW100 clock checks and adjustments (IANA zone, e.g. Europe/Berlin, requires -wws-key)")
	flag.BoolVar(&o.autoClock, "clock-auto", false, "enable automatic FW100 clock adjustment from two time broadcasts (requires -clock-sync-zone)")
	flag.BoolVar(&o.demo, "demo", false, "serve synthetic bytes on loopback without accessing any serial device")
	flag.BoolVar(&o.check, "check", false, "check the running local RX service once, without opening a device")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if *showVersion {
		fmt.Println("heatronic-proxy", version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, o); err != nil {
		log.Fatal(err)
	}
}

func privateIPv4(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Is4() && a.IsPrivate()
}

// Freigabe und Netzwerkbindung sind getrennt. Wer Messwerte im LAN
// bereitstellt, schaltet damit keine Fernsteuerung frei.
func (o options) validate() error {
	if o.demo && o.check {
		return errors.New("choose either -demo or -check")
	}
	if (o.demo || o.check) && (o.listen != local || o.keyFile != "" || o.client != "") {
		return errors.New("demo and check are local and read-only")
	}
	if o.listen != local && !privateIPv4(o.listen) {
		return errors.New("-listen requires 127.0.0.1 or a private IPv4 address")
	}
	if o.autoClock && o.clockZone == "" {
		return errors.New("-clock-auto requires -clock-sync-zone")
	}
	if o.clockZone != "" && (o.keyFile == "" || o.clockZone == "Local") {
		return errors.New("-clock-sync-zone requires -wws-key and an explicit time zone")
	}
	if o.client != "" && (o.keyFile == "" || o.listen == local || !privateIPv4(o.client) || o.client == o.listen) {
		return errors.New("-wws-client requires -wws-key, a LAN listener and a separate private client IPv4 address")
	}
	return nil
}

func run(ctx context.Context, o options) error {
	if err := o.validate(); err != nil {
		return err
	}
	if o.check {
		return checkRX(local + ":" + rxPort)
	}
	cfg := control.Config{Client: o.client, AutoClock: o.autoClock}
	if o.clockZone != "" {
		zone, err := time.LoadLocation(o.clockZone)
		if err != nil {
			return fmt.Errorf("clock time zone: %w", err)
		}
		cfg.Clock = func() time.Time { return synchronizedTime(zone) }
	}
	var key []byte
	if o.keyFile != "" {
		var err error
		key, err = readKey(o.keyFile)
		if err != nil {
			return fmt.Errorf("cannot enable WW-Sofort: %w", err)
		}
	}
	// Alle Ports reservieren, bevor die Platine geöffnet wird.
	hosts := []string{local}
	if o.listen != local {
		hosts = append(hosts, o.listen)
	}
	var rx, ctrl []net.Listener
	var controlHosts []string
	for _, host := range hosts {
		r, err := net.Listen("tcp4", net.JoinHostPort(host, rxPort))
		if err != nil {
			return err
		}
		defer r.Close()
		rx = append(rx, r)
		if key != nil && (host == local || o.client != "") {
			c, err := net.Listen("tcp4", net.JoinHostPort(host, controlPort))
			if err != nil {
				return err
			}
			defer c.Close()
			ctrl = append(ctrl, c)
			controlHosts = append(controlHosts, host)
		}
	}
	if o.demo {
		log.Print("DEMO: synthetic RX on 127.0.0.1:8088, no serial device")
		return serve(ctx, newDemo(), rx, nil, nil, control.Config{})
	}
	p, err := openPort(o.device, key != nil)
	if err != nil {
		return fmt.Errorf("Pitiny %s: %w", o.device, err)
	}
	o.logStartup(log.Default(), hosts, controlHosts)
	return serve(ctx, p, rx, ctrl, key, cfg)
}

// Der Empfang kann im LAN erreichbar sein, während die Steuerung lokal bleibt.
// Deshalb zeigen wir für beide Ports die jeweils geöffneten Adressen an.
func (o options) logStartup(l *log.Logger, rx, ctrl []string) {
	l.Printf("Heatronic Proxy %s", version)
	l.Printf("Pitiny %s, 19200 8N1", o.device)
	l.Printf("RX      %v:%s", rx, rxPort)
	if len(ctrl) == 0 {
		l.Print("Control disabled")
		return
	}
	l.Printf("Control %v:%s", ctrl, controlPort)
	if o.client != "" {
		l.Printf("Control LAN client=%s", o.client)
	}
	l.Print("FW100 WW-Sofort enabled=true")
	if o.clockZone != "" {
		l.Printf("FW100 clock zone=%s, automatic=%t", o.clockZone, o.autoClock)
	}
}

// Die Demodaten enthalten absichtlich keine gültigen Heizungsbefehle.
type demoPort struct{ *io.PipeReader }

func (demoPort) send([]byte) error { return errors.New("demo is read-only") }
func newDemo() demoPort {
	r, w := io.Pipe()
	go func() {
		defer w.Close()
		for {
			if _, err := io.WriteString(w, "DEMO"); err != nil {
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
	}()
	return demoPort{r}
}

// Die erste Ziffer ist die Lesernummer. Alle folgenden Bytes sind Nutzdaten,
// auch wenn sie zufällig ebenfalls einer ASCII-Ziffer entsprechen.
func checkRX(addr string) error {
	c, err := net.DialTimeout("tcp4", addr, 3*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	if _, err := io.WriteString(c, "RX"); err != nil {
		return err
	}
	var id [1]byte
	if _, err := io.ReadFull(c, id[:]); err != nil {
		return fmt.Errorf("RX handshake: %w", err)
	}
	if id[0] < '1' || id[0] > '9' {
		return errors.New("invalid RX reader ID")
	}
	var buf [32]byte
	n, err := c.Read(buf[:])
	if n == 0 {
		return fmt.Errorf("no RX data: %w", err)
	}
	fmt.Printf("RX OK (reader %c): % X\n", id[0], buf[:n])
	return nil
}

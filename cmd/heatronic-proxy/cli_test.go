package main

import (
	"io"
	"log"
	"net"
	"strings"
	"testing"
)

func TestStartupLog(t *testing.T) {
	hosts := []string{local, "10.0.0.1"}
	header := "Heatronic Proxy " + version + "\nPitiny /dev/ttyAMA0, 19200 8N1\n" +
		"RX      [127.0.0.1 10.0.0.1]:8088\n"
	for _, tc := range []struct {
		name         string
		ctrl         []string
		client, zone string
		auto         bool
		want         string
	}{
		{"receive only", nil, "", "", false, "Control disabled\n"},
		{"local control", hosts[:1], "", "", false,
			"Control [127.0.0.1]:8089\nFW100 WW-Sofort enabled=true\n"},
		{"manual clock", hosts[:1], "", "UTC", false,
			"Control [127.0.0.1]:8089\nFW100 WW-Sofort enabled=true\nFW100 clock zone=UTC, automatic=false\n"},
		{"LAN and clock", hosts, "10.0.0.2", "Europe/Berlin", true,
			"Control [127.0.0.1 10.0.0.1]:8089\nControl LAN client=10.0.0.2\n" +
				"FW100 WW-Sofort enabled=true\nFW100 clock zone=Europe/Berlin, automatic=true\n"},
	} {
		var out strings.Builder
		o := options{device: "/dev/ttyAMA0", client: tc.client, clockZone: tc.zone, autoClock: tc.auto}
		o.logStartup(log.New(&out, "", 0), hosts, tc.ctrl)
		if got, want := out.String(), header+tc.want; got != want {
			t.Errorf("%s: got %q, want %q", tc.name, got, want)
		}
	}
}

func TestOptions(t *testing.T) {
	const lan = "10.0.0.1"
	const client = "10.0.0.2"
	for _, o := range []options{
		{listen: local}, {listen: local, demo: true}, {listen: local, check: true},
		{listen: lan}, {listen: local, keyFile: "k"}, {listen: lan, keyFile: "k"},
		{listen: lan, keyFile: "k", client: client},
		{listen: local, keyFile: "k", clockZone: "Europe/Berlin"},
		{listen: local, keyFile: "k", clockZone: "Europe/Berlin", autoClock: true},
	} {
		if err := o.validate(); err != nil {
			t.Errorf("%v: %v", o, err)
		}
	}
	for _, o := range []options{
		{listen: local, clockZone: "Europe/Berlin"}, {listen: local, keyFile: "k", clockZone: "Local"},
		{listen: local, demo: true, clockZone: "Europe/Berlin"}, {listen: local, check: true, clockZone: "UTC"},
		{listen: local, autoClock: true}, {listen: local, keyFile: "k", autoClock: true},
		{listen: local, clockZone: "Europe/Berlin", autoClock: true},
		{listen: "0.0.0.0"}, {listen: "::"}, {listen: "host"}, {listen: "203.0.113.1"},
		{listen: lan, demo: true}, {listen: local, demo: true, check: true},
		{listen: local, demo: true, keyFile: "k"}, {listen: local, check: true, keyFile: "k"},
		{listen: lan, client: client}, {listen: local, keyFile: "k", client: client},
		{listen: lan, keyFile: "k", client: lan}, {listen: lan, keyFile: "k", client: "0.0.0.0"},
	} {
		if o.validate() == nil {
			t.Errorf("accepted %v", o)
		}
	}
}

func TestRXHealthCheck(t *testing.T) {
	for _, reply := range []string{"1DEMO", "97", "0", "Adata", "1", ""} {
		ln, err := net.Listen("tcp4", local+":0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			var cmd [2]byte
			if _, err := io.ReadFull(c, cmd[:]); err == nil && string(cmd[:]) == "RX" {
				io.WriteString(c, reply)
			}
		}()
		err = checkRX(ln.Addr().String())
		ln.Close()
		if (err == nil) != (reply == "1DEMO" || reply == "97") {
			t.Fatalf("reply %q, err=%v", reply, err)
		}
	}
}

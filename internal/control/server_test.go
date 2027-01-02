package control

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestPermissions(t *testing.T) {
	if (&Bus{}).allowed("192.0.2.1", "START") {
		t.Fatal("remote control enabled by default")
	}
	b := &Bus{client: "192.0.2.1"}
	for _, ip := range []string{"127.0.0.1", "192.0.2.1", "192.0.2.2", "127.0.0.2", "::1"} {
		local := ip == "127.0.0.1"
		permitted := local || ip == "192.0.2.1"
		if b.allowed(ip, "PROBE") != permitted || b.allowed(ip, "START") != permitted || b.allowed(ip, "STATUS") != local || b.allowed(ip, "RAW") {
			t.Errorf("incorrect permissions for %s", ip)
		}
	}
	for _, n := range []int{0, 31, 33} {
		if _, err := New(make([]byte, n), func([]byte) error { return nil }, Config{}); err == nil {
			t.Errorf("%d-byte key accepted", n)
		}
	}
	if _, err := New(make([]byte, 32), nil, Config{}); err == nil {
		t.Error("allowed missing sender")
	}
}

func sign(key []byte, text string) string {
	m := hmac.New(sha256.New, key)
	io.WriteString(m, text)
	return hex.EncodeToString(m.Sum(nil))
}

func TestControlChannel(t *testing.T) {
	r := clockRig(t, auto, auto, success, identity, slow, identity, slow, taken+announced)
	r.replies = append(r.replies, identity)
	for _, p := range settings["READ_DHW_WEEK"] {
		r.replies = append(r.replies, readAck6+frame(p.prefix+strings.Repeat("\xff", p.size)))
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Serve(ctx, ln) }()
	key := make([]byte, 32)
	format := regexp.MustCompile("^HT3-WWS-1 [a-f0-9]{64}\n$")
	nonces := map[string]bool{}
	call := func(op, expected string, modify func(string) string) string {
		t.Helper()
		c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(2 * time.Second))
		reader := bufio.NewReader(c)
		line, err := reader.ReadString('\n')
		if err != nil || !format.MatchString(line) || nonces[line] {
			t.Fatalf("invalid or reused challenge %q %v", line, err)
		}
		nonces[line] = true
		signed := strings.TrimSuffix(line, "\n") + " " + op
		command := op + " " + sign(key, signed) + "\n"
		if modify != nil {
			command = modify(command)
		}
		if _, err := io.WriteString(c, command); err != nil {
			t.Fatal(err)
		}
		result, err := reader.ReadString('\n')
		if expected == "" {
			if result != "" || err != io.EOF {
				t.Fatalf("expected rejection for %s, got %q %v", op, result, err)
			}
		} else if err != nil || result != expected+" "+sign(key, signed+" "+expected)+"\n" {
			t.Fatalf("invalid signed response to %s: %q %v", op, result, err)
		}
		return command
	}
	call("PROBE", "READY", nil)
	call("START", "", func(string) string { return "START " + strings.Repeat("x", 64) + "\n" })
	call("START", "", func(string) string { return strings.Repeat("x", 160) })
	call("RAW", "", nil)
	call("STATUS", "AUTO", nil)
	previous := call("START", "CONFIRMED", nil)
	call("START", "", func(string) string { return previous })
	call("CLOCK_SYNC", "", func(line string) string { return strings.Replace(line, "CLOCK_SYNC", "CLOCK_CHECK", 1) })
	call("CLOCK_CHECK", "CLOCK_SLOW_180S", nil)
	call("CLOCK_SYNC", "CLOCK_CONFIRMED", nil)
	call("READ_DHW_WEEK", "DATA_"+strings.Repeat("FF", 84), nil)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// Vergleich mit den festen Nachrichten der bisherigen Python-Version.
	// Die Prüfsummen des Pitiny gehören jeweils zum Vergleich.
	const preflight = "233f4d0000ce233f430100f4233f430200f2232153110690ff001900d3ba"
	const start = "232153110710ff000015ffffdd"
	const clockRead = "233f4d0000ce233f430100f4233f430200f223215311049002000ab0232153110490060008a2"
	const clockWrite = "232153110b1006001c020c1d22380200ad"
	expected := preflight + preflight + start + clockRead + clockRead + clockWrite + strings.TrimSuffix(clockRead, "232153110490060008a2")
	for _, p := range settings["READ_DHW_WEEK"] {
		expected += hex.EncodeToString([]byte(p.query))
	}
	if hex.EncodeToString([]byte(strings.Join(r.sent, ""))) != expected {
		t.Fatalf("unexpected UART packets %x", r.sent)
	}
}

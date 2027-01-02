package control

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschlappa/heatronic-proxy/internal/ht"
)

// Synthetische Antworten für die drei benötigten Busadressen.
// Sie werden ausschließlich an den simulierten Empfänger übergeben.
var (
	devices = frame(listing + "\x21\x01" + strings.Repeat("\x00", 13))
	auto    = frame(direct + "\x00\x00\x00")
	boost   = frame(broadcast + "\x08\x00\x00")
	success = ack + boost
)

func frame(data string) string { return data + string([]byte{ht.Checksum([]byte(data)), 0}) }

// rig spielt den Pitiny. Er protokolliert jeden Sendeversuch und liefert
// die vorbereiteten Antworten in der Reihenfolge des jeweiligen Tests.
type rig struct {
	*Bus
	sent    []string
	replies []string
}

func setup(t *testing.T, replies ...string) *rig {
	t.Helper()
	return setupConfig(t, Config{}, replies...)
}

func setupConfig(t *testing.T, cfg Config, replies ...string) *rig {
	t.Helper()
	r := &rig{replies: replies}
	b, err := New(make([]byte, 32), func(p []byte) error {
		r.sent = append(r.sent, string(p))
		for _, q := range checks {
			if string(p) == q.ask {
				r.Feed([]byte(q.reply))
				return nil
			}
		}
		if len(r.replies) > 0 {
			r.Feed([]byte(r.replies[0]))
			r.replies = r.replies[1:]
		}
		return nil
	}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.Bus = b
	r.delays = delays{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond}
	r.Feed([]byte("noise" + devices + auto))
	if !r.Ready() {
		t.Fatal("valid device list ignored")
	}
	r.lastList = time.Now().Add(-3 * time.Second)
	return r
}

func (r *rig) check(t *testing.T, op, result string, packets ...string) {
	t.Helper()
	got := r.request(context.Background(), op)
	if got != result || !slices.Equal(r.sent, packets) || r.data != nil {
		t.Fatalf("%s got %s, UART %x, listening=%v; want %s, UART %x", op, got, r.sent, r.data != nil, result, packets)
	}
	r.sent = nil
}

func TestPresence(t *testing.T) {
	r := setup(t)
	r.check(t, "PROBE", "READY")
	r.lastRX = time.Now().Add(-3 * time.Second)
	r.check(t, "PROBE", "WAIT_BUS")
	r.lastList = time.Now().Add(-76 * time.Second)
	r.Feed([]byte("heartbeat"))
	r.check(t, "START", "BUS_NOT_READY")
	r.Feed([]byte(devices[:19] + "\x00\x00"))
	r.check(t, "PROBE", "WAIT_BUS")
	for _, b := range []byte(devices) {
		r.Feed([]byte{b})
	}
	r.check(t, "PROBE", "READY")
	for _, bits := range []string{"\x03\x01", "\x23\x00"} {
		r.Feed([]byte(devices + frame(listing+bits+devices[6:19])))
		r.check(t, "START", "BUS_NOT_READY")
	}
}

func TestPreflight(t *testing.T) {
	for _, tc := range []struct {
		op, reply, result string
	}{
		{"STATUS", auto, "AUTO"},
		{"START", frame(direct + "\x08\x00\x00"), "ACTIVE"},
		{"START", frame(direct + "\x07\x00\x00"), "OTHER_MODE"},
		{"START", frame(direct + "\x00\x00\x01"), "UNSAFE_MODE"},
		{"START", frame(direct + "\x00\x00\x02"), "UNSAFE_MODE"},
		{"START", frame(direct + "\x00\xc9\x00"), "UNSAFE_MODE"},
		{"START", frame(direct + "\x00\xff\x00"), "UNSAFE_MODE"},
		{"START", frame(direct + "\x00\x32\x01"), "UNSAFE_MODE"},
		{"START", frame(direct + "\x00\x32\x02"), "UNSAFE_MODE"},
		{"START", frame(direct + "\x07\x32\x00"), "OTHER_MODE"},
		{"START", auto + boost, "UNSAFE_MODE"},
	} {
		r := setup(t, tc.reply)
		r.check(t, tc.op, tc.result, askType, askMode, askAddress, readMode)
	}
	setup(t, boost, auto).check(t, "STATUS", "AUTO", askType, askMode, askAddress, readMode, readMode)
	setup(t, boost, boost).check(t, "START", "NO_REPLY", askType, askMode, askAddress, readMode, readMode)
	setup(t, "", auto, success).check(t, "START", "CONFIRMED", askType, askMode, askAddress, readMode, readMode, charge)
}

func TestSolarReduction(t *testing.T) {
	// Vollständige FW100-Antwort mit 5,0 K Absenkung, einschließlich Prüfsumme.
	const reduced = "\x90\x0d\xff\x00\x00\xd3\x00\x32\x00\x1c\x00"
	setup(t, reduced, success).check(t, "START", "CONFIRMED",
		askType, askMode, askAddress, readMode, charge)
	setup(t, reduced+frame(broadcast+"\x00\x00\x00"), success).check(t, "START", "CONFIRMED",
		askType, askMode, askAddress, readMode, charge)
	setup(t, reduced+frame(broadcast+"\x00\x00\x01")).check(t, "START", "UNSAFE_MODE",
		askType, askMode, askAddress, readMode)
	// Eine andere zulässige Absenkung bei der Kontrolle bleibt Automatik.
	for _, v := range []byte{0, 1, 47, 50, 51, 200} {
		reply := frame(direct + string([]byte{0, v, 0}))
		setup(t, reply, ack, reduced, success).check(t, "START", "CONFIRMED",
			askType, askMode, askAddress, readMode, charge, readMode, charge)
	}
}

func TestDelayedPreflight(t *testing.T) {
	// Die Bestätigung gilt weiterhin. Ein verspätetes AUTO könnte aber noch
	// von der Vorabfrage stammen und erlaubt deshalb keinen zweiten Start.
	for _, tc := range []struct{ reply, want string }{
		{auto, "START_UNCONFIRMED"}, {"", "START_UNCONFIRMED"}, {boost, "CONFIRMED"},
	} {
		r := setup(t, "", auto, ack, tc.reply)
		r.check(t, "START", tc.want, askType, askMode, askAddress, readMode, readMode, charge, readMode)
	}
}

func TestSeparateAdapterReplies(t *testing.T) {
	const readAck = "\x23\x21\x73\x06\x00\xca"
	setup(t, readAck+auto, ack, readAck+auto, success).check(t, "START", "CONFIRMED",
		askType, askMode, askAddress, readMode, charge, readMode, charge)
	setup(t, readAck+auto, "", readAck+auto).check(t, "START", "START_UNCONFIRMED",
		askType, askMode, askAddress, readMode, charge, readMode)
}

func TestRetries(t *testing.T) {
	if normalDelays.retry != 2*time.Second || normalDelays.final != 12*time.Second {
		t.Fatal(normalDelays)
	}
	r := setup(t)
	packets := []string{askType, askMode, askAddress}
	var misses []string
	for i := 0; i < 4; i++ {
		packets = append(packets, readMode, charge)
		r.replies = append(misses, auto, success)
		r.check(t, "START", "CONFIRMED", packets...)
		misses = append(misses, auto, ack)
	}
	r.replies = misses
	r.check(t, "START", "START_UNCONFIRMED", packets...)
	// Ein neuer Auftrag beginnt sofort wieder mit der vollständigen Vorprüfung.
	r.replies = []string{auto, success}
	r.check(t, "START", "CONFIRMED", packets[:5]...)
}

// Dieselben unklaren Antworten müssen jede der drei möglichen Wiederholungen
// verhindern. Wir prüfen deshalb auch Fehler nach bereits erlaubten Versuchen.
func TestRequireFreshAutoForEveryRetry(t *testing.T) {
	var prior []string
	packets := []string{askType, askMode, askAddress}
	for i := 0; i < 3; i++ {
		packets = append(packets, readMode, charge)
		for _, tc := range []struct{ first, post string }{
			{"", auto}, {ack + ack, auto}, {ack, ""}, {ack + auto, ""}, {"", boost},
			{ack, boost + strings.Repeat("x", maxData)},
			{ack + "\x0d\x00\x00\x04\x00", auto}, {ack, "\x0d\x00\x00\x01\x00" + auto}, {ack + "\x90\x08\x35\x01", auto},
			{ack + boost[:9], auto}, {ack, boost + auto}, {ack, auto[:9] + "\x00\x00"},
			{ack, frame(direct + "\x01\x00\x00")}, {ack, frame(direct + "\x00\x00\x01")}, {ack, frame(direct + "\x08\x00\x01")},
			{ack, frame(direct + "\x00\xc9\x00")}, {ack, frame(direct + "\x00\x32\x02")},
			{ack, frame(broadcast+"\x00\x32\x01") + auto},
		} {
			r := setup(t, append(prior, auto, tc.first, tc.post)...)
			r.check(t, "START", "START_UNCONFIRMED", append(packets, readMode)...)
		}
		for _, answer := range []string{boost, auto + boost} {
			r := setup(t, append(prior, auto, ack, answer)...)
			r.check(t, "START", "CONFIRMED", append(packets, readMode)...)
		}
		r := setup(t, append(prior, auto, ack, frame(direct+"\x08\x00\x00"))...)
		r.check(t, "START", "CONFIRMED", append(packets, readMode)...)
		prior = append(prior, auto, ack)
	}
}

func TestFailClosed(t *testing.T) {
	r := setup(t)
	r.check(t, "RAW", "INVALID")
	if r.write(context.Background(), charge+"extra") != "INVALID_PACKET" {
		t.Fatal("allowed arbitrary packet")
	}
	r.busy.Lock()
	r.check(t, "START", "BUSY")
	r.check(t, "STATUS", "BUSY")
	r.check(t, "PROBE", "READY")
	r.busy.Unlock()
	r.send = func(p []byte) error { r.sent = append(r.sent, string(p)); return errors.New("UART down") }
	r.check(t, "START", "WRITE_FAILED", askType)
	r.send = func(p []byte) error { r.sent = append(r.sent, string(p)); r.Feed([]byte(checks[1].reply)); return nil }
	r.check(t, "START", "NO_REPLY", askType)
	for _, reply := range []string{ack + strings.Repeat("x", maxData), ack + frame(listing+"\x03"+devices[5:19])} {
		setup(t, auto, reply, auto).check(t, "START", "START_UNCONFIRMED", askType, askMode, askAddress, readMode, charge)
	}
}

func TestDeadline(t *testing.T) {
	r := setup(t, auto, ack, auto)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if got := r.request(ctx, "START"); got != "START_UNCONFIRMED" || !slices.Equal(r.sent, []string{askType, askMode, askAddress, readMode, charge}) {
		t.Fatalf("%s %x", got, r.sent)
	}
	cancel()
	r.sent = nil
	r.request(ctx, "START")
	if len(r.sent) > 0 {
		t.Fatal("sent after cancellation")
	}
}

func TestConcurrentControlAndUART(t *testing.T) {
	r := clockRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	written := make(chan string, 1)
	r.delays = normalDelays
	r.send = func(p []byte) error {
		select {
		case written <- string(p):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	done := make(chan string, 1)
	go func() { done <- r.request(ctx, "START") }()
	for _, pair := range []struct{ packet, reply string }{
		{askType, checks[0].reply}, {askMode, checks[1].reply}, {askAddress, checks[2].reply}, {readMode, auto}, {charge, success},
	} {
		select {
		case pkt := <-written:
			if pkt != pair.packet {
				t.Fatalf("got %x, expected %x", pkt, pair.packet)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case result := <-done:
			t.Fatalf("unexpected early result %s", result)
		}
		if r.request(ctx, "CLOCK_SYNC") != "BUSY" || r.request(ctx, "STATUS") != "BUSY" || r.request(ctx, "START") != "BUSY" || r.request(ctx, "PROBE") != "READY" {
			t.Fatal("parallel request during START")
		}
		for _, b := range []byte(pair.reply) {
			r.Feed([]byte{b})
		}
	}
	if result := <-done; result != "CONFIRMED" {
		t.Fatal(result)
	}
}

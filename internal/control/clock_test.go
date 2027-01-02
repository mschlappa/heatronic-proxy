package control

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

// Feste Beispielbytes für Dienstag, 29.02.2028. Der Regler geht drei
// Minuten nach. Der Test berechnet die erwarteten Nutzbytes unabhängig.
var (
	reference = time.Date(2028, 2, 29, 12, 34, 56, 0, time.UTC)
	identity  = readAck4 + frame("\x90\x0d\x02\x00\x69"+strings.Repeat("\x00", 9))
	slow      = readAck4 + frame("\x90\x0d\x06\x00\x1c\x02\x0c\x1d\x1f\x38\x02\x00")
	onTime    = readAck4 + frame("\x90\x0d\x06\x00\x1c\x02\x0c\x1d\x22\x38\x02\x00")
	announced = frame("\x90\x00\x06\x00\x1c\x02\x0c\x1d\x22\x38\x02\x00")
	pre       = []string{askType, askMode, askAddress, readIdentity, readClock}
)

const (
	adjustment = "\x23\x21\x53\x11\x0b\x10\x06\x00\x1c\x02\x0c\x1d\x22\x38\x02\x00\xad"
	taken      = setClockAck + busAccepted
)

func clockRig(t *testing.T, replies ...string) *rig {
	r := setup(t, replies...)
	r.clock = func() time.Time { return reference }
	return r
}

func TestClockPermissions(t *testing.T) {
	r := setup(t)
	r.client = "192.0.2.1"
	for _, op := range []string{"CLOCK_CHECK", "CLOCK_SYNC"} {
		if r.allowed("127.0.0.1", op) {
			t.Fatal("clock enabled by default")
		}
		r.check(t, op, "INVALID")
	}
	if r.write(context.Background(), adjustment) != "INVALID_PACKET" {
		t.Fatal("write without opt-in")
	}
	r.clock = func() time.Time { return reference }
	for _, op := range []string{"CLOCK_CHECK", "CLOCK_SYNC"} {
		if !r.allowed("127.0.0.1", op) || r.allowed(r.client, op) || r.allowed("127.0.0.2", op) {
			t.Fatal(op)
		}
	}
	r.busy.Lock()
	r.check(t, "CLOCK_SYNC", "BUSY")
	r.check(t, "CLOCK_CHECK", "BUSY")
	r.busy.Unlock()
	r.check(t, "CLOCK_SYNC 2029", "INVALID")
	for _, op := range []string{"START", "STATUS", "CLOCK_CHECK"} {
		r.current = op
		if r.packetAllowed(adjustment) || op != "START" && r.packetAllowed(charge) {
			t.Fatalf("wrong permission %s", op)
		}
	}
	r.current = "CLOCK_SYNC"
	for _, pkt := range []string{charge, readMode, adjustment[:16], adjustment + "x", adjustment[:16] + "x", "junk" + adjustment[4:]} {
		if r.write(context.Background(), pkt) != "INVALID_PACKET" {
			t.Fatalf("allowed %x", pkt)
		}
	}
}

func TestClockCalendar(t *testing.T) {
	if clockPacket(reference) != adjustment {
		t.Fatalf("%x", clockPacket(reference))
	}
	for _, bad := range []string{"", "1c020c1e22380300", "1c02181d22380200", "1c020c1d22380100", "1c020c1d22380201", "1c020c1d223c0200", "ff020c1d22380200"} {
		p, _ := hex.DecodeString(bad)
		if !parseClock(p).IsZero() {
			t.Errorf("accepted %x", p)
		}
	}
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, stamp := range []string{"2028-03-26T01:58:00+01:00", "2028-10-29T02:05:00+01:00", "2028-01-02T00:01:00+01:00", "2028-01-02T23:59:00+01:00"} {
		now, err := time.ParseInLocation(time.RFC3339, stamp, zone)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := difference(now, parseClock([]byte(clockPacket(now)[8:16]))); ok {
			t.Errorf("unsafe boundary %s", stamp)
		}
	}
	sun := time.Date(2028, 7, 2, 10, 21, 30, 0, zone)
	if got := clockPacket(sun)[8:16]; got != "\x1c\x07\x0a\x02\x15\x1e\x07\x00" {
		t.Fatalf("summer Sunday %x", got)
	}
	for _, n := range []int{-601, -600, -6, 0, 6, 600, 601, 86400} {
		delta, ok := difference(reference, reference.Add(time.Duration(n)*time.Second))
		if ok != (n >= -600 && n <= 600) || ok && delta != time.Duration(-n)*time.Second {
			t.Fatal(n, delta, ok)
		}
	}
}

func TestClockPreflight(t *testing.T) {
	clockRig(t, identity, slow).check(t, "CLOCK_CHECK", "CLOCK_SLOW_180S", pre...)
	fast := readAck4 + frame("\x90\x0d\x06\x00\x1c\x02\x0c\x1d\x23\x38\x02\x00")
	clockRig(t, identity, fast).check(t, "CLOCK_CHECK", "CLOCK_FAST_60S", pre...)
	clockRig(t, identity, onTime).check(t, "CLOCK_SYNC", "CLOCK_OK", pre...)
	other := readAck4 + frame("\x90\x0d\x02\x00\x68"+strings.Repeat("\x00", 9))
	clockRig(t, other).check(t, "CLOCK_SYNC", "UNSUPPORTED_CONTROLLER", pre[:4]...)
	r := clockRig(t, identity, slow)
	r.clock = func() time.Time { return time.Time{} }
	r.check(t, "CLOCK_SYNC", "CLOCK_UNSYNCED", pre...)
	for _, tc := range []struct{ data, want string }{
		{"", "NO_REPLY"}, {readAck4 + frame("\x90\x00\x06\x00"+slow[10:18]), "NO_REPLY"},
		{slow[:18] + "x\x00", "BLOCKED"}, {slow[6:], "BLOCKED"}, {slow + onTime, "BLOCKED"},
		{readAck4 + frame("\x90\x0d\x06\x00\x1c\x02\x0c\x1d\x00\x38\x02\x00"), "CLOCK_BLOCKED"},
		{readAck4 + frame("\x90\x0d\x06\x00\x1c\x02\x0c\x1d\x1f\x38\x02\x04"), "CLOCK_BLOCKED"},
	} {
		clockRig(t, identity, tc.data).check(t, "CLOCK_SYNC", tc.want, pre...)
	}
}

func TestClockOneWrite(t *testing.T) {
	sent := append(pre, adjustment)
	clockRig(t, identity, slow, setClockAck+busRejected).check(t, "CLOCK_SYNC", "CLOCK_REJECTED", sent...)
	// Nach dem Stellen meldet der FW100 seine neue Zeit von sich aus.
	// Auf dem Bus folgt kein weiterer Lesebefehl.
	clockRig(t, identity, slow, taken+announced).check(t, "CLOCK_SYNC", "CLOCK_CONFIRMED", sent...)
	for _, reply := range []string{
		"", taken, setClockAck + announced, busAccepted + announced, busAccepted + setClockAck + announced,
		taken + busRejected + announced, taken + busAccepted + announced, taken + strings.Repeat("x", maxData),
		announced + taken, setClockAck + announced + busAccepted, taken + onTime,
		taken + announced[:13], taken + announced[:12] + "\x00\x00",
		taken + frame("\x90\x00\x06\x00"+slow[10:18]),
		taken + frame("\x90\x00\x06\x00"+onTime[10:17]+"\x04"),
	} {
		clockRig(t, identity, slow, reply).check(t, "CLOCK_SYNC", "CLOCK_UNCONFIRMED", sent...)
	}
	r := clockRig(t, identity, slow)
	send := r.send
	r.send = func(p []byte) error {
		if string(p) == adjustment {
			r.sent = append(r.sent, string(p))
			if r.request(context.Background(), "START") != "BUSY" {
				t.Fatal("WWS during clock write")
			}
			return errors.New("partial write")
		}
		return send(p)
	}
	r.check(t, "CLOCK_SYNC", "CLOCK_UNCONFIRMED", sent...)
}

// So wächst der Empfangspuffer, wenn Quittungen und Zeittelegramm
// einzeln und mit anderem Busverkehr dazwischen eintreffen.
func TestClockReceiptInParts(t *testing.T) {
	data := []byte(setClockAck + devices + busAccepted + auto + announced)
	for i := range data {
		if stamp, rejected := clockReceipt(data[:i]); rejected || !stamp.IsZero() {
			t.Fatalf("premature receipt at byte %d", i)
		}
	}
	if stamp, rejected := clockReceipt(data); rejected || !stamp.Equal(reference) {
		t.Fatalf("missing broadcast: %v", stamp)
	}
}

func TestClockThresholds(t *testing.T) {
	for _, s := range []int{-10, -9, 6, 9, 10} {
		now := reference.Add(time.Duration(s) * time.Second)
		r := clockRig(t, identity, onTime)
		r.clock = func() time.Time { return now }
		if s == 10 || s == -10 {
			r.check(t, "CLOCK_SYNC", "CLOCK_UNCONFIRMED", append(pre, clockPacket(now))...)
		} else {
			r.check(t, "CLOCK_SYNC", "CLOCK_OK", pre...)
		}
	}
	for _, s := range []int{5, 6} {
		r := clockRig(t, identity, slow, taken+announced)
		calls := 0
		r.clock = func() time.Time {
			calls++
			if calls == 1 {
				return reference
			}
			return reference.Add(time.Duration(s) * time.Second)
		}
		want := "CLOCK_CONFIRMED"
		if s == 6 {
			want = "CLOCK_UNCONFIRMED"
		}
		r.check(t, "CLOCK_SYNC", want, append(pre, adjustment)...)
	}
}

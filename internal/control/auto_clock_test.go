package control

import (
	"context"
	"slices"
	"testing"
	"time"
)

// Die Testuhr springt zwischen den Meldungen. Der Busverkehr und die
// Anfragen an den simulierten Adapter brauchen keine echte Wartezeit.
func autoRig(t *testing.T, replies ...string) (*rig, *time.Time) {
	t.Helper()
	now := reference
	r := setupConfig(t, Config{Clock: func() time.Time { return now }, AutoClock: true}, replies...)
	return r, &now
}

func announcement(now time.Time, lag int) string {
	return frame(clockBroadcast + clockPacket(now.Add(-time.Duration(lag) * time.Second))[8:16])
}

func TestAutoClockOptIn(t *testing.T) {
	if _, err := New(make([]byte, 32), func([]byte) error { return nil }, Config{AutoClock: true}); err == nil {
		t.Fatal("missing clock")
	}
	if clockRig(t).auto != nil {
		t.Fatal("manual clock option enabled automation")
	}
	r, _ := autoRig(t)
	if r.allowed("127.0.0.1", "CLOCK_AUTO") || r.allowed("192.0.2.1", "CLOCK_AUTO") {
		t.Fatal("exposed to clients")
	}
	r.check(t, "CLOCK_AUTO", "INVALID")
}

func TestAutoClockPair(t *testing.T) {
	for _, tc := range []struct {
		lags []int
		due  bool
	}{
		{[]int{16}, false}, {[]int{15, 15}, false}, {[]int{16, 15}, false}, {[]int{-15, -16}, false},
		{[]int{16, 20}, true}, {[]int{-20, -16}, true}, {[]int{16, -20}, false}, {[]int{16, -20, -16}, true},
		{[]int{30, 0, 30}, false}, {[]int{20, 601}, false}, {[]int{-601, -20}, false},
	} {
		r, now := autoRig(t)
		for _, n := range tc.lags {
			data := []byte(announcement(*now, n))
			for _, b := range data {
				r.Feed([]byte{b})
			}
			r.Feed([]byte("other bytes"))
			*now = now.Add(time.Minute)
		}
		if r.auto.due != tc.due || (len(r.auto.wake) > 0) != tc.due {
			t.Errorf("lags %v: due=%t", tc.lags, r.auto.due)
		}
	}
}

func TestAutoClockBreaks(t *testing.T) {
	for _, reason := range []string{"rx gap", "missing minute", "bad CRC", "bad calendar", "unsynchronized", "duplicate", "direct only"} {
		t.Run(reason, func(t *testing.T) {
			r, now := autoRig(t)
			old := announcement(*now, 21)
			r.Feed([]byte(old))
			*now = reference.Add(time.Minute)
			next := announcement(*now, 21)
			switch reason {
			case "rx gap":
				r.lastRX = time.Now().Add(-3 * time.Second)
			case "missing minute":
				*now = now.Add(time.Minute)
				next = announcement(*now, 21)
			case "bad CRC":
				r.Feed([]byte(old[:12] + string([]byte{old[12] ^ 1, 0})))
			case "bad calendar":
				r.Feed([]byte(frame(old[:11] + "\x04")))
			case "unsynchronized":
				*now = time.Time{}
				r.Feed([]byte(old))
				*now = reference.Add(time.Minute)
			case "duplicate":
				next = old
			case "direct only":
				next = slow
			}
			r.Feed([]byte(next))
			if len(r.auto.wake) != 0 {
				t.Fatal("unexpected action")
			}
		})
	}
}

// Vor dem Senden wird die aktuelle Pi-Zeit genommen. Die verzögerte
// Direktantwort zur Uhr gehört nicht zu diesem Ablauf.
func TestAutoClockWorker(t *testing.T) {
	r, now := autoRig(t, identity, taken+announced)
	*now = reference.Add(-62 * time.Second)
	r.Feed([]byte(announcement(*now, -25)))
	*now = now.Add(time.Minute)
	r.Feed([]byte(announcement(*now, -25)))
	*now = reference
	send := r.send
	written := make(chan struct{}, 1)
	r.send = func(p []byte) error {
		err := send(p)
		if string(p) == adjustment {
			written <- struct{}{}
		}
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); r.RunAutoClock(ctx) }()
	select {
	case <-written:
	case <-time.After(time.Second):
		t.Fatal("no adjustment")
	}
	// Auf die Bestätigung warten, bevor der Kontext beendet wird.
	r.busy.Lock()
	r.busy.Unlock()
	cancel()
	<-done
	if r.auto.paused || r.auto.due || !slices.Equal(r.sent, []string{askType, askMode, askAddress, readIdentity, adjustment}) {
		t.Fatalf("unexpected result %+v, sent %x", r.auto, r.sent)
	}
}

func signalPair(r *rig, now *time.Time) {
	*now = reference.Add(-time.Minute)
	r.Feed([]byte(announcement(*now, 21)))
	*now = reference
	r.Feed([]byte(announcement(*now, 21)))
}

func TestAutoClockUnconfirmed(t *testing.T) {
	for _, reply := range []string{"", taken, setClockAck + busRejected, taken + announcement(reference, 20)} {
		r, now := autoRig(t, identity, reply)
		signalPair(r, now)
		select {
		case <-r.auto.wake:
		default:
			t.Fatal("missing trigger")
		}
		got := r.autoClockOnce(context.Background())
		want := "CLOCK_UNCONFIRMED"
		if reply == setClockAck+busRejected {
			want = "CLOCK_REJECTED"
		}
		if got != want || !r.auto.paused || !slices.Equal(r.sent, []string{askType, askMode, askAddress, readIdentity, adjustment}) {
			t.Fatalf("%s, packets %x", got, r.sent)
		}
		// Auch nach mehreren neuen Paaren, einer Lücke oder einem
		// Richtungswechsel wird kein weiterer Auftrag erzeugt.
		for _, n := range []int{20, 20, 20, -21, -21, 0, 20, 20} {
			*now = now.Add(time.Minute)
			r.Feed([]byte(announcement(*now, n)))
		}
		if len(r.auto.wake) != 0 || !r.auto.paused {
			t.Fatal("automatic retry")
		}
		r.sent = nil
		r.replies = []string{auto, success, identity, onTime, identity, slow, taken + announced}
		r.check(t, "START", "CONFIRMED", askType, askMode, askAddress, readMode, charge)
		*now = reference
		r.check(t, "CLOCK_SYNC", "CLOCK_OK", pre...)
		if !r.auto.paused {
			t.Fatal("WWS or a direct reply released a blocked clock")
		}
		r.check(t, "CLOCK_SYNC", "CLOCK_CONFIRMED", append(pre, adjustment)...)
		if r.auto.paused || r.auto.due {
			t.Fatal("manual confirmation did not reset the monitor")
		}
	}
}

func TestAutoClockGuards(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"busy", "BUSY"}, {"wrong controller", "UNSUPPORTED_CONTROLLER"}, {"missing controller", "NO_REPLY"},
		{"stale", "CLOCK_BLOCKED"}, {"lost sync", "CLOCK_BLOCKED"}, {"new report", "CLOCK_BLOCKED"},
		{"list expired", "BUS_NOT_READY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, now := autoRig(t, identity)
			signalPair(r, now)
			before := []string{askType, askMode, askAddress, readIdentity}
			switch tc.name {
			case "busy":
				r.busy.Lock()
				defer r.busy.Unlock()
				before = nil
			case "wrong controller":
				r.replies = []string{readAck4 + frame("\x90\x0d\x02\x00\x68"+identity[11:20])}
			case "missing controller":
				r.replies = nil
			case "stale":
				*now = now.Add(16 * time.Second)
				before = nil
			case "lost sync":
				*now = time.Time{}
				before = nil
			case "new report":
				r.replies = []string{identity + announced}
			case "list expired":
				r.lastList = time.Time{}
				before = nil
			}
			got := r.autoClockOnce(context.Background())
			if got != tc.want || !slices.Equal(before, r.sent) {
				t.Fatalf("got %s, UART %x", got, r.sent)
			}
		})
	}
}

// Zwischen Identitätsantwort und Stellbefehl meldet die Geräteliste,
// dass der FW100 nicht mehr am Bus ist. Es wurde noch nichts gestellt.
func TestClockBlockedBeforeSending(t *testing.T) {
	missing := frame(listing + "\x21\x00" + devices[6:19])
	r, now := autoRig(t, identity+missing)
	signalPair(r, now)
	if got := r.autoClockOnce(context.Background()); got != "BUS_NOT_READY" || r.auto.paused || len(r.sent) != 4 {
		t.Fatalf("unexpected pause before write: %s %x", got, r.sent)
	}
	r, _ = autoRig(t, identity, slow+missing)
	r.auto.paused = true
	r.check(t, "CLOCK_SYNC", "BUS_NOT_READY", pre...)
	if !r.auto.paused {
		t.Fatal("failed manual attempt cleared prior pause")
	}
}

func TestAutoClockFailedIdentification(t *testing.T) {
	other := readAck4 + frame("\x90\x0d\x02\x00\x68"+identity[11:20])
	for _, reply := range []string{"", "noise", other} {
		r, now := autoRig(t, reply)
		signalPair(r, now)
		if reply == "noise" {
			// Empfangslücke während der Abfrage. Der erste neue Datenblock
			// löscht die letzte Zeitmeldung und enthält keine Kennung.
			send := r.send
			r.send = func(p []byte) error {
				if string(p) == readIdentity {
					r.lastRX = time.Now().Add(-3 * time.Second)
				}
				return send(p)
			}
		}
		select {
		case <-r.auto.wake:
		default:
			t.Fatal("no initial trigger")
		}
		got := r.autoClockOnce(context.Background())
		for minute := 1; minute <= 11; minute++ {
			*now = now.Add(time.Minute)
			r.Feed([]byte(announcement(*now, 21)))
			want := reply != other && minute == 11
			if (len(r.auto.wake) != 0) != want || len(r.sent) != 4 {
				t.Fatalf("%s minute %d, trigger=%v, packets %x", got, minute, len(r.auto.wake), r.sent)
			}
		}
	}
}

func TestAutoClockAndHotWater(t *testing.T) {
	r, now := autoRig(t, auto, success)
	signalPair(r, now)
	send := r.send
	duringWWS, duringClock := false, false
	r.send = func(p []byte) error {
		switch string(p) {
		case charge:
			duringWWS = r.autoClockOnce(context.Background()) == "BUSY"
		case clockPacket(*now):
			duringClock = r.request(context.Background(), "START") == "BUSY"
		}
		return send(p)
	}
	r.check(t, "START", "CONFIRMED", askType, askMode, askAddress, readMode, charge)
	*now = now.Add(time.Minute)
	r.Feed([]byte(announcement(*now, 21)))
	r.replies = []string{identity, taken + announcement(*now, 0)}
	if got := r.autoClockOnce(context.Background()); got != "CLOCK_CONFIRMED" || !duringWWS || !duringClock {
		t.Fatalf("clock %s, exclusive during WWS=%t clock=%t", got, duringWWS, duringClock)
	}
}

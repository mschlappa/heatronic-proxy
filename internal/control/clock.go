package control

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"time"

	"github.com/mschlappa/heatronic-proxy/internal/ht"
)

// Die Uhr der Zeitprogramme gehört dem FW100 (0x10). Wir fragen ihn
// direkt nach seiner Kennung und nach Typ 0x06. Beide Abfragen haben
// vier Nutzbytes für die Pitiny, der Stellbefehl hat elf.
const (
	readIdentity   = "\x23\x21\x53\x11\x04\x90\x02\x00\x0a\xb0"
	clockBroadcast = "\x90\x00\x06\x00"
	readClock      = "\x23\x21\x53\x11\x04\x90\x06\x00\x08\xa2"
	setClockHead   = "\x23\x21\x53\x11\x0b\x10\x06\x00"
	readAck4       = "\x23\x21\x73\x04\x00\xce"
	setClockAck    = "\x23\x21\x73\x0b\x00\xd0"
	busAccepted    = "\x0d\x00\x00\x01\x00"
	busRejected    = "\x0d\x00\x00\x04\x00"
	maxAdjustment  = 10 * time.Minute
	// Abstand zwischen beiden Grenzen verhindert eine scheinbare
	// Korrektur allein durch Antwortlaufzeit und Sekundenrundung.
	minAdjustment = 10 * time.Second
	tolerance     = 5 * time.Second
)

// Junkers überträgt die Stunde vor dem Kalendertag, Montag als 1 und
// Sonntag als 7. Das letzte Byte bleibt 0, auch im Sommer.
func clockPacket(t time.Time) string {
	if t.Year() < 2000 || t.Year() > 2099 {
		return ""
	}
	p := append([]byte(setClockHead), byte(t.Year()-2000), byte(t.Month()), byte(t.Hour()), byte(t.Day()),
		byte(t.Minute()), byte(t.Second()), byte((t.Weekday()+6)%7+1), 0)
	return string(append(p, ht.Checksum(p)))
}

// UTC dient hier nur als Kalender ohne Zeitumstellung. Ein Rundvergleich
// erkennt auch normalisierte Werte wie den 31. Februar, falsche Wochentage
// oder unbekannte Statusbits.
func parseClock(p []byte) time.Time {
	if len(p) != 8 {
		return time.Time{}
	}
	t := time.Date(2000+int(p[0]), time.Month(p[1]), int(p[3]), int(p[2]), int(p[4]), int(p[5]), 0, time.UTC)
	pkt := clockPacket(t)
	if pkt == "" || pkt[8:16] != string(p) {
		return time.Time{}
	}
	return t
}

func validAdjustment(pkt string) bool {
	return len(pkt) == 17 && pkt[:8] == setClockHead && !parseClock([]byte(pkt[8:16])).IsZero() &&
		ht.Checksum([]byte(pkt[:16])) == pkt[16]
}

// Für die Vorabfrage zählen nur Direktantworten an die Pitiny nach der
// passenden Adapterquittung. Eine ältere Rundmeldung genügt hier nicht.
func (b *Bus) readDirect(ctx context.Context, query, prefix string, size int) ([]byte, string) {
	var payload []byte
	result := b.exchange(ctx, query, b.delays.read, func(d []byte) bool {
		i := bytes.Index(d, []byte(prefix))
		n := len(prefix) + size + 2
		if i < 0 || len(d)-i < n {
			return false
		}
		f := d[i : i+n]
		if bytes.Count(d, []byte(readAck4)) == 1 && bytes.Contains(d[:i], []byte(readAck4)) &&
			bytes.Count(d, []byte(prefix)) == 1 && valid(f) {
			payload = bytes.Clone(f[len(prefix) : n-2])
		}
		return true
	})
	if result == "" && payload == nil {
		result = "BLOCKED"
	}
	return payload, result
}

// Wir korrigieren nur den Gang der Uhr. Bei anderem Datum, einer
// Zeitumstellung oder nahe Mitternacht bleibt die Einstellung unverändert.
func difference(now, reported time.Time) (time.Duration, bool) {
	if now.IsZero() || reported.IsZero() || now.Year() != reported.Year() || now.YearDay() != reported.YearDay() {
		return 0, false
	}
	before, after := now.Add(-maxAdjustment), now.Add(maxAdjustment)
	_, z1 := before.Zone()
	_, z2 := after.Zone()
	if z1 != z2 || before.YearDay() != after.YearDay() {
		return 0, false
	}
	target := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), now.Minute(), now.Second(), 0, time.UTC)
	delta := target.Sub(reported)
	return delta, delta.Abs() <= maxAdjustment
}

// Direkt nach dem Stellen sendet der FW100 seine Uhrzeit an alle.
// Nur eine neue Rundmeldung hinter beiden Quittungen gehört zum Auftrag.
// Die drei Nachrichten dürfen in einem oder mehreren Leseblöcken ankommen.
func clockReceipt(d []byte) (reported time.Time, rejected bool) {
	i := bytes.Index(d, []byte(setClockAck))
	if i < 0 || bytes.Count(d, []byte(setClockAck)) != 1 {
		return time.Time{}, false
	}
	rest := d[i+len(setClockAck):]
	accepted := bytes.Count(rest, []byte(busAccepted))
	denied := bytes.Count(rest, []byte(busRejected))
	if accepted+denied != 1 {
		return time.Time{}, false
	}
	if denied == 1 {
		return time.Time{}, true
	}
	rest = rest[bytes.Index(rest, []byte(busAccepted))+len(busAccepted):]
	i = bytes.Index(rest, []byte(clockBroadcast))
	if i < 0 || len(rest)-i < 14 || !valid(rest[i:i+14]) {
		return time.Time{}, false
	}
	return parseClock(rest[i+4 : i+12]), false
}

func (b *Bus) controllerClock(ctx context.Context, op string) string {
	id, result := b.readDirect(ctx, readIdentity, "\x90\x0d\x02\x00", 10)
	if result != "" {
		return result
	}
	if id[0] != 105 {
		return "UNSUPPORTED_CONTROLLER"
	}
	if op == "CLOCK_AUTO" {
		// Die Direktantwort kann veraltet sein. Nur die beiden
		// Rundmeldungen entscheiden, ob die Uhr gestellt werden soll.
		return b.adjustClock(ctx, b.clock())
	}
	const reply = "\x90\x0d\x06\x00"
	data, result := b.readDirect(ctx, readClock, reply, 8)
	if result != "" {
		return result
	}
	now := b.clock()
	if now.IsZero() {
		return "CLOCK_UNSYNCED"
	}
	delta, ok := difference(now, parseClock(data))
	if !ok {
		return "CLOCK_BLOCKED"
	}
	if delta.Abs() < minAdjustment {
		return "CLOCK_OK"
	}
	if op == "CLOCK_CHECK" {
		if delta > 0 {
			return fmt.Sprintf("CLOCK_SLOW_%dS", delta/time.Second)
		}
		return fmt.Sprintf("CLOCK_FAST_%dS", -delta/time.Second)
	}
	if op != "CLOCK_SYNC" {
		return "INVALID"
	}

	return b.adjustClock(ctx, now)
}

func (b *Bus) adjustClock(ctx context.Context, now time.Time) string {
	w := b.auto
	if w == nil {
		return b.sendClock(ctx, now)
	}
	b.mu.Lock()
	if b.current == "CLOCK_AUTO" && !w.ready(now) {
		b.mu.Unlock()
		return "CLOCK_BLOCKED"
	}
	wasPaused := w.paused
	w.reset()
	w.paused = true
	b.mu.Unlock()

	result := b.sendClock(ctx, now)
	b.mu.Lock()
	switch result {
	case "CLOCK_CONFIRMED":
		w.paused = false
	case "BUS_NOT_READY":
		// Vor dem ersten Byte abgebrochen. Eine ältere Sperre bleibt bestehen.
		w.paused = wasPaused
	}
	paused := w.paused
	b.mu.Unlock()
	if paused && !wasPaused {
		log.Print("FW100 clock automation paused until a confirmed manual adjustment or proxy restart")
	}
	return result
}

func (b *Bus) sendClock(ctx context.Context, now time.Time) string {
	// Ein einziger Stellbefehl. Eine weitere Leseanfrage würde den
	// Empfangspuffer leeren und könnte die Bestätigung verwerfen.
	var reported time.Time
	var rejected bool
	result := b.exchange(ctx, clockPacket(now), b.delays.read, func(d []byte) bool {
		reported, rejected = clockReceipt(d)
		return rejected || !reported.IsZero()
	})
	if result == "BUS_NOT_READY" {
		return result
	}
	if result != "" {
		return "CLOCK_UNCONFIRMED"
	}
	if rejected {
		return "CLOCK_REJECTED"
	}
	delta, ok := difference(b.clock(), reported)
	if !ok || delta.Abs() > tolerance {
		return "CLOCK_UNCONFIRMED"
	}
	return "CLOCK_CONFIRMED"
}

package control

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/mschlappa/heatronic-proxy/internal/ht"
)

// Die Uhr der Zeitprogramme gehört dem FW100 (0x10). Wir fragen ihn
// direkt nach seiner Kennung und nach Typ 0x06. Beide Abfragen haben
// vier Nutzbytes für die Pitiny, der Stellbefehl hat elf.
const (
	readIdentity  = "\x23\x21\x53\x11\x04\x90\x02\x00\x0a\xb0"
	readClock     = "\x23\x21\x53\x11\x04\x90\x06\x00\x08\xa2"
	setClockHead  = "\x23\x21\x53\x11\x0b\x10\x06\x00"
	readAck4      = "\x23\x21\x73\x04\x00\xce"
	setClockAck   = "\x23\x21\x73\x0b\x00\xd0"
	busAccepted   = "\x0d\x00\x00\x01\x00"
	busRejected   = "\x0d\x00\x00\x04\x00"
	maxAdjustment = 10 * time.Minute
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

// Es zählt nur eine vollständige Direktantwort an die Pitiny nach der
// passenden Adapterquittung. Eine reguläre Rundmeldung genügt nie.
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

func clockReceipt(d []byte) string {
	i := bytes.Index(d, []byte(setClockAck))
	if i < 0 || bytes.Count(d, []byte(setClockAck)) != 1 {
		return ""
	}
	rest := d[i+len(setClockAck):]
	accepted := bytes.Count(rest, []byte(busAccepted))
	rejected := bytes.Count(rest, []byte(busRejected))
	if accepted+rejected != 1 {
		return ""
	}
	if rejected == 1 {
		return "CLOCK_REJECTED"
	}
	return "ACCEPTED"
}

func (b *Bus) controllerClock(ctx context.Context, op string) string {
	id, result := b.readDirect(ctx, readIdentity, "\x90\x0d\x02\x00", 10)
	if result != "" {
		return result
	}
	if id[0] != 105 {
		return "UNSUPPORTED_CONTROLLER"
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

	// Genau ein Versuch. Auch nach einem Schreibfehler können bereits
	// Bytes beim Regler sein. Ausschließlich ein frischer Vergleich nach
	// der Quittung kann die Übernahme bestätigen.
	var receipt string
	result = b.exchange(ctx, clockPacket(now), b.delays.read, func(d []byte) bool {
		receipt = clockReceipt(d)
		return receipt != ""
	})
	if result == "BUS_NOT_READY" {
		return result
	}
	if result != "" {
		return "CLOCK_UNCONFIRMED"
	}
	if receipt == "CLOCK_REJECTED" {
		return receipt
	}
	data, result = b.readDirect(ctx, readClock, reply, 8)
	if result != "" {
		return "CLOCK_UNCONFIRMED"
	}
	delta, ok = difference(b.clock(), parseClock(data))
	if !ok || delta.Abs() > tolerance {
		return "CLOCK_UNCONFIRMED"
	}
	return "CLOCK_CONFIRMED"
}

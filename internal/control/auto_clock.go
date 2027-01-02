package control

import (
	"bytes"
	"context"
	"log"
	"time"
)

// Der FW100 meldet die Zeit ungefähr einmal pro Minute. Wir zählen ganze
// Sekunden wie beim manuellen Vergleich. Genau 15 Sekunden reichen nicht.
const autoThreshold = 15 * time.Second

// Alle Felder außer dem Kanal gehören unter die Empfangssperre b.mu.
// Auf dem Pi bleibt nur die letzte Beobachtung im RAM.
type clockWatch struct {
	wake         chan struct{}
	at, reported time.Time
	delta        time.Duration
	due          bool
	paused       bool
	retryAfter   time.Time
}

func (w *clockWatch) reset() {
	w.at, w.reported, w.delta, w.due = time.Time{}, time.Time{}, 0, false
}

func (w *clockWatch) observe(now, reported time.Time) {
	delta, ok := difference(now, reported)
	if !ok || delta.Abs() <= autoThreshold || now.Before(w.retryAfter) {
		w.reset()
		return
	}
	// Nur benachbarte Minuten zählen. Damit lösen weder zwei Kopien
	// derselben Meldung noch ein ausgefallener Minutentakt aus.
	nextMinute := func(gap time.Duration) bool { return gap >= 45*time.Second && gap <= 90*time.Second }
	w.due = nextMinute(now.Sub(w.at)) && nextMinute(reported.Sub(w.reported)) && (delta > 0) == (w.delta > 0)
	w.at, w.reported, w.delta = now, reported, delta
	if w.due {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
}

// Bei der Adapterprüfung vergeht etwas Zeit. Eine zwischenzeitliche
// Korrektur, ein Uhrsprung oder eine Empfangslücke entwertet den Auftrag.
func (w *clockWatch) ready(now time.Time) bool {
	age := now.Sub(w.at)
	if !w.due || w.paused || age < 0 || age > 15*time.Second {
		return false
	}
	_, ok := difference(now, w.reported.Add(age))
	return ok
}

// Das Fenster enthält bis zu 13 alte Bytes. So zählt ein auf mehrere
// Lesevorgänge verteiltes Telegramm erst beim letzten Byte und genau einmal.
func (b *Bus) watchClock(data []byte) {
	for len(data) >= 14 {
		i := bytes.Index(data, []byte(clockBroadcast))
		if i < 0 || len(data)-i < 14 {
			return
		}
		f := data[i : i+14]
		if valid(f) {
			b.auto.observe(b.clock(), parseClock(f[4:12]))
		} else {
			b.auto.reset()
		}
		data = data[i+14:]
	}
}

// Der serielle Leser muss auch die Antworten empfangen können. Ein
// einziger Hintergrundablauf wartet deshalb auf das Signal des Lesers.
func (b *Bus) RunAutoClock(ctx context.Context) {
	if b.auto == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.auto.wake:
			result := b.autoClockOnce(ctx)
			log.Printf("FW100 CLOCK_AUTO %s", result)
		}
	}
}

// Wenn schon die Vorprüfung scheitert, soll sie den Bus nicht jede
// Minute erneut belegen. Hier wurde noch kein Stellbefehl gesendet.
func (b *Bus) autoClockOnce(ctx context.Context) string {
	// Eine Empfangslücke während der Abfrage löscht die letzte Meldung.
	// Die Wartezeit zählt deshalb ab dem Beginn der Vorprüfung.
	started := b.clock()
	b.mu.Lock()
	ready := b.auto.ready(started)
	b.mu.Unlock()
	if !ready {
		return "CLOCK_BLOCKED"
	}
	result := b.withBus(ctx, "CLOCK_AUTO", b.controllerClock)
	b.mu.Lock()
	switch result {
	case "UNSUPPORTED_CONTROLLER":
		b.auto.paused = true
	case "NO_REPLY", "BLOCKED", "WRITE_FAILED":
		b.auto.retryAfter = started.Add(10 * time.Minute)
		b.auto.reset()
	}
	b.mu.Unlock()
	return result
}

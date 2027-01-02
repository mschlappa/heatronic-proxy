package control

import (
	"bytes"
	"context"
	"log"
	"time"
)

// WW-Sofort hat eigene Voraussetzungen und eine eigene Wiederholungsregel.
// Andere Aufträge dürfen diese Regeln nicht erben.
const (
	readMode = "\x23\x21\x53\x11\x06\x90\xff\x00\x19\x00\xd3\xba"
	charge   = "\x23\x21\x53\x11\x07\x10\xff\x00\x00\x15\xff\xff\xdd"

	// ack kommt vom Pitiny und bestätigt nur die Aufnahme in den Puffer.
	// Der FW100 antwortet entweder direkt an uns (0x0D) oder an alle (0x00).
	ack        = "\x23\x21\x73\x07\x00\xc8"
	direct     = "\x90\x0d\xff\x00\x00\xd3"
	broadcast  = "\x90\x00\xff\x00\x00\xd3"
	maxRetries = 3
)

// latest sucht rückwärts nach der letzten vollständigen Betriebsart mit
// gültiger Prüfsumme. Bei einer gezielten Abfrage zählen nur Direktantworten.
// Für die Bestätigung kann auch die Meldung des FW100 an alle genügen.
func latest(data []byte, onlyDirect bool) []byte {
	for i := len(data) - 11; i >= 0; i-- {
		if data[i] != 0x90 {
			continue
		}
		f := data[i : i+11]
		if (string(f[:6]) == direct || (!onlyDirect && string(f[:6]) == broadcast)) && valid(f) {
			return f[6:9]
		}
	}
	return nil
}

// 0x01D3: Speicherautomatik, WW-Absenkung in 0,1 K, Desinfektionsstatus.
// Der FW100 erlaubt bis zu 20 K Absenkung. 00 32 00 bedeutet daher
// Automatik mit 5,0 K Absenkung. Nur Status 00 erlaubt einen Start.
func storageAuto(mode []byte) bool {
	return len(mode) == 3 && mode[0] == 0 && mode[1] <= 200 && mode[2] == 0
}

// Eine Wiederholung braucht stärkere Belege als die Anzeige der Betriebsart.
// Der Pitiny muss genau einen Start angenommen haben. Bei Busquittung,
// Warmwasservorgabe, beschädigter oder abweichender Betriebsart brechen wir ab.
func retryAllowed(data []byte) bool {
	if len(data) >= maxData || bytes.Count(data, []byte(ack)) != 1 {
		return false
	}
	for _, marker := range []string{"\x0d\x00\x00\x01\x00", "\x0d\x00\x00\x04\x00", "\x90\x08\x35\x01"} {
		if bytes.Contains(data, []byte(marker)) {
			return false
		}
	}
	for _, prefix := range []string{direct, broadcast} {
		for rest := data; ; {
			i := bytes.Index(rest, []byte(prefix))
			if i < 0 {
				break
			}
			f := rest[i:]
			if len(f) < 11 || !valid(f[:11]) || !storageAuto(f[6:9]) {
				return false
			}
			rest = f[1:]
		}
	}
	return latest(data, true) != nil
}

// 08 bezeichnet „Warmwasser sofort“. Der dritte Wert 01 bedeutet,
// dass eine thermische Desinfektion läuft.
func active(mode []byte) bool { return mode != nil && mode[0] == 8 && mode[2] != 1 }

func confirmed(data []byte) bool {
	return bytes.Contains(data, []byte(ack)) && active(latest(data, false))
}

// STATUS und START prüfen zuerst die aktuelle Betriebsart. Nur START
// darf anschließend aus der Automatik eine Speicherladung anfordern.
func (b *Bus) warmWater(ctx context.Context, op string) string {
	// Eine ausgebliebene Antwort auf die Vorabfrage lesen wir einmal nach.
	// Bis hierhin haben wir noch keine Speicherladung angefordert.
	gotMode := func(d []byte) bool { return latest(d, true) != nil }
	err := b.exchange(ctx, readMode, b.delays.read, gotMode)
	// Wenn beide Leseanfragen unterwegs sind, kann die spätere Antwort
	// zur ersten gehören. Für diesen Auftrag erlauben wir dann nur einen Start.
	secondQuery := err == "NO_REPLY"
	if secondQuery {
		err = b.exchange(ctx, readMode, b.delays.secondRead, gotMode)
	}
	if err != "" {
		return err
	}
	b.mu.Lock()
	mode, last := latest(b.data, true), latest(b.data, false)
	// Beim Wechsel des Zeitfensters kann sich die Absenkung zwischen
	// Direktantwort und Rundmeldung ändern. Beide müssen dann Automatik sein.
	agree := bytes.Equal(mode, last) || (storageAuto(mode) && storageAuto(last))
	if len(b.data) >= maxData || mode == nil || mode[2] == 1 || !agree {
		b.mu.Unlock()
		return "UNSAFE_MODE"
	}
	if op == "START" && mode[0] == 0 && !storageAuto(mode) {
		b.mu.Unlock()
		return "UNSAFE_MODE"
	}
	state := mode[0]
	b.data = b.data[:0]
	b.mu.Unlock()
	switch state {
	case 8:
		return "ACTIVE"
	case 0:
		if op == "STATUS" {
			return "AUTO"
		}
	default:
		return "OTHER_MODE"
	}
	if !b.Ready() || ctx.Err() != nil {
		return "BLOCKED"
	}
	if b.start(ctx, !secondQuery) {
		return "CONFIRMED"
	}
	return "START_UNCONFIRMED"
}

// start sendet einmal und erlaubt höchstens drei Wiederholungen.
// Bleibt die Bestätigung nach zwei Sekunden aus, fragen wir vor einer
// Wiederholung direkt beim FW100 nach. Die Antwortzeit kommt zur Wartezeit
// hinzu. Nach dem vierten Versuch warten wir nur noch auf die Bestätigung.
func (b *Bus) start(ctx context.Context, allowRetry bool) bool {
	deadline, _ := ctx.Deadline()
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if b.write(ctx, charge) != "" {
			return false
		}
		if attempt > 0 {
			log.Printf("WWS START Wiederholung %d/%d nach bestätigter Automatik", attempt, maxRetries)
		}
		if attempt == maxRetries {
			return b.wait(ctx, b.delays.final, confirmed) == ""
		}
		switch b.wait(ctx, b.delays.retry, confirmed) {
		case "":
			return true
		case "NO_REPLY":
		default:
			return false
		}
		b.mu.Lock()
		// Wir merken uns die Grenze im Empfangspuffer. Die Antwort auf die
		// Kontrollabfrage muss neu sein. Frühere Hinweise auf eine bereits
		// ausgeführte Ladung brauchen wir trotzdem für retryAllowed.
		before := len(b.data)
		done := confirmed(b.data)
		b.mu.Unlock()
		if before >= maxData {
			return false
		}
		if done {
			return true
		}
		if time.Until(deadline) < 5*time.Second || b.write(ctx, readMode) != "" {
			return false
		}
		result := b.wait(ctx, b.delays.secondRead, func(d []byte) bool { return latest(d[before:], true) != nil })
		if result != "" && result != "NO_REPLY" {
			return false
		}
		b.mu.Lock()
		mode := latest(b.data[before:], true)
		// Eine aktive Rundmeldung mit Adapterquittung bleibt auch während
		// der Kontrollabfrage eine Bestätigung, solange sie die neueste ist.
		if len(b.data) < maxData && (confirmed(b.data) || (active(mode) && active(latest(b.data, false)))) {
			b.mu.Unlock()
			return true
		}
		// Eine Wiederholung ist nur sinnvoll, wenn noch Zeit bleibt,
		// ihre Wirkung zu prüfen. Bei unklarer Lage meldet der Proxy
		// einen unbestätigten Start.
		retry := allowRetry && result == "" && b.ready() && time.Until(deadline) >= 6*time.Second && retryAllowed(b.data)
		if retry {
			b.data = b.data[:0]
		}
		b.mu.Unlock()
		if !retry {
			return false
		}
	}
	return false
}

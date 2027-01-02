package control

import (
	"bytes"
	"context"
	"log"
	"sync"
	"time"

	"github.com/mschlappa/heatronic-proxy/internal/ht"
)

// Hier stehen die vollständigen Nachrichten an die Pitiny-Platine samt
// Prüfsumme. Die ersten drei Abfragen beantwortet die Platine selbst.
// readMode liest die Warmwasser-Betriebsart am FW100. Nur charge fordert
// „Warmwasser sofort“ an. Der Regler entscheidet dann über die Speicherladung.
const (
	askType    = "\x23\x3f\x4d\x00\x00\xce"
	askMode    = "\x23\x3f\x43\x01\x00\xf4"
	askAddress = "\x23\x3f\x43\x02\x00\xf2"
	readMode   = "\x23\x21\x53\x11\x06\x90\xff\x00\x19\x00\xd3\xba"
	charge     = "\x23\x21\x53\x11\x07\x10\xff\x00\x00\x15\xff\xff\xdd"

	// ack kommt vom Pitiny und bestätigt nur die Aufnahme in den Puffer.
	// Der FW100 antwortet entweder direkt an uns (0x0D) oder an alle (0x00).
	ack        = "\x23\x21\x73\x07\x00\xc8"
	direct     = "\x90\x0d\xff\x00\x00\xd3"
	broadcast  = "\x90\x00\xff\x00\x00\xd3"
	listing    = "\x88\x00\x07\x00"
	maxData    = 4096
	maxRetries = 3
)

// Vor einer aktiven Abfrage müssen Gerätetyp, Betriebsmodus und Busadresse
// zu unserem Pitiny passen. Zu jeder Frage ist die erwartete Antwort hinterlegt.
var checks = [...]struct{ ask, reply string }{
	{askType, "\x23\x3f\x6d\x02\x00\x4a"},
	{askMode, "\x23\x3f\x63\x00\x01\x02\xec"},
	{askAddress, "\x23\x3f\x63\x00\x01\x0d\xe3"},
}

type delays struct {
	adapter, read, secondRead, retry, final time.Duration
}

var normalDelays = delays{
	adapter: 2500 * time.Millisecond, read: 3800 * time.Millisecond, secondRead: 4500 * time.Millisecond,
	retry: 2 * time.Second, final: 12 * time.Second,
}

type Bus struct {
	client           string // Optionaler entfernter Steuerclient. Leer bedeutet nur lokal.
	key              [32]byte
	send             func([]byte) error
	slots            chan struct{}
	delays           delays
	busy             sync.Mutex // Sperrt den Bus für die Dauer eines Auftrags.
	mu               sync.Mutex
	lastRX, lastList time.Time
	window           []byte
	data             []byte // Nur während eines Auftrags sammeln wir die Antworten.
	changed          chan struct{}
}

// Feed bekommt die frisch gelesenen Bytes, auch wenn gerade kein Auftrag
// läuft. Damit lässt sich die Bereitschaft prüfen, ohne selbst etwas zu senden.
func (b *Bus) Feed(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lastRX = time.Now()
	// Der Kessel meldet ungefähr einmal pro Minute eine 21 Byte lange Liste.
	// Sie kann über zwei oder mehr Lesevorgänge verteilt sein. Die letzten
	// 20 Bytes reichen, um jeden angefangenen Eintrag später zu vervollständigen.
	b.window = append(b.window, chunk...)
	for rest := b.window; len(rest) >= 21; {
		i := bytes.Index(rest, []byte(listing))
		if i < 0 || len(rest)-i < 21 {
			break
		}
		f := rest[i : i+21]
		if valid(f) {
			// Eine gültige neue Liste ersetzt die vorige sofort. Das Bitfeld
			// muss Kessel (0x08), Pitiny (0x0D) und FW100 (0x10) enthalten.
			b.lastList = time.Time{}
			if f[4]&0x21 == 0x21 && f[5]&1 != 0 {
				b.lastList = b.lastRX
			}
		}
		rest = rest[i+1:]
	}
	if n := len(b.window); n > 20 {
		copy(b.window, b.window[n-20:])
		b.window = b.window[:20]
	}
	if b.data != nil {
		b.data = append(b.data, chunk[:min(len(chunk), maxData-len(b.data))]...)
		// Eine Benachrichtigung genügt. Die Bytes selbst stehen bis zur
		// Puffergrenze in data. Der Empfang wartet hier nie auf den Auftrag.
		select {
		case b.changed <- struct{}{}:
		default:
		}
	}
}

func valid(f []byte) bool {
	n := len(f)
	return f[n-1] == 0 && ht.Checksum(f[:n-2]) == f[n-2]
}

// Ready prüft beides. Die Leitung muss in den letzten zwei Sekunden aktiv
// gewesen sein und die Geräteliste darf höchstens 75 Sekunden alt sein.
func (b *Bus) Ready() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ready()
}

func (b *Bus) ready() bool {
	return time.Since(b.lastRX) <= 2*time.Second && time.Since(b.lastList) <= 75*time.Second
}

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

// wait wartet auf die gesuchte Antwort. Nur ein regulärer Zeitablauf
// erlaubt eine neue Abfrage. Abbruch und voller Puffer beenden den Versuch.
func (b *Bus) wait(ctx context.Context, d time.Duration, match func([]byte) bool) string {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		b.mu.Lock()
		full := len(b.data) >= maxData
		ok := !full && match(b.data)
		b.mu.Unlock()
		if full || ctx.Err() != nil {
			return "BLOCKED"
		}
		if ok {
			return ""
		}
		select {
		case <-ctx.Done():
			return "BLOCKED"
		case <-timer.C:
			return "NO_REPLY"
		case <-b.changed:
		}
	}
}

// Diese fünf Nachrichten bilden den gesamten Sendeumfang. Der Aufrufer
// im Netzwerk kann keine eigenen Bytes für den Heizungsbus vorgeben.
func (b *Bus) write(ctx context.Context, pkt string) string {
	switch pkt {
	case askType, askMode, askAddress, readMode, charge:
	default:
		return "INVALID_PACKET"
	}
	if ctx.Err() != nil || !b.Ready() {
		return "BUS_NOT_READY"
	}
	if err := b.send([]byte(pkt)); err != nil {
		return "WRITE_FAILED"
	}
	return ""
}

func (b *Bus) exchange(ctx context.Context, pkt string, timeout time.Duration, match func([]byte) bool) string {
	b.mu.Lock()
	b.data = b.data[:0]
	b.mu.Unlock()
	if err := b.write(ctx, pkt); err != "" {
		return err
	}
	return b.wait(ctx, timeout, match)
}

// request führt durch den Ablauf für Warmwasser sofort.
//
//  1. PROBE verwendet nur den bisherigen Empfang und endet sofort.
//  2. STATUS und START prüfen den Pitiny und lesen die Betriebsart.
//  3. Nur START darf aus der Automatik heraus eine Ladung anfordern.
func (b *Bus) request(parent context.Context, op string) string {
	switch op {
	case "PROBE":
		if b.Ready() {
			return "READY"
		}
		return "WAIT_BUS"
	case "START", "STATUS":
	default:
		return "INVALID"
	}
	// Ein zweiter Tastendruck während der Bearbeitung wird nicht vorgemerkt.
	// Sobald der Auftrag endet, ist die Sperre wieder frei.
	if !b.busy.TryLock() {
		return "BUSY"
	}
	defer b.busy.Unlock()
	// Clients sollten mindestens 35 Sekunden auf die Antwort warten.
	ctx, cancel := context.WithTimeout(parent, 32*time.Second)
	defer cancel()
	b.mu.Lock()
	if !b.ready() {
		b.mu.Unlock()
		return "BUS_NOT_READY"
	}
	// Direkt nach der Geräteliste sendet der Kessel mehrere Nachrichten
	// hintereinander. Wir lassen diesen Block zuerst vorbeilaufen.
	pause := 2*time.Second - time.Since(b.lastList)
	b.data = make([]byte, 0, maxData)
	b.mu.Unlock()
	defer func() { b.mu.Lock(); b.data = nil; b.mu.Unlock() }()
	if pause > 0 {
		select {
		case <-ctx.Done():
			return "BLOCKED"
		case <-time.After(pause):
		}
	}
	for _, q := range checks {
		if err := b.exchange(ctx, q.ask, b.delays.adapter, func(d []byte) bool { return bytes.Contains(d, []byte(q.reply)) }); err != "" {
			return err
		}
	}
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

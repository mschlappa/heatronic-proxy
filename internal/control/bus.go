package control

import (
	"bytes"
	"context"
	"sync"
	"time"

	"github.com/mschlappa/heatronic-proxy/internal/ht"
)

// Diese drei Abfragen beantwortet die Pitiny selbst.
const (
	askType    = "\x23\x3f\x4d\x00\x00\xce"
	askMode    = "\x23\x3f\x43\x01\x00\xf4"
	askAddress = "\x23\x3f\x43\x02\x00\xf2"
	listing    = "\x88\x00\x07\x00"
	maxData    = 4096

	requestTimeout = 32 * time.Second
	afterListPause = 2 * time.Second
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
	clock            func() time.Time
	auto             *clockWatch
	key              [32]byte
	send             func([]byte) error
	slots            chan struct{}
	delays           delays
	current          string     // Nur der Inhaber von busy darf senden und dieses Feld verwenden.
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
	previous := b.lastRX
	b.lastRX = time.Now()
	// Der Kessel meldet ungefähr einmal pro Minute eine 21 Byte lange Liste.
	// Sie kann über zwei oder mehr Lesevorgänge verteilt sein. Die letzten
	// 20 Bytes reichen, um jeden angefangenen Eintrag später zu vervollständigen.
	start := max(0, len(b.window)-13)
	if b.auto != nil && b.lastRX.Sub(previous) > 2*time.Second {
		b.auto.reset()
		start = len(b.window) // Keine Teilmeldung über eine RX-Lücke hinweg.
	}
	b.window = append(b.window, chunk...)
	if b.auto != nil && !b.auto.paused {
		b.watchClock(b.window[start:])
	}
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

// Die Freigabe am letzten Schritt vor der seriellen Schnittstelle bleibt
// unabhängig vom Netzwerkprotokoll. Kein Client liefert Telegrammbytes.
func (b *Bus) write(ctx context.Context, pkt string) string {
	if !b.packetAllowed(pkt) {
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

// request reserviert den Bus bis zur letzten Rückmeldung. Für alle
// aktiven Befehle gelten dieselben Grenzen und dieselbe Adapterprüfung.
func (b *Bus) request(parent context.Context, op string) string {
	if op == "PROBE" {
		if b.Ready() {
			return "READY"
		}
		return "WAIT_BUS"
	}
	run, _ := b.command(op)
	if run == nil {
		return "INVALID"
	}
	return b.withBus(parent, op, run)
}

// Auch die lokale Automatik verwendet dieselbe Sperre und Adapterprüfung.
func (b *Bus) withBus(parent context.Context, op string, run func(context.Context, string) string) string {
	// Ein zweiter Tastendruck während der Bearbeitung wird nicht vorgemerkt.
	// Sobald der Auftrag endet, ist die Sperre wieder frei.
	if !b.busy.TryLock() {
		return "BUSY"
	}
	b.current = op
	defer func() { b.current = ""; b.busy.Unlock() }()
	// Clients sollten mindestens 35 Sekunden auf die Antwort warten.
	ctx, cancel := context.WithTimeout(parent, requestTimeout)
	defer cancel()
	b.mu.Lock()
	if !b.ready() {
		b.mu.Unlock()
		return "BUS_NOT_READY"
	}
	// Direkt nach der Geräteliste sendet der Kessel mehrere Nachrichten
	// hintereinander. Wir lassen diesen Block zuerst vorbeilaufen.
	pause := afterListPause - time.Since(b.lastList)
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
	return run(ctx, op)
}

package control

import (
	"bytes"
	"context"
	"fmt"

	"github.com/mschlappa/heatronic-proxy/internal/ht"
)

// Die Kennung schützt davor, die Daten eines anderen Reglers wie die
// eines FW100 auszulegen. Auch die Uhraufträge nutzen diese Prüfung.
const (
	readIdentity = "\x23\x21\x53\x11\x04\x90\x02\x00\x0a\xb0"
	readAck4     = "\x23\x21\x73\x04\x00\xce"
	readAck6     = "\x23\x21\x73\x06\x00\xca"
)

func (b *Bus) checkController(ctx context.Context) string {
	id, result := b.readDirect(ctx, readIdentity, "\x90\x0d\x02\x00", 10)
	if result != "" {
		return result
	}
	if id[0] != 105 {
		return "UNSUPPORTED_CONTROLLER"
	}
	return ""
}

// Nur die Direktantwort an die Pitiny nach der passenden Quittung zählt.
// Eine Rundmeldung oder eine Antwort aus einem früheren Auftrag genügt nicht.
func (b *Bus) readDirect(ctx context.Context, query, prefix string, size int) ([]byte, string) {
	ack := []byte(readAck4)
	if query[4] == 6 {
		ack = []byte(readAck6)
	}
	var payload []byte
	result := b.exchange(ctx, query, b.delays.read, func(d []byte) bool {
		i := bytes.Index(d, []byte(prefix))
		n := len(prefix) + size + 2
		if i < 0 || len(d)-i < n {
			return false
		}
		f := d[i : i+n]
		if bytes.Count(d, ack) == 1 && bytes.Contains(d[:i], ack) &&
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

type part struct {
	query, prefix string
	size          int
}

// Die Pitiny liest mit Adresse 0x90 (FW100 0x10 plus Lesebit).
// Beim erweiterten Format steht die Telegrammnummer minus 0x100 auf
// dem Bus. Auftrag, Offset und Länge sind fest im Programm hinterlegt.
func readPart(id uint16, offset, count, size byte) part {
	hi, lo := byte((id-0x100)>>8), byte(id)
	q := []byte{0x23, 0x21, 0x53, 0x11, 6, 0x90, 0xff, offset, count, hi, lo}
	prefix := []byte{0x90, 0x0d, 0xff, offset, hi, lo}
	return part{string(append(q, ht.Checksum(q))), string(prefix), int(size)}
}

func week(id uint16) []part {
	// Sechs Schaltpunkte pro Tag, je zwei Bytes. Zwei Tage pro
	// Antwort, der Sonntag kommt einzeln.
	return []part{readPart(id, 0, 24, 24), readPart(id, 24, 24, 24),
		readPart(id, 48, 24, 24), readPart(id, 72, 12, 12)}
}

var settings = map[string][]part{
	"READ_HC1":       {readPart(0x0165, 0, 25, 21)}, // FW100 liefert nur 21 Bytes
	"READ_DHW_WEEK":  week(0x01fb),
	"READ_CIRC_WEEK": week(0x020f),
}

func (b *Bus) readSettings(ctx context.Context, op string) string {
	if result := b.checkController(ctx); result != "" {
		return result
	}
	var data []byte
	for _, p := range settings[op] {
		payload, result := b.readDirect(ctx, p.query, p.prefix, p.size)
		if result != "" {
			return result // nie ein unvollständiges Programm ausgeben
		}
		data = append(data, payload...)
	}
	return fmt.Sprintf("DATA_%X", data)
}

package control

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const hcQuery = "\x23\x21\x53\x11\x06\x90\xff\x00\x19\x00\x65\x0c"

func TestSettingsTimeBudget(t *testing.T) {
	// Mit den echten Antwortfristen rechnen. Die Simulation verkürzt sie.
	// Pro Byte planen wir die 7 ms Pause am UART plus Zeit für die Übertragung ein.
	const perByte = 10 * time.Millisecond
	base := afterListPause + normalDelays.read + time.Duration(len(readIdentity))*perByte
	for _, check := range checks {
		base += normalDelays.adapter + time.Duration(len(check.ask))*perByte
	}
	for op, parts := range settings {
		budget := base
		for _, p := range parts {
			budget += normalDelays.read + time.Duration(len(p.query))*perByte
		}
		if budget >= requestTimeout {
			t.Errorf("%s needs %v of %v, split the query", op, budget, requestTimeout)
		}
	}
}

func TestSettingsHC1(t *testing.T) {
	header := "\x90\x0d\xff\x00\x00\x65"
	payload := strings.Repeat("\x23", 21)
	reply := frame(header + payload)
	packets := []string{askType, askMode, askAddress, readIdentity, hcQuery}
	setup(t, identity, readAck6+reply).check(t, "READ_HC1", "DATA_"+strings.Repeat("23", 21), packets...)
	for _, tc := range []struct{ response, want string }{
		{reply, "BLOCKED"}, {reply + readAck6, "BLOCKED"}, {readAck6 + readAck6 + reply, "BLOCKED"},
		{readAck4 + reply, "BLOCKED"}, {readAck6 + reply + reply, "BLOCKED"},
		{readAck6 + reply[:27] + "\x00\x01", "BLOCKED"},
		{readAck6 + reply[:28], "NO_REPLY"},
		{readAck6 + frame("\x90\x00"+header[2:]+payload), "NO_REPLY"},
		{readAck6 + frame(header+payload[:20]), "NO_REPLY"},
	} {
		setup(t, identity, tc.response).check(t, "READ_HC1", tc.want, packets...)
	}
	other := readAck4 + frame("\x90\x0d\x02\x00"+strings.Repeat("\x00", 10))
	setup(t, other).check(t, "READ_HC1", "UNSUPPORTED_CONTROLLER", packets[:4]...)
	r := setup(t, identity)
	r.Feed([]byte(readAck6 + reply))
	r.check(t, "READ_HC1", "NO_REPLY", packets...)
}

func TestSettingsWeeks(t *testing.T) {
	for op, code := range map[string]string{"READ_DHW_WEEK": "\x00\xfb", "READ_CIRC_WEEK": "\x01\x0f"} {
		var data string
		replies := []string{identity}
		packets := []string{askType, askMode, askAddress, readIdentity}
		for i, n := range []int{24, 24, 24, 12} {
			part := strings.Repeat(string(rune('A'+i)), n)
			data += part
			offset := string(rune(i * 24))
			replies = append(replies, readAck6+frame("\x90\x0d\xff"+offset+code+part))
			// Ein Pitiny-Paket endet nach der Prüfsumme, ohne das Bus-Trennbyte.
			q := frame("\x23\x21\x53\x11\x06\x90\xff" + offset + string(rune(n)) + code)
			packets = append(packets, q[:len(q)-1])
		}
		setup(t, replies...).check(t, op, fmt.Sprintf("DATA_%X", data), packets...)
		setup(t, replies[:4]...).check(t, op, "NO_REPLY", packets...)
		replies[2] = replies[1]
		setup(t, replies...).check(t, op, "NO_REPLY", packets[:6]...)
	}
}

func TestSettingsPermissions(t *testing.T) {
	r := clockRig(t)
	r.client = "192.0.2.1"
	r.busy.Lock()
	defer r.busy.Unlock()
	for op, parts := range settings {
		if !r.allowed("127.0.0.1", op) || r.allowed(r.client, op) {
			t.Fatal(op)
		}
		r.check(t, op, "BUSY")
		r.current = op
		for _, bad := range []string{charge, readMode, readClock, adjustment, hcQuery + "x"} {
			if r.packetAllowed(bad) {
				t.Fatalf("%s allowed %x", op, bad)
			}
		}
		for _, other := range []string{"START", "STATUS", "CLOCK_AUTO", "CLOCK_SYNC", "READ_HC1", "READ_DHW_WEEK", "READ_CIRC_WEEK"} {
			if op == other {
				continue
			}
			r.current = other
			for _, p := range parts {
				if r.packetAllowed(p.query) {
					t.Fatalf("%s allowed %x", other, p.query)
				}
			}
		}
	}
	r.check(t, "READ_HC1 01", "INVALID")
}

package control

import "context"

// command verbindet jeden aktiven Auftrag mit seinem Ablauf und seiner
// Freigabe für den konfigurierten LAN-Client. Unbekannte Aufträge bleiben
// gesperrt. PROBE liest nur den Empfangsstatus und belegt den Bus nie.
func (b *Bus) command(op string) (run func(context.Context, string) string, lan bool) {
	switch op {
	case "START":
		return b.warmWater, true
	case "STATUS":
		return b.warmWater, false
	case "CLOCK_CHECK", "CLOCK_SYNC":
		if b.clock != nil {
			return b.controllerClock, false
		}
	}
	if _, ok := settings[op]; ok {
		return b.readSettings, false
	}
	return nil, false
}

// Auch ein Fehler in einem neuen Ablauf soll nicht versehentlich einen
// anderen Befehl auslösen. Die drei gemeinsamen Adapterabfragen bleiben
// für alle Aufträge verfügbar. Der Bus prüft jedes Paket vor dem Senden.
func (b *Bus) packetAllowed(pkt string) bool {
	switch pkt {
	case askType, askMode, askAddress:
		return true
	}
	switch b.current {
	case "START", "STATUS":
		return pkt == readMode || (b.current == "START" && pkt == charge)
	case "CLOCK_AUTO":
		return b.auto != nil && (pkt == readIdentity || validAdjustment(pkt))
	case "CLOCK_CHECK", "CLOCK_SYNC":
		return b.clock != nil && (pkt == readIdentity || pkt == readClock ||
			(b.current == "CLOCK_SYNC" && validAdjustment(pkt)))
	}
	for _, p := range settings[b.current] {
		if pkt == readIdentity || pkt == p.query {
			return true
		}
	}
	return false
}

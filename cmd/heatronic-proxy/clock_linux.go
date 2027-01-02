package main

import (
	"log"
	"syscall"
	"time"
)

// Ohne Echtzeituhr kann ein frisch gestarteter Pi noch eine alte Zeit
// anzeigen. Modes=0 liest nur den Kernelstatus. TIME_OK hat den Wert 0.
func synchronizedTime(zone *time.Location) time.Time {
	var status syscall.Timex
	state, err := syscall.Adjtimex(&status)
	if err != nil || state != 0 {
		log.Printf("FW100 clock blocked: adjtimex state=%d, error=%v", state, err)
		return time.Time{}
	}
	return time.Now().In(zone)
}

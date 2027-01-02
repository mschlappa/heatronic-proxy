//go:build !linux

package main

import (
	"errors"
	"time"
)

func openPort(string, bool) (port, error) {
	return nil, errors.New("der Pitiny-UART benötigt Linux")
}

func synchronizedTime(*time.Location) time.Time { return time.Time{} }

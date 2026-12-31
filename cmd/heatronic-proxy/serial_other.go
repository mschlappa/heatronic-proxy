//go:build !linux

package main

import "errors"

func openPort(string, bool) (port, error) {
	return nil, errors.New("der Pitiny-UART benötigt Linux")
}

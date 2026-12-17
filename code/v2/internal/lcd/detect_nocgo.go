//go:build darwin && !cgo

package lcd

import (
	"errors"

	"go.bug.st/serial"
)

// USB serial port enumeration on macOS needs cgo (IOKit). In pure-Go darwin
// builds we cannot match ports by USB serial number, so auto-detection
// returns an error telling the user to configure screen_port manually.
// Build natively on a Mac (CGO_ENABLED=1, the default there) for full
// auto-detection.

func enumerateUSBPorts(match func(serialNumber string) bool) (string, error) {
	return "", errNoEnumerator
}

func enumerateUSBPortsByVIDPID(vid, pid uint16) (string, error) {
	return "", errNoEnumerator
}

var errNoEnumerator = errors.New("USB port enumeration is unavailable in pure-Go macOS builds; set screen_port in the config to your serial port (see " + portHint() + ")")

func portHint() string {
	ports, err := serial.GetPortsList()
	if err != nil || len(ports) == 0 {
		return "no serial ports found"
	}
	hint := "available ports: "
	for i, p := range ports {
		if i > 0 {
			hint += ", "
		}
		hint += p
	}
	return hint
}

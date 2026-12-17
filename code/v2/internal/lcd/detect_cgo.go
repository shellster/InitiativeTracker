//go:build !darwin || cgo

package lcd

import (
	"fmt"

	"go.bug.st/serial/enumerator"
)

// enumerateUSBPorts scans the USB serial ports and returns the name of the
// first port whose serial number satisfies match.
func enumerateUSBPorts(match func(serialNumber string) bool) (string, error) {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return "", fmt.Errorf("cannot enumerate serial ports: %w", err)
	}
	for _, p := range ports {
		if match(p.SerialNumber) {
			return p.Name, nil
		}
	}
	return "", nil
}

// enumerateUSBPortsByVIDPID scans for a port with the given USB VID/PID.
func enumerateUSBPortsByVIDPID(vid, pid uint16) (string, error) {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return "", fmt.Errorf("cannot enumerate serial ports: %w", err)
	}
	for _, p := range ports {
		v, errV := parseHexID(p.VID)
		i, errI := parseHexID(p.PID)
		if errV == nil && errI == nil && v == vid && i == pid {
			return p.Name, nil
		}
	}
	return "", nil
}

func parseHexID(s string) (uint16, error) {
	var v uint16
	_, err := fmt.Sscanf(s, "%4hx", &v)
	return v, err
}

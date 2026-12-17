package lcd

// findPort returns the first USB serial port whose serial number matches.
// It is a thin wrapper so every revision shares one enumeration path.
func findPort(match func(serialNumber string) bool) (string, error) {
	return enumerateUSBPorts(match)
}

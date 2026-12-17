package lcd

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"go.bug.st/serial"
)

const baudRate = 115200

// serialTrace logs every byte written to the screen when
// INITIATIVE_SERIAL_TRACE names a file (debugging aid).
var serialTrace *os.File

func init() {
	if path := os.Getenv("INITIATIVE_SERIAL_TRACE"); path != "" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err == nil {
			serialTrace = f
		}
	}
}

// portFinder locates the COM port for a screen model ("AUTO" support).
type portFinder func() (string, error)

// baseLcd implements the serial plumbing shared by every real screen driver.
// pyserial opened these screens with hardware RTS/CTS flow control enabled;
// Go's serial library cannot enable kernel-level RTSCTS, so writes are paced
// to the line rate and gated on the CTS modem status bit instead.
type baseLcd struct {
	comPort       string
	port          serial.Port
	orientation   Orientation
	displayWidth  int // portrait dimensions
	displayHeight int

	mu      sync.Mutex
	aborted atomic.Bool
}

func (b *baseLcd) Width() int {
	if b.orientation.portraitFamily() {
		return b.displayWidth
	}
	return b.displayHeight
}

func (b *baseLcd) Height() int {
	if b.orientation.portraitFamily() {
		return b.displayHeight
	}
	return b.displayWidth
}

func (b *baseLcd) DisplayConfig() DisplayConfig {
	return ComputeDisplayConfig(b.Width(), b.Height(), defaultFont)
}

// Abort makes in-flight and future writes fail with ErrAborted.
func (b *baseLcd) Abort() { b.aborted.Store(true) }

// Resume clears the abort flag (used before turning the screen off on exit).
func (b *baseLcd) Resume() { b.aborted.Store(false) }

func (b *baseLcd) openSerial(comPort string, find portFinder) error {
	if comPort == "" || comPort == "AUTO" {
		detected, err := find()
		if err != nil {
			return err
		}
		if detected == "" {
			return errors.New("cannot find COM port automatically; please set screen_port manually in the config")
		}
		fmt.Fprintf(os.Stderr, "Auto detected COM port: %s\n", detected)
		comPort = detected
	}
	p, err := serial.Open(comPort, &serial.Mode{BaudRate: baudRate})
	if err != nil {
		return fmt.Errorf("cannot open COM port %s: %w", comPort, err)
	}
	_ = p.SetReadTimeout(100 * time.Millisecond)
	b.port = p
	b.comPort = comPort
	return nil
}

func (b *baseLcd) closeSerial() {
	if b.port == nil {
		return
	}
	_ = b.port.Drain()
	_ = b.port.Close()
	b.port = nil
}

func (b *baseLcd) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeSerial()
	return nil
}

func (b *baseLcd) flushInput() {
	if b.port != nil {
		_ = b.port.ResetInputBuffer()
	}
}

// writeLine sends data to the screen as one continuous stream, like
// pyserial with rtscts=1: the kernel tty layer provides the backpressure.
// Interrupting the stream mid-image with sleeps desynchronizes the panel.
func (b *baseLcd) writeLine(data []byte) error {
	if serialTrace != nil {
		_, _ = serialTrace.Write(data)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.writeLocked(data)
}

func (b *baseLcd) writeLocked(data []byte) error {
	for len(data) > 0 {
		if b.aborted.Load() {
			return ErrAborted
		}
		if err := b.waitCTS(); err != nil {
			return err
		}
		n, err := b.port.Write(data)
		if err != nil {
			// Serial error: close and reopen the port, retry once (v1 behavior).
			b.closeSerial()
			time.Sleep(time.Second)
			if err := b.reopen(); err != nil {
				return err
			}
			n, err = b.port.Write(data)
			if err != nil {
				return fmt.Errorf("failed to send serial data to device: %w", err)
			}
			if n == 0 {
				return errors.New("failed to send serial data to device: no progress after retry")
			}
		}
		data = data[n:]
	}
	return nil
}

func (b *baseLcd) waitCTS() error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		if b.aborted.Load() {
			return ErrAborted
		}
		bits, err := b.port.GetModemStatusBits()
		if err != nil {
			return err
		}
		if bits.CTS {
			return nil
		}
		if time.Now().After(deadline) {
			// v1 dropped the write with a warning when the screen held CTS
			// off for too long; warn and continue rather than aborting.
			fmt.Fprintln(os.Stderr, "Warning: screen is not asserting CTS; writing anyway (data may be lost)")
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// reopen reopens the serial port at the previously resolved COM port.
func (b *baseLcd) reopen() error {
	p, err := serial.Open(b.comPort, &serial.Mode{BaudRate: baudRate})
	if err != nil {
		return fmt.Errorf("cannot reopen COM port %s: %w", b.comPort, err)
	}
	_ = p.SetReadTimeout(100 * time.Millisecond)
	b.port = p
	return nil
}

// readData reads up to n bytes, returning whatever arrived before timeout.
func (b *baseLcd) readData(n int, timeout time.Duration) []byte {
	buf := make([]byte, 0, n)
	tmp := make([]byte, n)
	deadline := time.Now().Add(timeout)
	for len(buf) < n {
		if b.aborted.Load() {
			return buf
		}
		m, _ := b.port.Read(tmp)
		if m > 0 {
			buf = append(buf, tmp[:m]...)
			continue
		}
		if time.Now().After(deadline) {
			return buf
		}
		time.Sleep(2 * time.Millisecond)
	}
	return buf
}

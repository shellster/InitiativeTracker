package lcd

import (
	"bytes"
	"fmt"
	"image"
	"time"
)

// RevA drives Turing Smart Screen (rev. A) 3.5" and UsbMonitor screens.
type RevA struct {
	baseLcd
	subRevision string
	// brightness is the last applied level: the panel resets its backlight
	// when turned back on, so ScreenOn re-applies it.
	brightness int
}

func newRevA(comPort string) (*RevA, error) {
	r := &RevA{baseLcd: baseLcd{
		comPort:       comPort,
		displayWidth:  320,
		displayHeight: 480,
	}}
	if err := r.openSerial(comPort, autoDetectRevA); err != nil {
		return nil, err
	}
	return r, nil
}

// Rev A command bytes.
const (
	revAReset          = 101
	revAClear          = 102
	revAScreenOff      = 108
	revAScreenOn       = 109
	revASetBrightness  = 110
	revASetOrientation = 121
	revADisplayBitmap  = 197
	revAHello          = 69
)

var (
	revAUsbMonitor35 = []byte{0x01, 0x01, 0x01, 0x01, 0x01, 0x01}
	revAUsbMonitor5  = []byte{0x02, 0x02, 0x02, 0x02, 0x02, 0x02}
	revAUsbMonitor7  = []byte{0x03, 0x03, 0x03, 0x03, 0x03, 0x03}
)

func autoDetectRevA() (string, error) {
	return findPort(func(serialNumber string) bool {
		return serialNumber == "USB35INCHIPSV2"
	})
}

func (r *RevA) Initialize() error {
	hello := bytes.Repeat([]byte{revAHello}, 6)
	if err := r.writeLine(hello); err != nil {
		return err
	}
	resp := r.readData(6, time.Second)
	r.flushInput()
	switch {
	case bytes.Equal(resp, revAUsbMonitor35):
		r.subRevision = "USBMONITOR_3_5"
		r.displayWidth, r.displayHeight = 320, 480
	case bytes.Equal(resp, revAUsbMonitor5):
		r.subRevision = "USBMONITOR_5"
		r.displayWidth, r.displayHeight = 480, 800
	case bytes.Equal(resp, revAUsbMonitor7):
		r.subRevision = "USBMONITOR_7"
		r.displayWidth, r.displayHeight = 600, 1024
	default:
		r.subRevision = "TURING_3_5"
		r.displayWidth, r.displayHeight = 320, 480
	}
	return nil
}

// sendCommand encodes the rev A 6-byte command packet.
func (r *RevA) sendCommand(cmd int, x, y, ex, ey int) error {
	buf := make([]byte, 6)
	buf[0] = byte(x >> 2)
	buf[1] = byte(((x & 3) << 6) + (y >> 4))
	buf[2] = byte(((y & 15) << 4) + (ex >> 6))
	buf[3] = byte(((ex & 63) << 2) + (ey >> 8))
	buf[4] = byte(ey & 255)
	buf[5] = byte(cmd)
	return r.writeLine(buf)
}

func (r *RevA) Reset() error {
	if err := r.sendCommand(revAReset, 0, 0, 0, 0); err != nil {
		return err
	}
	r.closeSerial()
	time.Sleep(5 * time.Second)
	return r.reopen()
}

func (r *RevA) Clear() error {
	// Orientation must be portrait before clearing (screen firmware bug).
	backup := r.orientation
	if err := r.SetOrientation(OrientationPortrait); err != nil {
		return err
	}
	if err := r.sendCommand(revAClear, 0, 0, 0, 0); err != nil {
		return err
	}
	return r.SetOrientation(backup)
}

func (r *RevA) ScreenOff() error { return r.sendCommand(revAScreenOff, 0, 0, 0, 0) }

func (r *RevA) ScreenOn() error {
	if err := r.sendCommand(revAScreenOn, 0, 0, 0, 0); err != nil {
		return err
	}
	// The panel resets its backlight when re-enabled: restore the level.
	return r.applyBrightness()
}

func (r *RevA) SetBrightness(level int) error {
	if level < 0 || level > 100 {
		return fmt.Errorf("brightness level must be [0-100]")
	}
	r.brightness = level
	return r.applyBrightness()
}

// applyBrightness sends the stored level; 0 is brightest, 255 darkest on
// this hardware.
func (r *RevA) applyBrightness() error {
	if r.brightness <= 0 {
		return nil
	}
	levelAbsolute := 255 - r.brightness*255/100
	return r.sendCommand(revASetBrightness, levelAbsolute, 0, 0, 0)
}

func (r *RevA) SetOrientation(o Orientation) error {
	r.orientation = o
	width, height := r.Width(), r.Height()
	buf := make([]byte, 16)
	buf[5] = revASetOrientation
	buf[6] = byte(int(o) + 100)
	buf[7] = byte(width >> 8)
	buf[8] = byte(width & 255)
	buf[9] = byte(height >> 8)
	buf[10] = byte(height & 255)
	return r.writeLine(buf)
}

func (r *RevA) DisplayImage(img *image.RGBA, x, y, width, height int) error {
	dw, dh := r.Width(), r.Height()
	if height == 0 {
		height = img.Bounds().Dy()
	}
	if width == 0 {
		width = img.Bounds().Dx()
	}
	if height <= 0 || width <= 0 {
		return fmt.Errorf("image dimensions must be > 0 (got %dx%d)", width, height)
	}
	if x > dw || y > dh {
		return fmt.Errorf("image at (%d, %d) is outside the %dx%d display", x, y, dw, dh)
	}
	if x+width > dw {
		width = dw - x
	}
	if y+height > dh {
		height = dh - y
	}
	if width != img.Bounds().Dx() || height != img.Bounds().Dy() {
		img = cropRGBA(img, width, height)
	}

	x1, y1 := x+width-1, y+height-1
	data := encodeRGB565(img, false)
	if err := r.sendCommand(revADisplayBitmap, x, y, x1, y1); err != nil {
		return err
	}
	// v1 sends image data in display_width*8-byte lines: each blocking write
	// returns once the panel has drained it, so the stream stays continuous
	// and paced by the panel itself. Larger single writes or sleep-gapped
	// chunks desynchronize these screens.
	chunk := dw * 8
	for len(data) > 0 {
		n := min(chunk, len(data))
		if err := r.writeLine(data[:n]); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

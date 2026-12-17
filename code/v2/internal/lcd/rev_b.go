package lcd

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"time"
)

// RevB drives XuanFang (rev. B & flagship) 3.5" screens.
type RevB struct {
	baseLcd
	subRevision byte
}

func newRevB(comPort string) (*RevB, error) {
	r := &RevB{baseLcd: baseLcd{
		comPort:       comPort,
		displayWidth:  320,
		displayHeight: 480,
	}}
	if err := r.openSerial(comPort, autoDetectRevB); err != nil {
		return nil, err
	}
	return r, nil
}

// Rev B command bytes (10-byte packets framed with the command).
const (
	revBHello          = 0xCA
	revBSetOrientation = 0xCB
	revBDisplayBitmap  = 0xCC
	revBSetLighting    = 0xCD
	revBSetBrightness  = 0xCE
)

// Rev B sub-revisions reported by the HELLO response.
const (
	revBA01 = 0x01 // brightness 0/1
	revBA02 = 0x02 // "flagship", brightness 0/1
	revBA11 = 0x11 // brightness 0-255
	revBA12 = 0x12 // "flagship", brightness 0-255
)

func autoDetectRevB() (string, error) {
	return findPort(func(serialNumber string) bool {
		return serialNumber == "2017-2-25"
	})
}

func (r *RevB) sendCommand(cmd byte, payload []byte) error {
	if len(payload) > 8 {
		return fmt.Errorf("rev B payload must be at most 8 bytes")
	}
	buf := make([]byte, 10)
	buf[0] = cmd
	copy(buf[1:9], payload)
	buf[9] = cmd
	return r.writeLine(buf)
}

func (r *RevB) hasBrightnessRange() bool {
	return r.subRevision == revBA11 || r.subRevision == revBA12
}

func (r *RevB) Initialize() error {
	hello := []byte{'H', 'E', 'L', 'L', 'O'}
	if err := r.sendCommand(revBHello, hello); err != nil {
		return err
	}
	resp := r.readData(10, time.Second)
	r.flushInput()
	if len(resp) != 10 {
		fmt.Fprintln(os.Stderr, "Warning: device not recognised (short response to HELLO)")
	}
	if len(resp) == 10 && resp[0] == revBHello && resp[9] == revBHello && bytes.Equal(resp[1:6], hello) {
		r.subRevision = resp[7]
	}
	return nil
}

func (r *RevB) Reset() error { return r.Clear() }

func (r *RevB) Clear() error {
	backup := r.orientation
	if err := r.SetOrientation(OrientationPortrait); err != nil {
		return err
	}
	blank := newRGBA(r.Width(), r.Height(), Color{R: 255, G: 255, B: 255})
	if err := r.DisplayImage(blank, 0, 0, 0, 0); err != nil {
		return err
	}
	return r.SetOrientation(backup)
}

func (r *RevB) ScreenOff() error { return r.SetBrightness(0) }

func (r *RevB) ScreenOn() error { return r.SetBrightness(25) }

func (r *RevB) SetBrightness(level int) error {
	if level < 0 || level > 100 {
		return fmt.Errorf("brightness level must be [0-100]")
	}
	var converted byte
	if r.hasBrightnessRange() {
		converted = byte(level * 255 / 100)
	} else {
		if level == 0 {
			converted = 1
		}
	}
	return r.sendCommand(revBSetBrightness, []byte{converted})
}

func (r *RevB) SetOrientation(o Orientation) error {
	r.orientation = o
	payload := []byte{0} // portrait family
	if !o.portraitFamily() {
		payload = []byte{1} // landscape family
	}
	return r.sendCommand(revBSetOrientation, payload)
}

func (r *RevB) DisplayImage(img *image.RGBA, x, y, width, height int) error {
	if height == 0 {
		height = img.Bounds().Dy()
	}
	if width == 0 {
		width = img.Bounds().Dx()
	}
	if img.Bounds().Dy() > r.Height() {
		height = r.Height()
	}
	if img.Bounds().Dx() > r.Width() {
		width = r.Width()
	}
	if height <= 0 || width <= 0 {
		return fmt.Errorf("image dimensions must be > 0 (got %dx%d)", width, height)
	}
	if x > r.Width() || y > r.Height() {
		return fmt.Errorf("image at (%d, %d) is outside the %dx%d display", x, y, r.Width(), r.Height())
	}
	img = cropRGBA(img, width, height)

	reverse := r.orientation == OrientationReverseLandscape || r.orientation == OrientationReversePortrait

	var x0, y0, x1, y1 int
	if r.orientation.portraitFamily() || r.orientation == OrientationLandscape {
		x0, y0 = x, y
		x1, y1 = x+width-1, y+height-1
	} else {
		x0, y0 = r.Width()-x-width, r.Height()-y-height
		x1, y1 = r.Width()-x-1, r.Height()-y-1
	}

	payload := []byte{
		byte(x0 >> 8), byte(x0), byte(y0 >> 8), byte(y0),
		byte(x1 >> 8), byte(x1), byte(y1 >> 8), byte(y1),
	}
	if err := r.sendCommand(revBDisplayBitmap, payload); err != nil {
		return err
	}

	// Big-endian RGB565; reverse orientations are flipped in software.
	data := make([]byte, 0, width*height*2)
	for row := 0; row < height; row++ {
		for col := 0; col < width; col++ {
			sx, sy := col, row
			if reverse {
				sx, sy = width-1-col, height-1-row
			}
			c := img.RGBAAt(sx, sy)
			rgb := uint16(uint16(c.R>>3)<<11 | uint16(c.G>>2)<<5 | uint16(c.B>>3))
			data = append(data, byte(rgb>>8), byte(rgb))
		}
	}
	return r.writeLine(data)
}

package lcd

import (
	"fmt"
	"image"
)

// RevD drives Kipye Qiye Smart Display 3.5" screens.
type RevD struct {
	baseLcd
}

func newRevD(comPort string) (*RevD, error) {
	r := &RevD{baseLcd: baseLcd{
		comPort:       comPort,
		displayWidth:  320,
		displayHeight: 480,
	}}
	if err := r.openSerial(comPort, autoDetectRevD); err != nil {
		return nil, err
	}
	return r, nil
}

var (
	revDSetOrg       = []byte{67, 72, 0, 0} // portrait orientation
	revDSet180       = []byte{67, 71, 0, 0} // reverse portrait orientation
	revDSetBL        = []byte{67, 67}       // brightness setting
	revDDispColor    = []byte{67, 66}       // fill screen with RGB565 color
	revDBlockWrite   = []byte{67, 65}       // send bitmap block size
	revDIntoPicMode  = []byte{68, 0, 0, 0}  // start bitmap transmission
	revDOutOfPicMode = []byte{65, 0, 0, 0}  // end bitmap transmission
)

func autoDetectRevD() (string, error) {
	return enumerateUSBPortsByVIDPID(0x454d, 0x4e41)
}

// writeData sends data and drops the acknowledgement bytes the screen sends
// back after every write (v1 calls reset_input_buffer after each write).
func (d *RevD) writeData(data []byte) error {
	if err := d.writeLine(data); err != nil {
		return err
	}
	d.flushInput()
	return nil
}

func (d *RevD) sendCommand(cmd []byte, payload []byte) error {
	message := append(append([]byte{}, cmd...), payload...)
	return d.writeData(message)
}

func (d *RevD) Initialize() error { return nil }

func (d *RevD) Reset() error { return d.Clear() }

func (d *RevD) Clear() error {
	return d.sendCommand(revDDispColor, []byte{0xff, 0xff}) // RGB565 white
}

func (d *RevD) ScreenOff() error { return d.SetBrightness(0) }

func (d *RevD) ScreenOn() error { return d.SetBrightness(25) }

func (d *RevD) SetBrightness(level int) error {
	if level < 0 || level > 100 {
		return fmt.Errorf("brightness level must be [0-100]")
	}
	// Brightness scales 0-500, 500 brightest.
	converted := level * 5
	payload := []byte{byte(converted >> 8), byte(converted)}
	// Sent twice because the screen sometimes drops the first one.
	if err := d.sendCommand(revDSetBL, payload); err != nil {
		return err
	}
	return d.sendCommand(revDSetBL, payload)
}

func (d *RevD) SetOrientation(o Orientation) error {
	d.orientation = o
	cmd := revDSetOrg
	if o == OrientationReverseLandscape || o == OrientationReversePortrait {
		cmd = revDSet180
	}
	return d.sendCommand(cmd, nil)
}

func (d *RevD) DisplayImage(img *image.RGBA, x, y, width, height int) error {
	dw, dh := d.Width(), d.Height()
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

	var x0, y0, x1, y1 int
	if d.orientation.portraitFamily() {
		x0, y0 = x, y
		x1, y1 = x+width-1, y+height-1
	} else {
		// Landscape orientations are software-managed: rotate 90 degrees
		// clockwise and remap the coordinates.
		img = rotate90CW(img)
		x0, y0 = d.displayWidth-y-height, x
		x1, y1 = d.displayWidth-y-1, x+width-1
		width, height = height, width
	}

	// Block bounds, each 2 bytes big-endian.
	payload := []byte{
		byte(x0 >> 8), byte(x0), byte(x1 >> 8), byte(x1),
		byte(y0 >> 8), byte(y0), byte(y1 >> 8), byte(y1),
	}
	if err := d.sendCommand(revDBlockWrite, payload); err != nil {
		return err
	}
	if err := d.sendCommand(revDIntoPicMode, nil); err != nil {
		return err
	}

	// Pixel stream: big-endian RGB565, transmitted in 64-byte blocks each
	// preceded by a 0x50 marker byte (v1 packs a "line" that starts with 80
	// and flushes the first 64 bytes every time it grows past 65).
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	line := []byte{80}
	for row := 0; row < h; row++ {
		for col := 0; col < w; col++ {
			c := img.RGBAAt(col, row)
			rgb := uint16(uint16(c.R>>3)<<11 | uint16(c.G>>2)<<5 | uint16(c.B>>3))
			line = append(line, byte(rgb>>8), byte(rgb))
			if len(line) >= 65 {
				if err := d.writeLine(line[:64]); err != nil {
					return err
				}
				line = append([]byte{80}, line[64:]...)
			}
		}
	}
	if len(line) > 0 {
		if err := d.writeLine(line); err != nil {
			return err
		}
	}
	return d.sendCommand(revDOutOfPicMode, nil)
}

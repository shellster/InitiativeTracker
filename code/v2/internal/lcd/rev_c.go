package lcd

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"time"

	"go.bug.st/serial"
)

// RevC drives Turing Smart Screen 5" screens.
type RevC struct {
	baseLcd
	subRevision string
	renderCount uint32
}

func newRevC(comPort string) (*RevC, error) {
	r := &RevC{baseLcd: baseLcd{
		comPort:       comPort,
		displayWidth:  480,
		displayHeight: 800,
	}}
	if err := r.openSerial(comPort, autoDetectRevC); err != nil {
		return nil, err
	}
	return r, nil
}

var (
	revCHello              = []byte{0x01, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0xc5, 0xd3}
	revCOptions            = []byte{0x7d, 0xef, 0x69, 0x00, 0x00, 0x00, 0x05, 0x00, 0x00, 0x00, 0x2d}
	revCRestart            = []byte{0x84, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01}
	revCTurnOff            = []byte{0x83, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01}
	revCSetBrightness      = []byte{0x7b, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00}
	revCStopVideo          = []byte{0x79, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01}
	revCStopMedia          = []byte{0x96, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01}
	revCQueryStatus        = []byte{0xcf, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01}
	revCStartDisplayBitmap = []byte{0x2c}
	revCPreUpdateBitmap    = []byte{0x86, 0xef, 0x69, 0x00, 0x00, 0x00, 0x01}
	revCUpdateBitmap       = []byte{0xcc, 0xef, 0x69, 0x00}
	revCDisplayBitmap      = []byte{0xc8, 0xef, 0x69, 0x00, 0x17, 0x70}
)

func autoDetectRevC() (string, error) { return autoDetectRevCAtDepth(0) }

func autoDetectRevCAtDepth(depth int) (string, error) {
	if depth > 3 {
		return "", fmt.Errorf("rev C screen did not re-enumerate after reset")
	}
	port, err := findPort(func(serialNumber string) bool {
		return serialNumber == "20080411"
	})
	if err != nil || port != "" {
		return port, err
	}
	// The device enumerates differently when off: connect once to reset it.
	offPort, err := findPort(func(serialNumber string) bool {
		return serialNumber == "USB7INCH"
	})
	if err != nil || offPort == "" {
		return "", err
	}
	fmt.Fprintf(os.Stderr, "Waiting for device %s to be turned ON...\n", offPort)
	if p, err := serial.Open(offPort, &serial.Mode{BaudRate: baudRate}); err == nil {
		_ = p.Close()
	}
	time.Sleep(10 * time.Second)
	return autoDetectRevCAtDepth(depth + 1)
}

func (r *RevC) sendCommand(cmd []byte, payload []byte, padding byte, readSize int) error {
	message := make([]byte, 0, len(cmd)+len(payload)+250)
	message = append(message, cmd...)
	message = append(message, payload...)
	if pad := (250 - len(message)%250) % 250; pad != 0 {
		message = append(message, bytes.Repeat([]byte{padding}, pad)...)
	}
	if err := r.writeLine(message); err != nil {
		return err
	}
	if readSize > 0 {
		r.readData(readSize, time.Second)
	}
	return nil
}

func (r *RevC) Initialize() error {
	r.subRevision = ""
	if err := r.sendCommand(revCHello, nil, 0x00, 0); err != nil {
		return err
	}
	resp := r.readData(22, time.Second)
	r.flushInput()
	if bytes.HasPrefix(resp, []byte("chs_5inch")) {
		r.subRevision = "chs_5inch"
	} else if len(resp) > 0 {
		fmt.Fprintf(os.Stderr, "Warning: display returned unknown sub-revision on Hello answer (%q)\n", resp)
	}
	return nil
}

func (r *RevC) Reset() error {
	if err := r.sendCommand(revCRestart, nil, 0x00, 0); err != nil {
		return err
	}
	r.closeSerial()
	time.Sleep(15 * time.Second)
	return r.reopen()
}

func (r *RevC) Clear() error {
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

func (r *RevC) ScreenOff() error {
	if err := r.sendCommand(revCStopVideo, nil, 0x00, 0); err != nil {
		return err
	}
	if err := r.sendCommand(revCStopMedia, nil, 0x00, 1024); err != nil {
		return err
	}
	return r.sendCommand(revCTurnOff, nil, 0x00, 0)
}

func (r *RevC) ScreenOn() error {
	if err := r.sendCommand(revCStopVideo, nil, 0x00, 0); err != nil {
		return err
	}
	return r.sendCommand(revCStopMedia, nil, 0x00, 1024)
}

func (r *RevC) SetBrightness(level int) error {
	if level < 0 || level > 100 {
		return fmt.Errorf("brightness level must be [0-100]")
	}
	converted := byte(level * 255 / 100)
	return r.sendCommand(revCSetBrightness, []byte{converted}, 0x00, 0)
}

func (r *RevC) SetOrientation(o Orientation) error {
	r.orientation = o
	flip := byte(0x00)
	if o == OrientationReverseLandscape || o == OrientationReversePortrait {
		flip = 0x01
	}
	payload := []byte{0x00, 0x00, flip, 0x00}
	return r.sendCommand(revCOptions, payload, 0x00, 0)
}

func (r *RevC) DisplayImage(img *image.RGBA, x, y, width, height int) error {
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

	if x == 0 && y == 0 && width == r.Width() && height == r.Height() {
		if err := r.sendCommand(revCPreUpdateBitmap, nil, 0x00, 0); err != nil {
			return err
		}
		if err := r.sendCommand(revCStartDisplayBitmap, nil, 0x2c, 0); err != nil {
			return err
		}
		if err := r.sendCommand(revCDisplayBitmap, nil, 0x00, 0); err != nil {
			return err
		}
		data := revCFullImage(img, r.orientation)
		if err := r.sendCommand(nil, data, 0x00, 1024); err != nil {
			return err
		}
		return r.sendCommand(revCQueryStatus, nil, 0x00, 1024)
	}

	imgBytes, payload := revCUpdateImage(img, x, y, r.renderCount, r.orientation, r.Width(), r.Height(), r.displayHeight)
	r.renderCount++
	if err := r.sendCommand(nil, payload, 0x00, 0); err != nil {
		return err
	}
	if err := r.sendCommand(nil, imgBytes, 0x00, 0); err != nil {
		return err
	}
	return r.sendCommand(revCQueryStatus, nil, 0x00, 1024)
}

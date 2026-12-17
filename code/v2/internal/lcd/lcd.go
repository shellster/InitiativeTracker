// Package lcd drives the USB-C status screens (and an emulated screen)
// supported by the original turing-smart-screen-python library.
//
// The serial protocol implementations in this package are derived from
// turing-smart-screen-python (https://github.com/mathoudebine/turing-smart-screen-python)
// Copyright (C) 2021-2023 Matthieu Houdebine and contributors, licensed
// under the GNU General Public License v3. This package is therefore also
// GPL-3.0.
package lcd

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"initiativetracker/internal/config"
)

// Orientation is the screen orientation, matching the v1 library values.
type Orientation int

const (
	OrientationPortrait         Orientation = 0
	OrientationReversePortrait  Orientation = 1
	OrientationLandscape        Orientation = 2
	OrientationReverseLandscape Orientation = 3
)

func (o Orientation) portraitFamily() bool {
	return o == OrientationPortrait || o == OrientationReversePortrait
}

// Color is an 8-bit RGB color (same type as the config colors).
type Color = config.Color

// DisplayConfig holds the layout parameters used to render rows of text.
type DisplayConfig struct {
	MaxNamesShow int
	LeftPad      int
	Font         string
	FontSize     int
	VerticalSize int
	MaxCharWidth int
}

// DefaultDisplayConfig returns the RevA-style layout used as a fallback
// when no screen is connected (see layout.go for the derivation).

// ErrAborted is returned when a write is interrupted by an abort request
// (Ctrl+C while the screen is drawing).
var ErrAborted = errors.New("screen write aborted")

// Lcd is a screen the tracker can draw on.
type Lcd interface {
	Initialize() error
	SetOrientation(o Orientation) error
	SetBrightness(level int) error
	ScreenOn() error
	ScreenOff() error
	Clear() error
	DisplayImage(img *image.RGBA, x, y, width, height int) error
	Width() int
	Height() int
	DisplayConfig() DisplayConfig
	Close() error
}

// TextCommand is one row of text to render on the screen.
type TextCommand struct {
	Text string
	X, Y int
	FG   Color
	BG   Color
	// Strikethrough draws a line through the row (incapacitated entities).
	Strikethrough bool
	// FontSize overrides the screen's configured font size for this row
	// (0 uses the configured size). Used when the caller shrinks the font
	// so the actual rows fit the screen.
	FontSize int
}

// ClearScreen turns the screen off and back on, clearing the last image.
func ClearScreen(l Lcd) error {
	if err := l.ScreenOff(); err != nil {
		return err
	}
	return l.ScreenOn()
}

// DrawScreen clears the screen and draws every text row, like the v1 mixin.
func DrawScreen(l Lcd, cmds []TextCommand) error {
	if err := ClearScreen(l); err != nil {
		return err
	}
	for _, c := range cmds {
		if err := DrawText(l, c); err != nil {
			return err
		}
	}
	return nil
}

// DrawText renders a single row of text. It mirrors v1's LcdComm.DisplayText:
// the text is rendered with the configured font onto a solid background, the
// tight ink bounding box is kept, and that image is sent to the screen.
func DrawText(l Lcd, cmd TextCommand) error {
	cfg := l.DisplayConfig()
	if cmd.Text == "" {
		return errors.New("text must not be empty")
	}
	size := cfg.FontSize
	if cmd.FontSize > 0 {
		size = cmd.FontSize
	}
	if size <= 0 {
		return errors.New("font size must be > 0")
	}
	w, h := l.Width(), l.Height()
	if cmd.X > w || cmd.Y > h {
		return fmt.Errorf("text at (%d, %d) is outside the %dx%d display", cmd.X, cmd.Y, w, h)
	}

	face, err := faceFor(cfg.Font, size)
	if err != nil {
		return err
	}

	// The ink top lands exactly at cmd.Y: the caller stacks rows by their
	// actual ink height, keeping the gaps between rows tight.
	bounds, _ := font.BoundString(face, cmd.Text)
	baseline := cmd.Y - floorPx(bounds.Min.Y)

	left := cmd.X + floorPx(bounds.Min.X)
	right := cmd.X + ceilPx(bounds.Max.X)
	top := baseline + floorPx(bounds.Min.Y)
	bottom := baseline + ceilPx(bounds.Max.Y)
	if left < 0 {
		left = 0
	}
	if top < 0 {
		top = 0
	}
	if right > w {
		right = w
	}
	if bottom > h {
		bottom = h
	}
	if right <= left || bottom <= top {
		return nil // nothing visible on screen
	}

	img := newRGBA(right-left, bottom-top, cmd.BG)
	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(color.RGBA{R: cmd.FG.R, G: cmd.FG.G, B: cmd.FG.B, A: 255}),
		Face: face,
		Dot:  fixed.Point26_6{X: fixed.I(cmd.X - left), Y: fixed.I(baseline - top)},
	}
	d.DrawString(cmd.Text)
	if cmd.Strikethrough {
		fg := color.RGBA{R: cmd.FG.R, G: cmd.FG.G, B: cmd.FG.B, A: 255}
		thickness := size / 24
		if thickness < 2 {
			thickness = 2
		}
		y := (bottom-top)/2 - thickness/2
		if y < 0 {
			y = 0
		}
		draw.Draw(img, image.Rect(0, y, right-left, y+thickness), image.NewUniform(fg), image.Point{}, draw.Src)
	}
	// The tight crop's ink starts at image x=0, but each row's crop offset
	// (left) varies with its first glyph's side bearing. Place the image at
	// a fixed column instead so every row's ink lines up. Aligning to the
	// minimum bearing only shifts rows left, so nothing runs off the right
	// edge of the display.
	placeX := cmd.X + alignBearing(cfg.Font, cfg.FontSize)
	// Monospace rows rarely divide the screen width exactly, so stretch the
	// row to fill it: every row gets the same target width, keeping them
	// aligned while using the full resolution.
	if avail := w - placeX; avail > img.Bounds().Dx() && avail > 0 {
		scaled := image.NewRGBA(image.Rect(0, 0, avail, img.Bounds().Dy()))
		xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), img, img.Bounds(), xdraw.Over, &xdraw.Options{})
		img = scaled
	}
	return l.DisplayImage(img, placeX, top, 0, 0)
}

func floorPx(v fixed.Int26_6) int {
	return int(math.Floor(float64(v) / 64))
}

func ceilPx(v fixed.Int26_6) int {
	return int(math.Ceil(float64(v) / 64))
}

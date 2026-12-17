package lcd

import (
	"image"
	"testing"
)

// recordingLCD captures images drawn via DisplayImage.
type recordingLCD struct {
	images  []*image.RGBA
	placedX []int
	placedY []int
	cleared int
}

func (r *recordingLCD) Initialize() error                  { return nil }
func (r *recordingLCD) SetOrientation(o Orientation) error { return nil }
func (r *recordingLCD) SetBrightness(level int) error      { return nil }
func (r *recordingLCD) ScreenOn() error                    { return nil }
func (r *recordingLCD) ScreenOff() error                   { r.cleared++; return nil }
func (r *recordingLCD) Clear() error                       { return nil }
func (r *recordingLCD) Width() int                         { return 800 }
func (r *recordingLCD) Height() int                        { return 480 }
func (r *recordingLCD) DisplayConfig() DisplayConfig       { return DefaultDisplayConfig() }
func (r *recordingLCD) Close() error                       { return nil }
func (r *recordingLCD) DisplayImage(img *image.RGBA, x, y, width, height int) error {
	clone := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	copy(clone.Pix, img.Pix)
	r.images = append(r.images, clone)
	r.placedX = append(r.placedX, x)
	r.placedY = append(r.placedY, y)
	return nil
}

func drawRow(t *testing.T, l *recordingLCD, strike bool) *image.RGBA {
	t.Helper()
	l.images = nil
	err := DrawText(l, TextCommand{
		Text:          "Test Name 20",
		X:             5,
		Y:             0,
		FG:            Color{R: 0, G: 9, B: 148},
		BG:            Color{R: 255, G: 255, B: 255},
		Strikethrough: strike,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.images) != 1 {
		t.Fatalf("images = %d, want 1", len(l.images))
	}
	return l.images[0]
}

// longestRun returns the widest horizontal run of non-white pixels.
func longestRun(img *image.RGBA) int {
	best := 0
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	for y := 0; y < h; y++ {
		run := 0
		for x := 0; x < w; x++ {
			c := img.RGBAAt(x, y)
			if c.R == 255 && c.G == 255 && c.B == 255 {
				if run > best {
					best = run
				}
				run = 0
			} else {
				run++
			}
		}
		if run > best {
			best = run
		}
	}
	return best
}

func TestStrikethroughAddsFullWidthLine(t *testing.T) {
	l := &recordingLCD{}
	plain := drawRow(t, l, false)
	struck := drawRow(t, l, true)

	plainRun := longestRun(plain)
	struckRun := longestRun(struck)
	// A strikethrough spans the full ink width; individual glyph strokes
	// are much narrower. Use generous thresholds to stay robust.
	if struckRun < plainRun+50 {
		t.Fatalf("widest run with strikethrough = %d, plain = %d (strike line missing?)", struckRun, plainRun)
	}
	// The line is drawn in the foreground color.
	img := struck
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	found := false
	for y := 0; y < h; y++ {
		run := 0
		for x := 0; x < w; x++ {
			c := img.RGBAAt(x, y)
			if c.R == 0 && c.G == 9 && c.B == 148 {
				run++
			} else {
				run = 0
			}
			if run > 100 {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("no full-width foreground-colored strike line found")
	}
}

func TestDrawScreenClearsFirst(t *testing.T) {
	l := &recordingLCD{}
	cmds := []TextCommand{
		{Text: "A 1", X: 5, Y: 0, FG: Color{R: 0, G: 0, B: 0}, BG: Color{R: 255, G: 255, B: 255}},
		{Text: "B 2", X: 5, Y: 90, FG: Color{R: 0, G: 0, B: 0}, BG: Color{R: 255, G: 255, B: 255}},
	}
	if err := DrawScreen(l, cmds); err != nil {
		t.Fatal(err)
	}
	// ClearScreen turns the screen off and on before drawing.
	if l.cleared < 1 {
		t.Fatal("DrawScreen should clear the screen first")
	}
	if len(l.images) != 2 {
		t.Fatalf("images = %d, want 2 rows", len(l.images))
	}
}

func TestDrawTextRejectsEmptyText(t *testing.T) {
	l := &recordingLCD{}
	if err := DrawText(l, TextCommand{Text: "", FG: Color{}, BG: Color{}}); err == nil {
		t.Fatal("empty text should be rejected")
	}
}

func TestRowsAlignInOneColumn(t *testing.T) {
	l := &recordingLCD{}
	for _, text := range []string{"Bob 20", "Goblin 15", "Alice 10"} {
		if err := DrawText(l, TextCommand{
			Text: text, X: 5, FG: Color{R: 0, G: 9, B: 148}, BG: Color{R: 255, G: 255, B: 255},
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i, x := range l.placedX[1:] {
		if x != l.placedX[0] {
			t.Fatalf("row %d placed at x=%d, row 0 at x=%d: rows must align in one column", i+1, x, l.placedX[0])
		}
	}
}

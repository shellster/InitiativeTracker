package lcd

import "testing"

func TestComputeDisplayConfigRevA5Inch(t *testing.T) {
	dc := ComputeDisplayConfig(800, 480, defaultFont)
	if dc.MaxNamesShow != 6 {
		t.Fatalf("rows = %d, want 6", dc.MaxNamesShow)
	}
	// Six typical rows plus the gaps must fit the height.
	if dc.VerticalSize*dc.MaxNamesShow > 480 {
		t.Fatalf("6 rows of %d px = %d, exceeds 480", dc.VerticalSize, dc.VerticalSize*6)
	}
	// The row width must fit: capacity * advance + left pad.
	face, _ := faceFor(defaultFont, dc.FontSize)
	adv, _ := face.GlyphAdvance('0')
	if dc.MaxCharWidth*ceilPx(adv)+dc.LeftPad > 800 {
		t.Fatalf("%d chars of %d px + pad %d exceeds 800", dc.MaxCharWidth, ceilPx(adv), dc.LeftPad)
	}
	// Name column = capacity minus initiative (2) and space (1).
	if dc.NameChars() != dc.MaxCharWidth-3 {
		t.Fatalf("name chars = %d, want %d", dc.NameChars(), dc.MaxCharWidth-3)
	}
}

func TestComputeDisplayConfigSmallScreenKeepsFiveRows(t *testing.T) {
	// The 3.5"/emulated landscape (480x320) must still show five rows.
	dc := ComputeDisplayConfig(480, 320, defaultFont)
	if dc.MaxNamesShow < 5 {
		t.Fatalf("rows = %d, want at least 5", dc.MaxNamesShow)
	}
	if dc.VerticalSize*dc.MaxNamesShow > 320 {
		t.Fatalf("rows of %d px * %d exceed 320", dc.VerticalSize, dc.MaxNamesShow)
	}
	if dc.FontSize <= 0 || dc.MaxCharWidth < 4 {
		t.Fatalf("degenerate config: %+v", dc)
	}
}

func TestComputeDisplayConfigLargerScreenScales(t *testing.T) {
	// A 7" landscape (1024x600): still at least five rows, bigger font.
	small := ComputeDisplayConfig(480, 320, defaultFont)
	big := ComputeDisplayConfig(1024, 600, defaultFont)
	if big.MaxNamesShow < 5 {
		t.Fatalf("rows = %d, want at least 5", big.MaxNamesShow)
	}
	if big.FontSize <= small.FontSize {
		t.Fatalf("larger screen should scale the font up: %d vs %d", big.FontSize, small.FontSize)
	}
	if big.VerticalSize*big.MaxNamesShow > 600 {
		t.Fatalf("rows exceed the screen height")
	}
}

func TestTruncateName(t *testing.T) {
	cases := []struct {
		name string
		n    int
		want string
	}{
		{"Bob", 10, "Bob"},
		{"Goblin 1", 10, "Goblin 1"},
		{"Bahamut, Platinum Dragon", 10, "Bahamut, …"},
		{"A very long name here", 5, "A ve…"},
		{"Ab", 2, "Ab"},
		{"Abc", 2, "A…"},
		{"Abcd", 1, "…"},
	}
	for _, c := range cases {
		if got := TruncateName(c.name, c.n); got != c.want {
			t.Fatalf("TruncateName(%q, %d) = %q, want %q", c.name, c.n, got, c.want)
		}
	}
}

func TestRowGapBetweenNames(t *testing.T) {
	// Rows are stacked by their actual ink height (as the server does):
	// every pair of consecutive rows leaves exactly the separator of
	// background, and everything fits the screen.
	l := &recordingLCD{}
	dc := l.DisplayConfig()
	texts := []string{"Goblin 99", "Bob 20", "Yyp Qqg 5", "Darius 17", "Zed 1"}
	y := 0
	sep := 3
	for _, text := range texts {
		err := DrawText(l, TextCommand{
			Text: text, X: dc.LeftPad, Y: y,
			FG: Color{R: 0, G: 9, B: 148}, BG: Color{R: 255, G: 255, B: 255},
		})
		if err != nil {
			t.Fatal(err)
		}
		y += RowInkHeight(dc.Font, dc.FontSize, text) + sep
	}
	if len(l.images) != len(texts) {
		t.Fatalf("rows drawn = %d, want %d", len(l.images), len(texts))
	}
	for row := 0; row < len(texts)-1; row++ {
		bottom := l.placedY[row] + l.images[row].Bounds().Dy()
		top := l.placedY[row+1]
		gap := top - bottom - 1
		if gap < 1 {
			t.Fatalf("row %d ink bottom %d touches row %d top %d (need >=1px gap)",
				row, bottom, row+1, top)
		}
		if gap != sep-1 {
			t.Fatalf("row %d gap = %d, want %d (tight stacking)", row, gap, sep-1)
		}
	}
	lastBottom := l.placedY[len(texts)-1] + l.images[len(texts)-1].Bounds().Dy()
	if lastBottom > l.Height() {
		t.Fatalf("last row ink bottom %d exceeds screen height %d", lastBottom, l.Height())
	}
}

func TestRowInkHeightMatchesDrawnImage(t *testing.T) {
	l := &recordingLCD{}
	dc := l.DisplayConfig()
	for _, text := range []string{"Goblin 99", "Bob 20", "Yyp Qqg 5"} {
		if err := DrawText(l, TextCommand{
			Text: text, X: dc.LeftPad, Y: 0,
			FG: Color{R: 0, G: 9, B: 148}, BG: Color{R: 255, G: 255, B: 255},
		}); err != nil {
			t.Fatal(err)
		}
		img := l.images[len(l.images)-1]
		if got := RowInkHeight(dc.Font, dc.FontSize, text); got != img.Bounds().Dy() {
			t.Fatalf("RowInkHeight(%q) = %d, drawn image height = %d", text, got, img.Bounds().Dy())
		}
	}
}

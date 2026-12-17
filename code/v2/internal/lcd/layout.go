package lcd

import (
	"sync"

	"golang.org/x/image/font"
)

const defaultFont = "roboto-mono/RobotoMono-SemiBold.ttf"

// Layout rules, mirroring the tracker's v1 conventions:
//   - at least five rows on screen, more only if they still fit
//   - at least one pixel row of background between consecutive rows
//   - one space between the name and the (two-character) initiative
//   - names too long for the row are truncated with a single ellipsis rune
const (
	layoutLeftPad   = 5
	layoutMinRows   = 5
	layoutInitChars = 2
	layoutSpace     = 1
)

// RowGap is the black separator between rows on the screen.
const RowGap = 2

// layoutRowSlot is the per-row pixel budget that decides how many rows a
// screen shows: 80px of row keeps the text readable from across the table
// and shows the maximal reasonable amount of data (6 rows on an 800x480
// panel, 7 on 1024x600, 12 on 1280x1024, minimum 5 everywhere).
const layoutRowSlot = 80

// layoutTypicalRow is a representative row for font sizing: a capital, a
// shallow descender and digits ink about what real tracker rows do (deep
// descenders like y/p/q ink ~20% taller and may clip the last row's
// bottom on a full screen of such names).
const layoutTypicalRow = "Goblin 12"

var (
	defaultCfgOnce sync.Once
	defaultCfg     DisplayConfig
)

// DefaultDisplayConfig is the layout used as a fallback when no screen is
// connected (sized for the RevA 5" landscape).
func DefaultDisplayConfig() DisplayConfig {
	defaultCfgOnce.Do(func() {
		defaultCfg = ComputeDisplayConfig(800, 480, defaultFont)
	})
	return defaultCfg
}

// ComputeDisplayConfig derives the text layout for a screen from its
// (orientation-adjusted) pixel dimensions and its font. The row count
// comes from an 80px-per-row budget (at least five rows); the font is
// sized so a typical row fills that budget with the row gap reserved, and
// the character capacity follows from the monospace advance: two
// characters of initiative, one separating space, and the rest for the
// name.
func ComputeDisplayConfig(width, height int, fontName string) DisplayConfig {
	// Row count from the per-row budget, at least layoutMinRows.
	rows := layoutMinRows
	if r := height / layoutRowSlot; r > rows {
		rows = r
	}
	// Per-row budget after reserving the gaps between rows.
	targetRow := (height - RowGap*(rows-1)) / rows

	// A typical row's ink scales linearly with the font size: probe the
	// ratio once, then solve for the size and verify against the real face.
	const probe = 1000
	probeInk := stringInkHeight(fontName, probe, layoutTypicalRow)
	if probeInk <= 0 || targetRow <= 1 {
		return DisplayConfig{
			MaxNamesShow: rows,
			LeftPad:      layoutLeftPad,
			Font:         fontName,
			FontSize:     16,
			VerticalSize: targetRow,
			MaxCharWidth: 12,
		}
	}
	size := (targetRow - RowGap) * probe / probeInk
	if size < 1 {
		size = 1
	}
	rowH := stringInkHeight(fontName, size, layoutTypicalRow) + RowGap
	for size > 1 && rowH > targetRow {
		size--
		rowH = stringInkHeight(fontName, size, layoutTypicalRow) + RowGap
	}

	// Monospace advance: measure the widest digit column.
	face, _ := faceFor(fontName, size)
	if face == nil {
		return DisplayConfig{
			MaxNamesShow: layoutMinRows,
			LeftPad:      layoutLeftPad,
			Font:         fontName,
			FontSize:     size,
			VerticalSize: rowH,
			MaxCharWidth: layoutMinChars,
		}
	}
	adv, _ := face.GlyphAdvance('0')
	advPx := ceilPx(adv)
	if advPx < 1 {
		advPx = 1
	}
	maxChars := (width - layoutLeftPad) / advPx
	if maxChars < layoutMinChars {
		maxChars = layoutMinChars
	}

	return DisplayConfig{
		MaxNamesShow: rows,
		LeftPad:      layoutLeftPad,
		Font:         fontName,
		FontSize:     size,
		VerticalSize: rowH,
		MaxCharWidth: maxChars,
	}
}

// layoutMinChars is the degenerate floor: room for "… 99".
const layoutMinChars = layoutInitChars + layoutSpace + 1

// NameChars returns the maximum name length for a display config: the row
// capacity minus the two-character initiative and one separating space.
func (dc DisplayConfig) NameChars() int {
	n := dc.MaxCharWidth - layoutInitChars - layoutSpace
	if n < 1 {
		n = 1
	}
	return n
}

// TruncateName shortens a name to at most n characters. When it does not
// fit, the last fitting character is dropped and replaced by a single
// ellipsis rune, so the result is exactly n characters.
func TruncateName(name string, n int) string {
	r := []rune(name)
	if len(r) <= n {
		return name
	}
	if n <= 1 {
		return "…"
	}
	return string(r[:n-1]) + "…"
}

// RowInkHeight returns the height in pixels of the rendered ink of text
// for the font: rows are stacked by their actual ink so the gap between
// them stays tight.
func RowInkHeight(fontName string, size int, text string) int {
	return stringInkHeight(fontName, size, text)
}

// stringInkHeight measures the ink height of a string (ceil'd extremes).
func stringInkHeight(fontName string, size int, text string) int {
	if text == "" {
		return 0
	}
	face, err := faceFor(fontName, size)
	if err != nil {
		return 0
	}
	b, _ := font.BoundString(face, text)
	return ceilPx(b.Max.Y) - floorPx(b.Min.Y)
}

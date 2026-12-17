package lcd

import (
	"embed"
	"fmt"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

//go:embed fonts
var fontsFS embed.FS

var (
	fontMu      sync.Mutex
	fonts       = map[string]*opentype.Font{}
	faces       = map[faceKey]font.Face{}
	refBearings = map[faceKey]int{}
)

type faceKey struct {
	name string
	size int
}

// faceFor returns a cached font.Face for a font like
// "roboto-mono/RobotoMono-SemiBold.ttf" at the given pixel size.
func faceFor(name string, size int) (font.Face, error) {
	fontMu.Lock()
	defer fontMu.Unlock()
	key := faceKey{name, size}
	if f, ok := faces[key]; ok {
		return f, nil
	}
	parsed, ok := fonts[name]
	if !ok {
		data, err := fontsFS.ReadFile("fonts/" + name)
		if err != nil {
			return nil, fmt.Errorf("font %q not found: %w", name, err)
		}
		parsed, err = opentype.Parse(data)
		if err != nil {
			return nil, fmt.Errorf("cannot parse font %q: %w", name, err)
		}
		fonts[name] = parsed
	}
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{
		Size:    float64(size),
		DPI:     72,
		Hinting: font.HintingNone,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot load font %q at size %d: %w", name, size, err)
	}
	faces[key] = face
	return face, nil
}

// alignBearing returns the minimum left side bearing of the printable
// ASCII glyphs of the font. Text rows are rendered as tight ink crops, so
// their left edge depends on the first glyph's bearing; aligning rows to
// this reference keeps them in one column. The minimum is used so rows
// only ever shift left: rows span the full screen width, and shifting
// right would push their right edge off the display.
func alignBearing(name string, size int) int {
	fontMu.Lock()
	defer fontMu.Unlock()
	key := faceKey{name, size}
	if b, ok := refBearings[key]; ok {
		return b
	}
	face, ok := faces[key]
	if !ok {
		return 0
	}
	best := 0
	first := true
	for c := ' '; c < '~'; c++ {
		bounds, _ := font.BoundString(face, string(c))
		b := floorPx(bounds.Min.X)
		if first || b < best {
			best = b
			first = false
		}
	}
	refBearings[key] = best
	return best
}

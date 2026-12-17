package lcd

import "image"

func newRGBA(w, h int, c Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fillRGBA(img, c)
	return img
}

func fillRGBA(img *image.RGBA, c Color) {
	col := []uint8{c.R, c.G, c.B, 255}
	for i := 0; i < len(img.Pix); i += 4 {
		copy(img.Pix[i:i+4], col)
	}
}

// cropRGBA returns the top-left width x height region of img.
func cropRGBA(img *image.RGBA, width, height int) *image.RGBA {
	if img.Bounds().Dx() == width && img.Bounds().Dy() == height {
		return img
	}
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			out.SetRGBA(x, y, img.RGBAAt(x, y))
		}
	}
	return out
}

// rotate90CW rotates 90 degrees clockwise (PIL rotate(270, expand=True)).
func rotate90CW(img *image.RGBA) *image.RGBA {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.SetRGBA(h-1-y, x, img.RGBAAt(x, y))
		}
	}
	return out
}

// rotate90CCW rotates 90 degrees counter-clockwise (PIL rotate(90, expand=True)).
func rotate90CCW(img *image.RGBA) *image.RGBA {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.SetRGBA(y, w-1-x, img.RGBAAt(x, y))
		}
	}
	return out
}

// rotate180 rotates 180 degrees.
func rotate180(img *image.RGBA) *image.RGBA {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.SetRGBA(w-1-x, h-1-y, img.RGBAAt(x, y))
		}
	}
	return out
}

func orientImage(img *image.RGBA, o Orientation) *image.RGBA {
	switch o {
	case OrientationPortrait:
		return rotate90CCW(img)
	case OrientationReversePortrait:
		return rotate90CW(img)
	case OrientationReverseLandscape:
		return rotate180(img)
	default: // landscape
		return img
	}
}

// encodeRGB565 serializes pixels row-major as RGB565, either little-endian
// (rev A) or big-endian (rev B/D).
func encodeRGB565(img *image.RGBA, bigEndian bool) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := make([]byte, 0, w*h*2)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := img.RGBAAt(x, y)
			rgb := uint16(uint16(c.R>>3)<<11 | uint16(c.G>>2)<<5 | uint16(c.B>>3))
			lo, hi := byte(rgb), byte(rgb>>8)
			if bigEndian {
				out = append(out, hi, lo)
			} else {
				out = append(out, lo, hi)
			}
		}
	}
	return out
}

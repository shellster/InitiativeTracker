package lcd

import (
	"encoding/binary"
	"image"
)

// revCFullImage serializes a full screen as BGRA pixels in 249-byte chunks
// joined by a single 0x00 byte (v1 built this via hex string manipulation).
func revCFullImage(img *image.RGBA, o Orientation) []byte {
	rotated := orientImage(img, o)
	w, h := rotated.Bounds().Dx(), rotated.Bounds().Dy()
	raw := make([]byte, 0, w*h*4)
	for yy := 0; yy < h; yy++ {
		for xx := 0; xx < w; xx++ {
			c := rotated.RGBAAt(xx, yy)
			raw = append(raw, c.B, c.G, c.R, 255)
		}
	}
	return chunkJoin(raw, 249, 0x00)
}

// revCUpdateImage serializes a partial-screen update. It returns the image
// data bytes and the header payload that precedes them, mirroring v1's
// _generate_update_image.
func revCUpdateImage(img *image.RGBA, x, y int, count uint32, o Orientation, screenWidth, screenHeight, displayHeight int) ([]byte, []byte) {
	x0, y0 := x, y
	switch o {
	case OrientationPortrait:
		img = rotate90CCW(img)
		x0 = screenWidth - x - img.Bounds().Dy()
	case OrientationReversePortrait:
		img = rotate90CW(img)
		y0 = screenHeight - y - img.Bounds().Dx()
	case OrientationReverseLandscape:
		img = rotate180(img)
		y0 = screenWidth - x - img.Bounds().Dx()
		x0 = screenHeight - y - img.Bounds().Dy()
	case OrientationLandscape:
		x0, y0 = y, x
	}
	rotW := img.Bounds().Dx()
	rotH := img.Bounds().Dy()

	// Each row: 3-byte big-endian row address, 2-byte big-endian row width,
	// then BGR pixels.
	msg := make([]byte, 0, rotH*(5+rotW*3))
	var hdr [5]byte
	for row := 0; row < rotH; row++ {
		addr := uint32((x0+row)*displayHeight + y0)
		hdr[0] = byte(addr >> 16)
		hdr[1] = byte(addr >> 8)
		hdr[2] = byte(addr)
		binary.BigEndian.PutUint16(hdr[3:5], uint16(rotW))
		msg = append(msg, hdr[:]...)
		for col := 0; col < rotW; col++ {
			c := img.RGBAAt(col, row)
			msg = append(msg, c.B, c.G, c.R)
		}
	}

	payload := make([]byte, 0, len(revCUpdateBitmap)+3+3+4)
	payload = append(payload, revCUpdateBitmap...)
	var size [3]byte
	n := uint32(len(msg) + 2)
	size[0] = byte(n >> 16)
	size[1] = byte(n >> 8)
	size[2] = byte(n)
	payload = append(payload, size[:]...)
	payload = append(payload, 0x00, 0x00, 0x00)
	var cnt [4]byte
	binary.BigEndian.PutUint32(cnt[:], count)
	payload = append(payload, cnt[:]...)

	if len(msg) > 250 {
		msg = chunkJoin(msg, 249, 0x00)
	}
	msg = append(msg, 0xef, 0x69)
	return msg, payload
}

// chunkJoin splits data into size-byte chunks joined by a single separator
// byte, exactly like v1's "'00'.join(...)" hex-string splitting.
func chunkJoin(data []byte, size int, sep byte) []byte {
	var out []byte
	for i := 0; i < len(data); i += size {
		if i > 0 {
			out = append(out, sep)
		}
		out = append(out, data[i:min(i+size, len(data))]...)
	}
	return out
}

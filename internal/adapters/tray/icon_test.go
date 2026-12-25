package tray

import (
	"bytes"
	"image/png"
	"testing"
)

func TestIconsDecodeAtTheRightSize(t *testing.T) {
	x1, x2 := icons()
	for _, c := range []struct {
		name string
		data []byte
		size int
	}{{"1x", x1, 18}, {"2x", x2, 36}} {
		img, err := png.Decode(bytes.NewReader(c.data))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if b := img.Bounds(); b.Dx() != c.size || b.Dy() != c.size {
			t.Fatalf("%s: %v, want %dx%d", c.name, b, c.size, c.size)
		}
		// Template image: only the alpha matters, and it should be
		// black where it is drawn. Some pixels drawn, some empty.
		drawn, empty := 0, 0
		for y := 0; y < c.size; y++ {
			for x := 0; x < c.size; x++ {
				r, g, b, a := img.At(x, y).RGBA()
				if r != 0 || g != 0 || b != 0 {
					t.Fatalf("%s: pixel %d,%d is not black", c.name, x, y)
				}
				if a > 0 {
					drawn++
				} else {
					empty++
				}
			}
		}
		if drawn < c.size*c.size/8 || empty < c.size*c.size/8 {
			t.Fatalf("%s: %d drawn, %d empty pixels: not a glyph on transparent", c.name, drawn, empty)
		}
	}
}

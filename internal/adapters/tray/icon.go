package tray

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// The placeholder icon is a small bird drawn here from four plain
// shapes, black on transparent. macOS treats it as a template image:
// it uses only the shape and recolours it for light and dark mode.
//
// To use a real drawing later: put it next to this file as icon16.png
// (16x16, the 1x image) and icon32.png (32x32, the 2x image), embed
// them with go:embed, and return them from icons below. Nothing else
// changes. The drawing must be our own work.
const (
	iconSize1x = 18 // points; the placeholder is 18 and 36 pixels
	iconSize2x = 36
)

// icons returns the PNG bytes for the 1x and the 2x menu bar image.
func icons() (x1, x2 []byte) {
	return renderIcon(iconSize1x), renderIcon(iconSize2x)
}

// The shapes, in a 0..1 square with y pointing down.
func inBird(x, y float64) bool {
	in := func(cx, cy, rx, ry float64) bool {
		dx, dy := (x-cx)/rx, (y-cy)/ry
		return dx*dx+dy*dy <= 1
	}
	tri := func(ax, ay, bx, by, cx, cy float64) bool {
		d := func(px, py, qx, qy, rx, ry float64) float64 { return (px-rx)*(qy-ry) - (qx-rx)*(py-ry) }
		d1, d2, d3 := d(x, y, ax, ay, bx, by), d(x, y, bx, by, cx, cy), d(x, y, cx, cy, ax, ay)
		neg := d1 < 0 || d2 < 0 || d3 < 0
		pos := d1 > 0 || d2 > 0 || d3 > 0
		return !(neg && pos)
	}
	return in(0.46, 0.60, 0.30, 0.20) || // body
		in(0.70, 0.36, 0.14, 0.14) || // head
		tri(0.82, 0.30, 0.82, 0.44, 0.97, 0.38) || // beak
		tri(0.22, 0.52, 0.22, 0.68, 0.02, 0.84) // tail
}

func renderIcon(size int) []byte {
	const sub = 4 // samples per pixel side, for smooth edges
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			hit := 0
			for sy := 0; sy < sub; sy++ {
				for sx := 0; sx < sub; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/sub) / float64(size)
					y := (float64(py) + (float64(sy)+0.5)/sub) / float64(size)
					if inBird(x, y) {
						hit++
					}
				}
			}
			img.SetNRGBA(px, py, color.NRGBA{A: uint8(hit * 255 / (sub * sub))})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err) // encoding into memory cannot fail
	}
	return buf.Bytes()
}

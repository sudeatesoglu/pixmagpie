package converter

import (
	"flag"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// update rewrites the golden images instead of comparing:
//
//	go test ./internal/core/converter -run Golden -update
//
// Look at the new files before committing them.
var update = flag.Bool("update", false, "rewrite testdata/*.golden.png")

// scene draws a test picture made for this repository: a sky gradient,
// a sun, hills and a see-through corner, at 320x200 (not square, not a
// multiple of 64).
func scene() *image.NRGBA {
	// Integer arithmetic only: floating point may round differently on
	// other CPUs (fused multiply-add on arm64), which would make the
	// golden images differ between machines.
	const w, h = 320, 200
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{uint8(40 + 180*y/h), uint8(80 + 100*y/h), uint8(200 - 60*y/h), 255}
			if dx, dy := x-200, y-70; dx*dx+dy*dy < 30*30 {
				c = color.NRGBA{255, 214, 90, 255}
			}
			// Rolling hills: a triangle wave with a 112-pixel period.
			wave := x % 112
			if wave > 56 {
				wave = 112 - wave
			}
			if y > 130+wave/2 {
				c = color.NRGBA{uint8(40 + x/8), 140, 70, 255}
			}
			if x < 40 && y < 40 {
				c.A = uint8(x * 6) // fades into the background
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestGolden(t *testing.T) {
	limited := Defaults()
	limited.Colors, limited.Dither = 16, true
	fit := Defaults()
	fit.Framing, fit.Background = Fit, color.RGBA{20, 20, 30, 255}

	tests := []struct {
		name string
		opts Options
	}{
		{"defaults", Defaults()},
		{"colors16-dither", limited},
		{"fit", fit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Image(scene(), tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", tt.name+".golden.png")
			if *update {
				writePNG(t, path, got)
				return
			}
			want := readPNG(t, path)
			sameImage(t, got, want)
		})
	}
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func readPNG(t *testing.T, path string) *image.RGBA {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	out := image.NewRGBA(img.Bounds())
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			out.Set(x, y, img.At(x, y))
		}
	}
	return out
}

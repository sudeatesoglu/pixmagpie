package converter

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
	"time"
)

var (
	black = color.RGBA{A: 255}
	white = color.RGBA{255, 255, 255, 255}
	red   = color.RGBA{255, 0, 0, 255}
	green = color.RGBA{0, 255, 0, 255}
	blue  = color.RGBA{0, 0, 255, 255}
)

func filled(w, h int, c color.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	return img
}

// pattern is a small piece of pixel art made up for tests: a few colours
// in a layout without symmetry, so a shift or a flip shows.
func pattern(n int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	pal := []color.RGBA{red, green, blue, white, black}
	for y := range n {
		for x := range n {
			img.SetRGBA(x, y, pal[(x*x+3*y+x*y/5)%len(pal)])
		}
	}
	return img
}

// enlarge scales img up by k with hard edges, like pixel art exported at x4.
func enlarge(img *image.RGBA, k int) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*k, b.Dy()*k))
	for y := range out.Bounds().Dy() {
		for x := range out.Bounds().Dx() {
			out.Set(x, y, img.At(x/k, y/k))
		}
	}
	return out
}

func sameImage(t *testing.T, got, want *image.RGBA) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("bounds = %v, want %v", got.Bounds(), want.Bounds())
	}
	for y := range want.Bounds().Dy() {
		for x := range want.Bounds().Dx() {
			if g, w := got.RGBAAt(x, y), want.RGBAAt(x, y); g != w {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, g, w)
			}
		}
	}
}

func colourCount(img *image.RGBA) int {
	seen := map[color.RGBA]bool{}
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			seen[img.RGBAAt(x, y)] = true
		}
	}
	return len(seen)
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Options)
		errHas string
	}{
		{"defaults", func(*Options) {}, ""},
		{"size zero", func(o *Options) { o.Size = 0 }, "size 0"},
		{"size too big", func(o *Options) { o.Size = MaxSize + 1 }, "outside"},
		{"unknown framing", func(o *Options) { o.Framing = 7 }, "unknown framing"},
		{"one colour", func(o *Options) { o.Colors = 1 }, "colours 1"},
		{"too many colours", func(o *Options) { o.Colors = 257 }, "colours 257"},
		{"dither without a limit", func(o *Options) { o.Dither = true }, "needs a colour limit"},
		{"see-through background", func(o *Options) { o.Background = color.RGBA{} }, "opaque"},
		{"negative max frames", func(o *Options) { o.MaxFrames = -1 }, "negative"},
		{"several problems at once", func(o *Options) { o.Size, o.Colors = 0, 1 }, "colours 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := Defaults()
			tt.change(&o)
			_, err := Image(filled(4, 4, red), o)
			if tt.errHas == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.errHas) {
				t.Fatalf("error = %v, want it to mention %q", err, tt.errHas)
			}
		})
	}
}

func TestEmptyImage(t *testing.T) {
	_, err := Image(image.NewRGBA(image.Rectangle{}), Defaults())
	if !errors.Is(err, ErrEmpty) {
		t.Fatalf("error = %v, want ErrEmpty", err)
	}
}

// Pixel art exported at x4 must come back exactly: area average over
// a 4x4 block of one colour is that colour.
func TestPixelArtAtFourTimesComesBackExactly(t *testing.T) {
	art := pattern(64)
	got, err := Image(enlarge(art, 4), Defaults())
	if err != nil {
		t.Fatal(err)
	}
	sameImage(t, got, art)
}

// Small art is enlarged with hard edges: each source pixel becomes a
// 4x4 block, nothing is blurred.
func TestSmallArtIsEnlargedWithHardEdges(t *testing.T) {
	art := pattern(16)
	got, err := Image(art, Defaults())
	if err != nil {
		t.Fatal(err)
	}
	sameImage(t, got, enlarge(art, 4))
}

func TestAreaAverage(t *testing.T) {
	// 2x2 checkerboard of black and white shrunk to one pixel: grey.
	img := filled(2, 2, black)
	img.SetRGBA(0, 0, white)
	img.SetRGBA(1, 1, white)
	o := Defaults()
	o.Size = 1
	got, err := Image(img, o)
	if err != nil {
		t.Fatal(err)
	}
	if c := got.RGBAAt(0, 0); c != (color.RGBA{128, 128, 128, 255}) {
		t.Fatalf("average = %v, want mid grey", c)
	}
}

func TestCropKeepsTheCentre(t *testing.T) {
	// Three 64-wide stripes: green | red | blue. A centred crop sees red only.
	img := image.NewRGBA(image.Rect(0, 0, 192, 64))
	draw.Draw(img, image.Rect(0, 0, 64, 64), image.NewUniform(green), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(64, 0, 128, 64), image.NewUniform(red), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(128, 0, 192, 64), image.NewUniform(blue), image.Point{}, draw.Src)

	got, err := Image(img, Defaults())
	if err != nil {
		t.Fatal(err)
	}
	sameImage(t, got, filled(64, 64, red))

	// Tall images crop the same way, with a source that does not start at 0,0.
	tall := filled(64, 192, green).SubImage(image.Rect(0, 32, 64, 160)).(*image.RGBA)
	draw.Draw(tall, image.Rect(0, 64, 64, 128), image.NewUniform(red), image.Point{}, draw.Src)
	got, err = Image(tall, Defaults())
	if err != nil {
		t.Fatal(err)
	}
	sameImage(t, got, filled(64, 64, red))
}

func TestFitAddsBars(t *testing.T) {
	o := Defaults()
	o.Framing = Fit
	o.Background = blue
	got, err := Image(filled(128, 64, white), o)
	if err != nil {
		t.Fatal(err)
	}
	want := filled(64, 64, blue)
	draw.Draw(want, image.Rect(0, 16, 64, 48), image.NewUniform(white), image.Point{}, draw.Src)
	sameImage(t, got, want)

	got, err = Image(filled(32, 64, white), o)
	if err != nil {
		t.Fatal(err)
	}
	want = filled(64, 64, blue)
	draw.Draw(want, image.Rect(16, 0, 48, 64), image.NewUniform(white), image.Point{}, draw.Src)
	sameImage(t, got, want)
}

func TestTransparencyShowsTheBackground(t *testing.T) {
	o := Defaults()
	got, err := Image(image.NewRGBA(image.Rect(0, 0, 8, 8)), o) // fully transparent
	if err != nil {
		t.Fatal(err)
	}
	sameImage(t, got, filled(64, 64, black))

	// Half-transparent white over black is mid grey.
	half := filled(8, 8, color.NRGBA{255, 255, 255, 128})
	got, err = Image(half, o)
	if err != nil {
		t.Fatal(err)
	}
	if c := got.RGBAAt(10, 10); c.R < 126 || c.R > 130 || c.R != c.G || c.G != c.B {
		t.Fatalf("half white over black = %v, want about 128 grey", c)
	}

	o.Background = red
	got, err = Image(image.NewRGBA(image.Rect(0, 0, 8, 8)), o)
	if err != nil {
		t.Fatal(err)
	}
	sameImage(t, got, filled(64, 64, red))
}

// gradient is a smooth image with many colours.
func gradient(n int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 255 / (n - 1)), uint8(y * 255 / (n - 1)), uint8((x + y) * 255 / (2*n - 2)), 255})
		}
	}
	return img
}

func TestColourLimit(t *testing.T) {
	for _, dither := range []bool{false, true} {
		o := Defaults()
		o.Colors, o.Dither = 8, dither
		got, err := Image(gradient(64), o)
		if err != nil {
			t.Fatal(err)
		}
		if n := colourCount(got); n > 8 || n < 4 {
			t.Errorf("dither %v: %d colours, want between 4 and 8", dither, n)
		}
		again, _ := Image(gradient(64), o)
		sameImage(t, again, got) // same input, same output
	}
}

// Art that already has few colours keeps them exactly under a limit.
func TestColourLimitKeepsArtThatFits(t *testing.T) {
	art := pattern(64) // five colours
	o := Defaults()
	o.Colors = 16
	got, err := Image(art, o)
	if err != nil {
		t.Fatal(err)
	}
	sameImage(t, got, art)
}

func TestPalette(t *testing.T) {
	if p := Palette(nil, 4); p != nil {
		t.Errorf("no pixels: %v, want nil", p)
	}
	px := allPixels(gradient(32))
	p := Palette(px, 16)
	if len(p) != 16 {
		t.Fatalf("got %d colours, want 16", len(p))
	}
	// Every pixel should be fairly close to some palette colour.
	for _, c := range px {
		q := p.Convert(c).(color.RGBA)
		dr, dg, db := int(c.R)-int(q.R), int(c.G)-int(q.G), int(c.B)-int(q.B)
		if dr*dr+dg*dg+db*db > 3*80*80 {
			t.Fatalf("%v is far from its palette colour %v", c, q)
		}
	}
	// Above the sample size the result stays usable and the same each time.
	big := allPixels(gradient(160))
	if a, b := Palette(big, 32), Palette(big, 32); len(a) != 32 || len(b) != 32 || !samePalette(a, b) {
		t.Fatalf("large input: %d and %d colours, equal %v", len(a), len(b), samePalette(a, b))
	}
}

func samePalette(a, b color.Palette) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFramingString(t *testing.T) {
	if Crop.String() != "crop" || Fit.String() != "fit" || Framing(9).String() != "Framing(9)" {
		t.Fatal("unexpected Framing names")
	}
}

func allPixels(img *image.RGBA) []color.RGBA {
	read := pixelReader(img)
	px := make([]color.RGBA, pixelCount(img))
	for i := range px {
		px[i] = read(i)
	}
	return px
}

// Above the sample size, samples must come from the whole input: a
// colour that only appears at the end (the last frames of an animation)
// still gets a palette entry.
func TestPaletteSamplesTheWholeInput(t *testing.T) {
	var px []color.RGBA
	for i := range 17000 {
		v := uint8(i % 200)
		px = append(px, color.RGBA{v, v, v, 255})
	}
	for range 3000 {
		px = append(px, red)
	}
	pal := Palette(px, 8)
	got := pal.Convert(red).(color.RGBA)
	if got.R < 200 || got.G > 60 || got.B > 60 {
		t.Fatalf("red maps to %v; the end of the input was not sampled", got)
	}
}

// huge reports enormous bounds without holding any pixels.
type huge struct{}

func (huge) ColorModel() color.Model { return color.RGBAModel }
func (huge) Bounds() image.Rectangle { return image.Rect(0, 0, 65535, 65535) }
func (huge) At(int, int) color.Color { return black }

func TestImageTooLarge(t *testing.T) {
	if _, err := Image(huge{}, Defaults()); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("error = %v, want ErrTooLarge", err)
	}
}

func TestAverageDelay(t *testing.T) {
	f := Frames{Delays: []time.Duration{0, 100 * time.Millisecond, 300 * time.Millisecond}}
	if got := f.AverageDelay(); got != 200*time.Millisecond {
		t.Fatalf("got %v", got)
	}
	if got := (Frames{Delays: []time.Duration{0}}).AverageDelay(); got != 0 {
		t.Fatalf("got %v", got)
	}
}

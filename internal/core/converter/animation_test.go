package converter

import (
	"errors"
	"image"
	"image/color"
	"image/gif"
	"testing"
	"time"
)

var gifPalette = color.Palette{color.RGBA{}, red, green, blue, white}

// patch is a GIF frame of colour c covering r, on a 4x4 screen.
func patch(r image.Rectangle, c color.Color) *image.Paletted {
	p := image.NewPaletted(r, gifPalette)
	idx := uint8(gifPalette.Index(c))
	for i := range p.Pix {
		p.Pix[i] = idx
	}
	return p
}

func tiny() Options {
	o := Defaults()
	o.Size = 4 // the 4x4 test GIFs map pixel for pixel
	return o
}

func TestGIFDisposal(t *testing.T) {
	full := image.Rect(0, 0, 4, 4)
	corner := image.Rect(0, 0, 2, 2)

	tests := []struct {
		name     string
		disposal byte
		// colour of the top-left pixel in the third frame, after a red
		// full frame, then a blue corner patch with this disposal, then
		// a small green patch elsewhere.
		want color.RGBA
	}{
		{"none keeps the patch", gif.DisposalNone, blue},
		{"background clears to see-through, shown as black", gif.DisposalBackground, black},
		{"previous restores the frame before", gif.DisposalPrevious, red},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := &gif.GIF{
				Image:    []*image.Paletted{patch(full, red), patch(corner, blue), patch(image.Rect(3, 3, 4, 4), green)},
				Delay:    []int{10, 10, 10},
				Disposal: []byte{gif.DisposalNone, tt.disposal, gif.DisposalNone},
				Config:   image.Config{Width: 4, Height: 4},
			}
			anim, err := GIF(g, tiny())
			if err != nil {
				t.Fatal(err)
			}
			if len(anim.Frames) != 3 {
				t.Fatalf("%d frames, want 3", len(anim.Frames))
			}
			// The second frame always shows the blue patch on red.
			if c := anim.Frames[1].Image.RGBAAt(0, 0); c != blue {
				t.Errorf("frame 2 corner = %v, want blue", c)
			}
			if c := anim.Frames[1].Image.RGBAAt(3, 0); c != red {
				t.Errorf("frame 2 elsewhere = %v, want red", c)
			}
			if c := anim.Frames[2].Image.RGBAAt(0, 0); c != tt.want {
				t.Errorf("frame 3 corner = %v, want %v", c, tt.want)
			}
			if c := anim.Frames[2].Image.RGBAAt(3, 3); c != green {
				t.Errorf("frame 3 new patch = %v, want green", c)
			}
		})
	}
}

func TestGIFDelays(t *testing.T) {
	g := &gif.GIF{
		Image:  []*image.Paletted{patch(image.Rect(0, 0, 4, 4), red), patch(image.Rect(0, 0, 4, 4), blue), patch(image.Rect(0, 0, 4, 4), green), patch(image.Rect(0, 0, 4, 4), white)},
		Delay:  []int{0, 1, 2, 50},
		Config: image.Config{Width: 4, Height: 4},
	}
	anim, err := GIF(g, tiny())
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{100 * time.Millisecond, 100 * time.Millisecond, 20 * time.Millisecond, 500 * time.Millisecond}
	for i, f := range anim.Frames {
		if f.Delay != want[i] {
			t.Errorf("frame %d delay = %v, want %v", i, f.Delay, want[i])
		}
	}
}

func TestGIFMaxFrames(t *testing.T) {
	var frames []*image.Paletted
	for range 5 {
		frames = append(frames, patch(image.Rect(0, 0, 4, 4), red))
	}
	g := &gif.GIF{Image: frames, Config: image.Config{Width: 4, Height: 4}}

	o := tiny()
	o.MaxFrames = 3
	anim, err := GIF(g, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(anim.Frames) != 3 || !anim.Truncated {
		t.Fatalf("%d frames, truncated %v; want 3, true", len(anim.Frames), anim.Truncated)
	}

	o.MaxFrames = 5
	anim, err = GIF(g, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(anim.Frames) != 5 || anim.Truncated {
		t.Fatalf("%d frames, truncated %v; want 5, false", len(anim.Frames), anim.Truncated)
	}
}

// Without Config, the canvas is the area the frames cover.
func TestGIFWithoutScreenSize(t *testing.T) {
	g := &gif.GIF{Image: []*image.Paletted{patch(image.Rect(0, 0, 8, 8), white)}}
	anim, err := GIF(g, Defaults())
	if err != nil {
		t.Fatal(err)
	}
	sameImage(t, anim.Frames[0].Image, filled(64, 64, white))
}

// With a colour limit every frame uses the same palette.
func TestGIFSharesOnePalette(t *testing.T) {
	var frames []*image.Paletted
	for i := range 4 {
		p := image.NewPaletted(image.Rect(0, 0, 32, 32), nil)
		var pal color.Palette
		for j := range 256 {
			pal = append(pal, color.RGBA{uint8(j), uint8(i * 60), uint8(255 - j), 255})
		}
		p.Palette = pal
		for k := range p.Pix {
			p.Pix[k] = uint8((k + i*7) % 256)
		}
		frames = append(frames, p)
	}
	o := Defaults()
	o.Colors = 6
	anim, err := GIF(&gif.GIF{Image: frames, Config: image.Config{Width: 32, Height: 32}}, o)
	if err != nil {
		t.Fatal(err)
	}
	all := map[color.RGBA]bool{}
	for _, f := range anim.Frames {
		for y := range 64 {
			for x := range 64 {
				all[f.Image.RGBAAt(x, y)] = true
			}
		}
	}
	if len(all) > 6 {
		t.Fatalf("frames use %d colours together, want at most 6", len(all))
	}
}

func TestGIFErrors(t *testing.T) {
	if _, err := GIF(&gif.GIF{}, Defaults()); !errors.Is(err, ErrNoFrames) {
		t.Errorf("no frames: %v, want ErrNoFrames", err)
	}
	o := Defaults()
	o.Size = 0
	g := &gif.GIF{Image: []*image.Paletted{patch(image.Rect(0, 0, 4, 4), red)}}
	if _, err := GIF(g, o); err == nil {
		t.Error("bad options: no error")
	}
}

// GIF headers are untrusted: none of these may allocate or loop over
// what the header claims.
func TestGIFTooLarge(t *testing.T) {
	dot := func(n int) []*image.Paletted {
		f := make([]*image.Paletted, n)
		for i := range f {
			f[i] = patch(image.Rect(0, 0, 1, 1), red)
		}
		return f
	}
	tests := []struct {
		name string
		g    *gif.GIF
		opts Options
	}{
		{"huge screen", &gif.GIF{Image: dot(1), Config: image.Config{Width: 65535, Height: 65535}}, Defaults()},
		{"too much to read", &gif.GIF{Image: dot(2000), Config: image.Config{Width: 512, Height: 512}}, Defaults()},
		{"too much to keep", &gif.GIF{Image: dot(5000), Config: image.Config{Width: 4, Height: 4}}, Defaults()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := GIF(tt.g, tt.opts); !errors.Is(err, ErrTooLarge) {
				t.Fatalf("error = %v, want ErrTooLarge", err)
			}
		})
	}

	// MaxFrames brings a long animation back under the limit.
	o := Defaults()
	o.MaxFrames = 100
	anim, err := GIF(&gif.GIF{Image: dot(5000), Config: image.Config{Width: 4, Height: 4}}, o)
	if err != nil || len(anim.Frames) != 100 || !anim.Truncated {
		t.Fatalf("with MaxFrames: %d frames, truncated %v, err %v", len(anim.Frames), anim.Truncated, err)
	}
}

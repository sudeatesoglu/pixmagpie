// Package converter turns ordinary images and GIFs into small square
// pixel art for LED displays such as the Pixoo.
//
// It is pure: it takes decoded images and returns RGBA images. Reading
// files and talking to the device happen elsewhere.
//
// Defaults (chosen by comparing methods on sample images, see #4):
// area-average resize, all colours kept, no dithering, transparent
// pixels on black, centred square crop.
package converter

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
)

// DefaultSize is the edge of the Pixoo-64 screen in pixels.
const DefaultSize = 64

// Framing says what to do when the source is not square.
type Framing int

const (
	// Crop fills the whole screen and cuts the longer side, keeping the centre.
	Crop Framing = iota
	// Fit shows the whole source and fills the rest with the background.
	Fit
)

func (f Framing) String() string {
	switch f {
	case Crop:
		return "crop"
	case Fit:
		return "fit"
	default:
		return fmt.Sprintf("Framing(%d)", int(f))
	}
}

// Options control a conversion. Start from Defaults and change fields.
type Options struct {
	// Size is the edge of the square result in pixels.
	Size int
	// Framing handles sources that are not square.
	Framing Framing
	// Colors limits the result to at most this many colours; 0 keeps
	// every colour (the Pixoo shows full RGB).
	Colors int
	// Dither spreads the rounding error of a colour limit over
	// neighbouring pixels (Floyd–Steinberg). Needs Colors.
	Dither bool
	// Background shows through transparent pixels and fills the bars of
	// Fit. Black means the LEDs stay off.
	Background color.RGBA
	// MaxFrames cuts animations to this many frames; 0 means no limit.
	MaxFrames int
}

// Defaults returns the options used when the user sets nothing.
func Defaults() Options {
	return Options{
		Size:       DefaultSize,
		Framing:    Crop,
		Background: color.RGBA{A: 255},
	}
}

// MaxSize is the largest Size accepted; Divoom displays go up to 256.
const MaxSize = 256

func (o Options) validate() error {
	var errs []error
	if o.Size < 1 || o.Size > MaxSize {
		errs = append(errs, fmt.Errorf("size %d is outside 1..%d", o.Size, MaxSize))
	}
	if o.Framing != Crop && o.Framing != Fit {
		errs = append(errs, fmt.Errorf("unknown framing %v", o.Framing))
	}
	if o.Colors < 0 || o.Colors == 1 || o.Colors > 256 {
		errs = append(errs, fmt.Errorf("colours %d: use 0 (all) or 2..256", o.Colors))
	}
	if o.Dither && o.Colors == 0 {
		errs = append(errs, errors.New("dithering needs a colour limit"))
	}
	if o.Background.A != 255 {
		errs = append(errs, errors.New("the background must be opaque"))
	}
	if o.MaxFrames < 0 {
		errs = append(errs, fmt.Errorf("max frames %d is negative", o.MaxFrames))
	}
	return errors.Join(errs...)
}

// ErrEmpty is returned for a source with no pixels.
var ErrEmpty = errors.New("the image has no pixels")

// Image converts one still image.
func Image(src image.Image, o Options) (*image.RGBA, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	out, err := resize(src, o)
	if err != nil {
		return nil, err
	}
	if o.Colors > 0 {
		pal := Palette(pixelsOf(out), o.Colors)
		out = remap(out, pal, o.Dither)
	}
	return out, nil
}

// resize frames src into an o.Size square on the background, averaging
// every source pixel that falls into a target pixel.
func resize(src image.Image, o Options) (*image.RGBA, error) {
	sb := src.Bounds()
	if sb.Empty() {
		return nil, ErrEmpty
	}
	n := o.Size
	dst := image.NewRGBA(image.Rect(0, 0, n, n))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(o.Background), image.Point{}, draw.Src)

	srcRect, dstRect := sb, dst.Bounds()
	w, h := sb.Dx(), sb.Dy()
	switch o.Framing {
	case Crop:
		side := min(w, h)
		x0, y0 := sb.Min.X+(w-side)/2, sb.Min.Y+(h-side)/2
		srcRect = image.Rect(x0, y0, x0+side, y0+side)
	case Fit:
		// The longer side spans the screen; the other keeps the ratio,
		// rounded, and at least one pixel.
		dw, dh := n, n
		if w > h {
			dh = max(1, (h*n+w/2)/w)
		} else if h > w {
			dw = max(1, (w*n+h/2)/h)
		}
		x0, y0 := (n-dw)/2, (n-dh)/2
		dstRect = image.Rect(x0, y0, x0+dw, y0+dh)
	}
	sample(dst, dstRect, src, srcRect, o.Background)
	return dst, nil
}

// sample fills dstRect of dst with srcRect of src. Each target pixel is
// the average of the source pixels under it (area average). When the
// source is smaller than the target, each target pixel takes the one
// source pixel under it, so small pixel art is enlarged with sharp
// edges. Transparent pixels are laid over bg first.
func sample(dst *image.RGBA, dstRect image.Rectangle, src image.Image, srcRect image.Rectangle, bg color.RGBA) {
	sw, sh := srcRect.Dx(), srcRect.Dy()
	dw, dh := dstRect.Dx(), dstRect.Dy()
	for ty := 0; ty < dh; ty++ {
		y0 := srcRect.Min.Y + ty*sh/dh
		y1 := max(srcRect.Min.Y+(ty+1)*sh/dh, y0+1)
		for tx := 0; tx < dw; tx++ {
			x0 := srcRect.Min.X + tx*sw/dw
			x1 := max(srcRect.Min.X+(tx+1)*sw/dw, x0+1)
			var r, g, b, count uint64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					c := over(src.At(x, y), bg)
					r, g, b = r+uint64(c.R), g+uint64(c.G), b+uint64(c.B)
					count++
				}
			}
			dst.SetRGBA(dstRect.Min.X+tx, dstRect.Min.Y+ty, color.RGBA{
				R: uint8((r + count/2) / count),
				G: uint8((g + count/2) / count),
				B: uint8((b + count/2) / count),
				A: 255,
			})
		}
	}
}

// over lays c on the opaque colour bg and returns the opaque result.
// color.Color.RGBA returns alpha-premultiplied 16-bit values, so the
// background only needs to be weighted by the transparency.
func over(c color.Color, bg color.RGBA) color.RGBA {
	r, g, b, a := c.RGBA()
	t := 0xffff - a
	mix := func(fg uint32, back uint8) uint8 {
		v := fg + uint32(back)*0x101*t/0xffff
		return uint8(v >> 8)
	}
	return color.RGBA{R: mix(r, bg.R), G: mix(g, bg.G), B: mix(b, bg.B), A: 255}
}

func pixelsOf(imgs ...*image.RGBA) []color.RGBA {
	var px []color.RGBA
	for _, img := range imgs {
		for i := 0; i+3 < len(img.Pix); i += 4 {
			px = append(px, color.RGBA{img.Pix[i], img.Pix[i+1], img.Pix[i+2], 255})
		}
	}
	return px
}

// remap draws img with only the colours of pal.
func remap(img *image.RGBA, pal color.Palette, dither bool) *image.RGBA {
	p := image.NewPaletted(img.Bounds(), pal)
	if dither {
		draw.FloydSteinberg.Draw(p, p.Bounds(), img, img.Bounds().Min)
	} else {
		draw.Draw(p, p.Bounds(), img, img.Bounds().Min, draw.Src)
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), p, p.Bounds().Min, draw.Src)
	return out
}

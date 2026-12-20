// Package imagefile reads pictures from disk and writes previews.
//
// Files are untrusted: a few bytes of header can claim a huge picture,
// so the size is checked from the header before anything is decoded.
package imagefile

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	_ "image/jpeg" // registers JPEG with image.Decode
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
)

// MaxFileSize is the largest file Load opens.
const MaxFileSize = 32 << 20

// ErrUnsupported is returned for files that are not PNG, JPEG or GIF.
var ErrUnsupported = errors.New("not a PNG, JPEG or GIF picture")

// Picture is a decoded file: a still image, or a GIF with its frames.
// GIFs are always returned as GIF, even with one frame, so their
// palette transparency is handled the same way.
type Picture struct {
	Still image.Image
	GIF   *gif.GIF
}

// Load reads the picture at path.
func Load(path string) (Picture, error) {
	f, err := os.Open(path)
	if err != nil {
		return Picture{}, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return Picture{}, err
	}
	if info.IsDir() {
		return Picture{}, fmt.Errorf("%s is a folder, not a picture", path)
	}
	if info.Size() > MaxFileSize {
		return Picture{}, fmt.Errorf("%s: %w (%d MB; the limit is %d MB)", path, converter.ErrTooLarge, info.Size()>>20, MaxFileSize>>20)
	}

	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		if errors.Is(err, image.ErrFormat) {
			return Picture{}, fmt.Errorf("%s: %w", path, ErrUnsupported)
		}
		return Picture{}, fmt.Errorf("%s: cannot read the picture: %w", path, err)
	}
	if err := checkHeader(cfg); err != nil {
		return Picture{}, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Picture{}, err
	}

	if format == "gif" {
		g, err := gif.DecodeAll(f)
		if err != nil {
			return Picture{}, fmt.Errorf("%s: cannot read the GIF: %w", path, err)
		}
		return Picture{GIF: g}, nil
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return Picture{}, fmt.Errorf("%s: cannot read the picture: %w", path, err)
	}
	return Picture{Still: img}, nil
}

func checkHeader(cfg image.Config) error {
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return converter.ErrEmpty
	}
	if cfg.Width > converter.MaxSourcePixels/cfg.Height {
		return fmt.Errorf("%w: %dx%d is over %d pixels", converter.ErrTooLarge, cfg.Width, cfg.Height, converter.MaxSourcePixels)
	}
	return nil
}

// SavePreview writes frames enlarged scale times with hard edges, so
// each Pixoo pixel is a visible square. A .gif path gets the whole
// animation; any other path gets a PNG of the first frame.
func SavePreview(path string, frames []*image.RGBA, delays []time.Duration, scale int) error {
	if len(frames) == 0 {
		return errors.New("nothing to preview")
	}
	if scale < 1 || scale > 32 {
		return fmt.Errorf("preview scale %d: use 1 to 32", scale)
	}
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	if strings.EqualFold(filepath.Ext(path), ".gif") {
		err = encodeGIF(out, frames, delays, scale)
	} else {
		err = png.Encode(out, enlarge(frames[0], scale))
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("writing the preview: %w", err)
	}
	return nil
}

func enlarge(src *image.RGBA, k int) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx()*k, b.Dy()*k))
	for y := range b.Dy() {
		for x := range b.Dx() {
			c := src.RGBAAt(b.Min.X+x, b.Min.Y+y)
			draw.Draw(dst, image.Rect(x*k, y*k, x*k+k, y*k+k), &image.Uniform{C: c}, image.Point{}, draw.Src)
		}
	}
	return dst
}

// encodeGIF writes an animated GIF. GIF frames hold at most 256
// colours, so each frame gets its own palette, picked from the small
// frame before it is enlarged.
func encodeGIF(w io.Writer, frames []*image.RGBA, delays []time.Duration, scale int) error {
	g := &gif.GIF{}
	for i, f := range frames {
		b := f.Bounds()
		px := make([]color.RGBA, 0, b.Dx()*b.Dy())
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := f.RGBAAt(x, y)
				c.A = 255
				px = append(px, c)
			}
		}
		big := enlarge(f, scale)
		pf := image.NewPaletted(big.Bounds(), converter.Palette(px, 256))
		draw.Draw(pf, pf.Rect, big, image.Point{}, draw.Src)
		g.Image = append(g.Image, pf)
		delay := 10 // hundredths of a second
		if i < len(delays) && delays[i] > 0 {
			delay = max(2, int(delays[i]/(10*time.Millisecond)))
		}
		g.Delay = append(g.Delay, delay)
	}
	return gif.EncodeAll(w, g)
}

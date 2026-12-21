// Package imagefile reads pictures from disk and writes previews.
//
// Files are untrusted: a few bytes of header can claim a huge picture,
// so the size is checked from the header before anything is decoded.
package imagefile

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	_ "image/jpeg" // registers JPEG with image.Decode
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
)

// MaxFileSize is the largest file Load opens.
const MaxFileSize = 32 << 20

// ErrUnsupported is returned for files that are not PNG, JPEG or GIF.
var ErrUnsupported = errors.New("not a PNG, JPEG or GIF picture")

// Load reads the picture at path. A GIF keeps at most maxFrames frames
// (all of them when maxFrames is 0). JPEGs are turned upright following
// their EXIF orientation.
func Load(path string, maxFrames int) (converter.Source, error) {
	data, err := readLimited(path)
	if err != nil {
		return converter.Source{}, err
	}
	return Decode(data, path, maxFrames)
}

// Decode reads a picture from its bytes, with the same checks as Load;
// path only names it in messages.
func Decode(data []byte, path string, maxFrames int) (converter.Source, error) {
	if len(data) > MaxFileSize {
		return converter.Source{}, fmt.Errorf("%s: %w (over %d MB)", path, converter.ErrTooLarge, MaxFileSize>>20)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		if errors.Is(err, image.ErrFormat) {
			return converter.Source{}, fmt.Errorf("%s: %w", path, ErrUnsupported)
		}
		return converter.Source{}, fmt.Errorf("%s: cannot read the picture: %w", path, err)
	}
	if err := checkHeader(cfg); err != nil {
		return converter.Source{}, fmt.Errorf("%s: %w", path, err)
	}

	if format == "gif" {
		return loadGIF(path, data, cfg, maxFrames)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return converter.Source{}, fmt.Errorf("%s: cannot read the picture: %w", path, err)
	}
	if format == "jpeg" {
		img = orient(img, jpegOrientation(data))
	}
	return converter.Source{Still: img}, nil
}

// Read returns a picture file's bytes, with the same size limit and
// messages as Load, without decoding them.
func Read(path string) ([]byte, error) {
	return readLimited(path)
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		// The same words on every system (Windows words it differently).
		return nil, fmt.Errorf("no file at %s (%w)", path, fs.ErrNotExist)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s is a folder, not a picture", path)
	}
	if info.Size() > MaxFileSize {
		return nil, fmt.Errorf("%s: %w (%d MB; the limit is %d MB)", path, converter.ErrTooLarge, info.Size()>>20, MaxFileSize>>20)
	}
	// Read one byte past the limit, in case the file grew since Stat.
	data, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileSize {
		return nil, fmt.Errorf("%s: %w (over %d MB)", path, converter.ErrTooLarge, MaxFileSize>>20)
	}
	return data, nil
}

func loadGIF(path string, data []byte, cfg image.Config, maxFrames int) (converter.Source, error) {
	limit := maxFrames
	if limit <= 0 {
		limit = -1 // never equal to a frame count: keep them all
	}
	cut, frames, more, err := gifPrefix(data, limit)
	if err != nil {
		return converter.Source{}, fmt.Errorf("%s: cannot read the GIF: %w", path, err)
	}
	if frames > converter.MaxAnimationWork/(cfg.Width*cfg.Height) {
		return converter.Source{}, fmt.Errorf("%s: %w: %d frames of %dx%d", path, converter.ErrTooLarge, frames, cfg.Width, cfg.Height)
	}
	g, err := gif.DecodeAll(bytes.NewReader(cut))
	if err != nil {
		return converter.Source{}, fmt.Errorf("%s: cannot read the GIF: %w", path, err)
	}
	return converter.Source{GIF: g, Truncated: more}, nil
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
	// Write next to the target and rename, so a failure never leaves a
	// half-written file or removes one that was already there.
	out, err := os.CreateTemp(filepath.Dir(path), ".magpie-preview-*")
	if err != nil {
		return fmt.Errorf("writing the preview: %w", err)
	}
	defer func() { _ = os.Remove(out.Name()) }() // no-op after the rename
	if strings.EqualFold(filepath.Ext(path), ".gif") {
		err = encodeGIF(out, frames, delays, scale)
	} else {
		err = png.Encode(out, enlarge(frames[0], scale))
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(out.Name(), path)
	}
	if err != nil {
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

// Files reads pictures from disk; it is the actions.Pictures adapter.
type Files struct{}

// Upload is a picture that arrived as bytes, such as over the local
// API. It never reads a file: whatever name it is asked for, it decodes
// its own bytes.
type Upload []byte

// Load decodes the uploaded bytes. Any problem with them is the
// sender's to fix, so it is reported as bad input.
func (u Upload) Load(_ string, maxFrames int) (converter.Source, error) {
	src, err := Decode(u, "the uploaded picture", maxFrames)
	if err != nil {
		return src, fmt.Errorf("%w: %w", actions.ErrBadInput, err)
	}
	return src, nil
}

// Load is the package's Load.
func (Files) Load(path string, maxFrames int) (converter.Source, error) {
	return Load(path, maxFrames)
}

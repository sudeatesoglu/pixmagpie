package imagefile

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
)

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func square(n int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return img
}

func TestLoadFormats(t *testing.T) {
	red := color.RGBA{200, 0, 0, 255}
	var pngBuf, jpgBuf, gifBuf bytes.Buffer
	if err := png.Encode(&pngBuf, square(8, red)); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpgBuf, square(8, red), nil); err != nil {
		t.Fatal(err)
	}
	pal := color.Palette{color.Black, red}
	g := &gif.GIF{Image: []*image.Paletted{image.NewPaletted(image.Rect(0, 0, 8, 8), pal), image.NewPaletted(image.Rect(0, 0, 8, 8), pal)}, Delay: []int{5, 5}}
	if err := gif.EncodeAll(&gifBuf, g); err != nil {
		t.Fatal(err)
	}

	p, err := Load(write(t, "a.png", pngBuf.Bytes()))
	if err != nil || p.Still == nil || p.GIF != nil {
		t.Fatalf("png: %+v, %v", p, err)
	}
	p, err = Load(write(t, "a.jpg", jpgBuf.Bytes()))
	if err != nil || p.Still == nil {
		t.Fatalf("jpeg: %+v, %v", p, err)
	}
	p, err = Load(write(t, "a.gif", gifBuf.Bytes()))
	if err != nil || p.GIF == nil || len(p.GIF.Image) != 2 {
		t.Fatalf("gif: %+v, %v", p, err)
	}
}

func TestLoadRefuses(t *testing.T) {
	// A PNG header that claims 65535x65535 pixels, with no pixel data.
	var hdr bytes.Buffer
	hdr.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], 65535)
	binary.BigEndian.PutUint32(ihdr[4:], 65535)
	ihdr[8], ihdr[9] = 8, 6 // 8-bit RGBA
	_ = binary.Write(&hdr, binary.BigEndian, uint32(len(ihdr)))
	chunk := append([]byte("IHDR"), ihdr...)
	hdr.Write(chunk)
	_ = binary.Write(&hdr, binary.BigEndian, crc32.ChecksumIEEE(chunk))

	dir := t.TempDir()
	tests := []struct {
		name string
		path string
		want error
		has  string
	}{
		{"huge header", write(t, "huge.png", hdr.Bytes()), converter.ErrTooLarge, ""},
		{"not a picture", write(t, "notes.txt", []byte("hello")), ErrUnsupported, ""},
		{"truncated", write(t, "cut.png", hdr.Bytes()[:10]), nil, "cannot read"},
		{"folder", dir, nil, "is a folder"},
		{"missing", filepath.Join(dir, "nope.png"), os.ErrNotExist, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tt.path)
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) || !strings.Contains(err.Error(), tt.has) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestLoadRefusesBigFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxFileSize + 1); err != nil { // sparse: takes no disk space
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := Load(p); !errors.Is(err, converter.ErrTooLarge) {
		t.Fatalf("error = %v", err)
	}
}

func TestSavePreview(t *testing.T) {
	dir := t.TempDir()
	a, b := square(4, color.RGBA{255, 0, 0, 255}), square(4, color.RGBA{0, 0, 255, 255})
	b.SetRGBA(0, 0, color.RGBA{0, 255, 0, 255})

	pngPath := filepath.Join(dir, "p.png")
	if err := SavePreview(pngPath, []*image.RGBA{b, a}, nil, 3); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(pngPath)
	img, err := png.Decode(f)
	_ = f.Close()
	if err != nil || img.Bounds().Dx() != 12 {
		t.Fatalf("png: %v, %v", img.Bounds(), err)
	}
	// Pixel (0,0) of the first frame fills a 3x3 block.
	for _, pt := range []image.Point{{0, 0}, {2, 2}} {
		if r, g, _, _ := img.At(pt.X, pt.Y).RGBA(); r != 0 || g != 0xffff {
			t.Errorf("pixel %v is not green", pt)
		}
	}
	if r, _, bl, _ := img.At(3, 3).RGBA(); r != 0 || bl != 0xffff {
		t.Errorf("pixel (3,3) is not blue")
	}

	gifPath := filepath.Join(dir, "p.GIF")
	if err := SavePreview(gifPath, []*image.RGBA{a, b}, []time.Duration{200 * time.Millisecond, 0}, 2); err != nil {
		t.Fatal(err)
	}
	f, _ = os.Open(gifPath)
	g, err := gif.DecodeAll(f)
	_ = f.Close()
	if err != nil || len(g.Image) != 2 || g.Image[0].Bounds().Dx() != 8 || g.Delay[0] != 20 || g.Delay[1] != 10 {
		t.Fatalf("gif: %d frames, delays %v, err %v", len(g.Image), g.Delay, err)
	}
	if r, _, _, _ := g.Image[0].At(7, 7).RGBA(); r != 0xffff {
		t.Errorf("gif frame 1 is not red")
	}

	if err := SavePreview(filepath.Join(dir, "x.png"), nil, nil, 8); err == nil {
		t.Error("no frames: want an error")
	}
	if err := SavePreview(filepath.Join(dir, "x.png"), []*image.RGBA{a}, nil, 0); err == nil {
		t.Error("scale 0: want an error")
	}
	if err := SavePreview(filepath.Join(dir, "no", "such", "x.png"), []*image.RGBA{a}, nil, 1); err == nil {
		t.Error("missing folder: want an error")
	}
}

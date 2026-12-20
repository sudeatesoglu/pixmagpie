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
	"slices"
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

	p, err := Load(write(t, "a.png", pngBuf.Bytes()), 0)
	if err != nil || p.Still == nil || p.GIF != nil {
		t.Fatalf("png: %+v, %v", p, err)
	}
	p, err = Load(write(t, "a.jpg", jpgBuf.Bytes()), 0)
	if err != nil || p.Still == nil {
		t.Fatalf("jpeg: %+v, %v", p, err)
	}
	p, err = Load(write(t, "a.gif", gifBuf.Bytes()), 0)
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
			_, err := Load(tt.path, 0)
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
	if _, err := Load(p, 0); !errors.Is(err, converter.ErrTooLarge) {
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

func gifBytes(t *testing.T, frames int) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{}
	for i := range frames {
		f := image.NewPaletted(image.Rect(0, 0, 8, 8), pal)
		f.SetColorIndex(i%8, 0, 1)
		g.Image = append(g.Image, f)
		g.Delay = append(g.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLoadKeepsOnlyTheFramesAskedFor(t *testing.T) {
	path := write(t, "five.gif", gifBytes(t, 5))
	p, err := Load(path, 3)
	if err != nil || len(p.GIF.Image) != 3 || !p.Truncated {
		t.Fatalf("frames %d, truncated %v, err %v", len(p.GIF.Image), p.Truncated, err)
	}
	// The kept frames are the first ones, decoded correctly.
	if p.GIF.Image[2].ColorIndexAt(2, 0) != 1 {
		t.Fatal("frame 3 is not the third frame")
	}
	p, err = Load(path, 5)
	if err != nil || len(p.GIF.Image) != 5 || p.Truncated {
		t.Fatalf("exact: frames %d, truncated %v, err %v", len(p.GIF.Image), p.Truncated, err)
	}
}

// A small file can claim many huge frames; it is refused before any
// frame is decoded.
func TestLoadRefusesHugeAnimations(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("GIF89a")
	_ = binary.Write(&b, binary.LittleEndian, [2]uint16{4096, 4096})
	b.Write([]byte{0, 0, 0}) // no global colour table
	for range 20 {
		b.WriteByte(0x2C)
		_ = binary.Write(&b, binary.LittleEndian, [4]uint16{0, 0, 4096, 4096})
		b.Write([]byte{0, 2, 1, 0x4C, 0}) // flags, LZW size, one tiny data block, end
	}
	b.WriteByte(0x3B)
	_, err := Load(write(t, "bomb.gif", b.Bytes()), 60)
	if !errors.Is(err, converter.ErrTooLarge) || !strings.Contains(err.Error(), "20 frames") {
		t.Fatalf("error = %v", err)
	}
}

func TestGIFPrefixBroken(t *testing.T) {
	good := gifBytes(t, 2)
	for _, data := range [][]byte{nil, []byte("GIF89a"), good[:len(good)-5], append(slices.Clone(good[:len(good)-1]), 0x99)} {
		if _, _, _, err := gifPrefix(data, 60); err == nil {
			t.Errorf("gifPrefix(%d bytes) gave no error", len(data))
		}
	}
}

func TestOrient(t *testing.T) {
	// 3 wide, 2 tall, every pixel different: A B C / D E F.
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for i := range 6 {
		src.SetRGBA(i%3, i/3, color.RGBA{uint8('A' + i), 0, 0, 255})
	}
	rows := func(img image.Image) string {
		var sb strings.Builder
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			if y > 0 {
				sb.WriteByte('/')
			}
			for x := b.Min.X; x < b.Max.X; x++ {
				r, _, _, _ := img.At(x, y).RGBA()
				sb.WriteByte(byte(r >> 8))
			}
		}
		return sb.String()
	}
	want := map[int]string{
		1: "ABC/DEF", 2: "CBA/FED", 3: "FED/CBA", 4: "DEF/ABC",
		5: "AD/BE/CF", 6: "DA/EB/FC", 7: "FC/EB/DA", 8: "CF/BE/AD",
	}
	for o, w := range want {
		if got := rows(orient(src, o)); got != w {
			t.Errorf("orientation %d: %s, want %s", o, got, w)
		}
	}
}

// exifJPEG returns a JPEG of img with an EXIF orientation tag.
func exifJPEG(t *testing.T, img image.Image, o uint16, order binary.ByteOrder) []byte {
	t.Helper()
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	var tiff bytes.Buffer
	if order == binary.LittleEndian {
		tiff.WriteString("II")
	} else {
		tiff.WriteString("MM")
	}
	_ = binary.Write(&tiff, order, uint16(42))
	_ = binary.Write(&tiff, order, uint32(8))
	_ = binary.Write(&tiff, order, uint16(1))      // one entry
	_ = binary.Write(&tiff, order, uint16(0x0112)) // Orientation
	_ = binary.Write(&tiff, order, uint16(3))      // SHORT
	_ = binary.Write(&tiff, order, uint32(1))
	_ = binary.Write(&tiff, order, o)
	_ = binary.Write(&tiff, order, uint16(0))
	_ = binary.Write(&tiff, order, uint32(0)) // no next IFD
	seg := append([]byte("Exif\x00\x00"), tiff.Bytes()...)

	var out bytes.Buffer
	out.Write(plain.Bytes()[:2]) // SOI
	out.Write([]byte{0xFF, 0xE1})
	_ = binary.Write(&out, binary.BigEndian, uint16(len(seg)+2))
	out.Write(seg)
	out.Write(plain.Bytes()[2:])
	return out.Bytes()
}

func TestLoadTurnsPhotosUpright(t *testing.T) {
	// Stored sideways: 16 wide, 8 tall, left half red, right half blue.
	img := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for y := range 8 {
		for x := range 16 {
			c := color.RGBA{220, 0, 0, 255}
			if x >= 8 {
				c = color.RGBA{0, 0, 220, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		data := exifJPEG(t, img, 6, order)
		if got := jpegOrientation(data); got != 6 {
			t.Fatalf("%v: orientation %d", order, got)
		}
		p, err := Load(write(t, "photo.jpg", data), 0)
		if err != nil {
			t.Fatal(err)
		}
		b := p.Still.Bounds()
		r, _, bl, _ := p.Still.At(4, 2).RGBA()
		if b.Dx() != 8 || b.Dy() != 16 || r < bl {
			t.Fatalf("%v: %v, top is not red", order, b)
		}
	}
	if got := jpegOrientation([]byte("not a jpeg")); got != 1 {
		t.Fatalf("not a jpeg: %d", got)
	}
}

// A failed write leaves what was there and no temporary files.
func TestSavePreviewFailureLeavesNoMess(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "taken.png")
	if err := os.MkdirAll(filepath.Join(target, "inside"), 0o700); err != nil { // renaming onto a full folder fails
		t.Fatal(err)
	}
	if err := SavePreview(target, []*image.RGBA{square(2, color.RGBA{A: 255})}, nil, 1); err == nil {
		t.Fatal("want an error")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "taken.png" || !entries[0].IsDir() {
		t.Fatalf("left behind: %v", entries)
	}
}

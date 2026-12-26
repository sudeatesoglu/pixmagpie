package divoomfile

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"runtime"
	"testing"
	"time"
)

// colourFor makes the k-th colour of a test palette: different for every
// k below 256, and never black, so "black" means "not drawn".
func colourFor(k int) color.RGBA {
	return color.RGBA{R: uint8(k), G: uint8(255 - k), B: uint8(k*7%251 + 1), A: 0xFF}
}

// drawFrame draws a frame of 64x64 that uses exactly n colours (n <= 4096),
// with a pattern that changes with seed.
func drawFrame(n, seed int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			k := (y*size + x + seed*5) % n
			img.SetRGBA(x, y, colourFor(k))
		}
	}
	return img
}

// encode is the test-side encoder: the same layout the package doc
// describes, written the other way round. paletteN is the number of
// palette entries to write (0 means 256), which may be bigger than the
// colours the frame uses.
func encode(frames []*image.RGBA, speedMs int, paletteN int) []byte {
	out := []byte{ContainerID, byte(len(frames)), byte(speedMs >> 8), byte(speedMs), 4, 4}
	for _, img := range frames {
		n := paletteN
		colours := n
		if n == 0 {
			colours = 256
		}
		// The palette is the colours of colourFor 0..colours-1.
		index := map[color.RGBA]int{}
		for k := 0; k < colours; k++ {
			if _, dup := index[colourFor(k)]; !dup {
				index[colourFor(k)] = k
			}
		}
		bits := bitsFor(colours)
		f := []byte{0xAA, 0, 0, 0, 0, frameFlag, byte(n), 0}
		for k := 0; k < colours; k++ {
			c := colourFor(k)
			f = append(f, c.R, c.G, c.B)
		}
		packed := make([]byte, (pixels*bits+7)/8)
		for i := 0; i < pixels; i++ {
			t, in := i/tileCells, i%tileCells
			x := (t%4)*tile + in%tile
			y := (t/4)*tile + in/tile
			k := index[img.RGBAAt(x, y)]
			for b := 0; b < bits; b++ {
				if k>>b&1 == 1 {
					bit := i*bits + b
					packed[bit/8] |= 1 << (bit % 8)
				}
			}
		}
		f = append(f, packed...)
		out = binary.BigEndian.AppendUint32(out, uint32(len(f)))
		out = append(out, f...)
	}
	return out
}

func sameImage(a, b *image.RGBA) bool {
	return a.Rect == b.Rect && bytes.Equal(a.Pix, b.Pix)
}

func TestRoundTrip(t *testing.T) {
	frames := []*image.RGBA{drawFrame(5, 0), drawFrame(12, 1), drawFrame(2, 2)}
	got, err := Decode(encode(frames, 300, 16))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Images) != 3 || len(got.Delays) != 3 {
		t.Fatalf("%d images, %d delays", len(got.Images), len(got.Delays))
	}
	for i := range frames {
		if !sameImage(got.Images[i], frames[i]) {
			t.Errorf("frame %d differs", i)
		}
		if got.Delays[i] != 300*time.Millisecond {
			t.Errorf("delay %d = %v", i, got.Delays[i])
		}
	}
	if got.Truncated {
		t.Error("Truncated set")
	}
}

func TestPaletteSizeZeroMeansTwoHundredFiftySix(t *testing.T) {
	frame := drawFrame(256, 3) // uses every one of the 256 colours
	got, err := Decode(encode([]*image.RGBA{frame}, 100, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !sameImage(got.Images[0], frame) {
		t.Fatal("the 256-colour frame differs")
	}
}

func TestEveryIndexWidth(t *testing.T) {
	// A palette of n colours takes ceil(log2 n) bits: 1 colour none,
	// 2 one bit, ... 129..256 eight.
	for _, c := range []struct{ colours, bits int }{
		{1, 0}, {2, 1}, {3, 2}, {4, 2}, {5, 3}, {8, 3}, {9, 4}, {16, 4}, {17, 5},
		{32, 5}, {33, 6}, {64, 6}, {65, 7}, {128, 7}, {129, 8}, {255, 8},
	} {
		t.Run(fmt.Sprintf("%dcolours", c.colours), func(t *testing.T) {
			if got := bitsFor(c.colours); got != c.bits {
				t.Fatalf("bitsFor(%d) = %d, want %d", c.colours, got, c.bits)
			}
			frame := drawFrame(c.colours, 1)
			got, err := Decode(encode([]*image.RGBA{frame, frame}, 80, c.colours))
			if err != nil {
				t.Fatal(err)
			}
			if !sameImage(got.Images[0], frame) || !sameImage(got.Images[1], frame) {
				t.Fatal("the frame differs")
			}
		})
	}
}

// rawFile builds a one-frame file by hand, so the layout is tested
// without the encoder: a palette of colours and the 4096 pixel indexes
// as given by set (a pixel that is not set has index 0).
func rawFile(colours [][3]byte, bits int, set map[int]int) []byte {
	f := []byte{0, 0, 0, 0, 0, frameFlag, byte(len(colours)), 0}
	for _, c := range colours {
		f = append(f, c[:]...)
	}
	packed := make([]byte, (pixels*bits+7)/8)
	for i, k := range set {
		for b := 0; b < bits; b++ {
			if k>>b&1 == 1 {
				bit := i*bits + b
				packed[bit/8] |= 1 << (bit % 8)
			}
		}
	}
	f = append(f, packed...)
	out := []byte{ContainerID, 1, 0, 100, 4, 4}
	out = binary.BigEndian.AppendUint32(out, uint32(len(f)))
	return append(out, f...)
}

func TestTileLayout(t *testing.T) {
	// Pixel number i of the file is in tile i/256 (tiles go left to
	// right, then down) and at (i%256)%16, (i%256)/16 inside it.
	red, blue := [3]byte{255, 0, 0}, [3]byte{0, 0, 255}
	file := rawFile([][3]byte{red, blue}, 1, map[int]int{
		0:    1, // the first pixel of the first tile
		15:   1, // the right end of the first row of tile 0
		16:   1, // the second row of tile 0
		256:  1, // the first pixel of tile 1: x=16, y=0
		1024: 1, // the first pixel of tile 4: x=0, y=16
		4095: 1, // the last pixel of the last tile: x=63, y=63
	})
	got, err := Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	img := got.Images[0]
	isBlue := map[image.Point]bool{{0, 0}: true, {15, 0}: true, {0, 1}: true, {16, 0}: true, {0, 16}: true, {63, 63}: true}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			want := color.RGBA{255, 0, 0, 255}
			if isBlue[image.Pt(x, y)] {
				want = color.RGBA{0, 0, 255, 255}
			}
			if img.RGBAAt(x, y) != want {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, img.RGBAAt(x, y), want)
			}
		}
	}
}

func TestIndexBitsAreLowestFirstAndMayCrossABytes(t *testing.T) {
	// Seven colours take three bits. The first four pixels have indexes
	// 5, 3, 6 and 4, written by hand: bits 0-2 hold the first, 3-5 the
	// second, 6-8 the third (its top bit is in the next byte), 9-11 the
	// fourth.
	//   byte 0 = 5 | 3<<3 | (6&3)<<6 = 0x9D
	//   byte 1 = 6>>2 | 4<<1          = 0x09
	var colours [][3]byte
	for k := 0; k < 7; k++ {
		colours = append(colours, [3]byte{byte(10 * (k + 1)), 0, 0})
	}
	f := []byte{0, 0, 0, 0, 0, frameFlag, 7, 0}
	for _, c := range colours {
		f = append(f, c[:]...)
	}
	idx := make([]byte, (pixels*3+7)/8) // index 0 everywhere else
	idx[0], idx[1] = 0x9D, 0x09
	f = append(f, idx...)
	file := []byte{ContainerID, 1, 0, 0, 4, 4}
	file = binary.BigEndian.AppendUint32(file, uint32(len(f)))
	file = append(file, f...)
	got, err := Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	for x, want := range []byte{60, 40, 70, 50, 10} { // colours 5, 3, 6, 4, 0
		if c := got.Images[0].RGBAAt(x, 0); c.R != want {
			t.Fatalf("pixel %d has red %d, want %d", x, c.R, want)
		}
	}
}

func TestAOneColourFrameHasNoIndexBytes(t *testing.T) {
	// 11 bytes: 8 of header and 3 of colour. Nothing after the palette.
	f := []byte{0xAA, 0, 0, 0, 0, frameFlag, 1, 0, 10, 20, 30}
	file := []byte{ContainerID, 1, 0, 0, 4, 4}
	file = binary.BigEndian.AppendUint32(file, uint32(len(f)))
	file = append(file, f...)
	got, err := Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []image.Point{{0, 0}, {63, 63}, {17, 40}} {
		if c := got.Images[0].RGBAAt(p.X, p.Y); c != (color.RGBA{10, 20, 30, 255}) {
			t.Fatalf("%v = %v", p, c)
		}
	}
}

func TestAnIndexPastThePaletteDrawsBlack(t *testing.T) {
	// Three colours take two bits, so index 3 does not exist.
	file := rawFile([][3]byte{{1, 1, 1}, {2, 2, 2}, {3, 3, 3}}, 2, map[int]int{5: 3})
	got, err := Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	if c := got.Images[0].RGBAAt(5, 0); c != (color.RGBA{0, 0, 0, 255}) {
		t.Fatalf("got %v", c)
	}
}

func TestTheSpeedField(t *testing.T) {
	frames := []*image.RGBA{drawFrame(3, 0), drawFrame(3, 1)}
	file := encode(frames, 0x0102, 4) // 258 ms: high byte first
	if file[2] != 0x01 || file[3] != 0x02 {
		t.Fatalf("encoder wrote %x %x", file[2], file[3])
	}
	got, err := Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	if got.Delays[0] != 258*time.Millisecond || got.Delays[1] != 258*time.Millisecond {
		t.Fatalf("delays %v", got.Delays)
	}
	// A picture with one frame is a still: delay 0, as converter.Frames says.
	still, err := Decode(encode(frames[:1], 500, 4))
	if err != nil || still.Delays[0] != 0 {
		t.Fatalf("still: %v, %v", still.Delays, err)
	}
}

func TestOtherContainersAreNamedAndRefused(t *testing.T) {
	for _, id := range []byte{0x00, 0x08, 0x09, 0x11, 0x12, 0xFF} {
		_, err := Decode([]byte{id, 1, 2, 3, 4, 5, 6, 7})
		if !errors.Is(err, ErrUnsupportedFormat) {
			t.Errorf("0x%02X: %v", id, err)
			continue
		}
		if want := fmt.Sprintf("0x%02X", id); !bytes.Contains([]byte(err.Error()), []byte(want)) {
			t.Errorf("0x%02X: the error does not name the id: %v", id, err)
		}
	}
}

func TestOnlySixtyFourBySixtyFour(t *testing.T) {
	file := encode([]*image.RGBA{drawFrame(2, 0)}, 100, 2)
	file[4], file[5] = 8, 8 // 128x128
	if _, err := Decode(file); !errors.Is(err, ErrUnsupportedSize) {
		t.Fatalf("got %v", err)
	}
}

func TestATruncatedFileIsAnErrorAtEveryLength(t *testing.T) {
	file := encode([]*image.RGBA{drawFrame(7, 0), drawFrame(30, 1)}, 100, 30)
	if _, err := Decode(file); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < len(file); n++ {
		if _, err := Decode(file[:n]); err == nil {
			t.Fatalf("a file cut at %d of %d bytes decoded", n, len(file))
		}
	}
}

func TestBounds(t *testing.T) {
	good := encode([]*image.RGBA{drawFrame(4, 0)}, 100, 4)

	t.Run("empty", func(t *testing.T) {
		if _, err := Decode(nil); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	})
	t.Run("no frames", func(t *testing.T) {
		f := append([]byte(nil), good...)
		f[1] = 0
		if _, err := Decode(f); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	})
	t.Run("more frames than bytes", func(t *testing.T) {
		f := append([]byte(nil), good...)
		f[1] = 255
		if _, err := Decode(f); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	})
	t.Run("a frame size bigger than the file", func(t *testing.T) {
		f := append([]byte(nil), good...)
		binary.BigEndian.PutUint32(f[headerLen:], 0xFFFFFFFF)
		if _, err := Decode(f); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	})
	t.Run("a file over the limit", func(t *testing.T) {
		if _, err := Decode(make([]byte, MaxFileSize+1)); !errors.Is(err, ErrTooLarge) {
			t.Fatal(err)
		}
	})
	t.Run("a frame that is not a palette frame", func(t *testing.T) {
		f := append([]byte(nil), good...)
		f[headerLen+4+5] = 0x0D
		if _, err := Decode(f); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	})
	t.Run("frames that claim a big palette cost nothing", func(t *testing.T) {
		// Each frame is 8 bytes of header that says 256 colours, then
		// nothing: no image may be made before the palette is known to
		// be there.
		f := []byte{ContainerID, 255, 0, 10, 4, 4}
		for i := 0; i < 255; i++ {
			f = binary.BigEndian.AppendUint32(f, 8)
			f = append(f, 0, 0, 0, 0, 0, frameFlag, 0, 0)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Decode(f)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
		if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
			t.Fatalf("a hostile file made Decode allocate %d bytes", used)
		}
	})
	t.Run("claims cost nothing", func(t *testing.T) {
		// 255 frames of claimed size, with none of the bytes: no image
		// may be made for them.
		f := []byte{ContainerID, 255, 0, 10, 4, 4}
		for i := 0; i < 255; i++ {
			f = binary.BigEndian.AppendUint32(f, 60000)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Decode(f)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
		if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
			t.Fatalf("a hostile file made Decode allocate %d bytes", used)
		}
	})
}

func FuzzDecode(f *testing.F) {
	f.Add(encode([]*image.RGBA{drawFrame(2, 0)}, 100, 2))
	f.Add(encode([]*image.RGBA{drawFrame(9, 1), drawFrame(9, 2)}, 40, 9))
	f.Add(encode([]*image.RGBA{drawFrame(256, 0)}, 40, 0))
	f.Add([]byte{ContainerID, 1, 0, 0, 4, 4, 0, 0, 0, 11, 0xAA, 0, 0, 0, 0, frameFlag, 1, 0, 1, 2, 3})
	f.Add([]byte{0x11, 1, 2, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := Decode(data)
		if err != nil {
			return
		}
		// Whatever decoded is a well-formed set of frames.
		if len(got.Images) == 0 || len(got.Images) > 255 || len(got.Images) != len(got.Delays) {
			t.Fatalf("%d images, %d delays", len(got.Images), len(got.Delays))
		}
		for _, img := range got.Images {
			if img.Rect != image.Rect(0, 0, size, size) || len(img.Pix) != size*size*4 {
				t.Fatalf("bad image %v", img.Rect)
			}
		}
	})
}

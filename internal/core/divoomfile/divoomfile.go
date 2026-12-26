// Package divoomfile decodes the files the Divoom cloud serves for 64x64
// artworks (container id 0x1A) into frames magpie can show or save.
//
// The layout is known from the community's reverse-engineered notes,
// above all fabkury/servoom (FILE_FORMATS.md, Apache License 2.0), and
// from our own reading of a few files (spike S2). This package is
// written from those notes; it contains none of servoom's code.
//
// A file is:
//
//	byte  0      container id, 0x1A
//	byte  1      frame count
//	bytes 2-3    time each frame stays on screen in milliseconds (big endian)
//	byte  4      tile rows
//	byte  5      tile columns
//	then, per frame: a 4-byte big-endian size, then that many bytes.
//
// A frame is 16x16-pixel tiles, left to right and top to bottom, each
// tile row by row. Its bytes are:
//
//	bytes 0-4    not used by this decoder
//	byte  5      0x0C, the palette frame
//	byte  6      palette size N (0 means 256)
//	byte  7      not used by this decoder
//	bytes 8...   N colours of three bytes (red, green, blue)
//	then         one palette index per pixel, ceil(log2 N) bits each, packed
//	             starting from the lowest bit of each byte
//
// With one colour there are no index bits at all: the frame is that
// colour. Only 4x4 tiles (64x64 pixels) are decoded. Bytes after the
// last frame, and extra bytes after a frame's indexes, are ignored; a
// file that is cut short is an error.
//
// Nothing here reads a file or the network: Decode takes bytes.
package divoomfile

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
)

const (
	// ContainerID is the first byte of a 64x64 file.
	ContainerID = 0x1A

	// MaxFileSize is the biggest file Decode takes. The cloud's files
	// are far smaller; a bigger one is not one of them.
	MaxFileSize = 8 << 20

	size        = 64          // the picture is size x size pixels
	tile        = 16          // a tile is tile x tile pixels
	tilesAcross = size / tile // 4
	tileCells   = tile * tile // pixels in one tile
	pixels      = size * size // pixels in one frame
	frameFlag   = 0x0C        // byte 5 of a palette frame
	headerLen   = 6           // container id .. tile columns
	frameHead   = 8           // bytes before a frame's palette
)

var (
	// ErrUnsupportedFormat means the first byte is not a container this
	// package reads. The error names the id.
	ErrUnsupportedFormat = errors.New("not a Divoom 64x64 file")
	// ErrUnsupportedSize means the file is 0x1A but not 4x4 tiles.
	ErrUnsupportedSize = errors.New("only 64x64 artworks are supported")
	// ErrInvalid means the file claims to be 0x1A but is cut short or
	// does not hold together.
	ErrInvalid = errors.New("the Divoom file is damaged")
	// ErrTooLarge means the input is bigger than MaxFileSize.
	ErrTooLarge = errors.New("the Divoom file is too large")
)

// Decode reads a 0x1A file. The frames are 64x64, opaque, and all stay
// on screen for the file's speed; a picture with one frame has a delay
// of 0, like a still in converter.Frames.
//
// The result is converter.Frames, the type the rest of magpie already
// uses for pictures ready to send or save, so it needs no conversion.
// A palette index past the end of the palette draws black (LEDs off).
func Decode(data []byte) (converter.Frames, error) {
	if len(data) > MaxFileSize {
		return converter.Frames{}, fmt.Errorf("%w: %d bytes", ErrTooLarge, len(data))
	}
	if len(data) == 0 {
		return converter.Frames{}, fmt.Errorf("%w: empty", ErrInvalid)
	}
	if data[0] != ContainerID {
		return converter.Frames{}, fmt.Errorf("%w: container 0x%02X", ErrUnsupportedFormat, data[0])
	}
	if len(data) < headerLen {
		return converter.Frames{}, fmt.Errorf("%w: cut short in the header", ErrInvalid)
	}
	count := int(data[1])
	delay := time.Duration(binary.BigEndian.Uint16(data[2:4])) * time.Millisecond
	rows, cols := int(data[4]), int(data[5])
	if rows != tilesAcross || cols != tilesAcross {
		return converter.Frames{}, fmt.Errorf("%w: %dx%d pixels", ErrUnsupportedSize, cols*tile, rows*tile)
	}
	if count == 0 {
		return converter.Frames{}, fmt.Errorf("%w: no frames", ErrInvalid)
	}
	if count == 1 {
		delay = 0
	}

	out := converter.Frames{}
	body := data[headerLen:]
	for i := 0; i < count; i++ {
		if len(body) < 4 {
			return converter.Frames{}, fmt.Errorf("%w: cut short before frame %d", ErrInvalid, i+1)
		}
		n := binary.BigEndian.Uint32(body)
		body = body[4:]
		// Compared as uint64 so a huge claimed size cannot wrap around
		// on a 32-bit build.
		if uint64(n) > uint64(len(body)) {
			return converter.Frames{}, fmt.Errorf("%w: frame %d is cut short", ErrInvalid, i+1)
		}
		img, err := decodeFrame(body[:n])
		if err != nil {
			return converter.Frames{}, fmt.Errorf("frame %d: %w", i+1, err)
		}
		// The image is only made once its bytes are known to be there,
		// so a file that claims many frames costs nothing it cannot back.
		out.Images = append(out.Images, img)
		out.Delays = append(out.Delays, delay)
		body = body[n:]
	}
	return out, nil
}

// bitsFor is how many bits a palette index takes: ceil(log2 n).
func bitsFor(n int) int {
	b := 0
	for 1<<b < n {
		b++
	}
	return b
}

func decodeFrame(f []byte) (*image.RGBA, error) {
	if len(f) < frameHead {
		return nil, fmt.Errorf("%w: frame too short", ErrInvalid)
	}
	if f[5] != frameFlag {
		return nil, fmt.Errorf("%w: frame type 0x%02X", ErrInvalid, f[5])
	}
	colours := int(f[6])
	if colours == 0 {
		colours = 256
	}
	bits := bitsFor(colours)
	palette := f[frameHead:]
	if len(palette) < colours*3 {
		return nil, fmt.Errorf("%w: palette cut short", ErrInvalid)
	}
	idx := palette[colours*3:]
	if need := (pixels*bits + 7) / 8; len(idx) < need {
		return nil, fmt.Errorf("%w: pixels cut short", ErrInvalid)
	}

	img := image.NewRGBA(image.Rect(0, 0, size, size))
	mask := 1<<bits - 1
	for i := 0; i < pixels; i++ {
		p := 0
		if bits > 0 {
			bit := bits * i
			at := bit / 8
			v := int(idx[at])
			if at+1 < len(idx) { // an index may straddle two bytes
				v |= int(idx[at+1]) << 8
			}
			p = (v >> (bit % 8)) & mask
		}
		t, in := i/tileCells, i%tileCells
		x := (t%tilesAcross)*tile + in%tile
		y := (t/tilesAcross)*tile + in/tile
		o := img.PixOffset(x, y)
		img.Pix[o+3] = 0xFF
		if p < colours {
			copy(img.Pix[o:o+3], palette[p*3:p*3+3])
		}
	}
	return img, nil
}

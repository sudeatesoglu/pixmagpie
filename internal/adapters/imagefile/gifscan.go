package imagefile

import (
	"errors"
	"slices"
)

var errBadGIF = errors.New("the GIF's structure is broken")

// gifPrefix walks the block structure of a GIF without decoding any
// pixels. It returns the stream cut after maxFrames images (with a
// trailer added), how many frames are kept, and whether more followed.
//
// Go's GIF decoder turns every frame into a full image before we can
// look at it, and LZW packs a single-colour frame into a few bytes, so a
// small file can hold thousands of huge frames. Cutting the stream first
// means only the frames we use are ever decoded.
func gifPrefix(data []byte, maxFrames int) (out []byte, frames int, more bool, err error) {
	if len(data) < 13 || (string(data[:6]) != "GIF87a" && string(data[:6]) != "GIF89a") {
		return nil, 0, false, errBadGIF
	}
	pos := 13 + colorTableSize(data[10])
	for {
		if pos >= len(data) {
			return nil, 0, false, errBadGIF
		}
		switch data[pos] {
		case 0x21: // extension: introducer, label, sub-blocks
			if pos, err = skipSubBlocks(data, pos+2); err != nil {
				return nil, 0, false, err
			}
		case 0x2C: // image descriptor
			if frames == maxFrames {
				return withTrailer(data[:pos]), frames, true, nil
			}
			if pos+10 > len(data) {
				return nil, 0, false, errBadGIF
			}
			pos += 10 + colorTableSize(data[pos+9]) + 1 // + LZW minimum code size
			if pos, err = skipSubBlocks(data, pos); err != nil {
				return nil, 0, false, err
			}
			frames++
		case 0x3B: // trailer
			return data[:pos+1], frames, false, nil
		default:
			return nil, 0, false, errBadGIF
		}
	}
}

// colorTableSize is the byte length of the colour table that a packed
// flags byte announces (0 when there is none).
func colorTableSize(flags byte) int {
	if flags&0x80 == 0 {
		return 0
	}
	return 3 << ((flags & 7) + 1)
}

// skipSubBlocks moves past a chain of length-prefixed sub-blocks that
// ends with a zero length.
func skipSubBlocks(data []byte, pos int) (int, error) {
	for {
		if pos >= len(data) {
			return 0, errBadGIF
		}
		n := int(data[pos])
		pos++
		if n == 0 {
			return pos, nil
		}
		pos += n
	}
}

func withTrailer(b []byte) []byte {
	return append(slices.Clip(b), 0x3B)
}

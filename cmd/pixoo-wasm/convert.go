// Command pixoo-wasm is the picture converter of magpie for a web
// browser. Built for WebAssembly (make wasm), it sets one JavaScript
// function, pixooConvert, that turns the bytes of a PNG, JPEG or GIF
// into the 64x64 pixels magpie show sends to the Pixoo. It has no
// network, device or file access.
package main

import (
	"errors"
	"fmt"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
)

// OutputSize is the length of what convert returns: 64x64 pixels, four
// bytes (red, green, blue, alpha) each.
const OutputSize = converter.DefaultSize * converter.DefaultSize * 4

// convert turns the bytes of a PNG, JPEG or GIF into 64x64 RGBA bytes,
// row by row, the same way `magpie show` does with no flags: the middle
// square is kept, transparent parts become black, and the same size
// limits apply. A GIF gives its first frame. Every alpha byte is 255.
func convert(data []byte) ([]byte, error) {
	// The options show uses when none are given, cut to one frame.
	o, err := actions.ShowOptions(actions.Input{}, 1)
	if err != nil {
		return nil, err
	}
	src, err := imagefile.Decode(data, "the picture", o.MaxFrames)
	if err != nil {
		return nil, err
	}
	fr, err := converter.Convert(src, o)
	if err != nil {
		return nil, err
	}
	if len(fr.Images) == 0 {
		return nil, errors.New("the picture has no frames")
	}
	img := fr.Images[0]
	// The converter's image has no padding between rows, but do not
	// rely on that: copy row by row.
	out := make([]byte, 0, OutputSize)
	for y := 0; y < converter.DefaultSize; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+converter.DefaultSize*4]
		out = append(out, row...)
	}
	if len(out) != OutputSize {
		return nil, fmt.Errorf("unexpected result size %d", len(out))
	}
	return out, nil
}

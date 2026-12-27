//go:build js && wasm

package main

import (
	"errors"
	"fmt"
	"syscall/js"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
)

// main sets the global function pixooConvert(bytes: Uint8Array) and
// then blocks, so the page can keep calling it. On success it returns a
// Uint8Array of 64*64*4 RGBA bytes. A GIF gives its first frame.
//
// On bad input it returns a JavaScript Error object (check
// `result instanceof Error`). It cannot throw: a Go function called
// from JavaScript has no way to raise an exception, and a Go panic
// would end the whole Go program. A panic inside the converter is
// caught and returned as an Error too.
func main() {
	// js.FuncOf makes a Go function callable from JavaScript. Go keeps
	// the wrapper alive until Release is called; here it must live as
	// long as the page, so Release only runs if main ever returns.
	fn := js.FuncOf(pixooConvert)
	defer fn.Release()
	js.Global().Set("pixooConvert", fn)
	select {} // never returns: the Go program must stay alive
}

func pixooConvert(_ js.Value, args []js.Value) (result any) {
	defer func() {
		if r := recover(); r != nil {
			result = jsError(fmt.Errorf("the converter failed: %v", r))
		}
	}()
	if len(args) != 1 || args[0].Type() != js.TypeObject || !args[0].InstanceOf(js.Global().Get("Uint8Array")) {
		return jsError(errors.New("give pixooConvert one Uint8Array with the picture's bytes"))
	}
	// Check the length before allocating: the decoder's size limit
	// would come too late for a huge array.
	n := args[0].Get("length").Int()
	if n > imagefile.MaxFileSize {
		return jsError(fmt.Errorf("the picture is too large (over %d MB)", imagefile.MaxFileSize>>20))
	}
	in := make([]byte, n)
	js.CopyBytesToGo(in, args[0])
	out, err := convert(in)
	if err != nil {
		return jsError(err)
	}
	res := js.Global().Get("Uint8Array").New(len(out))
	js.CopyBytesToJS(res, out)
	return res
}

// jsError is err as a JavaScript Error object.
func jsError(err error) js.Value {
	return js.Global().Get("Error").New(err.Error())
}

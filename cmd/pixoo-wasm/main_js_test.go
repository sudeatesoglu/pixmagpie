//go:build js && wasm

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"syscall/js"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
)

// These tests run the glue inside a WebAssembly runtime (node):
//
//	GOOS=js GOARCH=wasm go test ./cmd/pixoo-wasm
//
// CI does not run them; the native tests cover convert.
func bytesToJS(b []byte) js.Value {
	a := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(a, b)
	return a
}

func TestGlueReturnsPixels(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	img.Set(0, 0, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	got := pixooConvert(js.Undefined(), []js.Value{bytesToJS(buf.Bytes())})
	v, ok := got.(js.Value)
	if !ok || !v.InstanceOf(js.Global().Get("Uint8Array")) || v.Get("length").Int() != OutputSize {
		t.Fatalf("result %v", got)
	}
}

func TestGlueReturnsAnErrorForBadInput(t *testing.T) {
	for name, args := range map[string][]js.Value{
		"garbage":  {bytesToJS([]byte("not a picture"))},
		"no args":  nil,
		"a string": {js.ValueOf("text")},
		"two args": {bytesToJS(nil), bytesToJS(nil)},
		"empty":    {bytesToJS(nil)},
	} {
		v, ok := pixooConvert(js.Undefined(), args).(js.Value)
		if !ok || !v.InstanceOf(js.Global().Get("Error")) || strings.TrimSpace(v.Get("message").String()) == "" {
			t.Errorf("%s: result %v", name, v)
		}
	}
}

// A huge array is refused before Go allocates a copy of it.
func TestGlueRefusesAHugeArrayBeforeCopyingIt(t *testing.T) {
	huge := js.Global().Get("Uint8Array").New(imagefile.MaxFileSize + 1)
	v, ok := pixooConvert(js.Undefined(), []js.Value{huge}).(js.Value)
	if !ok || !v.InstanceOf(js.Global().Get("Error")) || !strings.Contains(v.Get("message").String(), "too large") {
		t.Fatalf("result %v", v)
	}
}

package main

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
)

// drawn is a picture made here, never anyone's art: a gradient, wider than tall, so the crop matters.
func drawn(w, h int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.NRGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 90, A: 255})
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestConvertGivesSixtyFourSquareOpaquePixels(t *testing.T) {
	out, err := convert(encodePNG(t, drawn(200, 120)))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != OutputSize || OutputSize != 16384 {
		t.Fatalf("got %d bytes, want 16384", len(out))
	}
	for i := 3; i < len(out); i += 4 {
		if out[i] != 255 {
			t.Fatalf("pixel %d has alpha %d", i/4, out[i])
		}
	}
}

// Transparent parts become black: the LEDs stay off.
func TestConvertMakesTransparencyBlack(t *testing.T) {
	out, err := convert(encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 64, 64)))) // all transparent
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(out); i += 4 {
		if out[i] != 0 || out[i+1] != 0 || out[i+2] != 0 || out[i+3] != 255 {
			t.Fatalf("pixel %d is %v", i/4, out[i:i+4])
		}
	}
}

// It must be exactly what magpie show makes with no flags.
func TestConvertMatchesWhatShowDoes(t *testing.T) {
	data := encodePNG(t, drawn(200, 120))
	o, err := actions.ShowOptions(actions.Input{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	src, err := imagefile.Decode(data, "x", o.MaxFrames)
	if err != nil {
		t.Fatal(err)
	}
	fr, err := converter.Convert(src, o)
	if err != nil {
		t.Fatal(err)
	}
	want := fr.Images[0]
	got, err := convert(data)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Pix) {
		t.Fatal("convert differs from the converter's own result")
	}
	if o.Framing != converter.Crop || o.Colors != 0 || o.Dither {
		t.Fatalf("show's defaults changed: %+v", o)
	}
}

func TestConvertRejectsBadInput(t *testing.T) {
	for name, in := range map[string][]byte{
		"garbage":   []byte("this is not a picture"),
		"empty":     nil,
		"truncated": encodePNG(t, drawn(50, 50))[:40],
	} {
		if out, err := convert(in); err == nil || out != nil {
			t.Errorf("%s: got %d bytes, %v", name, len(out), err)
		}
	}
}

func TestConvertRejectsOversizeInput(t *testing.T) {
	// Over the file size limit, rejected before decoding.
	big := make([]byte, imagefile.MaxFileSize+1)
	if _, err := convert(big); !errors.Is(err, converter.ErrTooLarge) {
		t.Fatalf("a file over the limit: %v", err)
	}
	// A tiny file whose header claims a huge picture: rejected from the
	// header, without allocating it.
	var buf bytes.Buffer
	buf.Write([]byte("\x89PNG\r\n\x1a\n"))
	hdr := []byte{0, 0, 0, 13, 'I', 'H', 'D', 'R', 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 8, 6, 0, 0, 0, 0, 0, 0, 0}
	buf.Write(hdr)
	if _, err := convert(buf.Bytes()); err == nil {
		t.Fatal("a header claiming a huge picture was accepted")
	}
}

package cli

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

func writePNG(t *testing.T, w, h int, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "pic.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeGIF(t *testing.T, frames int, delay int) string {
	t.Helper()
	pal := color.Palette{color.Black, color.RGBA{255, 0, 0, 255}}
	g := &gif.GIF{}
	for i := range frames {
		f := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
		f.SetColorIndex(i%16, 0, 1)
		g.Image = append(g.Image, f)
		g.Delay = append(g.Delay, delay)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "anim.gif")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestShowStill(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	code, out, errOut := w.run("show", writePNG(t, 200, 100, color.RGBA{10, 20, 30, 255}))
	if code != exitcode.OK || errOut != "" || !strings.Contains(out, "Shown on the Pixoo.") || strings.Contains(out, "loading screen") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if len(w.fake.Shown) != 1 {
		t.Fatalf("shown %d times", len(w.fake.Shown))
	}
	a := w.fake.Shown[0]
	if len(a.Frames) != 1 || a.Frames[0].Bounds().Dx() != 64 || a.Frames[0].RGBAAt(5, 5) != (color.RGBA{10, 20, 30, 255}) {
		t.Fatalf("frames %d, size %v", len(a.Frames), a.Frames[0].Bounds())
	}
}

func TestShowAnimation(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	code, out, errOut := w.run("show", writeGIF(t, 4, 25))
	if code != exitcode.OK || errOut != "" {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if !strings.Contains(out, "Sending 4 frames; the Pixoo shows a loading screen for about 6 seconds.") {
		t.Fatalf("output %q", out)
	}
	a := w.fake.Shown[0]
	if len(a.Frames) != 4 || a.Speed != 250*time.Millisecond {
		t.Fatalf("%d frames at %v", len(a.Frames), a.Speed)
	}
}

func TestShowCutsLongAnimations(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	code, _, errOut := w.run("show", writeGIF(t, 70, 5))
	if code != exitcode.OK || !strings.Contains(errOut, "only the first 60 frames") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if n := len(w.fake.Shown[0].Frames); n != 60 {
		t.Fatalf("%d frames", n)
	}
}

func TestShowOptions(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	pic := writePNG(t, 128, 32, color.RGBA{200, 200, 200, 255})
	if code, _, errOut := w.run("show", pic, "--fit", "--background", "102030"); code != exitcode.OK {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	// Fit: bars above and below in the background colour.
	if got := w.fake.Shown[0].Frames[0].RGBAAt(32, 0); got != (color.RGBA{0x10, 0x20, 0x30, 255}) {
		t.Fatalf("bar pixel %v", got)
	}
}

func TestShowPreview(t *testing.T) {
	w := newWorld(t) // no saved device: previews do not need one
	dir := t.TempDir()
	still := filepath.Join(dir, "still.png")
	code, out, errOut := w.run("show", writePNG(t, 64, 64, color.RGBA{1, 2, 3, 255}), "--preview", still, "--preview-scale", "2")
	if code != exitcode.OK || !strings.Contains(out, "Wrote the picture to") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	f, err := os.Open(still)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(f)
	_ = f.Close()
	if err != nil || img.Bounds().Dx() != 128 {
		t.Fatalf("preview %v, %v", img.Bounds(), err)
	}

	anim := writeGIF(t, 3, 10)
	if _, out, _ := w.run("show", anim, "--preview", filepath.Join(dir, "a.png")); !strings.Contains(out, "the first of 3 frames (use a .gif name") {
		t.Fatalf("output %q", out)
	}
	if _, out, _ := w.run("show", anim, "--preview", filepath.Join(dir, "a.gif")); !strings.Contains(out, "Wrote 3 frames") {
		t.Fatalf("output %q", out)
	}
	if len(w.fake.Calls) != 0 {
		t.Fatalf("previews reached the device: %v", w.fake.Calls)
	}
}

func TestShowStopped(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	w.fake.Err = context.Canceled
	code, _, errOut := w.run("show", writePNG(t, 8, 8, color.RGBA{A: 255}))
	if code != exitcode.Failed || !strings.Contains(errOut, "stopped") || !strings.Contains(errOut, "magpie channel clock") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestShowBadInput(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	pic := writePNG(t, 8, 8, color.RGBA{A: 255})
	notPic := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(notPic, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		args []string
		code exitcode.Code
		want string
	}{
		{[]string{"show"}, exitcode.Usage, "give one picture file"},
		{[]string{"show", pic, "--colors", "1"}, exitcode.Usage, "use 0 (all) or 2..256"},
		{[]string{"show", pic, "--dither"}, exitcode.Usage, "dithering needs a colour limit"},
		{[]string{"show", pic, "--background", "blue"}, exitcode.Usage, "#rrggbb"},
		{[]string{"show", pic, "--preview", "x.png", "--preview-scale", "0"}, exitcode.Failed, "preview scale"},
		{[]string{"show", pic, "--preview", pic}, exitcode.Usage, "names the picture itself"},
		{[]string{"show", notPic}, exitcode.Failed, "not a PNG, JPEG or GIF"},
		{[]string{"show", filepath.Join(t.TempDir(), "missing.png")}, exitcode.Failed, "no such file"},
	}
	for _, tt := range tests {
		code, _, errOut := w.run(tt.args...)
		if code != tt.code || !strings.Contains(errOut, tt.want) {
			t.Errorf("%v: code %d, stderr %q", tt.args, code, errOut)
		}
	}
	if len(w.fake.Calls) != 0 {
		t.Fatalf("reached the device: %v", w.fake.Calls)
	}
}

func TestShowStopsBeforeConverting(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.context = ctx
	code, _, _ := w.run("show", writePNG(t, 8, 8, color.RGBA{A: 255}))
	if code != exitcode.Failed || len(w.fake.Calls) != 0 {
		t.Fatalf("code %d, calls %v", code, w.fake.Calls)
	}
}

func TestShowNeedsADevice(t *testing.T) {
	w := newWorld(t)
	code, _, errOut := w.run("show", writePNG(t, 8, 8, color.RGBA{A: 255}))
	if code != exitcode.Failed || !strings.Contains(errOut, "magpie device find") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestAverageDelay(t *testing.T) {
	if got := averageDelay([]time.Duration{0, 100 * time.Millisecond, 300 * time.Millisecond}); got != 200*time.Millisecond {
		t.Fatalf("got %v", got)
	}
	if got := averageDelay([]time.Duration{0}); got != 0 {
		t.Fatalf("got %v", got)
	}
}

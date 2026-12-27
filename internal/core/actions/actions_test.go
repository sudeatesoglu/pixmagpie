package actions

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"strings"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device/devicetest"
)

// pictures is a fake Pictures that returns src, or err.
type pictures struct {
	src   converter.Source
	err   error
	asked []string
}

func (p *pictures) Load(path string, _ int) (converter.Source, error) {
	p.asked = append(p.asked, path)
	return p.src, p.err
}

func solid(n int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return img
}

func newEnv(t *testing.T) (Env, *devicetest.Fake, *pictures) {
	t.Helper()
	fake := &devicetest.Fake{State: device.Status{Channel: device.Cloud, Brightness: 40}}
	pics := &pictures{src: converter.Source{Still: solid(16, color.RGBA{200, 10, 10, 255})}}
	return Env{Device: fake, Pictures: pics, MaxFrames: 60, FrameUploadTime: 1500 * time.Millisecond}, fake, pics
}

func builtin(t *testing.T) *Registry {
	t.Helper()
	r, err := NewRegistry(Builtin()...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestNewRegistryRefusesBadActions(t *testing.T) {
	run := func(context.Context, Env, Input) (Result, error) { return Result{}, nil }
	tests := []struct {
		name string
		as   []Action
	}{
		{"empty name", []Action{{Run: run}}},
		{"upper case", []Action{{Name: "Show", Run: run}}},
		{"space", []Action{{Name: "show it", Run: run}}},
		{"slash", []Action{{Name: "a/b", Run: run}}},
		{"no Run", []Action{{Name: "show"}}},
		{"twice", []Action{{Name: "show", Run: run}, {Name: "show", Run: run}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewRegistry(tt.as...); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestListIsSorted(t *testing.T) {
	var names []string
	for _, a := range builtin(t).List() {
		names = append(names, a.Name)
		if a.Summary == "" {
			t.Errorf("%s has no summary", a.Name)
		}
	}
	if got := strings.Join(names, " "); got != "back brightness channel keep next now pin show status" {
		t.Fatalf("List = %s", got)
	}
	if _, ok := builtin(t).Get("show"); !ok {
		t.Fatal("Get(show) not found")
	}
}

func TestCheck(t *testing.T) {
	r := builtin(t)
	tests := []struct {
		name   string
		action string
		in     Input
		want   error
		has    []string
	}{
		{"unknown action", "dance", nil, ErrUnknown, []string{`"dance"`}},
		{"unknown param", "status", Input{"loud": "yes"}, ErrBadInput, []string{`does not take "loud"`}},
		{"missing file", "show", nil, ErrBadInput, []string{"show needs file"}},
		{"every problem at once", "show", Input{"x": "1", "y": "2"}, ErrBadInput, []string{"needs file", `"x"`, `"y"`}},
		{"brightness too high", "brightness", Input{"level": "101"}, ErrBadInput, []string{"0 to 100"}},
		{"brightness not a number", "brightness", Input{"level": "lots"}, ErrBadInput, []string{`"lots"`}},
		{"unknown channel", "channel", Input{"name": "radio"}, ErrBadInput, []string{"radio"}},
		{"bad colour", "show", Input{"file": "a.png", "background": "blue"}, ErrBadInput, []string{"#rrggbb"}},
		{"bad bool", "show", Input{"file": "a.png", "fit": "maybe"}, ErrBadInput, []string{"true or false"}},
		{"bad colour count", "show", Input{"file": "a.png", "colors": "1"}, ErrBadInput, []string{"2..256"}},
		{"dither without colours", "show", Input{"file": "a.png", "dither": "true"}, ErrBadInput, []string{"colour limit"}},
		{"good", "show", Input{"file": "a.png", "fit": "true", "colors": "16", "dither": "1", "background": "#102030"}, nil, nil},
		{"brightness with percent", "brightness", Input{"level": "60%"}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := r.Check(tt.action, tt.in)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("Check = %v", err)
				}
				return
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("Check = %v, want %v", err, tt.want)
			}
			for _, h := range tt.has {
				if !strings.Contains(err.Error(), h) {
					t.Errorf("error %q does not mention %q", err, h)
				}
			}
		})
	}
}

func TestRunRefusesBeforeTheDevice(t *testing.T) {
	env, fake, pics := newEnv(t)
	if _, err := builtin(t).Run(context.Background(), env, "show", Input{"file": "a.png", "colors": "1"}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("Run = %v", err)
	}
	if len(fake.Calls) != 0 || len(pics.asked) != 0 {
		t.Fatalf("bad input reached the device or the disk: %v %v", fake.Calls, pics.asked)
	}
}

func TestDeviceActions(t *testing.T) {
	tests := []struct {
		action string
		in     Input
		text   string
		values map[string]any
		calls  string
	}{
		{"status", nil, "answers:    yes\nchannel:    cloud\nbrightness: 40", map[string]any{"channel": "cloud", "brightness": 40}, "Status"},
		{"brightness", nil, "Brightness is 40.", map[string]any{"brightness": 40}, "Status"},
		{"brightness", Input{"level": "60%"}, "Brightness set to 60.", map[string]any{"brightness": 60}, "SetBrightness 60"},
		{"channel", nil, "Showing the cloud channel.", map[string]any{"channel": "cloud"}, "Status"},
		{"channel", Input{"name": "Clock"}, "Switched to the clock channel.", map[string]any{"channel": "clock"}, "SetChannel clock"},
	}
	for _, tt := range tests {
		t.Run(tt.action+" "+tt.calls, func(t *testing.T) {
			env, fake, _ := newEnv(t)
			res, err := builtin(t).Run(context.Background(), env, tt.action, tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != tt.text {
				t.Errorf("Text = %q, want %q", res.Text, tt.text)
			}
			for k, v := range tt.values {
				if res.Values[k] != v {
					t.Errorf("Values[%s] = %v, want %v", k, res.Values[k], v)
				}
			}
			if got := strings.Join(fake.Calls, "|"); got != tt.calls {
				t.Errorf("Calls = %s, want %s", got, tt.calls)
			}
		})
	}
}

func TestDeviceErrorsPassThrough(t *testing.T) {
	for _, name := range []string{"status", "brightness", "channel", "show"} {
		env, fake, _ := newEnv(t)
		fake.Err = device.ErrUnreachable
		in := Input{}
		if name == "show" {
			in["file"] = "a.png"
		}
		if _, err := builtin(t).Run(context.Background(), env, name, in); !errors.Is(err, device.ErrUnreachable) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestShowStill(t *testing.T) {
	env, fake, pics := newEnv(t)
	var infos []string
	env.Info = func(m string) { infos = append(infos, m) }
	res, err := builtin(t).Run(context.Background(), env, "show", Input{"file": "cat.png"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Shown on the Pixoo." || res.Values["frames"] != 1 || len(infos) != 0 {
		t.Fatalf("result %+v, info %v", res, infos)
	}
	if len(pics.asked) != 1 || pics.asked[0] != "cat.png" {
		t.Fatalf("loaded %v", pics.asked)
	}
	a := fake.Shown[0]
	if len(a.Frames) != 1 || a.Frames[0].Bounds().Dx() != 64 || a.Frames[0].RGBAAt(30, 30) != (color.RGBA{200, 10, 10, 255}) {
		t.Fatalf("shown %d frames", len(a.Frames))
	}
}

func TestShowAnimation(t *testing.T) {
	env, fake, pics := newEnv(t)
	pics.src = converter.Source{GIF: animation(4, 25), Truncated: true}
	var infos, warns []string
	env.Info = func(m string) { infos = append(infos, m) }
	env.Warn = func(m string) { warns = append(warns, m) }
	if _, err := builtin(t).Run(context.Background(), env, "show", Input{"file": "a.gif"}); err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || !strings.Contains(infos[0], "Sending 4 frames") || !strings.Contains(infos[0], "about 6 seconds") {
		t.Fatalf("info %v", infos)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "only the first 4 frames") {
		t.Fatalf("warn %v", warns)
	}
	if a := fake.Shown[0]; len(a.Frames) != 4 || a.Speed != 250*time.Millisecond {
		t.Fatalf("%d frames at %v", len(a.Frames), a.Speed)
	}
}

func TestShowStopped(t *testing.T) {
	env, fake, _ := newEnv(t)
	fake.Err = context.Canceled
	_, err := builtin(t).Run(context.Background(), env, "show", Input{"file": "a.png"})
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "magpie channel clock") {
		t.Fatalf("error = %v", err)
	}
}

func TestLoadFramesStopsWhenCancelled(t *testing.T) {
	env, _, _ := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LoadFrames(ctx, env, "a.png", converter.Defaults()); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}

func TestLoadFramesPassesFileErrors(t *testing.T) {
	env, _, pics := newEnv(t)
	boom := errors.New("no file at a.png")
	pics.err = boom
	if _, err := LoadFrames(context.Background(), env, "a.png", converter.Defaults()); !errors.Is(err, boom) {
		t.Fatalf("error = %v", err)
	}
}

// animation is a GIF of n frames, each delay hundredths of a second.
func animation(n, delay int) *gif.GIF {
	pal := color.Palette{color.Black, color.RGBA{255, 0, 0, 255}}
	g := &gif.GIF{}
	for i := range n {
		f := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
		f.SetColorIndex(i, 0, 1)
		g.Image = append(g.Image, f)
		g.Delay = append(g.Delay, delay)
	}
	return g
}

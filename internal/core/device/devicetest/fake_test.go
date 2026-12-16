package devicetest

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
)

func TestFake(t *testing.T) {
	ctx := context.Background()
	f := &Fake{State: device.Status{Channel: device.Cloud, Brightness: 50}}
	_ = f.SetBrightness(ctx, 80)
	_ = f.SetChannel(ctx, device.Clock)
	_ = f.PlayCloud(ctx, "id")
	_ = f.Show(ctx, device.Animation{Frames: []*image.RGBA{image.NewRGBA(image.Rect(0, 0, 64, 64))}})
	st, err := f.Status(ctx)
	if err != nil || st != (device.Status{Channel: device.Clock, Brightness: 80}) {
		t.Fatalf("Status = %+v, %v", st, err)
	}
	want := "SetBrightness 80|SetChannel clock|PlayCloud id|Show 1 frames|Status"
	if got := strings.Join(f.Calls, "|"); got != want {
		t.Fatalf("Calls = %s, want %s", got, want)
	}
	if len(f.Shown) != 1 {
		t.Fatalf("Shown = %d", len(f.Shown))
	}
}

func TestFakeErr(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	f := &Fake{Err: boom, State: device.Status{Brightness: 50}}
	calls := []error{
		f.SetBrightness(ctx, 80),
		f.SetChannel(ctx, device.Clock),
		f.PlayCloud(ctx, "id"),
		f.Show(ctx, device.Animation{}),
	}
	_, err := f.Status(ctx)
	calls = append(calls, err)
	for i, err := range calls {
		if !errors.Is(err, boom) {
			t.Errorf("call %d error = %v", i, err)
		}
	}
	if f.State.Brightness != 50 || len(f.Shown) != 0 {
		t.Fatalf("a failing call changed the fake: %+v, %d shown", f.State, len(f.Shown))
	}
}

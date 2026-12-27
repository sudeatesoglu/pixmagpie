// Package devicetest has an in-memory device.Device for tests of code
// that uses a device (commands, the service, actions), so those tests
// need neither a network nor a Pixoo.
package devicetest

import (
	"context"
	"fmt"
	"sync"

	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
)

// Fake remembers what it was told and answers from its fields.
// It is safe to use from several goroutines.
type Fake struct {
	mu sync.Mutex
	// State is what Status returns; the setters change it.
	State device.Status
	// Err, if set, is returned by every call, which changes nothing.
	Err error
	// Calls lists the calls in order, such as "SetBrightness 80".
	Calls []string
	// Shown holds every animation passed to Show.
	Shown []device.Animation
}

var _ device.Device = (*Fake)(nil)

func (f *Fake) record(call string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, call)
	return f.Err
}

func (f *Fake) Status(context.Context) (device.Status, error) {
	if err := f.record("Status"); err != nil {
		return device.Status{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.State, nil
}

func (f *Fake) SetBrightness(_ context.Context, percent int) error {
	if err := f.record(fmt.Sprintf("SetBrightness %d", percent)); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.State.Brightness = percent
	return nil
}

func (f *Fake) SetChannel(_ context.Context, c device.Channel) error {
	if err := f.record("SetChannel " + c.String()); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.State.Channel = c
	return nil
}

func (f *Fake) PlayCloud(_ context.Context, fileID string) error {
	return f.record("PlayCloud " + fileID)
}

func (f *Fake) Show(_ context.Context, a device.Animation) error {
	if err := f.record(fmt.Sprintf("Show %d frames", len(a.Frames))); err != nil {
		return err
	}
	f.mu.Lock()
	f.Shown = append(f.Shown, a)
	f.mu.Unlock()
	// Like the real adapter: report after each frame, outside the lock,
	// for every upload, even of one frame.
	if a.Progress != nil {
		for i := range a.Frames {
			a.Progress(i+1, len(a.Frames))
		}
	}
	return nil
}

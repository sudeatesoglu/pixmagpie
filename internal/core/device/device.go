// Package device says what pixmagpie can ask of a display, without
// knowing how. Adapters (internal/adapters/...) implement Device for a
// real device API; the rest of the program only uses this interface.
package device

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"
)

// Device is a Divoom display reached over the network.
//
// Methods may take seconds (sending frames takes about 1.5 s each on
// the Pixoo-64), so every call takes a context: cancelling it stops the
// work between requests.
type Device interface {
	// Status reads what the device shows and how bright it is.
	Status(ctx context.Context) (Status, error)
	// SetBrightness sets the screen brightness, 0 to 100.
	SetBrightness(ctx context.Context, percent int) error
	// SetChannel switches to one of the device's own screens.
	SetChannel(ctx context.Context, c Channel) error
	// PlayCloud makes the device download and play a Divoom cloud
	// artwork itself, by the FileId from a gallery listing.
	PlayCloud(ctx context.Context, fileID string) error
	// Show sends pictures made on the computer. The device shows a
	// loading screen until every frame has arrived, then loops them.
	// If ctx is cancelled part way, the device may stay on its loading
	// screen until something else is shown or a channel is selected.
	Show(ctx context.Context, a Animation) error
}

// Status is what Device.Status reads.
type Status struct {
	Channel    Channel
	Brightness int
	// ID is the identity the device reports, so a device found at a
	// new address can be told apart from another one. It is opaque and
	// only compared; it never goes into messages. Empty if unknown.
	ID string
}

// Channel is one of the device's own screens.
type Channel int

// The channels of the Pixoo-64, by the number the device uses.
const (
	Clock      Channel = 0
	Cloud      Channel = 1
	Visualizer Channel = 2
	Custom     Channel = 3
)

var channelNames = map[Channel]string{
	Clock: "clock", Cloud: "cloud", Visualizer: "visualizer", Custom: "custom",
}

func (c Channel) String() string {
	if n, ok := channelNames[c]; ok {
		return n
	}
	return fmt.Sprintf("channel %d", int(c))
}

// ParseChannel reads a channel name as String writes it.
func ParseChannel(s string) (Channel, error) {
	for c, n := range channelNames {
		if n == s {
			return c, nil
		}
	}
	return 0, fmt.Errorf("unknown channel %q (use clock, cloud, visualizer or custom)", s)
}

// Animation is a list of same-sized square frames shown in a loop.
type Animation struct {
	Frames []*image.RGBA
	// Speed is how long each frame stays; the Pixoo has one speed for
	// the whole animation.
	Speed time.Duration
	// Progress, if set, is called after each frame is sent. It runs
	// while the device is busy with the upload, so it must not call
	// the device itself (that call would wait for the upload to end).
	Progress func(sent, total int)
}

// ErrUnreachable means the device did not answer: wrong address, off,
// asleep or on another network.
var ErrUnreachable = errors.New("the device did not answer")

// Error is a refusal reported by the device itself.
type Error struct {
	Command string
	Code    int
	Message string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s: the device refused (code %d)", e.Command, e.Code)
	}
	return fmt.Sprintf("%s: the device refused (code %d): %s", e.Command, e.Code, e.Message)
}

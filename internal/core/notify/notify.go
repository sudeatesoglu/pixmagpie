// Package notify is the port for short notices to the person at the
// computer, such as "Brightness set to 40." after a hotkey. The adapter
// that shows them lives outside core; tests give a fake.
package notify

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/retry"
)

// Title is the title of every notice.
const Title = "magpie"

// MaxRunes is the longest body a notice keeps.
const MaxRunes = 120

// Message is one short notice.
type Message struct {
	Title string
	Body  string
}

// Notifier shows a Message. A failure is returned, never fatal: a
// missing notice must not stop an action.
type Notifier interface {
	Notify(ctx context.Context, m Message) error
}

// Nop is a Notifier that shows nothing: notifications are off, or this
// system has no adapter.
type Nop struct{}

// Notify does nothing.
func (Nop) Notify(context.Context, Message) error { return nil }

// Describe turns an action's error into a fixed sentence for a notice.
// It never repeats err's own text, which can hold an address or a path.
// It knows only core errors; the caller maps its own kinds first.
func Describe(err error) string {
	var gaveUp *retry.GaveUp
	var refused *device.Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &gaveUp) && errors.Is(err, device.ErrUnreachable):
		if gaveUp.Tries > 1 {
			return fmt.Sprintf("The Pixoo did not answer after %d tries.", gaveUp.Tries)
		}
		return "The Pixoo did not answer."
	case errors.Is(err, device.ErrUnreachable):
		return "The Pixoo did not answer."
	case errors.As(err, &refused):
		return "The Pixoo refused the command."
	case errors.Is(err, converter.ErrTooLarge), errors.Is(err, converter.ErrEmpty), errors.Is(err, converter.ErrNoFrames):
		return "That picture cannot be shown."
	case errors.Is(err, context.Canceled):
		return "Stopped before it finished."
	case errors.Is(err, context.DeadlineExceeded):
		return "It took too long."
	}
	return "Something went wrong; see the magpie log."
}

// ipv4 matches IPv4 addresses only. That is enough today: a failure is
// a fixed sentence, and the only free text is an action's own result
// (such as "Brightness set to 40."), which holds no address. If an
// action ever reports an IPv6 address or a host name, extend this.
var ipv4 = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`)

// Clean makes text safe and short for a notice: control characters and
// runs of spaces become one space, anything that looks like an IPv4
// address becomes "<address>", and it is cut to MaxRunes.
func Clean(s string) string {
	s = ipv4.ReplaceAllString(s, "<address>")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxRunes {
		s = string(r[:MaxRunes-1]) + "…"
	}
	return s
}

// BaseName is the last element of a file path written the Unix or the
// Windows way, so a notice can name a picture without its folders
// (which hold the user's name). Trailing separators are ignored.
func BaseName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		p = p[i+1:]
	}
	return p
}

// Dedup wraps a Notifier so the same Message is shown once within a
// window: a held key or a key mash would otherwise fire a storm.
type Dedup struct {
	inner  Notifier
	window time.Duration
	now    func() time.Time
	mu     sync.Mutex
	last   map[Message]time.Time
}

// NewDedup returns a Dedup. now is the clock; tests give their own.
func NewDedup(inner Notifier, window time.Duration, now func() time.Time) *Dedup {
	return &Dedup{inner: inner, window: window, now: now, last: map[Message]time.Time{}}
}

// Notify shows m unless the same one was shown within the window.
func (d *Dedup) Notify(ctx context.Context, m Message) error {
	d.mu.Lock()
	t := d.now()
	if at, ok := d.last[m]; ok && t.Sub(at) < d.window {
		d.mu.Unlock()
		return nil
	}
	d.last[m] = t
	for k, at := range d.last { // forget old ones, so the map stays small
		if t.Sub(at) >= d.window {
			delete(d.last, k)
		}
	}
	d.mu.Unlock()
	return d.inner.Notify(ctx, m)
}

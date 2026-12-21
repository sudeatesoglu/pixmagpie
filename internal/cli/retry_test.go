package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/pixoo"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device/devicetest"
	"github.com/sudeatesoglu/pixmagpie/internal/core/retry"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

// movedWorld has a Pixoo saved at 192.0.2.7 that no longer answers,
// and one that answers at 192.0.2.9.
func movedWorld(t *testing.T) (*world, deps, *devicetest.Fake) {
	w := newWorld(t)
	w.save("192.0.2.7")
	gone := &devicetest.Fake{Err: device.ErrUnreachable}
	moved := &devicetest.Fake{State: device.Status{Channel: device.Clock, Brightness: 74}}
	w.found = []pixoo.Found{found("192.0.2.9:9000")}
	d := w.deps()
	d.open = func(addr string, _ func(string)) (device.Device, error) {
		w.openedAt = append(w.openedAt, addr)
		if addr == "192.0.2.7" {
			return gone, nil
		}
		return moved, nil
	}
	return w, d, moved
}

func runDeps(w *world, d deps, args ...string) (exitcode.Code, string, string) {
	var o, e bytes.Buffer
	code := runWith(w.ctx(), args, Streams{Out: &o, Err: &e}, d)
	return code, o.String(), e.String()
}

func TestFollowsAMovedPixoo(t *testing.T) {
	w, d, moved := movedWorld(t)
	code, out, errOut := runDeps(w, d, "brightness", "60")
	if code != exitcode.OK || out != "Brightness set to 60.\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, want := range []string{"looking for it on the network", "Saved 192.0.2.9 in place of 192.0.2.7", "Trying again there."} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr does not say %q:\n%s", want, errOut)
		}
	}
	if w.saved() != "192.0.2.9" || moved.State.Brightness != 60 {
		t.Fatalf("saved %s, brightness %d", w.saved(), moved.State.Brightness)
	}
}

// slowGone answers nothing until the caller gives up, as a Pixoo that
// moved does: every try uses up time.
type slowGone struct{ devicetest.Fake }

func (g *slowGone) Status(ctx context.Context) (device.Status, error) {
	<-ctx.Done()
	return device.Status{}, device.ErrUnreachable
}

func TestTheRunAtTheNewAddressGetsItsOwnTime(t *testing.T) {
	old := commandTimeout
	commandTimeout = 50 * time.Millisecond
	t.Cleanup(func() { commandTimeout = old })

	w, d, _ := movedWorld(t)
	moved := &devicetest.Fake{State: device.Status{Channel: device.Clock, Brightness: 74}}
	d.open = func(addr string, _ func(string)) (device.Device, error) {
		if addr == "192.0.2.7" {
			return &slowGone{}, nil // uses up the whole timeout
		}
		return moved, nil
	}
	code, out, errOut := runDeps(w, d, "status")
	if code != exitcode.OK || !strings.Contains(out, "brightness: 74") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestNoSearchAfterCtrlC(t *testing.T) {
	w, d, _ := movedWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.context = ctx
	if code, _, _ := runDeps(w, d, "status"); code == exitcode.OK || w.asked != nil {
		t.Fatalf("code %d, searched %v", code, w.asked)
	}
}

func TestDoesNotLookWhenTheAddressWasGiven(t *testing.T) {
	w, d, _ := movedWorld(t)
	code, _, errOut := runDeps(w, d, "status", "--device", "192.0.2.7")
	if code != exitcode.Failed || !strings.Contains(errOut, "could not reach the Pixoo (--device address)") || w.asked != nil {
		t.Fatalf("code %d, stderr %q, searched %v", code, errOut, w.asked)
	}
	if w.saved() != "192.0.2.7" {
		t.Fatalf("saved %s", w.saved())
	}
}

func TestKeepsTheErrorWhenNoPixooMoved(t *testing.T) {
	for _, tc := range []struct {
		name  string
		found []pixoo.Found
		say   string
	}{
		{"none answers", nil, "Its address may have changed"},
		{"two answer", []pixoo.Found{found("192.0.2.9:9000"), found("192.0.2.1:9000")}, "More than one Pixoo answered"},
		{"same address", []pixoo.Found{found("192.0.2.7:9000")}, "could not reach"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, d, _ := movedWorld(t)
			w.found = tc.found
			code, _, errOut := runDeps(w, d, "status")
			if code != exitcode.Failed || !strings.Contains(errOut, tc.say) || w.saved() != "192.0.2.7" {
				t.Fatalf("code %d, saved %s, stderr %q", code, w.saved(), errOut)
			}
		})
	}
}

func TestRetryMessage(t *testing.T) {
	got := retryMessage(retry.Attempt{Number: 1, Of: 3, Err: device.ErrUnreachable, Wait: time.Second})
	if got != "The Pixoo did not answer; trying again (2 of 3)..." {
		t.Fatalf("got %q", got)
	}
	if got := retryMessage(retry.Attempt{Number: 2, Of: 3, Err: errors.New("HTTP 503")}); !strings.Contains(got, "had a problem") {
		t.Fatalf("got %q", got)
	}
}

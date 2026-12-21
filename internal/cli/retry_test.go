package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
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
	w.saveID("192.0.2.7", "42")
	gone := &devicetest.Fake{Err: device.ErrUnreachable}
	moved := &devicetest.Fake{State: device.Status{Channel: device.Clock, Brightness: 74}}
	w.found = []pixoo.Found{foundID("192.0.2.9:9000", "42")}
	d := w.deps()
	d.open = func(addr string, _ openOpts) (device.Device, error) {
		w.openedAt = append(w.openedAt, addr)
		if addr == "192.0.2.7" {
			return gone, nil
		}
		return moved, nil
	}
	return w, d, moved
}

func (w *world) saveID(addr, id string) {
	w.t.Helper()
	if err := config.Save(w.path, config.Config{Device: addr, DeviceID: id}); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) savedID() string {
	w.t.Helper()
	c, err := config.Load(w.path)
	if err != nil {
		w.t.Fatal(err)
	}
	return c.DeviceID
}

func foundID(addr, id string) pixoo.Found {
	f := found(addr)
	f.Status.ID = id
	return f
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
	return device.Status{}, ctx.Err() // as the real client does when time runs out
}

func TestTheRunAtTheNewAddressGetsItsOwnTime(t *testing.T) {
	old := commandTimeout
	commandTimeout = 50 * time.Millisecond
	t.Cleanup(func() { commandTimeout = old })

	w, d, _ := movedWorld(t)
	moved := &devicetest.Fake{State: device.Status{Channel: device.Clock, Brightness: 74}}
	d.open = func(addr string, _ openOpts) (device.Device, error) {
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
		{"another Pixoo", []pixoo.Found{foundID("192.0.2.9:9000", "77")}, "Other Pixoos answer, but not this one"},
		{"same address", []pixoo.Found{foundID("192.0.2.7:9000", "42")}, "could not reach"},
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

func TestPicksTheSamePixooAmongOthers(t *testing.T) {
	w, d, moved := movedWorld(t)
	w.found = []pixoo.Found{foundID("192.0.2.1:9000", "77"), foundID("192.0.2.9:9000", "42")}
	if code, _, errOut := runDeps(w, d, "brightness", "60"); code != exitcode.OK || moved.State.Brightness != 60 {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if w.saved() != "192.0.2.9" || w.savedID() != "42" {
		t.Fatalf("saved %s (%s)", w.saved(), w.savedID())
	}
}

func TestNoSwitchWithoutAKnownIdentity(t *testing.T) {
	w, d, _ := movedWorld(t)
	w.save("192.0.2.7") // saved by an older magpie: no identity
	code, _, errOut := runDeps(w, d, "status")
	if code != exitcode.Failed || !strings.Contains(errOut, "cannot tell whether it is the same one") || w.saved() != "192.0.2.7" {
		t.Fatalf("code %d, saved %s, stderr %q", code, w.saved(), errOut)
	}
}

func TestSavedAddressForms(t *testing.T) {
	for _, tc := range []struct {
		saved  string
		search bool
	}{
		{"192.0.2.7:9000", true}, // the same Pixoo, written with its port: nothing moved
		{"pixoo.local", false},   // a name follows the device by itself
	} {
		t.Run(tc.saved, func(t *testing.T) {
			w, d, _ := movedWorld(t)
			w.saveID(tc.saved, "42")
			w.found = []pixoo.Found{foundID("192.0.2.7:9000", "42")}
			d.open = func(string, openOpts) (device.Device, error) {
				return &devicetest.Fake{Err: device.ErrUnreachable}, nil
			}
			code, _, errOut := runDeps(w, d, "status")
			if code != exitcode.Failed || w.saved() != tc.saved || (w.asked != nil) != tc.search {
				t.Fatalf("code %d, saved %s, searched %v, stderr %q", code, w.saved(), w.asked != nil, errOut)
			}
		})
	}
}

func TestOwnTimeoutReadsAsNoAnswer(t *testing.T) {
	old := commandTimeout
	commandTimeout = 50 * time.Millisecond
	t.Cleanup(func() { commandTimeout = old })
	w, d, _ := movedWorld(t)
	w.found = nil
	d.open = func(string, openOpts) (device.Device, error) { return &slowGone{}, nil }
	code, _, errOut := runDeps(w, d, "status")
	if code != exitcode.Failed || !strings.Contains(errOut, "could not reach the Pixoo") || strings.Contains(errOut, "context deadline exceeded") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestDeviceSetKeepsTheIdentityOfTheSameAddress(t *testing.T) {
	for _, tc := range []struct {
		addr, wantID string
	}{
		{"192.0.2.7", "42"}, // the same Pixoo, off right now
		{"192.0.2.8", ""},   // somewhere else: the old identity does not belong there
	} {
		t.Run(tc.addr, func(t *testing.T) {
			w, d, _ := movedWorld(t)
			d.open = func(string, openOpts) (device.Device, error) {
				return &devicetest.Fake{Err: device.ErrUnreachable}, nil
			}
			if code, _, errOut := runDeps(w, d, "device", "set", tc.addr); code != exitcode.OK {
				t.Fatalf("code %d, stderr %q", code, errOut)
			}
			if w.saved() != tc.addr || w.savedID() != tc.wantID {
				t.Fatalf("saved %s (%q), want %s (%q)", w.saved(), w.savedID(), tc.addr, tc.wantID)
			}
		})
	}
}

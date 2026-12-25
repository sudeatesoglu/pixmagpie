package cli

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/notify"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
	"github.com/sudeatesoglu/pixmagpie/internal/service"
)

// fakeNotes stands in for the system's notices; tests never show real ones.
type fakeNotes struct {
	mu   sync.Mutex
	got  []notify.Message
	fail error
}

func (f *fakeNotes) Notify(_ context.Context, m notify.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.got = append(f.got, m)
	return nil
}

func (f *fakeNotes) bodies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.got {
		out = append(out, m.Body)
	}
	return out
}

// What viaService returns for each way magpie serve can fail: the
// mapping to a notice depends on it.
func TestViaServiceKeepsTheKindOfEachFailure(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	startServe(t, w)
	run := func(action string, in actions.Input) error {
		_, handled, err := viaService(context.Background(), Streams{Out: os.Stderr, Err: &lockedBuffer{}}, w.deps(), action, in, runOpts{})
		if !handled {
			t.Fatal("the service did not take it")
		}
		return err
	}
	kindOf := func(err error) service.Kind {
		var ce *Error
		if !errors.As(err, &ce) {
			t.Fatalf("not a cli.Error: %T %v", err, err)
		}
		return ce.Kind
	}

	if err := run("brightness", actions.Input{"level": "400"}); kindOf(err) != service.KindBadInput {
		t.Errorf("bad input: %v", err)
	}
	w.fake.Err = &device.Error{Command: "Channel/SetBrightness", Code: 1}
	if err := run("brightness", actions.Input{"level": "40"}); kindOf(err) != service.KindRefused {
		t.Errorf("refused: %v", err)
	}
	w.fake.Err = device.ErrUnreachable
	if err := run("brightness", actions.Input{"level": "40"}); kindOf(err) != service.KindUnreachable {
		t.Errorf("unreachable: %v", err)
	}
}

func TestFailureTextNeverRepeatsTheError(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{&Error{Kind: service.KindUnreachable, Message: "dial tcp 192.0.2.7:80: no route"}, "The Pixoo did not answer."},
		{&Error{Kind: service.KindRefused, Message: "Channel/X: refused 192.0.2.7"}, "The Pixoo refused the command."},
		{&Error{Kind: service.KindBadInput, Code: exitcode.Usage}, noticeBadInput},
		{&Error{Kind: service.KindUnknown, Code: exitcode.Usage}, noticeBadInput},
		{&Error{Setup: true, Message: "no Pixoo yet"}, noticeSetup},
		{&Error{Kind: service.KindSetup}, noticeSetup},
		{service.ErrBusy, noticeBusy},
		{&Error{Kind: service.KindFailed, Message: "boom at 192.0.2.7"}, "Something went wrong; see the magpie log."},
		{errors.New("dial tcp 192.0.2.7: refused"), "Something went wrong; see the magpie log."},
		{device.ErrUnreachable, "The Pixoo did not answer."},
	}
	for _, tc := range tests {
		got := failureText(tc.err)
		if got != tc.want || strings.Contains(got, "192.0.2.7") {
			t.Errorf("failureText(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestShownTextNamesOnlyTheFile(t *testing.T) {
	h := config.Hotkey{Action: "show", Input: map[string]string{"file": "/Users/me/Pictures/cat.png"}}
	got := shownText(h, actions.Result{Text: "Shown on the Pixoo."})
	if got != "Shown on the Pixoo: cat.png." {
		t.Errorf("got %q", got)
	}
	if got := shownText(config.Hotkey{Action: "brightness"}, actions.Result{Text: "Brightness set to 40."}); got != "Brightness set to 40." {
		t.Errorf("got %q", got)
	}
}

func TestHotkeyPressNotifies(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	w.save("192.0.2.7")
	_, log, stop := startServe(t, w)
	defer stop()
	w.run("hotkey", "set", "brightness", "ctrl+alt+b", "level=40")
	waitFor(t, "the hotkey", func() bool { return len(w.keys.registered()) == 1 })

	w.keys.press(t, "ctrl+alt+b")
	waitFor(t, "the notice", func() bool { return len(w.notes.bodies()) == 1 })
	if got := w.notes.bodies()[0]; got != "Brightness set to 40." {
		t.Errorf("notice %q", got)
	}

	// A failure says what kind, not the error's own words.
	w.fake.Err = device.ErrUnreachable
	w.run("hotkey", "set", "brightness", "ctrl+alt+b", "level=50")
	waitFor(t, "the new hotkey", func() bool { return strings.Contains(log.String(), "level=50") })
	w.keys.press(t, "ctrl+alt+b")
	waitFor(t, "the failure notice", func() bool { return len(w.notes.bodies()) == 2 })
	if got := w.notes.bodies()[1]; got != "The Pixoo did not answer." {
		t.Errorf("notice %q", got)
	}
	for _, b := range w.notes.bodies() {
		if strings.Contains(b, "192.0.2.7") {
			t.Errorf("an address in a notice: %q", b)
		}
	}
}

func TestSwitchingNoticesOffAppliesAtOnce(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	w.save("192.0.2.7")
	_, log, stop := startServe(t, w)
	defer stop()
	w.run("hotkey", "set", "brightness", "ctrl+alt+b", "level=40")
	waitFor(t, "the hotkey", func() bool { return len(w.keys.registered()) == 1 })

	if code, out, _ := w.run("notifications", "off"); code != exitcode.OK || !strings.Contains(out, "off") {
		t.Fatal(code, out)
	}
	c, _ := config.Load(w.path)
	if c.NotificationsOn() || len(c.Hotkeys) != 1 {
		t.Fatalf("settings: %+v", c)
	}
	w.keys.press(t, "ctrl+alt+b")
	waitFor(t, "the action", func() bool { return strings.Count(log.String(), "Brightness set to 40.") >= 1 })
	if n := w.notes.bodies(); len(n) != 0 {
		t.Fatalf("notices while off: %q", n)
	}

	w.run("notifications", "on")
	w.keys.press(t, "ctrl+alt+b")
	waitFor(t, "the notice", func() bool { return len(w.notes.bodies()) == 1 })
}

func TestNotificationsTest(t *testing.T) {
	w := newWorld(t)
	code, out, _ := w.run("notifications", "test")
	if code != exitcode.OK || !strings.Contains(out, "Script Editor") || len(w.notes.bodies()) != 1 {
		t.Fatalf("code %d, stdout %q, notices %q", code, out, w.notes.bodies())
	}
	// It shows one even when they are off, and says they are.
	w.run("notifications", "off")
	if _, out, _ := w.run("notifications", "test"); !strings.Contains(out, "are off") || len(w.notes.bodies()) != 2 {
		t.Fatalf("stdout %q, notices %q", out, w.notes.bodies())
	}
	w.notes.fail = errors.New("exit status 1")
	if code, _, errOut := w.run("notifications", "test"); code != exitcode.Failed || !strings.Contains(errOut, "could not show a notice") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	w.os = "linux"
	if code, _, errOut := w.run("notifications", "test"); code != exitcode.Failed || !strings.Contains(errOut, "macOS only") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestNotificationsOnOffKeepOtherSettings(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	w.run("notifications", "off")
	c, err := config.Load(w.path)
	if err != nil || c.Device != "192.0.2.7" || c.NotificationsOn() {
		t.Fatalf("%+v %v", c, err)
	}
	raw, _ := os.ReadFile(w.path)
	if !strings.Contains(string(raw), `"notifications": false`) {
		t.Errorf("file: %s", raw)
	}
	w.run("notifications", "on")
	if c, _ := config.Load(w.path); !c.NotificationsOn() {
		t.Error("still off")
	}
}

func TestATakenHotkeyIsToldOnce(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	w.keys.taken = "ctrl+alt+x"
	c := config.Config{Device: "192.0.2.7", Hotkeys: []config.Hotkey{{Keys: "ctrl+alt+x", Action: "status"}}}
	if err := config.Save(w.path, c); err != nil {
		t.Fatal(err)
	}
	_, log, stop := startServe(t, w)
	defer stop()
	waitFor(t, "the notice", func() bool { return len(w.notes.bodies()) == 1 })
	if got := w.notes.bodies()[0]; got != "ctrl+alt+x is used by another app, so it does not work." {
		t.Errorf("notice %q", got)
	}
	// An unrelated change registers everything again; no second notice.
	c.Hotkeys = append(c.Hotkeys, config.Hotkey{Keys: "ctrl+alt+s", Action: "status"})
	if err := config.Save(w.path, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second hotkey", func() bool {
		return len(w.keys.registered()) == 1 && strings.Contains(log.String(), "hotkey ctrl+alt+s")
	})
	if n := w.notes.bodies(); len(n) != 1 {
		t.Fatalf("notices: %q", n)
	}
}

func TestNotifyResultLogsAFailedNotice(t *testing.T) {
	w := newWorld(t)
	w.notes.fail = errors.New("not allowed")
	var logged []string
	notifyResult(context.Background(), w.deps(), "hotkey ctrl+alt+b", actions.Result{Text: "ok"}, nil, func(s string) { logged = append(logged, s) })
	if len(logged) != 1 || !strings.Contains(logged[0], "no notice: not allowed") {
		t.Errorf("log %q", logged)
	}
}

func TestATakenHotkeyIsToldAgainWhenItComesBack(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	w.keys.taken = "ctrl+alt+x"
	taken := config.Hotkey{Keys: "ctrl+alt+x", Action: "status"}
	other := config.Hotkey{Keys: "ctrl+alt+s", Action: "status"}
	save := func(hks ...config.Hotkey) {
		t.Helper()
		if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: hks}); err != nil {
			t.Fatal(err)
		}
	}
	save(taken)
	_, _, stop := startServe(t, w)
	defer stop()
	waitFor(t, "the first notice", func() bool { return len(w.notes.bodies()) == 1 })

	save(other) // the taken one leaves the settings
	waitFor(t, "the other hotkey", func() bool { return len(w.keys.registered()) == 1 })
	save(other, taken) // and comes back
	waitFor(t, "the second notice", func() bool { return len(w.notes.bodies()) == 2 })
}

func TestASlowNoticeDoesNotHoldUpRegistration(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	w.keys.taken = "ctrl+alt+x"
	slow := &blockingNotes{release: make(chan struct{})}
	d := w.deps()
	d.notifier = slow
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: []config.Hotkey{
		{Keys: "ctrl+alt+x", Action: "status"}, {Keys: "ctrl+alt+s", Action: "status"},
	}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); watchHotkeys(ctx, d, func(string) {}, nil) }()
	// The notice is stuck, yet the second hotkey is registered.
	waitFor(t, "the second hotkey", func() bool { return len(w.keys.registered()) == 1 })
	close(slow.release)
	cancel()
	<-done
}

// blockingNotes waits until released, like an osascript that is slow.
type blockingNotes struct{ release chan struct{} }

func (b *blockingNotes) Notify(ctx context.Context, _ notify.Message) error {
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	return nil
}

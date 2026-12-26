package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/hotkey"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

// fakeKeys stands in for the system's hotkeys; tests never register
// real ones.
type fakeKeys struct {
	mu          sync.Mutex
	held        map[string]func()
	taken       string // a combination "another app" holds
	unsupported bool
	failWith    error // a plain error, as the system adapter may return
}

func (f *fakeKeys) register(c hotkey.Combo, fn func()) (func() error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unsupported {
		return nil, hotkey.ErrUnsupported
	}
	if f.failWith != nil {
		return nil, f.failWith
	}
	if c.String() == f.taken {
		return nil, hotkey.ErrTaken
	}
	if _, ok := f.held[c.String()]; ok {
		return nil, hotkey.ErrTaken
	}
	f.held[c.String()] = fn
	return func() error {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.held, c.String())
		return nil
	}, nil
}

// release is another app letting go of the combination it held.
func (f *fakeKeys) release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.taken = ""
}

func (f *fakeKeys) press(t *testing.T, keys string) {
	t.Helper()
	f.mu.Lock()
	fn := f.held[keys]
	f.mu.Unlock()
	if fn == nil {
		t.Fatalf("%s is not registered", keys)
	}
	fn()
}

func (f *fakeKeys) registered() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.held {
		out = append(out, k)
	}
	return out
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func fastPoll(t *testing.T) {
	old := hotkeyPoll
	hotkeyPoll = 20 * time.Millisecond
	t.Cleanup(func() { hotkeyPoll = old })
}

func fastRetry(t *testing.T) {
	old := hotkeyRetry
	hotkeyRetry = 20 * time.Millisecond
	t.Cleanup(func() { hotkeyRetry = old })
}

func TestHotkeySetListRemove(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	if code, out, errOut := w.run("hotkey", "set", "brightness", "Option+Ctrl+B", "level=40"); code != exitcode.OK || !strings.Contains(out, "ctrl+alt+b now runs brightness level=40") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, _, _ := w.run("hotkey", "set", "show", "ctrl+alt+c", "file=~/cat.png"); code != exitcode.OK {
		t.Fatal(code)
	}
	if _, out, _ := w.run("hotkey", "set", "brightness", "ctrl+alt+b", "level=10"); !strings.Contains(out, "instead of its old action") {
		t.Fatalf("replace: %q", out)
	}
	_, out, _ := w.run("hotkey", "list")
	// The fake home is /Users/me; Windows adds a drive letter and flips the slashes.
	wantPic, err := filepath.Abs(filepath.Join("/Users/me", "cat.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "ctrl+alt+b  brightness level=10") || !strings.Contains(out, "ctrl+alt+c  show file="+wantPic) {
		t.Fatalf("list: %q", out)
	}
	c, _ := config.Load(w.path)
	if c.Device != "192.0.2.7" || len(c.Hotkeys) != 2 {
		t.Fatalf("settings: %+v", c)
	}
	if code, out, _ := w.run("hotkey", "remove", "alt+ctrl+b"); code != exitcode.OK || !strings.Contains(out, "Removed ctrl+alt+b") {
		t.Fatalf("remove: %d %q", code, out)
	}
	if code, _, errOut := w.run("hotkey", "remove", "ctrl+alt+b"); code != exitcode.Failed || !strings.Contains(errOut, "no hotkey") {
		t.Fatalf("remove again: %d %q", code, errOut)
	}
}

func TestHotkeySetRefuses(t *testing.T) {
	w := newWorld(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"brightness"}, "give an action and keys"},
		{[]string{"brightness", "b", "level=4"}, "add a modifier"},
		{[]string{"dance", "ctrl+alt+d"}, "no action"},
		{[]string{"brightness", "ctrl+alt+b", "level=400"}, "0 to 100"},
		{[]string{"brightness", "ctrl+alt+b", "level"}, "name=value"},
	} {
		code, _, errOut := w.run(append([]string{"hotkey", "set"}, tc.args...)...)
		if code != exitcode.Usage || !strings.Contains(errOut, tc.want) {
			t.Errorf("%v: code %d, stderr %q", tc.args, code, errOut)
		}
	}
}

func TestServeRunsHotkeys(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	_, log, stop := startServe(t, w)
	defer stop()

	// Saved while the service runs: it picks the hotkey up.
	if code, _, errOut := w.run("hotkey", "set", "brightness", "ctrl+alt+b", "level=40"); code != exitcode.OK || strings.Contains(errOut, "while magpie serve runs") {
		t.Fatalf("set: %d %q", code, errOut)
	}
	waitFor(t, "the hotkey", func() bool { return len(w.keys.registered()) == 1 })
	w.keys.press(t, "ctrl+alt+b")
	waitFor(t, "the action", func() bool { return strings.Contains(log.String(), "hotkey ctrl+alt+b: Brightness set to 40.") })
	if w.fake.State.Brightness != 40 {
		t.Fatalf("brightness %d", w.fake.State.Brightness)
	}
	// The press went through the API, like any client.
	if !strings.Contains(log.String(), "brightness: done") {
		t.Fatalf("log %q", log.String())
	}

	w.run("hotkey", "remove", "ctrl+alt+b")
	waitFor(t, "the hotkey to go", func() bool { return len(w.keys.registered()) == 0 })
}

func TestServeReportsHotkeyProblems(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	w.keys.taken = "shift+cmd+space" // as Combo.String writes it
	_, log, stop := startServe(t, w)
	defer stop()
	c, _ := config.Load(w.path)
	c.Hotkeys = []config.Hotkey{
		{Keys: "cmd+shift+space", Action: "status"},
		{Keys: "hyper+x", Action: "status"},
		{Keys: "ctrl+alt+x", Action: "dance"},
		{Keys: "ctrl+alt+s", Action: "status"},
	}
	if err := config.Save(w.path, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the good hotkey", func() bool { return len(w.keys.registered()) == 1 })
	for _, want := range []string{"another app already uses", "not a modifier", "dance", "hotkey ctrl+alt+s: status"} {
		waitFor(t, want, func() bool { return strings.Contains(log.String(), want) })
	}
}

func TestServeSaysHotkeysAreUnsupported(t *testing.T) {
	w := newWorld(t)
	w.keys.unsupported = true
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: []config.Hotkey{{Keys: "ctrl+alt+s", Action: "status"}}}); err != nil {
		t.Fatal(err)
	}
	_, log, stop := startServe(t, w)
	defer stop()
	waitFor(t, "the note", func() bool { return strings.Contains(log.String(), "none active") })
}

func TestServeKeepsHotkeysWhenSettingsBreak(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: []config.Hotkey{{Keys: "ctrl+alt+s", Action: "status"}}}); err != nil {
		t.Fatal(err)
	}
	_, log, stop := startServe(t, w)
	defer stop()
	waitFor(t, "the hotkey", func() bool { return len(w.keys.registered()) == 1 })

	if err := os.WriteFile(w.path, []byte(`{"hotkeys": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the warning", func() bool { return strings.Contains(log.String(), "not valid JSON") })
	time.Sleep(200 * time.Millisecond) // many polls
	if n := strings.Count(log.String(), "not valid JSON"); n != 1 {
		t.Fatalf("warned %d times, want once", n)
	}
	if len(w.keys.registered()) != 1 {
		t.Fatalf("hotkeys dropped: %v", w.keys.registered())
	}
}

func TestServeLogsPlainHotkeyErrors(t *testing.T) {
	w := newWorld(t)
	w.keys.failWith = errors.New("macOS refused the hotkey (error 7)")
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: []config.Hotkey{{Keys: "ctrl+alt+x", Action: "status"}}}); err != nil {
		t.Fatal(err)
	}
	_, log, stop := startServe(t, w)
	defer stop()
	want := "hotkey ctrl+alt+x: macOS refused the hotkey (error 7)"
	waitFor(t, "the error", func() bool { return strings.Contains(log.String(), want) })
	if strings.Contains(log.String(), "<nil>") {
		t.Fatalf("log %q", log.String())
	}
}

// slowDevice holds SetBrightness until release is closed.
type slowDevice struct {
	device.Device
	started chan struct{}
	release chan struct{}
}

func (d *slowDevice) SetBrightness(ctx context.Context, n int) error {
	d.started <- struct{}{}
	<-d.release
	return d.Device.SetBrightness(ctx, n)
}

func TestHotkeyPressWhileRunningIsIgnored(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	slow := &slowDevice{started: make(chan struct{}, 10), release: make(chan struct{})}
	w.wrap = func(d device.Device) device.Device { slow.Device = d; return slow }
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: []config.Hotkey{
		{Keys: "ctrl+alt+b", Action: "brightness", Input: map[string]string{"level": "40"}}}}); err != nil {
		t.Fatal(err)
	}
	_, log, stop := startServe(t, w)
	defer stop()
	waitFor(t, "the hotkey", func() bool { return len(w.keys.registered()) == 1 })
	w.keys.press(t, "ctrl+alt+b")
	<-slow.started
	w.keys.press(t, "ctrl+alt+b") // while the first still runs
	w.keys.press(t, "ctrl+alt+b")
	if n := strings.Count(log.String(), "busy, press ignored"); n != 2 {
		t.Fatalf("ignored %d presses, want 2; log %q", n, log.String())
	}
	close(slow.release)
	waitFor(t, "the action", func() bool { return strings.Contains(log.String(), "Brightness set to 40.") })
	waitFor(t, "free again", func() bool {
		w.keys.press(t, "ctrl+alt+b")
		return strings.Count(log.String(), "Brightness set to 40.") == 2
	})
}

func TestServeSkipsSameKeysAndRelativePictures(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: []config.Hotkey{
		{Keys: "ctrl+alt+s", Action: "status"},
		{Keys: "Alt+Control+S", Action: "status"},
		{Keys: "ctrl+alt+p", Action: "show", Input: map[string]string{"file": "~/cat.png"}},
	}}); err != nil {
		t.Fatal(err)
	}
	_, log, stop := startServe(t, w)
	defer stop()
	for _, want := range []string{"same keys as Alt+Control+S"[:0] + "same keys as ctrl+alt+s", "not a full path"} {
		waitFor(t, want, func() bool { return strings.Contains(log.String(), want) })
	}
	if strings.Contains(log.String(), "another app") {
		t.Fatalf("log %q", log.String())
	}
	if got := w.keys.registered(); len(got) != 1 || got[0] != "ctrl+alt+s" {
		t.Fatalf("registered %v", got)
	}
}

func TestServeUsesOnlyTheFirstHotkeys(t *testing.T) {
	fastPoll(t)
	w := newWorld(t)
	var hks []config.Hotkey
	mods := []string{"ctrl+alt+", "ctrl+cmd+", "alt+cmd+"}
	for i := range maxHotkeys + 3 {
		hks = append(hks, config.Hotkey{Keys: mods[i/26] + string(rune('a'+i%26)), Action: "status"})
	}
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: hks}); err != nil {
		t.Fatal(err)
	}
	_, log, stop := startServe(t, w)
	defer stop()
	waitFor(t, "the note", func() bool { return strings.Contains(log.String(), "the rest are ignored") })
	waitFor(t, "registration", func() bool { return len(w.keys.registered()) == maxHotkeys })
}

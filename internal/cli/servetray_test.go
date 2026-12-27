package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/hotkey"
	traymac "github.com/sudeatesoglu/pixmagpie/internal/adapters/tray"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
	"github.com/sudeatesoglu/pixmagpie/internal/core/tray/traytest"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

// trayWorld is a menu bar the serve tests can look at: it counts starts
// and stops and keeps a record of whether serve's work was still running
// when the item was removed.
type trayWorld struct {
	*traytest.Fake
	started, stopped atomic.Int32
	startErr         error

	mu       sync.Mutex
	inWork   bool // serve's work is running (the main loop would be alive)
	stopInOK bool // the item was removed while the work was running
}

func newTrayWorld(w *world) *trayWorld {
	tw := &trayWorld{Fake: &traytest.Fake{}}
	w.trayFn = func() (tray.Tray, func() error, error) {
		if tw.startErr != nil {
			return nil, nil, tw.startErr
		}
		tw.started.Add(1)
		return tw.Fake, func() error {
			tw.mu.Lock()
			tw.stopInOK = tw.inWork
			tw.mu.Unlock()
			tw.stopped.Add(1)
			return nil
		}, nil
	}
	return tw
}

// loop is a mainLoop that tells the trayWorld when the work is running.
func (tw *trayWorld) loop(work func()) {
	tw.mu.Lock()
	tw.inWork = true
	tw.mu.Unlock()
	work()
	tw.mu.Lock()
	tw.inWork = false
	tw.mu.Unlock()
}

func fastTray(t *testing.T) {
	fastPoll(t)
	old, oldDev := trayPoll, devicePoll
	trayPoll, devicePoll = 20*time.Millisecond, time.Hour
	t.Cleanup(func() { trayPoll, devicePoll = old, oldDev })
}

func menuText(m tray.Menu) string {
	var b strings.Builder
	var walk func(tray.Menu)
	walk = func(m tray.Menu) {
		for _, it := range m {
			b.WriteString(it.Title + "\n")
			walk(it.Children)
		}
	}
	walk(m)
	return b.String()
}

func TestServeShowsTheTrayAndRemovesItBeforeTheWorkReturns(t *testing.T) {
	fastTray(t)
	w := newWorld(t)
	tw := newTrayWorld(w)
	w.mainLoopFn = tw.loop
	_, _, stop := startServe(t, w)
	waitFor(t, "the menu", func() bool { return tw.Last() != nil })
	if got := tw.Last()[0].Title; !strings.HasPrefix(got, "Pixoo: ") {
		t.Fatalf("status line %q", got)
	}
	if code := stop(); code != exitcode.OK {
		t.Fatalf("serve ended with %d", code)
	}
	if tw.started.Load() != 1 || tw.stopped.Load() != 1 {
		t.Fatalf("started %d, stopped %d", tw.started.Load(), tw.stopped.Load())
	}
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if !tw.stopInOK {
		t.Fatal("the menu bar item was removed after the work had returned")
	}
}

func TestAServeThatCannotListenNeverShowsAnIcon(t *testing.T) {
	// The port is taken, so the second serve ends before it gets to the
	// tray: it neither shows nor removes an icon.
	w := newWorld(t)
	w.save("192.0.2.7")
	tw := newTrayWorld(w)
	_, _, stop1 := startServe(t, w)
	defer stop1()
	svc, _ := config.LoadService(filepath.Join(filepath.Dir(w.path), "service.json"))
	waitFor(t, "the first icon", func() bool { return tw.started.Load() == 1 })
	_, port, _ := net.SplitHostPort(svc.Addr)
	code, _, _ := w.run("serve", "--port", port)
	if code == exitcode.OK {
		t.Fatal("a second serve on the same port should fail")
	}
	if tw.started.Load() != 1 || tw.stopped.Load() != 0 {
		t.Fatalf("the failed serve touched the icon: started %d, stopped %d", tw.started.Load(), tw.stopped.Load())
	}
}

func TestNoTrayWhenTheSettingIsOff(t *testing.T) {
	w := newWorld(t)
	off := false
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Tray: &off}); err != nil {
		t.Fatal(err)
	}
	tw := newTrayWorld(w)
	_, log, stop := startServe(t, w)
	waitFor(t, "the icon-off line", func() bool { return strings.Contains(log.String(), "tray: the menu bar icon is off") })
	stop()
	if tw.started.Load() != 0 {
		t.Fatal("the icon was shown with the setting off")
	}
}

func TestServeWithoutATrayAdapterIsUnchanged(t *testing.T) {
	for name, fn := range map[string]func() (tray.Tray, func() error, error){
		"none":        nil,
		"unsupported": func() (tray.Tray, func() error, error) { return nil, nil, tray.ErrUnsupported },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.trayFn = fn
			_, log, stop := startServe(t, w)
			if code := stop(); code != exitcode.OK {
				t.Fatalf("code %d", code)
			}
			if strings.Contains(log.String(), "tray") {
				t.Fatalf("the log mentions the tray: %q", log.String())
			}
		})
	}
}

func TestATrayThatCannotStartIsLoggedAndServeRuns(t *testing.T) {
	w := newWorld(t)
	tw := newTrayWorld(w)
	tw.startErr = errors.New("no window server")
	svc, log, stop := startServe(t, w)
	if code, _ := apiCall(t, svc, "GET", "/v1/status", ""); code != 200 {
		t.Fatalf("status %d", code)
	}
	stop()
	if !strings.Contains(log.String(), "tray: no window server") {
		t.Fatalf("log %q", log.String())
	}
}

func TestPauseKeepsTheKeysButIgnoresPresses(t *testing.T) {
	fastTray(t)
	w := newWorld(t)
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: []config.Hotkey{
		{Keys: "ctrl+alt+b", Action: "brightness", Input: map[string]string{"level": "40"}},
	}}); err != nil {
		t.Fatal(err)
	}
	tw := newTrayWorld(w)
	_, log, stop := startServe(t, w)
	defer stop()
	waitFor(t, "the hotkey", func() bool { return len(w.keys.registered()) == 1 })
	waitFor(t, "the menu", func() bool { return tw.Last() != nil })

	tw.Click("toggle:pause")
	waitFor(t, "the paused check", func() bool { return tw.Last()[9].Checked })
	if got := w.keys.registered(); len(got) != 1 {
		t.Fatalf("pausing unregistered the keys: %v", got)
	}
	w.keys.press(t, "ctrl+alt+b")
	waitFor(t, "the ignored press", func() bool { return strings.Contains(log.String(), "paused, press ignored") })
	if strings.Contains(log.String(), "Brightness set to 40") {
		t.Fatal("a paused hotkey ran its action")
	}

	tw.Click("toggle:pause")
	waitFor(t, "the resumed menu", func() bool { return !tw.Last()[9].Checked })
	w.keys.press(t, "ctrl+alt+b")
	waitFor(t, "the action", func() bool { return strings.Contains(log.String(), "hotkey ctrl+alt+b: Brightness set to 40") })
}

func TestPauseGreysTheIconAndResumeRestoresIt(t *testing.T) {
	fastTray(t)
	w := newWorld(t)
	tw := newTrayWorld(w)
	_, _, stop := startServe(t, w)
	defer stop()
	waitFor(t, "the menu", func() bool { return tw.Last() != nil })
	if len(tw.Dims()) != 0 {
		t.Fatalf("dimmed before any pause: %v", tw.Dims())
	}
	tw.Click("toggle:pause")
	waitFor(t, "dimmed", func() bool { return slices.Equal(tw.Dims(), []bool{true}) })
	tw.Click("toggle:pause")
	waitFor(t, "normal again", func() bool { return slices.Equal(tw.Dims(), []bool{true, false}) })
}

func TestAnIconThatCannotBeDimmedStillPausesAndSaysSoOnce(t *testing.T) {
	fastTray(t)
	w := newWorld(t)
	tw := newTrayWorld(w)
	tw.DimErr = errors.New("no icon")
	_, log, stop := startServe(t, w)
	defer stop()
	waitFor(t, "the menu", func() bool { return tw.Last() != nil })
	tw.Click("toggle:pause")
	waitFor(t, "the paused check", func() bool { return tw.Last()[9].Checked })
	tw.Click("toggle:pause")
	waitFor(t, "the resumed menu", func() bool { return !tw.Last()[9].Checked })
	if n := strings.Count(log.String(), "tray: icon not dimmed: no icon"); n != 1 {
		t.Fatalf("said %d times:\n%s", n, log.String())
	}
	if !strings.Contains(log.String(), "tray: hotkeys paused") || !strings.Contains(log.String(), "tray: hotkeys resumed") {
		t.Fatalf("the pause was not carried out:\n%s", log.String())
	}
}

func TestTheNotificationsSwitchSavesOnlyThatSetting(t *testing.T) {
	fastTray(t)
	w := newWorld(t)
	hks := []config.Hotkey{{Keys: "ctrl+alt+b", Action: "brightness", Input: map[string]string{"level": "40"}}}
	on := true
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", DeviceID: "id-1", Hotkeys: hks, Tray: &on}); err != nil {
		t.Fatal(err)
	}
	tw := newTrayWorld(w)
	_, _, stop := startServe(t, w)
	defer stop()
	waitFor(t, "the menu", func() bool { return tw.Last() != nil })
	if !tw.Last()[8].Checked {
		t.Fatal("notifications should start on")
	}
	tw.Click("toggle:notifications")
	waitFor(t, "the saved setting", func() bool {
		c, err := config.Load(w.path)
		return err == nil && !c.NotificationsOn()
	})
	c, err := config.Load(w.path)
	if err != nil || c.Device != "192.0.2.7" || c.DeviceID != "id-1" || len(c.Hotkeys) != 1 || !c.TrayOn() {
		t.Fatalf("other settings changed: %+v %v", c, err)
	}
	waitFor(t, "the unchecked line", func() bool { return !tw.Last()[8].Checked })
}

func TestANotificationsSwitchOnAnUnreadableFileLeavesItAlone(t *testing.T) {
	path := t.TempDir() + "/config.json"
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveNotifications(path, false); err == nil {
		t.Fatal("expected an error")
	}
	if got, _ := os.ReadFile(path); string(got) != "{broken" {
		t.Fatalf("the file was changed: %q", got)
	}
}

func TestTheMenuNeverShowsTheDeviceAddress(t *testing.T) {
	fastTray(t)
	w := newWorld(t)
	tw := newTrayWorld(w)
	svc, _, stop := startServe(t, w)
	defer stop()
	if code, body := apiCall(t, svc, "POST", "/v1/actions/brightness", `{"input":{"level":"60"}}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	waitFor(t, "the last action", func() bool {
		m := tw.Last()
		return m != nil && strings.Contains(m[0].Title, "last: brightness")
	})
	if got := tw.Last()[0].Title; got != "Pixoo: connected, last: brightness" {
		t.Fatalf("status line %q", got)
	}
	for _, m := range tw.Menus() {
		if text := menuText(m); strings.Contains(text, "192.0.2.") || strings.Contains(text, "127.0.0.1") {
			t.Fatalf("an address in the menu:\n%s", text)
		}
	}
}

func TestTheStatusLineFollowsTheDevice(t *testing.T) {
	fastTray(t)
	w := newWorld(t)
	tw := newTrayWorld(w)
	svc, _, stop := startServe(t, w)
	defer stop()
	waitFor(t, "connected", func() bool { m := tw.Last(); return m != nil && strings.HasPrefix(m[0].Title, "Pixoo: connected") })
	w.fake.Err = fmt.Errorf("%w (test)", device.ErrUnreachable)
	apiCall(t, svc, "POST", "/v1/actions/brightness", `{"input":{"level":"60"}}`)
	waitFor(t, "not found", func() bool { return strings.HasPrefix(tw.Last()[0].Title, "Pixoo: not found") })
}

func TestTrayCommand(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	if code, out, _ := w.run("tray", "off"); code != exitcode.OK || !strings.Contains(out, "icon is off") {
		t.Fatalf("code %d out %q", code, out)
	}
	c, err := config.Load(w.path)
	if err != nil || c.TrayOn() || c.Device != "192.0.2.7" {
		t.Fatalf("%+v %v", c, err)
	}
	if code, out, _ := w.run("tray", "on"); code != exitcode.OK || !strings.Contains(out, "icon is on") {
		t.Fatalf("code %d out %q", code, out)
	}
	if c, _ = config.Load(w.path); !c.TrayOn() || c.Tray == nil {
		t.Fatalf("%+v", c)
	}
}

func TestTheFirstMenuIsDrawnEvenWhenEveryValueIsZero(t *testing.T) {
	fake := &traytest.Fake{}
	m := &trayMenu{tray: fake, exists: always}
	m.sync(func() trayState { return trayState{} })
	if fake.Last() == nil {
		t.Fatal("no menu was drawn for the all-zero state")
	}
	n := len(fake.Menus())
	m.sync(func() trayState { return trayState{} })
	if len(fake.Menus()) != n {
		t.Fatal("an unchanged state was drawn again")
	}
}

func TestTheStatusProbeIsQuietAndALogLineSaysAChange(t *testing.T) {
	fastTray(t)
	old := devicePoll
	devicePoll = 15 * time.Millisecond
	t.Cleanup(func() { devicePoll = old })
	w := newWorld(t)
	var down atomic.Bool
	w.wrap = func(d device.Device) device.Device { return switchableDevice{d, &down} }
	tw := newTrayWorld(w)
	_, log, stop := startServe(t, w)
	defer stop()
	waitFor(t, "connected", func() bool { return strings.Contains(log.String(), "tray: Pixoo connected") })
	time.Sleep(300 * time.Millisecond) // many probes
	if strings.Contains(log.String(), "status:") {
		t.Fatalf("the probe wrote to the log:\n%s", log.String())
	}
	down.Store(true)
	waitFor(t, "not found", func() bool { return strings.Contains(log.String(), "tray: Pixoo not found") })
	time.Sleep(300 * time.Millisecond)
	out := log.String()
	if n := strings.Count(out, "tray: Pixoo"); n != 2 || strings.Contains(out, "status:") {
		t.Fatalf("want one line per change, got:\n%s", out)
	}
	if tw.Last() == nil {
		t.Fatal("no menu")
	}
}

func TestARealStatusStillLogs(t *testing.T) {
	w := newWorld(t)
	svc, log, stop := startServe(t, w)
	defer stop()
	if code, body := apiCall(t, svc, "POST", "/v1/actions/status", `{}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if !strings.Contains(log.String(), "status: done in") {
		t.Fatalf("log %q", log.String())
	}
}

// switchableDevice does not answer a status read while down is set.
type switchableDevice struct {
	device.Device
	down *atomic.Bool
}

func (d switchableDevice) Status(ctx context.Context) (device.Status, error) {
	if d.down.Load() {
		return device.Status{}, fmt.Errorf("%w (test)", device.ErrUnreachable)
	}
	return d.Device.Status(ctx)
}

// With no window server session there is no event loop: serve still
// serves, says so in one line, and neither the hotkeys nor the tray add
// a second complaint about the tray.
func TestServeWithNoWindowServerSessionSaysSoOnceAndRuns(t *testing.T) {
	w := newWorld(t)
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: []config.Hotkey{
		{Keys: "ctrl+alt+b", Action: "brightness", Input: map[string]string{"level": "40"}},
	}}); err != nil {
		t.Fatal(err)
	}
	w.noSessionFn = func() bool { return true }
	w.keys.failWith = hotkey.ErrNoSession
	w.trayFn = func() (tray.Tray, func() error, error) { return nil, nil, traymac.ErrNoLoop }
	svc, log, stop := startServe(t, w)
	waitFor(t, "the hotkeys line", func() bool { return strings.Contains(log.String(), "none active") })
	if code, body := apiCall(t, svc, "POST", "/v1/actions/brightness", `{"input":{"level":"60"}}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if code := stop(); code != exitcode.OK {
		t.Fatalf("code %d", code)
	}
	out := log.String()
	if n := strings.Count(out, "no window server session: hotkeys and the menu bar icon are off"); n != 1 {
		t.Fatalf("the session line appears %d times:\n%s", n, out)
	}
	if strings.Contains(out, "tray:") {
		t.Fatalf("the tray complained as well:\n%s", out)
	}
	if !strings.Contains(out, "hotkeys: there is no window server session here") || !strings.Contains(out, "1 saved, none active") {
		t.Fatalf("the hotkeys did not say it:\n%s", out)
	}
}

// ErrNoLoop without a missing session is a mistake, and is still said.
func TestAnErrNoLoopThatIsNotANoSessionStaysLoud(t *testing.T) {
	w := newWorld(t)
	w.trayFn = func() (tray.Tray, func() error, error) { return nil, nil, traymac.ErrNoLoop }
	_, log, stop := startServe(t, w)
	stop()
	if !strings.Contains(log.String(), "tray: the menu bar item needs the event loop") {
		t.Fatalf("log %q", log.String())
	}
}

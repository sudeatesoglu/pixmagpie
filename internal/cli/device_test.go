package cli

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/pixoo"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device/devicetest"
	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

// world is a fake outside world for device commands: a settings file
// in a temporary folder, a made-up network and fake devices.
type world struct {
	t        *testing.T
	path     string
	nets     []pixoo.Network
	found    []pixoo.Found
	asked    []netip.Addr
	fake     *devicetest.Fake
	openedAt []string
	env      map[string]string
	// context, if set, is what commands run under (to test cancelling).
	context context.Context
	// agent stands in for launchd; os and exePath are what magpie
	// thinks it runs on and as.
	agent   *fakeAgent
	os      string
	exePath string
	// keys stands in for the system's hotkeys.
	keys *fakeKeys
	// wrap, if set, wraps the device that open returns.
	wrap        func(device.Device) device.Device
	notes       *fakeNotes
	trayFn      func() (tray.Tray, func() error, error)
	noSessionFn func() bool
	mainLoopFn  func(work func())
	// nest is the library of kept artworks; nil means there is none.
	nest nest.Store
}

func (w *world) ctx() context.Context {
	if w.context != nil {
		return w.context
	}
	return context.Background()
}

func newWorld(t *testing.T) *world {
	return &world{
		t:    t,
		path: filepath.Join(t.TempDir(), "pixmagpie", "config.json"),
		nets: []pixoo.Network{{
			Prefix: netip.MustParsePrefix("192.0.2.0/24"),
			Hosts:  []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.9")},
		}},
		fake:    &devicetest.Fake{State: device.Status{Channel: device.Clock, Brightness: 74}},
		agent:   &fakeAgent{},
		os:      "darwin",
		exePath: "/usr/local/bin/magpie",
		keys:    &fakeKeys{held: map[string]func(){}},
		notes:   &fakeNotes{},
	}
}

func (w *world) deps() deps {
	return deps{
		configPath: func() (string, error) { return w.path, nil },
		networks:   func() ([]pixoo.Network, error) { return w.nets, nil },
		find: func(_ context.Context, hosts []netip.Addr) []pixoo.Found {
			w.asked = hosts
			return w.found
		},
		open: func(addr string, _ openOpts) (device.Device, error) {
			if _, err := pixoo.New(addr); err != nil { // the real address check
				return nil, err
			}
			w.openedAt = append(w.openedAt, addr)
			if w.wrap != nil {
				return w.wrap(w.fake), nil
			}
			return w.fake, nil
		},
		getenv:      func(key string) string { return w.env[key] },
		pictures:    imagefile.Files{}, // tests write their pictures to temporary files
		servicePath: func() (string, error) { return filepath.Join(filepath.Dir(w.path), "service.json"), nil },
		listen:      net.Listen,
		goos:        w.os,
		agent:       func() (agent, error) { return w.agent, nil },
		executable:  func() (string, error) { return w.exePath, nil },
		home:        func() (string, error) { return "/Users/me", nil },
		hotkeys:     w.keys.register,
		mainLoop: func(work func()) {
			if w.mainLoopFn != nil {
				w.mainLoopFn(work)
				return
			}
			work()
		},
		notifier:  w.notes,
		tray:      w.trayFn,
		noSession: w.noSessionFn,
		nest: func() (nest.Store, error) {
			if w.nest == nil {
				return nil, errors.New("no nest in this test")
			}
			return w.nest, nil
		},
	}
}

func (w *world) run(args ...string) (exitcode.Code, string, string) {
	w.t.Helper()
	var o, e bytes.Buffer
	code := runWith(w.ctx(), args, Streams{Out: &o, Err: &e}, w.deps())
	return code, o.String(), e.String()
}

func (w *world) saved() string {
	w.t.Helper()
	c, err := config.Load(w.path)
	if err != nil {
		w.t.Fatal(err)
	}
	return c.Device
}

func found(addr string) pixoo.Found {
	return pixoo.Found{Addr: netip.MustParseAddrPort(addr), Status: device.Status{Channel: device.Cloud, Brightness: 50}}
}

func TestDeviceFindOne(t *testing.T) {
	w := newWorld(t)
	w.found = []pixoo.Found{found("192.0.2.9:9000")}
	code, out, errOut := w.run("device", "find")
	if code != exitcode.OK || errOut != "" {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	for _, want := range []string{"192.0.2.0/24 (2 addresses)", "Found a Pixoo at 192.0.2.9 (showing the cloud channel, brightness 50)", "Saved 192.0.2.9"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if w.saved() != "192.0.2.9" || len(w.asked) != 2 {
		t.Fatalf("saved %q, asked %v", w.saved(), w.asked)
	}

	// Finding another one later replaces it and says so.
	w.found = []pixoo.Found{found("192.0.2.1:9000")}
	if _, out, _ := w.run("device", "find"); !strings.Contains(out, "Saved 192.0.2.1 in place of 192.0.2.9") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestDeviceFindSeveral(t *testing.T) {
	w := newWorld(t)
	w.found = []pixoo.Found{found("192.0.2.1:9000"), found("192.0.2.9:9000")}
	code, out, _ := w.run("device", "find")
	if code != exitcode.OK || !strings.Contains(out, "Found 2 devices") || !strings.Contains(out, "magpie device set <address>") {
		t.Fatalf("code %d, output:\n%s", code, out)
	}
	if w.saved() != "" {
		t.Fatalf("saved %q; with several it should ask", w.saved())
	}
}

func TestDeviceFindNone(t *testing.T) {
	w := newWorld(t)
	code, _, errOut := w.run("device", "find")
	if code != exitcode.Failed || !strings.Contains(errOut, "no Pixoo answered") || !strings.Contains(errOut, "same Wi-Fi") {
		t.Fatalf("code %d, stderr:\n%s", code, errOut)
	}
}

func TestDeviceFindNoNetwork(t *testing.T) {
	w := newWorld(t)
	w.nets = nil
	code, _, errOut := w.run("device", "find")
	if code != exitcode.Failed || !strings.Contains(errOut, "not on a local network") {
		t.Fatalf("code %d, stderr:\n%s", code, errOut)
	}
}

func TestDeviceFindNarrowed(t *testing.T) {
	w := newWorld(t)
	w.nets[0].Narrowed = true
	w.found = []pixoo.Found{found("192.0.2.9:9000")}
	if _, out, _ := w.run("device", "find"); !strings.Contains(out, "bigger than this") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestDeviceSet(t *testing.T) {
	w := newWorld(t)
	code, out, errOut := w.run("device", "set", " 192.0.2.7 ")
	if code != exitcode.OK || errOut != "" || !strings.Contains(out, "It answered: showing the clock channel, brightness 74") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if w.saved() != "192.0.2.7" {
		t.Fatalf("saved %q", w.saved())
	}
}

func TestDeviceSetUnreachableStillSaves(t *testing.T) {
	w := newWorld(t)
	w.fake.Err = device.ErrUnreachable
	code, _, errOut := w.run("device", "set", "pixoo.local:9000")
	if code != exitcode.OK || !strings.Contains(errOut, "did not answer just now") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if w.saved() != "pixoo.local:9000" {
		t.Fatalf("saved %q", w.saved())
	}
}

func TestDeviceSetBadInput(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"device", "set"}, "give the Pixoo's address"},
		{[]string{"device", "set", "a", "b"}, "give the Pixoo's address"},
		{[]string{"device", "set", "http://192.0.2.7"}, "give an IP address or host name"},
	}
	for _, tt := range tests {
		w := newWorld(t)
		code, _, errOut := w.run(tt.args...)
		if code != exitcode.Usage || !strings.Contains(errOut, tt.want) {
			t.Errorf("%v: code %d, stderr %q", tt.args, code, errOut)
		}
		if w.saved() != "" {
			t.Errorf("%v saved %q", tt.args, w.saved())
		}
	}
}

func TestDeviceSettingsErrors(t *testing.T) {
	w := newWorld(t)
	d := w.deps()
	d.configPath = func() (string, error) { return "", errors.New("no home folder") }
	var o, e bytes.Buffer
	if code := runWith(context.Background(), []string{"device", "set", "192.0.2.7"}, Streams{Out: &o, Err: &e}, d); code != exitcode.Failed || !strings.Contains(e.String(), "no home folder") {
		t.Fatalf("code %d, stderr %q", code, e.String())
	}
}

// A broken settings file must not block the commands that rewrite it.
func TestDeviceSetRepairsBrokenSettings(t *testing.T) {
	w := newWorld(t)
	if err := os.MkdirAll(filepath.Dir(w.path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.path, nil, 0o600); err != nil { // cut short to nothing
		t.Fatal(err)
	}
	code, out, errOut := w.run("device", "set", "192.0.2.7")
	if code != exitcode.OK || !strings.Contains(errOut, "writing a new one") || !strings.Contains(out, "Saved 192.0.2.7;") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if w.saved() != "192.0.2.7" {
		t.Fatalf("saved %q", w.saved())
	}
}

func TestDeviceHelp(t *testing.T) {
	w := newWorld(t)
	code, out, _ := w.run("device")
	if code != exitcode.OK || !strings.Contains(out, "find") || !strings.Contains(out, "set") {
		t.Fatalf("code %d, output:\n%s", code, out)
	}
}

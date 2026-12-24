package cli

import (
	"strings"
	"sync"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
	"github.com/sudeatesoglu/pixmagpie/internal/core/tray/traytest"
)

func always(string) bool { return true }

func titles(m tray.Menu) []string {
	var out []string
	for _, it := range m {
		out = append(out, it.Title)
	}
	return out
}

func TestMenuOrderAndStatusLine(t *testing.T) {
	m := buildMenu(trayState{Connected: true, Notifications: true}, always)
	want := "Pixoo: connected|-|Brightness 25|Brightness 50|Brightness 100|Clock|Hotkeys|-|Notifications|Pause hotkeys"
	if got := strings.Join(titles(m), "|"); got != want {
		t.Fatalf("menu %s, want %s", got, want)
	}
	if !m[0].Disabled || m[0].ID != "" {
		t.Errorf("the status line can be clicked: %+v", m[0])
	}
	if !m[8].Checked || m[9].Checked {
		t.Errorf("checks: notifications %v, pause %v", m[8].Checked, m[9].Checked)
	}
	if got := buildMenu(trayState{}, always)[0].Title; got != "Pixoo: not found" {
		t.Errorf("status %q", got)
	}
	for _, it := range m {
		if strings.EqualFold(it.Title, "quit") {
			t.Error("there is a Quit")
		}
	}
}

func TestMenuHotkeysSubmenu(t *testing.T) {
	st := trayState{Hotkeys: []config.Hotkey{
		{Keys: "Option+Ctrl+B", Action: "brightness", Input: map[string]string{"level": "40"}},
		{Keys: "ctrl+alt+c", Action: "show", Input: map[string]string{"file": "/Users/me/pics/cat.png"}},
		{Keys: "not a key", Action: "status"},
		{Keys: "ctrl+alt+g", Action: "show", Input: map[string]string{"file": "/gone/dog.png"}},
	}}
	m := buildMenu(st, func(p string) bool { return !strings.HasPrefix(p, "/gone") })
	kids := m[6].Children
	if len(kids) != 3 {
		t.Fatalf("submenu %+v", kids)
	}
	if kids[0].Title != "ctrl+alt+b  brightness level=40" || kids[0].ID != "hotkey:ctrl+alt+b" || kids[0].Disabled {
		t.Errorf("first %+v", kids[0])
	}
	if kids[1].Title != "ctrl+alt+c  show file=cat.png" {
		t.Errorf("a picture shows more than its name: %q", kids[1].Title)
	}
	if !kids[2].Disabled || kids[2].ID != "" || !strings.Contains(kids[2].Title, "file missing") {
		t.Errorf("a missing file is clickable: %+v", kids[2])
	}
	if got := buildMenu(trayState{}, always)[6].Children; len(got) != 1 || !got[0].Disabled {
		t.Errorf("empty submenu %+v", got)
	}
}

func TestMenuShowsNoFolderOrAddress(t *testing.T) {
	st := trayState{Connected: true, Hotkeys: []config.Hotkey{
		{Keys: "ctrl+alt+b", Action: "status"},
		{Keys: "ctrl+alt+c", Action: "show", Input: map[string]string{"file": "/Users/me/192.0.2.7/cat.png"}},
	}}
	var walk func(tray.Menu)
	walk = func(m tray.Menu) {
		for _, it := range m {
			if strings.Contains(it.Title, "/") || strings.Contains(it.Title, "192.") {
				t.Errorf("a folder or address in %q", it.Title)
			}
			walk(it.Children)
		}
	}
	walk(buildMenu(st, always))
}

func TestTwoHotkeysWithTheSameKeysGiveOneLine(t *testing.T) {
	st := trayState{Hotkeys: []config.Hotkey{
		{Keys: "Ctrl+Alt+B", Action: "brightness", Input: map[string]string{"level": "40"}},
		{Keys: "ctrl+alt+b", Action: "brightness", Input: map[string]string{"level": "90"}},
	}}
	kids := buildMenu(st, always)[6].Children
	if len(kids) != 1 || !strings.Contains(kids[0].Title, "level=40") {
		t.Fatalf("submenu %+v", kids)
	}
}

type clickWorld struct {
	*world
	tray      *traytest.Fake
	menu      *trayMenu
	mu        sync.Mutex
	paused    []bool
	notesSeen []bool
}

func newClickWorld(t *testing.T, hks ...config.Hotkey) *clickWorld {
	w := newWorld(t)
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: hks}); err != nil {
		t.Fatal(err)
	}
	cw := &clickWorld{world: w, tray: &traytest.Fake{}}
	cw.menu = &trayMenu{
		d: w.deps(), tray: cw.tray, exists: always,
		pause:            func(b bool) { cw.mu.Lock(); cw.paused = append(cw.paused, b); cw.mu.Unlock() },
		setNotifications: func(b bool) { cw.mu.Lock(); cw.notesSeen = append(cw.notesSeen, b); cw.mu.Unlock() },
	}
	if err := cw.menu.show(trayState{Connected: true, Notifications: true, Hotkeys: hks}); err != nil {
		t.Fatal(err)
	}
	return cw
}

func TestClickRunsActionsThroughTheService(t *testing.T) {
	cw := newClickWorld(t, config.Hotkey{Keys: "ctrl+alt+b", Action: "brightness", Input: map[string]string{"level": "40"}})
	_, _, stop := startServe(t, cw.world)
	defer stop()

	cw.menu.handleClick(cw.ctx(), "brightness:25")
	if cw.fake.State.Brightness != 25 {
		t.Fatalf("brightness %d", cw.fake.State.Brightness)
	}
	cw.menu.handleClick(cw.ctx(), "hotkey:ctrl+alt+b")
	if cw.fake.State.Brightness != 40 {
		t.Fatalf("brightness %d", cw.fake.State.Brightness)
	}
	cw.fake.State.Channel = device.Cloud
	cw.menu.handleClick(cw.ctx(), "channel:clock")
	if cw.fake.State.Channel != device.Clock {
		t.Fatalf("channel %v", cw.fake.State.Channel)
	}
	got := cw.notes.bodies()
	want := []string{"Brightness set to 25.", "Brightness set to 40.", "Switched to the clock channel."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("notices %q, want %q", got, want)
	}
}

func TestClickNeedsTheServiceAndSaysSo(t *testing.T) {
	cw := newClickWorld(t) // magpie serve is not running
	cw.menu.handleClick(cw.ctx(), "brightness:50")
	if cw.fake.State.Brightness != 74 {
		t.Fatalf("brightness changed to %d", cw.fake.State.Brightness)
	}
	if got := cw.notes.bodies(); len(got) != 1 || strings.Contains(got[0], "192.") {
		t.Fatalf("notices %q", got)
	}
}

func TestUnknownIDsDoNothing(t *testing.T) {
	cw := newClickWorld(t, config.Hotkey{Keys: "ctrl+alt+b", Action: "brightness", Input: map[string]string{"level": "40"}})
	_, _, stop := startServe(t, cw.world)
	defer stop()
	before := len(cw.tray.Menus())
	for _, id := range []string{"", "nope", "brightness:", "brightness:7", "brightness:025", "hotkey:", "hotkey:ctrl+alt+z", "toggle:", "channel:cloud"} {
		cw.menu.handleClick(cw.ctx(), id)
	}
	if cw.fake.State.Brightness != 74 || cw.fake.State.Channel != device.Clock {
		t.Fatalf("the device changed: %+v", cw.fake.State)
	}
	if n := len(cw.notes.bodies()); n != 0 {
		t.Fatalf("%d notices", n)
	}
	if len(cw.paused) != 0 || len(cw.notesSeen) != 0 || len(cw.tray.Menus()) != before {
		t.Fatal("a switch or the menu changed")
	}
}

func TestSwitchesCallTheirFunctionAndRedraw(t *testing.T) {
	cw := newClickWorld(t)
	cw.menu.handleClick(cw.ctx(), "toggle:pause")
	cw.menu.handleClick(cw.ctx(), "toggle:notifications")
	if len(cw.paused) != 1 || !cw.paused[0] || len(cw.notesSeen) != 1 || cw.notesSeen[0] {
		t.Fatalf("paused %v, notifications %v", cw.paused, cw.notesSeen)
	}
	last := cw.tray.Last()
	if !last[9].Checked || last[8].Checked {
		t.Fatalf("checks pause %v, notifications %v", last[9].Checked, last[8].Checked)
	}
	cw.menu.handleClick(cw.ctx(), "toggle:pause")
	if p := cw.paused; len(p) != 2 || p[1] || cw.tray.Last()[9].Checked {
		t.Fatalf("second click: %v", p)
	}
}

func TestAFailingHotkeyActionIsToldWithoutTheError(t *testing.T) {
	cw := newClickWorld(t, config.Hotkey{Keys: "ctrl+alt+b", Action: "brightness", Input: map[string]string{"level": "400"}})
	cw.menu.handleClick(cw.ctx(), "hotkey:ctrl+alt+b")
	got := cw.notes.bodies()
	if len(got) != 1 || got[0] != noticeBadInput {
		t.Fatalf("notices %q", got)
	}
}

func TestQuickClicksOnASwitchDoNotUndoEachOther(t *testing.T) {
	cw := newClickWorld(t)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); cw.menu.handleClick(cw.ctx(), "toggle:pause") }()
	}
	wg.Wait()
	cw.mu.Lock()
	defer cw.mu.Unlock()
	trues := 0
	for _, p := range cw.paused {
		if p {
			trues++
		}
	}
	if len(cw.paused) != 10 || trues != 5 {
		t.Fatalf("calls %v", cw.paused)
	}
	for i, p := range cw.paused {
		if p != (i%2 == 0) {
			t.Fatalf("calls %v do not alternate", cw.paused)
		}
	}
	if cw.tray.Last()[9].Checked {
		t.Fatal("the menu shows a pause that is not on")
	}
}

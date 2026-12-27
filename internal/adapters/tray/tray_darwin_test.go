//go:build darwin && cgo

package tray

import (
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/hotkey"
	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
)

// TestMain runs the tests inside hotkey.Main, as magpie serve does, so
// the event loop has the main thread. That needs a logged-in desktop
// session and puts an icon in the menu bar, so it is opt-in:
// MAGPIE_TRAY_TEST=1 go test -v -run Trial ./internal/adapters/tray
func TestMain(m *testing.M) {
	var code int
	if os.Getenv("MAGPIE_TRAY_TEST") == "1" {
		hotkey.Main(func() { code = m.Run() })
	} else {
		code = m.Run()
	}
	os.Exit(code)
}

func TestStartWithoutLoop(t *testing.T) {
	if hotkey.Looping() {
		t.Skip("running inside Main")
	}
	if _, _, err := Start(); !errors.Is(err, ErrNoLoop) {
		t.Fatalf("got %v, want ErrNoLoop", err)
	}
}

func TestSetMenuWithoutLoop(t *testing.T) {
	if hotkey.Looping() {
		t.Skip("running inside Main")
	}
	mu.Lock()
	started, gen = true, 1
	mu.Unlock()
	defer reset()
	if err := (&item{gen: 1}).SetMenu(tray.Menu{{ID: "a", Title: "A"}}); !errors.Is(err, ErrNoLoop) {
		t.Fatalf("got %v, want ErrNoLoop", err)
	}
}

func TestSetDimmedWithoutLoop(t *testing.T) {
	if hotkey.Looping() {
		t.Skip("running inside Main")
	}
	mu.Lock()
	started, gen = true, 1
	mu.Unlock()
	defer reset()
	if err := (&item{gen: 1}).SetDimmed(true); !errors.Is(err, ErrNoLoop) {
		t.Fatalf("got %v, want ErrNoLoop", err)
	}
}

func TestClickRunsOffTheCallersThread(t *testing.T) {
	// The click path needs no event loop: the C side only passes the handle.
	mu.Lock()
	handles = map[uint32]string{7: "quit"}
	got := make(chan string, 1)
	onClick = func(id string) { got <- id }
	mu.Unlock()
	defer reset()
	magpieTrayClicked(7)
	magpieTrayClicked(8) // unknown handle: ignored
	select {
	case id := <-got:
		if id != "quit" {
			t.Fatalf("got %q", id)
		}
	case <-time.After(time.Second):
		t.Fatal("the click never arrived")
	}
}

// TestTrial shows the icon and a small menu for up to 60 seconds, with
// a hotkey registered beside it, then removes the icon. Somebody has to
// watch the screen. The hotkey is MAGPIE_TRAY_TEST_KEY (default ctrl+alt+t).
func TestTrial(t *testing.T) {
	if os.Getenv("MAGPIE_TRAY_TEST") != "1" || !hotkey.Looping() {
		t.Skip("shows a real icon: set MAGPIE_TRAY_TEST=1 and watch the menu bar")
	}
	spec := os.Getenv("MAGPIE_TRAY_TEST_KEY")
	if spec == "" {
		spec = "ctrl+alt+t"
	}
	combo, err := hotkey.Parse(spec)
	if err != nil {
		t.Fatal(err)
	}
	var presses atomic.Int32
	unregister, err := hotkey.Register(combo, func() {
		t.Logf("HOTKEY FIRED (%d)", presses.Add(1))
	})
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()

	tr, stop, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	stopped := false
	defer func() {
		if !stopped {
			stop()
		}
	}()

	finish := make(chan struct{})
	var once atomic.Bool
	clicks := make(chan string, 16)
	tr.OnClick(func(id string) {
		clicks <- id
		if id == "finish" && once.CompareAndSwap(false, true) {
			close(finish)
		}
	})
	menu := tray.Menu{
		{Title: "magpie tray trial", Disabled: true},
		{Title: tray.Separator},
		{ID: "one", Title: "A plain item"},
		{ID: "checked", Title: "A checked item", Checked: true},
		{ID: "off", Title: "A disabled item", Disabled: true},
		{Title: "A submenu", Children: []tray.Item{
			{ID: "sub.a", Title: "Inside A"},
			{Title: tray.Separator},
			{ID: "sub.b", Title: "Inside B", Checked: true},
		}},
		{Title: tray.Separator},
		{ID: "finish", Title: "Finish the trial now"},
	}
	if err := tr.SetMenu(menu); err != nil {
		t.Fatal(err)
	}
	t.Logf("ICON SHOWN. Menu has 5 lines and a submenu. Hotkey: %s. Up to 60 s.", combo)

	timeout := time.After(60 * time.Second)
wait:
	for {
		select {
		case id := <-clicks:
			t.Logf("MENU CLICK: %s", id)
		case <-finish:
			break wait
		case <-timeout:
			break wait
		}
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	stopped = true
	t.Logf("ICON REMOVED. Hotkey fired %d times.", presses.Load())
}

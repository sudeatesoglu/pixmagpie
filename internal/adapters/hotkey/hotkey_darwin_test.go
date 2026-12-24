//go:build darwin && cgo

package hotkey

import (
	"errors"
	"testing"
)

// A combination nobody uses, so the test never clashes with the
// person's own shortcuts.
var unusual = Combo{Mods: Ctrl | Alt | Shift | Cmd, Key: "f19"}

// The press path needs no event loop: the C handler only looks the id up.
func TestPressRunsTheFunction(t *testing.T) {
	ran := false
	mu.Lock()
	nextID++
	id := nextID
	actions[id] = func() { ran = true }
	mu.Unlock()
	defer func() { mu.Lock(); delete(actions, id); mu.Unlock() }()
	magpieHotkeyPressed(_Ctype_uint32_t(id))
	magpieHotkeyPressed(_Ctype_uint32_t(id + 1000)) // unknown id: ignored
	if !ran {
		t.Fatal("the hotkey's function did not run")
	}
}

func TestRegisterWithoutLoop(t *testing.T) {
	if looping.Load() {
		t.Skip("running inside Main")
	}
	if _, err := Register(unusual, func() {}); !errors.Is(err, ErrNoLoop) {
		t.Fatalf("got %v, want ErrNoLoop", err)
	}
}

func TestRegisterAndPress(t *testing.T) {
	if !looping.Load() {
		t.Skip("needs the event loop and a desktop session: set MAGPIE_HOTKEY_TEST=1")
	}
	pressed := make(chan struct{}, 1)
	unregister, err := Register(unusual, func() { pressed <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	id := nextID
	mu.Unlock()
	magpieHotkeyPressed(_Ctype_uint32_t(id)) // what the C handler calls
	select {
	case <-pressed:
	default:
		t.Fatal("the hotkey's function did not run")
	}

	// The same combination cannot be held twice.
	if _, err := Register(unusual, func() {}); !errors.Is(err, ErrTaken) {
		t.Fatalf("second registration: %v", err)
	}
	if err := unregister(); err != nil {
		t.Fatal(err)
	}
	if err := unregister(); err != nil { // a second call does nothing
		t.Fatal(err)
	}
	again, err := Register(unusual, func() {})
	if err != nil {
		t.Fatalf("after unregistering: %v", err)
	}
	_ = again()
}

package cli

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
)

const retryLine = "hotkey ctrl+alt+x: no longer used by another app"

// watch runs watchHotkeys on the saved settings until the test ends and
// returns its log.
func watch(t *testing.T, w *world, paused *atomic.Bool) *lockedBuffer {
	t.Helper()
	var log lockedBuffer
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchHotkeys(ctx, w.deps(), func(s string) { _, _ = log.Write([]byte(s + "\n")) }, paused)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return &log
}

func saveHotkeys(t *testing.T, w *world, hks ...config.Hotkey) {
	t.Helper()
	if err := config.Save(w.path, config.Config{Device: "192.0.2.7", Hotkeys: hks}); err != nil {
		t.Fatal(err)
	}
}

var takenKey = config.Hotkey{Keys: "ctrl+alt+x", Action: "brightness", Input: map[string]string{"level": "40"}}

func TestATakenHotkeyIsTakenBackOnceFree(t *testing.T) {
	fastPoll(t)
	fastRetry(t)
	w := newWorld(t)
	w.keys.taken = "ctrl+alt+x"
	saveHotkeys(t, w, takenKey)
	log := watch(t, w, nil)
	waitFor(t, "the taken note", func() bool { return strings.Contains(log.String(), "another app already uses") })
	w.keys.release()
	waitFor(t, "the key", func() bool { return len(w.keys.registered()) == 1 })
	waitFor(t, "the line", func() bool { return strings.Contains(log.String(), retryLine) })
	time.Sleep(10 * hotkeyRetry) // more ticks must not say it again
	if n := strings.Count(log.String(), retryLine); n != 1 {
		t.Fatalf("said %d times:\n%s", n, log.String())
	}
	if n := strings.Count(log.String(), "another app already uses"); n != 1 {
		t.Fatalf("taken said %d times:\n%s", n, log.String())
	}
	if len(w.keys.registered()) != 1 {
		t.Fatalf("registered %v", w.keys.registered())
	}
}

func TestATakenHotkeyStaysQuietWhileStillTaken(t *testing.T) {
	fastPoll(t)
	fastRetry(t)
	w := newWorld(t)
	w.keys.taken = "ctrl+alt+x"
	saveHotkeys(t, w, takenKey)
	log := watch(t, w, nil)
	waitFor(t, "the taken note", func() bool { return strings.Contains(log.String(), "another app already uses") })
	time.Sleep(10 * hotkeyRetry)
	if n := strings.Count(log.String(), "\n"); n != 1 {
		t.Fatalf("expected one line, got:\n%s", log.String())
	}
	if len(w.keys.registered()) != 0 {
		t.Fatalf("registered %v", w.keys.registered())
	}
}

func TestATakenHotkeyRetakenWhilePausedIgnoresPresses(t *testing.T) {
	fastPoll(t)
	fastRetry(t)
	w := newWorld(t)
	w.keys.taken = "ctrl+alt+x"
	saveHotkeys(t, w, takenKey)
	var paused atomic.Bool
	paused.Store(true)
	log := watch(t, w, &paused)
	waitFor(t, "the taken note", func() bool { return strings.Contains(log.String(), "another app already uses") })
	w.keys.release()
	waitFor(t, "the key", func() bool { return len(w.keys.registered()) == 1 }) // held, so no one else can take it
	w.keys.press(t, "ctrl+alt+x")
	waitFor(t, "the ignored press", func() bool { return strings.Contains(log.String(), "hotkey ctrl+alt+x: paused, press ignored") })
}

func TestARefusedHotkeyIsNotTriedAgain(t *testing.T) {
	fastPoll(t)
	fastRetry(t)
	w := newWorld(t)
	w.keys.taken = "ctrl+alt+x"
	saveHotkeys(t, w, takenKey)
	log := watch(t, w, nil)
	waitFor(t, "the taken note", func() bool { return strings.Contains(log.String(), "another app already uses") })
	w.keys.mu.Lock()
	w.keys.taken = ""
	w.keys.failWith = errors.New("macOS refused the hotkey (error -9)")
	w.keys.mu.Unlock()
	waitFor(t, "the refusal", func() bool { return strings.Contains(log.String(), "macOS refused") })
	time.Sleep(10 * hotkeyRetry)
	if n := strings.Count(log.String(), "macOS refused"); n != 1 {
		t.Fatalf("refusal said %d times:\n%s", n, log.String())
	}
	if len(w.keys.registered()) != 0 {
		t.Fatalf("registered %v", w.keys.registered())
	}
}

func TestSettingsChangeAfterARetakeKeepsOneKey(t *testing.T) {
	fastPoll(t)
	fastRetry(t)
	w := newWorld(t)
	w.keys.taken = "ctrl+alt+x"
	saveHotkeys(t, w, takenKey)
	log := watch(t, w, nil)
	waitFor(t, "the taken note", func() bool { return strings.Contains(log.String(), "another app already uses") })
	w.keys.release()
	waitFor(t, "the line", func() bool { return strings.Contains(log.String(), retryLine) })
	other := config.Hotkey{Keys: "ctrl+alt+s", Action: "status"}
	saveHotkeys(t, w, takenKey, other)
	waitFor(t, "both keys", func() bool { return len(w.keys.registered()) == 2 })
	time.Sleep(10 * hotkeyRetry)
	if len(w.keys.registered()) != 2 {
		t.Fatalf("registered %v", w.keys.registered())
	}
	// The change registers the key the normal way; the retry does not
	// claim it a second time.
	if n := strings.Count(log.String(), retryLine); n != 1 {
		t.Fatalf("retry said %d times:\n%s", n, log.String())
	}
	// A key that is taken again after the change is retried again.
	w.keys.mu.Lock()
	delete(w.keys.held, "ctrl+alt+x")
	w.keys.taken = "ctrl+alt+x"
	w.keys.mu.Unlock()
	saveHotkeys(t, w, takenKey) // re-applies: taken again
	waitFor(t, "taken again", func() bool { return strings.Count(log.String(), "another app already uses") == 2 })
	w.keys.release()
	waitFor(t, "retaken", func() bool { return strings.Count(log.String(), retryLine) == 2 })
}

func TestATakenHotkeyRemovedFromTheSettingsIsNotTakenBack(t *testing.T) {
	fastPoll(t)
	fastRetry(t)
	w := newWorld(t)
	w.keys.taken = "ctrl+alt+x"
	saveHotkeys(t, w, takenKey)
	log := watch(t, w, nil)
	waitFor(t, "the taken note", func() bool { return strings.Contains(log.String(), "another app already uses") })
	other := config.Hotkey{Keys: "ctrl+alt+s", Action: "status"}
	saveHotkeys(t, w, other) // the taken key leaves the settings
	waitFor(t, "the other key", func() bool { return len(w.keys.registered()) == 1 })
	w.keys.release()
	time.Sleep(10 * hotkeyRetry)
	if got := w.keys.registered(); len(got) != 1 || got[0] != "ctrl+alt+s" {
		t.Fatalf("registered %v", got)
	}
	if strings.Contains(log.String(), retryLine) {
		t.Fatalf("took back a key that left the settings:\n%s", log.String())
	}
}

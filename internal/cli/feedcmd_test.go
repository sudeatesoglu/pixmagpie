package cli

import (
	"strings"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

var feedCommands = []string{"now", "next", "back", "pin", "keep"}

// No feed runs yet, so each command fails the same plain way. It does
// not look for a Pixoo first: no device is saved in this world.
func TestFeedCommandsSayTheFeedIsOffWithoutTheService(t *testing.T) {
	for _, name := range feedCommands {
		w := newWorld(t)
		code, out, errOut := w.run(name)
		if code != exitcode.Failed || out != "" || !strings.Contains(errOut, "the feed is not running") ||
			!strings.Contains(errOut, "magpie serve") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", name, code, out, errOut)
		}
		if strings.Contains(errOut, "no Pixoo yet") || len(w.openedAt) != 0 {
			t.Errorf("%s looked for a device: %q %v", name, errOut, w.openedAt)
		}
	}
}

// The same table through the service: the same exit code and message.
func TestFeedCommandsSayTheFeedIsOffThroughTheService(t *testing.T) {
	w := newWorld(t)
	_, log, stop := startServe(t, w)
	defer stop()
	for _, name := range feedCommands {
		code, out, errOut := w.run(name)
		if code != exitcode.Failed || out != "" || !strings.Contains(errOut, "the feed is not running") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", name, code, out, errOut)
		}
		if !strings.Contains(log.String(), name+": ") {
			t.Errorf("the service did not see %s: %q", name, log.String())
		}
	}
	if len(w.fake.Shown) != 0 || len(w.openedAt) != 0 {
		t.Errorf("a feed command touched the device: %v %v", w.fake.Shown, w.openedAt)
	}
}

func TestFeedCommandsTakeNoArguments(t *testing.T) {
	w := newWorld(t)
	for _, name := range feedCommands {
		if code, _, _ := w.run(name, "extra"); code != exitcode.Usage {
			t.Errorf("%s extra: code %d; want usage", name, code)
		}
	}
}

func TestActionsListsTheFeedActions(t *testing.T) {
	w := newWorld(t)
	_, out, _ := w.run("actions")
	for _, name := range feedCommands {
		if !strings.Contains(out, name+" ") {
			t.Errorf("magpie actions lacks %s:\n%s", name, out)
		}
	}
}

func TestAHotkeyCanNameFeedActions(t *testing.T) {
	for _, name := range []string{"next", "keep", "back", "pin", "now"} {
		w := newWorld(t)
		code, _, errOut := w.run("hotkey", "set", name, "ctrl+alt+k")
		if code != exitcode.OK {
			t.Errorf("hotkey set %s: code %d, stderr %q", name, code, errOut)
		}
	}
}

func TestAHotkeyForANextWithInputIsRefused(t *testing.T) {
	w := newWorld(t)
	if code, _, _ := w.run("hotkey", "set", "next", "ctrl+alt+k", "speed=3"); code != exitcode.Usage {
		t.Fatalf("code %d; want usage", code)
	}
}

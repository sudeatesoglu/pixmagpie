package hotkey

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// TestMain runs the tests inside Main, as magpie serve does, so on
// macOS the event loop has the main thread. That needs a logged-in
// desktop session, which a CI runner may not have, so it is opt-in:
// MAGPIE_HOTKEY_TEST=1 go test ./internal/adapters/hotkey
func TestMain(m *testing.M) {
	var code int
	if os.Getenv("MAGPIE_HOTKEY_TEST") == "1" {
		Main(func() { code = m.Run() })
	} else {
		code = m.Run()
	}
	os.Exit(code)
}

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"ctrl+alt+b":         "ctrl+alt+b",
		"Option + Command+B": "alt+cmd+b",
		"cmd+shift+f5":       "shift+cmd+f5",
		"control+opt+Enter":  "ctrl+alt+return",
		"ctrl+esc":           "ctrl+escape",
		"f19":                "f19",
		"shift+f13":          "shift+f13",
		"alt+/":              "alt+/",
		"ctrl+shift+space":   "ctrl+shift+space",
	} {
		c, err := Parse(in)
		if err != nil || c.String() != want {
			t.Errorf("Parse(%q) = %q, %v; want %q", in, c, err, want)
			continue
		}
		if again, err := Parse(c.String()); err != nil || again != c {
			t.Errorf("%q does not read back: %v, %v", c, again, err)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for in, want := range map[string]string{
		"":             "give modifiers and a key",
		"ctrl+":        "give modifiers and a key",
		"b":            "add a modifier",
		"space":        "add a modifier",
		"shift+b":      "shift alone",
		"shift+left":   "shift alone",
		"shift+space":  "shift alone",
		"shift+tab":    "shift alone",
		"shift+return": "shift alone",
		"shift+delete": "shift alone",
		"hyper+b":      "not a modifier",
		"ctrl+ctrl+b":  "ctrl twice",
		"ctrl+alt":     "ends with a modifier",
		"ctrl+é":       "not a key magpie knows",
		"ctrl+f21":     "not a key magpie knows",
	} {
		if _, err := Parse(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) = %v; want an error with %q", in, err, want)
		}
	}
}

func TestCarbonMods(t *testing.T) {
	if got := carbonMods(Ctrl | Alt | Shift | Cmd); got != 0x1b00 {
		t.Fatalf("all modifiers = %#x", got)
	}
	if got := carbonMods(Cmd); got != 0x100 {
		t.Fatalf("cmd = %#x", got)
	}
}

func TestNoSessionIsAlsoUnsupported(t *testing.T) {
	if !errors.Is(ErrNoSession, ErrUnsupported) {
		t.Fatal("callers that handle ErrUnsupported must handle ErrNoSession")
	}
	if errors.Is(ErrNoLoop, ErrUnsupported) || errors.Is(ErrTaken, ErrNoSession) {
		t.Fatal("other errors must not match")
	}
	if ErrNoSession.Error() == ErrUnsupported.Error() {
		t.Fatal("the message should say what is wrong")
	}
}

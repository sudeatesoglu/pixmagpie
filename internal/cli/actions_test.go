package cli

import (
	"strings"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

func TestActionsList(t *testing.T) {
	w := newWorld(t)
	code, out, errOut := w.run("actions")
	if code != exitcode.OK || errOut != "" {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	for _, want := range []string{"brightness ", "channel ", "show ", "status ", "file=…  a PNG, JPEG or GIF file, required", "level=…"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not list %q:\n%s", want, out)
		}
	}
	if len(w.fake.Calls) != 0 {
		t.Fatalf("listing reached the device: %v", w.fake.Calls)
	}
}

func TestBadInputNeedsNoDevice(t *testing.T) {
	w := newWorld(t) // no saved device
	code, _, errOut := w.run("brightness", "300")
	if code != exitcode.Usage || !strings.Contains(errOut, "give a number from 0 to 100") || strings.Contains(errOut, "bad input") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

package cli

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

func (w *world) save(addr string) {
	w.t.Helper()
	if err := config.Save(w.path, config.Config{Device: addr}); err != nil {
		w.t.Fatal(err)
	}
}

func TestStatus(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	code, out, errOut := w.run("status")
	if code != exitcode.OK || errOut != "" {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	for _, want := range []string{"Pixoo at 192.0.2.7 (saved address)", "answers:    yes", "channel:    clock", "brightness: 74"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// --device beats $MAGPIE_DEVICE, which beats the saved address.
func TestAddressOrder(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.1")
	if _, out, _ := w.run("status"); !strings.Contains(out, "192.0.2.1 (saved address)") {
		t.Fatalf("saved: %s", out)
	}
	w.env = map[string]string{deviceEnv: "192.0.2.2"}
	if _, out, _ := w.run("status"); !strings.Contains(out, "192.0.2.2 ($MAGPIE_DEVICE address)") {
		t.Fatalf("env: %s", out)
	}
	if _, out, _ := w.run("status", "--device", "192.0.2.3"); !strings.Contains(out, "192.0.2.3 (--device address)") {
		t.Fatalf("flag: %s", out)
	}
	if got := strings.Join(w.openedAt, " "); got != "192.0.2.1 192.0.2.2 192.0.2.3" {
		t.Fatalf("opened %s", got)
	}
}

func TestNoDeviceYet(t *testing.T) {
	w := newWorld(t)
	code, _, errOut := w.run("status")
	if code != exitcode.Failed || !strings.Contains(errOut, "magpie device find") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestBadAddressSaysWhereItCameFrom(t *testing.T) {
	w := newWorld(t)
	w.env = map[string]string{deviceEnv: "http://x"}
	code, _, errOut := w.run("status")
	if code != exitcode.Usage || !strings.Contains(errOut, "from $MAGPIE_DEVICE") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestUnreachableExplains(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	w.fake.Err = device.ErrUnreachable
	code, _, errOut := w.run("status")
	if code != exitcode.Failed || !strings.Contains(errOut, "could not reach the Pixoo (saved address)") || !strings.Contains(errOut, "address may have changed") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if strings.Contains(errOut, "192.0.2.7") {
		t.Fatalf("the error shows the address: %q", errOut)
	}
	// A typed address did not come from a stale save: no hint to search.
	_, _, errOut = w.run("status", "--device", "192.0.2.8")
	if strings.Contains(errOut, "address may have changed") {
		t.Fatalf("stderr %q", errOut)
	}
}

func TestRefusedExplains(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	w.fake.Err = &device.Error{Command: "Channel/SetBrightness", Code: 1}
	code, _, errOut := w.run("brightness", "50")
	if code != exitcode.Failed || !strings.Contains(errOut, "refused") || strings.Contains(errOut, "192.0.2.7") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	w.fake.Err = errors.New("something else")
	if _, _, errOut := w.run("brightness", "50"); !strings.Contains(errOut, "something else") {
		t.Fatalf("stderr %q", errOut)
	}
}

func TestBrightness(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	if code, out, _ := w.run("brightness"); code != exitcode.OK || !strings.Contains(out, "Brightness is 74.") {
		t.Fatalf("code %d, output %q", code, out)
	}
	if code, out, _ := w.run("brightness", "60%"); code != exitcode.OK || !strings.Contains(out, "set to 60") {
		t.Fatalf("code %d, output %q", code, out)
	}
	if w.fake.State.Brightness != 60 {
		t.Fatalf("brightness %d", w.fake.State.Brightness)
	}
}

func TestChannel(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	if code, out, _ := w.run("channel"); code != exitcode.OK || !strings.Contains(out, "Showing the clock channel.") {
		t.Fatalf("code %d, output %q", code, out)
	}
	if code, out, _ := w.run("channel", "Visualizer"); code != exitcode.OK || !strings.Contains(out, "Switched to the visualizer channel.") {
		t.Fatalf("code %d, output %q", code, out)
	}
	if w.fake.State.Channel != device.Visualizer {
		t.Fatalf("channel %v", w.fake.State.Channel)
	}
}

// Bad input is refused before the device is even opened.
func TestControlBadInput(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"brightness", "101"}, "from 0 to 100"},
		{[]string{"brightness", "bright"}, "from 0 to 100"},
		{[]string{"brightness", "1", "2"}, "one number"},
		{[]string{"brightness", "-5"}, "unknown shorthand flag"},
		{[]string{"channel", "radio"}, "unknown channel"},
		{[]string{"channel", "clock", "cloud"}, "one channel"},
		{[]string{"status", "now"}, "magpie help"},
	}
	for _, tt := range tests {
		w := newWorld(t)
		w.save("192.0.2.7")
		code, _, errOut := w.run(tt.args...)
		if code != exitcode.Usage || !strings.Contains(errOut, tt.want) {
			t.Errorf("%v: code %d, stderr %q", tt.args, code, errOut)
		}
		if len(w.fake.Calls) != 0 {
			t.Errorf("%v reached the device: %v", tt.args, w.fake.Calls)
		}
	}
}

func TestLocalNetworkHintOnMacOS(t *testing.T) {
	blocked := fmt.Errorf("Channel/GetIndex: %w (connect: no route to host)", device.ErrUnreachable)
	for _, tc := range []struct {
		os, want string
		err      error
	}{
		{"darwin", "Local Network", blocked},
		{"linux", "", blocked},
		{"darwin", "", fmt.Errorf("Channel/GetIndex: %w (no answer in time)", device.ErrUnreachable)},
	} {
		w := newWorld(t)
		w.save("192.0.2.7")
		w.os = tc.os
		w.fake.Err = tc.err
		w.found = nil
		_, _, errOut := w.run("status", "--direct")
		if got := strings.Contains(errOut, "Local Network"); got != (tc.want != "") {
			t.Errorf("%s, %v: stderr %q", tc.os, tc.err, errOut)
		}
	}
}

func TestServiceInstallMentionsLocalNetwork(t *testing.T) {
	shortStartWait(t)
	w := newWorld(t)
	if _, out, _ := w.run("service", "install"); !strings.Contains(out, "Local Network") {
		t.Fatalf("stdout %q", out)
	}
}

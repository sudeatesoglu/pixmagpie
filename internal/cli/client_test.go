package cli

import (
	"image/color"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

func TestCommandsGoThroughTheService(t *testing.T) {
	w := newWorld(t)
	_, log, stop := startServe(t, w)
	defer stop()

	code, out, errOut := w.run("brightness", "60")
	if code != exitcode.OK || out != "Brightness set to 60.\n" || w.fake.State.Brightness != 60 {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if !strings.Contains(log.String(), "brightness: done") {
		t.Fatalf("the service did not run it: %q", log.String())
	}
	if code, out, _ := w.run("status"); code != exitcode.OK || !strings.HasPrefix(out, "Pixoo (through magpie serve)\n") {
		t.Fatalf("status: %d %q", code, out)
	}

	// A picture goes as bytes; the service shows it.
	pic := writePNG(t, 8, 8, color.RGBA{200, 0, 0, 255})
	code, out, errOut = w.run("show", pic)
	if code != exitcode.OK || !strings.Contains(out, "Sending it through magpie serve") || len(w.fake.Shown) == 0 {
		t.Fatalf("show: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if !strings.Contains(log.String(), "show: done") {
		t.Fatalf("log %q", log.String())
	}

	// Input the CLI can check itself never reaches the service.
	if code, _, _ := w.run("brightness", "300"); code != exitcode.Usage {
		t.Fatalf("bad input: %d", code)
	}
}

func TestDirectAndOwnDeviceSkipTheService(t *testing.T) {
	w := newWorld(t)
	_, log, stop := startServe(t, w)
	defer stop()
	before := log.String()
	if code, _, errOut := w.run("brightness", "20", "--direct"); code != exitcode.OK {
		t.Fatalf("--direct: %d %q", code, errOut)
	}
	if code, _, errOut := w.run("brightness", "30", "--device", "192.0.2.7"); code != exitcode.OK {
		t.Fatalf("--device: %d %q", code, errOut)
	}
	if log.String() != before {
		t.Fatalf("the service ran something: %q", log.String())
	}
}

func TestNoServiceMeansDirect(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	// A service file left behind by a magpie serve that has stopped.
	if err := config.SaveService(filepath.Join(filepath.Dir(w.path), "service.json"), config.Service{Addr: "127.0.0.1:1", Token: "old"}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.run("brightness", "40")
	if code != exitcode.OK || out != "Brightness set to 40.\n" || errOut != "" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestAnImpostorNeverGetsTheToken(t *testing.T) {
	var sawToken atomic.Bool
	impostor := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawToken.Store(true)
		}
		_, _ = rw.Write([]byte(`{"service":"magpie","proof":"nope"}`))
	}))
	defer impostor.Close()
	w := newWorld(t)
	w.save("192.0.2.7")
	if err := config.SaveService(filepath.Join(filepath.Dir(w.path), "service.json"),
		config.Service{Addr: strings.TrimPrefix(impostor.URL, "http://"), Token: "real-token"}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.run("brightness", "40")
	if code != exitcode.OK || out != "Brightness set to 40.\n" || !strings.Contains(errOut, "something other than magpie serve") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if sawToken.Load() {
		t.Fatal("the token went to a program that could not prove it is magpie serve")
	}
}

func TestServiceErrorsKeepTheirMeaning(t *testing.T) {
	w := newWorld(t)
	_, _, stop := startServe(t, w)
	defer stop()
	if err := config.Save(w.path, config.Config{}); err != nil { // the service has no Pixoo now
		t.Fatal(err)
	}
	code, _, errOut := w.run("status")
	if code != exitcode.Failed || !strings.Contains(errOut, "no Pixoo yet") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	code, _, errOut = w.run("show", filepath.Join(t.TempDir(), "missing.png"))
	if code != exitcode.Failed || !strings.Contains(errOut, "no file at") {
		t.Fatalf("missing file: code %d, stderr %q", code, errOut)
	}
}

func TestRunCommand(t *testing.T) {
	w := newWorld(t)
	w.save("192.0.2.7")
	if code, out, errOut := w.run("run", "brightness", "level=30"); code != exitcode.OK || out != "Brightness set to 30.\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, tc := range []struct {
		args []string
		say  string
	}{
		{[]string{"run"}, "name an action"},
		{[]string{"run", "brightness", "30"}, "name=value"},
		{[]string{"run", "brightness", "level=1", "level=2"}, "given twice"},
		{[]string{"run", "explode"}, "explode"},
		{[]string{"run", "brightness", "colour=red"}, "colour"},
	} {
		code, _, errOut := w.run(tc.args...)
		if code != exitcode.Usage || !strings.Contains(errOut, tc.say) {
			t.Errorf("%v: code %d, stderr %q", tc.args, code, errOut)
		}
	}
}

func TestTheEnvironmentAddressDoesNotSkipTheService(t *testing.T) {
	w := newWorld(t)
	_, log, stop := startServe(t, w)
	defer stop()
	w.env = map[string]string{deviceEnv: "192.0.2.50"}
	if code, _, errOut := w.run("brightness", "25"); code != exitcode.OK || !strings.Contains(log.String(), "brightness: done") {
		t.Fatalf("code %d, stderr %q, log %q", code, errOut, log.String())
	}
}

func TestExitCodesMatchWithAndWithoutTheService(t *testing.T) {
	direct := newWorld(t)
	direct.save("not an address/") // unusable: a usage problem in-process
	codeDirect, _, _ := direct.run("status")

	served := newWorld(t)
	_, _, stop := startServe(t, served)
	defer stop()
	served.save("not an address/")
	codeServed, _, errOut := served.run("status")
	if codeDirect != exitcode.Usage || codeServed != codeDirect {
		t.Fatalf("direct %d, through the service %d (%q)", codeDirect, codeServed, errOut)
	}
}

func TestServiceNotesReachTheCommand(t *testing.T) {
	w := newWorld(t)
	_, _, stop := startServe(t, w)
	defer stop()
	w.fake.Err = device.ErrUnreachable // the saved Pixoo is gone...
	w.found = nil                      // ...and nothing answers elsewhere
	_, _, errOut := w.run("status")
	if !strings.Contains(errOut, "trying again") && !strings.Contains(errOut, "looking for it") {
		t.Fatalf("stderr %q", errOut)
	}
}

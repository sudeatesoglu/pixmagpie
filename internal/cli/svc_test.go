package cli

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/launchd"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

// fakeAgent stands in for launchd; tests never touch the real one.
type fakeAgent struct {
	st      launchd.State
	failing error
	calls   []string
}

func (f *fakeAgent) Install(exe string) error {
	f.calls = append(f.calls, "install "+exe)
	if f.failing != nil {
		return f.failing
	}
	f.st = launchd.State{Installed: true, Loaded: true, Running: true, PID: 42, Program: exe}
	return nil
}

func (f *fakeAgent) Uninstall() (bool, error) {
	f.calls = append(f.calls, "uninstall")
	had := f.st.Installed
	f.st = launchd.State{}
	return had, nil
}

func (f *fakeAgent) Status() (launchd.State, error) { return f.st, nil }
func (f *fakeAgent) Path() string {
	return "/Users/me/Library/LaunchAgents/" + launchd.Label + ".plist"
}
func (f *fakeAgent) LogPath() string { return "/Users/me/Library/Logs/pixmagpie/serve.log" }

func shortStartWait(t *testing.T) {
	old := startWait
	startWait = 50 * time.Millisecond
	t.Cleanup(func() { startWait = old })
}

func TestServiceInstall(t *testing.T) {
	shortStartWait(t)
	w := newWorld(t)
	code, out, errOut := w.run("service", "install")
	if code != exitcode.OK || !strings.Contains(out, "starts when you log in") || !strings.Contains(out, "serve.log") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	// The fake launchd starts nothing, so nothing answers yet.
	if !strings.Contains(errOut, "has not answered yet") {
		t.Fatalf("stderr %q", errOut)
	}
	if got := strings.Join(w.agent.calls, ","); got != "install /usr/local/bin/magpie" {
		t.Fatalf("calls %s", got)
	}
}

func TestServiceInstallSaysWhenItAnswers(t *testing.T) {
	shortStartWait(t)
	w := newWorld(t)
	_, _, stop := startServe(t, w) // as if launchd had started it
	defer stop()
	w.agent.st = launchd.State{Installed: true, Loaded: true, Running: true}
	code, out, _ := w.run("service", "install")
	if code != exitcode.OK || !strings.Contains(out, "running and answering") {
		t.Fatalf("code %d, stdout %q", code, out)
	}
}

func TestServiceInstallRefuses(t *testing.T) {
	shortStartWait(t)
	t.Run("a serve started by hand", func(t *testing.T) {
		w := newWorld(t)
		_, _, stop := startServe(t, w)
		defer stop()
		code, _, errOut := w.run("service", "install")
		if code != exitcode.Failed || !strings.Contains(errOut, "started yourself") || len(w.agent.calls) != 0 {
			t.Fatalf("code %d, stderr %q", code, errOut)
		}
	})
	t.Run("go run", func(t *testing.T) {
		w := newWorld(t)
		w.exePath = "/private/var/folders/x/T/go-build123/b001/exe/magpie"
		if code, _, errOut := w.run("service", "install"); code != exitcode.Usage || !strings.Contains(errOut, "temporary build") {
			t.Fatalf("code %d, stderr %q", code, errOut)
		}
	})
	t.Run("not macOS", func(t *testing.T) {
		w := newWorld(t)
		w.os = "linux"
		for _, sub := range []string{"install", "uninstall", "status"} {
			if code, _, errOut := w.run("service", sub); code != exitcode.Failed || !strings.Contains(errOut, "macOS only") {
				t.Fatalf("%s: code %d, stderr %q", sub, code, errOut)
			}
		}
	})
	t.Run("launchd fails", func(t *testing.T) {
		w := newWorld(t)
		w.agent.failing = errors.New("starting the agent: launchctl: exit status 5")
		if code, _, errOut := w.run("service", "install"); code != exitcode.Failed || !strings.Contains(errOut, "exit status 5") {
			t.Fatalf("code %d, stderr %q", code, errOut)
		}
	})
}

func TestServiceStatusAndUninstall(t *testing.T) {
	w := newWorld(t)
	if _, out, _ := w.run("service", "status"); !strings.Contains(out, "not installed") || !strings.Contains(out, "answers:  no") {
		t.Fatalf("before: %q", out)
	}
	w.agent.st = launchd.State{Installed: true, Loaded: true, Running: true, PID: 42, Program: "/opt/old/magpie"}
	code, out, errOut := w.run("service", "status")
	if code != exitcode.OK || !strings.Contains(out, "running (process 42)") || !strings.Contains(out, "program:  /opt/old/magpie") {
		t.Fatalf("code %d, stdout %q", code, out)
	}
	if !strings.Contains(errOut, "not this magpie") {
		t.Fatalf("stderr %q", errOut)
	}
	w.agent.st = launchd.State{Installed: true, Loaded: true, LastExit: "1"}
	if _, out, _ := w.run("service", "status"); !strings.Contains(out, "not running (last exit: 1)") {
		t.Fatalf("stopped: %q", out)
	}
	w.agent.st = launchd.State{Installed: true}
	if code, out, _ := w.run("service", "uninstall"); code != exitcode.OK || !strings.Contains(out, "Removed") {
		t.Fatalf("uninstall: %d %q", code, out)
	}
	if _, out, _ := w.run("service", "uninstall"); !strings.Contains(out, "Nothing to remove") {
		t.Fatalf("again: %q", out)
	}
}

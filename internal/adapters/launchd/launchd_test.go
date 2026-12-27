package launchd

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeLaunchctl records calls and answers like launchctl. Tests never
// run the real one.
type fakeLaunchctl struct {
	calls  []string
	loaded bool
	fail   string // a subcommand that fails
}

func (f *fakeLaunchctl) run(name string, args ...string) ([]byte, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if name != "launchctl" || len(args) == 0 {
		return nil, errors.New("unexpected program")
	}
	if args[0] == f.fail {
		return []byte("Bootstrap failed: 5: Input/output error"), errors.New("exit status 5")
	}
	switch args[0] {
	case "print":
		if !f.loaded {
			return []byte("Could not find service"), errors.New("exit status 113")
		}
		return []byte("gui/501/" + Label + " = {\n\tstate = running\n\tpid = 4242\n\tlast exit code = (never exited)\n\tendpoints = {\n\t\tstate = active\n\t}\n}\n"), nil
	case "bootstrap":
		f.loaded = true
	case "bootout":
		f.loaded = false
	}
	return nil, nil
}

func newAgent(t *testing.T) (Agent, *fakeLaunchctl) {
	old := pause
	pause = func(time.Duration) {}
	t.Cleanup(func() { pause = old })
	f := &fakeLaunchctl{}
	return Agent{Home: t.TempDir(), UID: 501, Run: f.run}, f
}

func TestPlist(t *testing.T) {
	p := string(Plist("/Users/a b/bin/mag<pie>&", "/Users/a b/Library/Logs/pixmagpie/serve.log"))
	for _, want := range []string{
		"<string>" + Label + "</string>",
		"<string>/Users/a b/bin/mag&lt;pie&gt;&amp;</string>\n\t\t<string>serve</string>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>SuccessfulExit</key>\n\t\t<false/>",
		"<key>StandardErrorPath</key>\n\t<string>/Users/a b/Library/Logs/pixmagpie/serve.log</string>",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("plist lacks %q:\n%s", want, p)
		}
	}
}

func TestInstallStatusUninstall(t *testing.T) {
	a, f := newAgent(t)
	st, err := a.Status()
	if err != nil || st != (State{}) {
		t.Fatalf("before: %+v, %v", st, err)
	}
	exe := "/opt/magpie & co/magpie"
	if err := a.Install(exe); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(a.Path())
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o644) {
		t.Fatalf("agent file %v, %v", info, err)
	}
	if info, err := os.Stat(filepath.Dir(a.LogPath())); err != nil || !info.IsDir() {
		t.Fatalf("log folder: %v", err)
	}
	st, err = a.Status()
	want := State{Installed: true, Loaded: true, Running: true, PID: 4242, Program: exe, LastExit: "(never exited)"}
	if err != nil || st != want {
		t.Fatalf("after install: %+v, %v", st, err)
	}

	// Installing again replaces the loaded agent.
	f.calls = nil
	if err := a.Install("/usr/local/bin/magpie"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, "; "); !strings.Contains(got, "bootout gui/501/"+Label) || !strings.HasSuffix(got, "bootstrap gui/501 "+a.Path()) {
		t.Fatalf("calls: %s", got)
	}
	if st, _ := a.Status(); st.Program != "/usr/local/bin/magpie" {
		t.Fatalf("program %q", st.Program)
	}

	removed, err := a.Uninstall()
	if err != nil || !removed || f.loaded {
		t.Fatalf("uninstall: %v, %v, loaded %v", removed, err, f.loaded)
	}
	if _, err := os.Stat(a.Path()); !os.IsNotExist(err) {
		t.Fatalf("agent file still there: %v", err)
	}
	if removed, err := a.Uninstall(); err != nil || removed {
		t.Fatalf("second uninstall: %v, %v", removed, err)
	}
}

func TestInstallErrors(t *testing.T) {
	a, f := newAgent(t)
	if err := a.Install("magpie"); err == nil || !strings.Contains(err.Error(), "not absolute") {
		t.Fatalf("relative path: %v", err)
	}
	f.fail = "bootstrap"
	err := a.Install("/usr/local/bin/magpie")
	if err == nil || !strings.Contains(err.Error(), "Input/output error") {
		t.Fatalf("err = %v", err)
	}
}

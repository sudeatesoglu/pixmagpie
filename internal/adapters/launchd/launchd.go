// Package launchd installs magpie serve as a launchd agent on macOS, so
// it starts when the user logs in and again if it stops. It writes the
// agent's file and runs launchctl; nothing here needs root.
package launchd

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Label names the agent to launchd.
const Label = "io.github.sudeatesoglu.pixmagpie"

// Runner runs a program and returns what it printed (stdout and
// stderr together) and its error; tests replace it.
type Runner func(name string, args ...string) ([]byte, error)

// Agent is magpie serve's launchd agent for one user.
type Agent struct {
	// Home is the user's home folder; the agent file goes to
	// Home/Library/LaunchAgents and the log to Home/Library/Logs.
	Home string
	// UID is the user's id, for launchctl's gui/<uid> domain.
	UID int
	Run Runner
}

// Path is the agent's file.
func (a Agent) Path() string {
	return filepath.Join(a.Home, "Library", "LaunchAgents", Label+".plist")
}

// LogPath is where magpie serve's output goes.
func (a Agent) LogPath() string {
	return filepath.Join(a.Home, "Library", "Logs", "pixmagpie", "serve.log")
}

func (a Agent) domain() string  { return "gui/" + strconv.Itoa(a.UID) }
func (a Agent) service() string { return a.domain() + "/" + Label }

// Plist is the agent file that runs exe serve at login, restarts it if
// it stops with an error, and sends its output to log.
func Plist(exe, log string) []byte {
	var b bytes.Buffer
	esc := func(s string) string {
		var e bytes.Buffer
		_ = xml.EscapeText(&e, []byte(s))
		return e.String()
	}
	fmt.Fprintf(&b, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>serve</string>
		<string>--agent</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ThrottleInterval</key>
	<integer>30</integer>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, Label, esc(exe), esc(log), esc(log))
	return b.Bytes()
}

// Install writes the agent file for exe and (re)starts the agent. If an
// agent was already loaded, it is replaced, so installing again after
// moving magpie points it at the new place.
func (a Agent) Install(exe string) error {
	if !strings.HasPrefix(exe, "/") { // launchd paths are macOS paths, whatever builds this
		return fmt.Errorf("magpie's path %q is not absolute", exe)
	}
	if err := os.MkdirAll(filepath.Dir(a.LogPath()), 0o700); err != nil {
		return fmt.Errorf("creating the log folder: %w", err)
	}
	if err := os.Chmod(filepath.Dir(a.LogPath()), 0o700); err != nil {
		return fmt.Errorf("creating the log folder: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(a.Path()), 0o755); err != nil {
		return fmt.Errorf("creating the LaunchAgents folder: %w", err)
	}
	// launchd refuses agent files others can write.
	if err := writeFile(a.Path(), Plist(exe, a.LogPath()), 0o644); err != nil {
		return err
	}
	if a.loaded() {
		if out, err := a.Run("launchctl", "bootout", a.service()); err != nil {
			return launchctlError("stopping the old agent", out, err)
		}
		// bootout can return before launchd has let go of the agent.
		for i := 0; i < 20 && a.loaded(); i++ {
			pause(250 * time.Millisecond)
		}
	}
	var out []byte
	var err error
	for i := 0; i < 3; i++ {
		if out, err = a.Run("launchctl", "bootstrap", a.domain(), a.Path()); err == nil {
			return nil
		}
		pause(time.Second)
	}
	return launchctlError("starting the agent", out, err)
}

// pause waits between launchctl calls; tests make it instant.
var pause = time.Sleep

// loaded reports whether launchd knows the agent, whatever its file says.
func (a Agent) loaded() bool {
	_, err := a.Run("launchctl", "print", a.service())
	return err == nil
}

// Uninstall stops the agent and removes its file. It reports whether
// there was anything to remove.
func (a Agent) Uninstall() (bool, error) {
	st, err := a.Status()
	if err != nil {
		return false, err
	}
	if st.Loaded {
		if out, err := a.Run("launchctl", "bootout", a.service()); err != nil {
			return false, launchctlError("stopping the agent", out, err)
		}
	}
	err = os.Remove(a.Path())
	if errors.Is(err, fs.ErrNotExist) {
		return st.Loaded, nil
	}
	if err != nil {
		return false, fmt.Errorf("removing %s: %w", a.Path(), err)
	}
	return true, nil
}

// State is what launchd knows about the agent.
type State struct {
	Installed bool   // the agent file exists
	Loaded    bool   // launchd knows the agent
	Running   bool   // its process runs now
	PID       int    // when running
	Program   string // the magpie the agent file runs
	LastExit  string // launchd's words for how it last ended, if it did
}

var (
	// The agent's own fields are indented by one tab; deeper ones
	// (such as its endpoints' state) by more.
	stateRe = regexp.MustCompile(`(?m)^\tstate = (\S+)`)
	pidRe   = regexp.MustCompile(`(?m)^\tpid = (\d+)`)
	exitRe  = regexp.MustCompile(`(?m)^\tlast exit code = (.+)$`)
	progRe  = regexp.MustCompile(`<string>([^<]*)</string>\s*<string>serve</string>`)
)

// Status reads the agent file and asks launchd about the agent.
func (a Agent) Status() (State, error) {
	var st State
	data, err := os.ReadFile(a.Path())
	switch {
	case err == nil:
		st.Installed = true
		if m := progRe.FindSubmatch(data); m != nil {
			st.Program = unescape(string(m[1]))
		}
	case !errors.Is(err, fs.ErrNotExist):
		return st, fmt.Errorf("reading %s: %w", a.Path(), err)
	}
	out, err := a.Run("launchctl", "print", a.service())
	if err != nil {
		return st, nil // launchctl print fails when the agent is not loaded
	}
	st.Loaded = true
	if m := stateRe.FindSubmatch(out); m != nil {
		st.Running = string(m[1]) == "running"
	}
	if m := pidRe.FindSubmatch(out); m != nil {
		st.PID, _ = strconv.Atoi(string(m[1]))
	}
	if m := exitRe.FindSubmatch(out); m != nil {
		st.LastExit = strings.TrimSpace(string(m[1]))
	}
	return st, nil
}

func unescape(s string) string {
	var v string
	if err := xml.Unmarshal([]byte("<s>"+s+"</s>"), &v); err != nil {
		return s
	}
	return v
}

func launchctlError(doing string, out []byte, err error) error {
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		return fmt.Errorf("%s: launchctl: %w", doing, err)
	}
	return fmt.Errorf("%s: launchctl: %v: %s", doing, err, msg)
}

// writeFile writes data through a temporary file and a rename, so a
// crash never leaves half an agent file.
func writeFile(path string, data []byte, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pixmagpie-*.plist")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// Exec runs the real program.
func Exec(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

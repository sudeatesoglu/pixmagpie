// Package osascript shows notifications on macOS through osascript, so
// it needs no cgo (ADR-0005). The text of a notice never becomes part
// of the script: the script is a constant and the texts travel as
// arguments after "--", which AppleScript reads as data (item 1 and
// item 2 of argv), so quotes or backslashes in them cannot run as
// AppleScript, and a text that starts with "-" is not read as an option.
package osascript

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/notify"
)

// Path is the program that runs the script, by absolute path so a
// program of the same name earlier in PATH is never run.
const Path = "/usr/bin/osascript"

// script is the constant script, one line for each -e. Its first
// argument is the body and its second the title. It is not exported,
// so no other package can change it.
var script = []string{
	"on run argv",
	"display notification (item 1 of argv) with title (item 2 of argv)",
	"end run",
}

// Timeout is how long a notice may take to show.
const Timeout = 5 * time.Second

// Runner runs a program and returns what it printed (stdout and
// stderr). Tests give a fake.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Notifier shows notices with osascript. It implements notify.Notifier.
type Notifier struct {
	// Run defaults to Exec.
	Run Runner
}

var _ notify.Notifier = Notifier{}

// Notify shows m. Text is cleaned first (see notify.Clean).
func (n Notifier) Notify(ctx context.Context, m notify.Message) error {
	run := n.Run
	if run == nil {
		run = Exec
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	title := notify.Clean(m.Title)
	if title == "" {
		title = notify.Title
	}
	if out, err := run(ctx, Path, args(script, notify.Clean(m.Body), title)...); err != nil {
		return fmt.Errorf("osascript: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// args is osascript's command line for a script and the two texts. The
// "--" comes before the texts: without it a text that starts with "-"
// would be read as an option.
func args(lines []string, body, title string) []string {
	out := make([]string, 0, 2*len(lines)+3)
	for _, line := range lines {
		out = append(out, "-e", line)
	}
	return append(out, "--", body, title)
}

// Exec is the real Runner.
func Exec(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = ChildEnv(os.Environ())
	return cmd.CombinedOutput()
}

// ChildEnv keeps only the search path, the home folder and the
// language settings from the environment, so nothing else from magpie
// serve's environment (a token, a key) reaches the child. The texts
// do not travel in the environment: osascript reads environment values
// as MacRoman text, which garbles anything beyond ASCII.
func ChildEnv(environ []string) []string {
	var out []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if name == "PATH" || name == "HOME" || name == "LANG" || strings.HasPrefix(name, "LC_") {
			out = append(out, kv)
		}
	}
	return out
}

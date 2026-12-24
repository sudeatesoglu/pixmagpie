// Package osascript shows notifications on macOS through osascript, so
// it needs no cgo (ADR-0005). The text of a notice never becomes part
// of the script: the script is a constant and the text travels in
// environment variables, so quotes or backslashes in it cannot run as
// AppleScript.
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

// Script reads the title and the body from the environment.
const Script = `display notification (system attribute "MAGPIE_BODY") with title (system attribute "MAGPIE_TITLE")`

// Timeout is how long a notice may take to show.
const Timeout = 5 * time.Second

// Runner runs a program with extra environment variables and returns
// what it printed (stdout and stderr). Tests give a fake.
type Runner func(ctx context.Context, env []string, name string, args ...string) ([]byte, error)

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
	env := []string{"MAGPIE_TITLE=" + title, "MAGPIE_BODY=" + notify.Clean(m.Body)}
	if out, err := run(ctx, env, Path, "-e", Script); err != nil {
		return fmt.Errorf("osascript: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Exec is the real Runner.
func Exec(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(ChildEnv(os.Environ()), env...)
	return cmd.CombinedOutput()
}

// ChildEnv keeps only what osascript needs from the environment (the
// search path, the home folder, the language, and the text encoding
// macOS reads for non-ASCII text), so nothing else from magpie
// serve's environment reaches the child. TMPDIR, USER and the like are
// left out on purpose: macOS finds the temporary folder and the user
// by itself. If a notice with non-ASCII text ever shows wrong, this is
// the first place to look.
func ChildEnv(environ []string) []string {
	var out []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if name == "PATH" || name == "HOME" || name == "LANG" || name == "__CF_USER_TEXT_ENCODING" || strings.HasPrefix(name, "LC_") {
			out = append(out, kv)
		}
	}
	return out
}

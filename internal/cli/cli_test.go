package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
	"github.com/sudeatesoglu/pixmagpie/internal/version"
)

// run calls Run like main does, but with buffers in place of the
// terminal, and returns what was written.
func run(t *testing.T, args ...string) (code exitcode.Code, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	code = Run(args, Streams{Out: &o, Err: &e})
	return code, o.String(), e.String()
}

func TestRun(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		code    exitcode.Code
		outHas  string
		errHas  string
		errNone bool
	}{
		{name: "no command shows help", args: nil, code: exitcode.OK, outHas: "Available Commands", errNone: true},
		{name: "help", args: []string{"help"}, code: exitcode.OK, outHas: "Available Commands", errNone: true},
		{name: "help for a command", args: []string{"help", "version"}, code: exitcode.OK, outHas: "Print the magpie version", errNone: true},
		{name: "version", args: []string{"version"}, code: exitcode.OK, outHas: "magpie dev (", errNone: true},
		{name: "unknown command", args: []string{"fly"}, code: exitcode.Usage, errHas: `unknown command "fly"`},
		{name: "unknown flag", args: []string{"version", "--loud"}, code: exitcode.Usage, errHas: "unknown flag: --loud"},
		{name: "extra argument", args: []string{"version", "now"}, code: exitcode.Usage, errHas: "magpie help"},
		{name: "unknown help topic", args: []string{"help", "fly"}, code: exitcode.Usage, errHas: `unknown help topic "fly"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := run(t, tt.args...)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d (stderr: %q)", code, tt.code, errOut)
			}
			if !strings.Contains(out, tt.outHas) {
				t.Errorf("stdout = %q, want it to contain %q", out, tt.outHas)
			}
			if !strings.Contains(errOut, tt.errHas) {
				t.Errorf("stderr = %q, want it to contain %q", errOut, tt.errHas)
			}
			if tt.errNone && errOut != "" {
				t.Errorf("stderr = %q, want nothing", errOut)
			}
		})
	}
}

func TestHumanVersion(t *testing.T) {
	tests := []struct {
		info version.Info
		want string
	}{
		{version.Info{Version: "dev", Commit: "unknown"}, "magpie dev (commit unknown)"},
		{version.Info{Version: "v0.1.0", Commit: "abc123", GoVersion: "go1.27.5"}, "magpie v0.1.0 (commit abc123, go1.27.5)"},
		{version.Info{Version: "dev", Commit: "abc123", Modified: true, GoVersion: "go1.27.5"}, "magpie dev (commit abc123, modified, go1.27.5)"},
	}
	for _, tt := range tests {
		if got := humanVersion(tt.info); got != tt.want {
			t.Errorf("humanVersion(%+v) = %q, want %q", tt.info, got, tt.want)
		}
	}
}

// asFailed turns a plain error into Failed and keeps an *Error as it
// is. Run counts on this: only cobra's own parse errors reach it
// unclassified.
func TestAsFailed(t *testing.T) {
	hook := func(err error) func(*cobra.Command, []string) error {
		return asFailed(func(*cobra.Command, []string) error { return err })
	}

	if err := hook(nil)(nil, nil); err != nil {
		t.Errorf("nil error became %v", err)
	}

	var cliErr *Error
	err := hook(errors.New("device did not answer"))(nil, nil)
	if !errors.As(err, &cliErr) || cliErr.Code != exitcode.Failed || cliErr.Message != "device did not answer" {
		t.Errorf("plain error became %#v, want Failed with the same message", err)
	}

	usage := usageError("missing file")
	if err := hook(usage)(nil, nil); err != usage {
		t.Errorf("*Error became %#v, want it unchanged", err)
	}
}

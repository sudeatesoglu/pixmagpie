// Package cli is the command-line layer of pixmagpie: it parses
// arguments, calls the other packages and prints results.
//
// It is the only package that knows about cobra and terminal output.
// Other packages return values and errors; this package decides how
// they look.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
	"github.com/sudeatesoglu/pixmagpie/internal/service"
)

// Streams are where commands write. They are passed in rather than
// taken from os.Stdout and os.Stderr, so tests can capture the output.
type Streams struct {
	Out io.Writer
	Err io.Writer
}

// Error is an error the CLI expects and knows how to report: it
// carries the exit code to end with.
type Error struct {
	Code    exitcode.Code
	Message string
	// Setup marks a problem with magpie's own settings (no Pixoo saved,
	// a saved address that is not an address) rather than with what
	// was asked.
	Setup bool
	// Kind is how magpie serve sorted the failure, when it came back
	// through the service; empty otherwise.
	Kind service.Kind
}

func (e *Error) Error() string { return e.Message }

func usageError(msg string) *Error {
	return &Error{Code: exitcode.Usage, Message: msg}
}

// Run executes magpie with args (without the program name) and
// returns the exit code. It never calls os.Exit, so tests can call it.
func Run(args []string, s Streams) exitcode.Code {
	// The first Ctrl-C cancels the command's context, so long work such
	// as an upload stops cleanly between steps. Handling ends right
	// after, so a second Ctrl-C ends the program at once.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM) // launchd stops with SIGTERM
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()
	return runWith(ctx, args, s, realDeps())
}

// runWith is Run with the outside world passed in: tests give it a
// settings file in a temporary folder and fake devices.
func runWith(ctx context.Context, args []string, s Streams, d deps) exitcode.Code {
	root := newRootCmd(s, d)
	root.SetArgs(args)

	err := root.ExecuteContext(ctx)
	if err == nil {
		return exitcode.OK
	}

	var cliErr *Error
	if !errors.As(err, &cliErr) {
		// Every command hook is wrapped (see classifyErrors), so an
		// error that is not an *Error came from cobra itself while
		// parsing the command line: an unknown command, wrong args.
		cliErr = usageError(err.Error())
	}
	fmt.Fprintf(s.Err, "magpie: %s\n", cliErr.Message)
	if cliErr.Code == exitcode.Usage {
		fmt.Fprintln(s.Err, "Run 'magpie help' to see the commands.")
	}
	return cliErr.Code
}

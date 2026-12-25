package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/retry"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
	"github.com/sudeatesoglu/pixmagpie/internal/service"
)

// viaServe is the target source of an action that magpie serve ran.
const viaServe = "magpie serve"

// viaService runs the action through magpie serve when it runs.
// handled is false when there is no service to ask: the caller then
// talks to the device itself. A service that is there but slow is
// asked again and never gone around, so the two never race.
func viaService(ctx context.Context, s Streams, d deps, name string, in actions.Input, o runOpts) (res actions.Result, handled bool, err error) {
	path, err := d.servicePath()
	if err != nil {
		return res, false, nil
	}
	svc, err := config.LoadService(path)
	if err != nil || svc.Addr == "" || svc.Token == "" {
		return res, false, nil
	}
	c := service.NewClient(svc.Addr, svc.Token)
	c.Quiet = o.quiet
	err = retry.Do(ctx, retry.Default, retry.Options{
		Retryable: func(err error) bool { return errors.Is(err, service.ErrBusy) },
		OnRetry: func(a retry.Attempt) {
			fmt.Fprintf(s.Err, "magpie serve is busy; trying again (%d of %d)...\n", a.Number+1, a.Of)
		},
	}, c.Hello)
	switch {
	case err == nil:
	case errors.Is(err, service.ErrNotRunning):
		return res, false, nil
	case errors.Is(err, service.ErrImpostor):
		// Not ours: keep the token, and talk to the Pixoo directly.
		fmt.Fprintf(s.Err, "Warning: something other than magpie serve answers at %s; not using it.\n", svc.Addr)
		return res, false, nil
	case errors.Is(err, context.Canceled):
		return res, true, err
	case errors.Is(err, service.ErrTooOld):
		return res, true, fmt.Errorf("%w (or run this command with --direct)", err)
	default:
		return res, true, fmt.Errorf("%w\nIf it is stuck, stop it and start it again, or run this command with --direct", err)
	}

	// Pictures travel as bytes: the service never opens a path.
	var picture []byte
	if p, ok := in["file"]; ok {
		if picture, err = imagefile.Read(p); err != nil {
			return res, true, err
		}
		in = maps.Clone(in)
		delete(in, "file")
		if o.progress {
			fmt.Fprintln(s.Out, "Sending it through magpie serve...")
		}
	}
	// No deadline of our own: the service bounds the device work with
	// the same limits (and may wait its turn behind an upload, or look
	// for a Pixoo that moved). Ctrl-C stops the waiting.
	rep, err := c.Run(ctx, name, in, picture)
	var se *service.Error
	switch {
	case err == nil:
		printNotes(s, rep.Notes)
		return actions.Result{Text: rep.Text, Values: rep.Values}, true, nil
	case errors.As(err, &se):
		printNotes(s, se.Notes)
		code := exitcode.Code(se.Exit)
		if code != exitcode.Failed && code != exitcode.Usage {
			code = exitcode.Failed
			if se.Kind == service.KindBadInput || se.Kind == service.KindUnknown {
				code = exitcode.Usage
			}
		}
		return res, true, &Error{Code: code, Message: se.Message, Setup: se.Kind == service.KindSetup, Kind: se.Kind}
	case errors.Is(err, context.Canceled) && picture != nil:
		return res, true, fmt.Errorf("%w; magpie serve finishes sending what it started", err)
	default:
		return res, true, err
	}
}

// printNotes shows what the action had to say on the service's side.
func printNotes(s Streams, notes []string) {
	for _, n := range notes {
		fmt.Fprintln(s.Err, n)
	}
}

// exitOf is the exit code an error ends a command with in-process.
func exitOf(err error) int {
	var ce *Error
	if errors.As(err, &ce) {
		return int(ce.Code)
	}
	return int(exitcode.Failed)
}

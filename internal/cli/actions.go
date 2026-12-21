package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/pixoo"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
)

// registry is built once: the built-in actions are fixed, so a mistake
// in them is a bug that every test run finds.
var registry = func() *actions.Registry {
	r, err := actions.NewRegistry(actions.Builtin()...)
	if err != nil {
		panic(err)
	}
	return r
}()

// runOpts says how a command runs its action.
type runOpts struct {
	// timeout bounds the whole action; 0 means none (uploads take as
	// long as they take, and Ctrl-C stops them).
	timeout time.Duration
	// progress shows upload messages and a frame counter.
	progress bool
}

// runAction checks the input, finds the device and runs one action
// in-process. It returns the target too, for messages that name where
// the address came from.
func runAction(ctx context.Context, s Streams, d deps, addrFlag, name string, in actions.Input, o runOpts) (actions.Result, target, error) {
	if err := registry.Check(name, in); err != nil {
		return actions.Result{}, target{}, inputError(err)
	}
	t, err := resolve(d, addrFlag)
	if err != nil {
		return actions.Result{}, t, err
	}
	env := baseEnv(s, d)
	env.Device = t.dev
	if o.progress {
		env.Info = func(msg string) { fmt.Fprintln(s.Out, msg) }
		env.Progress = func(sent, total int) {
			fmt.Fprintf(s.Out, "\rSent %d of %d", sent, total)
			if sent == total {
				fmt.Fprintln(s.Out)
			}
		}
	}
	if o.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.timeout)
		defer cancel()
	}
	res, err := registry.Run(ctx, env, name, in)
	if err != nil {
		if errors.Is(err, context.Canceled) && o.progress {
			fmt.Fprintln(s.Out) // end the "Sent n of m" line
		}
		return res, t, t.explain(inputError(err))
	}
	return res, t, nil
}

// baseEnv is the environment every action gets, before the device.
func baseEnv(s Streams, d deps) actions.Env {
	return actions.Env{
		Pictures:        d.pictures,
		MaxFrames:       pixoo.MaxFrames,
		FrameUploadTime: pixoo.FrameUploadTime,
		Warn:            func(msg string) { fmt.Fprintln(s.Err, msg) },
	}
}

// inputError turns an error about the user's input into a usage error
// (exit code 2); other errors pass through.
func inputError(err error) error {
	if errors.Is(err, actions.ErrBadInput) || errors.Is(err, actions.ErrUnknown) {
		return usageError(cleanInputError(err))
	}
	return err
}

// cleanInputError drops the "bad input: " prefix from every line, so
// messages read as advice.
func cleanInputError(err error) string {
	lines := strings.Split(err.Error(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimPrefix(l, actions.ErrBadInput.Error()+": ")
	}
	return strings.Join(lines, "\n")
}

func newActionsCmd(s Streams) *cobra.Command {
	return &cobra.Command{
		Use:   "actions",
		Short: "List the actions that hotkeys, the menu bar and other programs can run",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			for _, a := range registry.List() {
				fmt.Fprintf(s.Out, "%-12s %s\n", a.Name, a.Summary)
				for _, p := range a.Params {
					req := ""
					if p.Required {
						req = ", required"
					}
					fmt.Fprintf(s.Out, "  %s=…  %s%s\n", p.Name, p.Help, req)
				}
			}
			return nil
		},
	}
}

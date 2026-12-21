package cli

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/pixoo"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/retry"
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
	t, err := resolve(s, d, addrFlag)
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
	// Each run gets the whole timeout: a run at a new address must not
	// inherit a clock the first run used up.
	run := func() (actions.Result, error) {
		runCtx := ctx
		if o.timeout > 0 {
			var cancel context.CancelFunc
			runCtx, cancel = context.WithTimeout(ctx, o.timeout)
			defer cancel()
		}
		return registry.Run(runCtx, env, name, in)
	}
	res, err := run()
	if errors.Is(err, device.ErrUnreachable) && t.source == "saved" && ctx.Err() == nil {
		// The router may have given the Pixoo a new address (ADR-0006):
		// look once, and if exactly one Pixoo answers elsewhere, save
		// it and run the action there.
		if moved, ok := relocate(ctx, s, d, t.addr); ok {
			t.addr = moved
			if t.dev, err = d.open(moved, func(msg string) { fmt.Fprintln(s.Err, msg) }); err != nil {
				return res, t, err
			}
			env.Device = t.dev
			fmt.Fprintln(s.Err, "Trying again there.")
			res, err = run()
		}
	}
	if err != nil {
		if errors.Is(err, context.Canceled) && o.progress {
			fmt.Fprintln(s.Out) // end the "Sent n of m" line
		}
		return res, t, t.explain(inputError(err))
	}
	return res, t, nil
}

// relocateTimeout bounds the search for a Pixoo that moved; a search
// of one home network takes about ten seconds.
const relocateTimeout = 30 * time.Second

// relocate looks for a Pixoo on the local networks after the one at
// old stopped answering. It saves and returns the new address when
// exactly one Pixoo answers at another address.
func relocate(parent context.Context, s Streams, d deps, old string) (string, bool) {
	nets, err := d.networks()
	if err != nil || len(nets) == 0 {
		return "", false
	}
	fmt.Fprintln(s.Err, "The Pixoo did not answer at its saved address; looking for it on the network...")
	var hosts []netip.Addr
	for _, n := range nets {
		hosts = append(hosts, n.Hosts...)
	}
	ctx, cancel := context.WithTimeout(parent, relocateTimeout)
	defer cancel()
	found := d.find(ctx, hosts)
	if ctx.Err() != nil {
		return "", false // Ctrl-C, or the search ran out of time
	}
	if len(found) != 1 {
		if len(found) > 1 {
			fmt.Fprintln(s.Err, "More than one Pixoo answered; 'magpie device find' lists them.")
		}
		return "", false
	}
	addr := found[0].Address()
	if addr == old {
		return "", false // it answers at the same address now; nothing moved
	}
	if err := saveDevice(Streams{Out: s.Err, Err: s.Err}, d, addr); err != nil {
		fmt.Fprintf(s.Err, "Found it at %s but could not save that: %v\n", addr, err)
		return addr, true
	}
	return addr, true
}

// retryMessage tells a person waiting why nothing happened yet.
func retryMessage(a retry.Attempt) string {
	what := "did not answer"
	if !errors.Is(a.Err, device.ErrUnreachable) {
		what = "had a problem"
	}
	return fmt.Sprintf("The Pixoo %s; trying again (%d of %d)...", what, a.Number+1, a.Of)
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

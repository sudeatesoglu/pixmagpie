package cli

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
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

// globals are the flags every command shares.
type globals struct {
	device string // --device
	direct bool   // --direct
}

// runOpts says how a command runs its action.
type runOpts struct {
	// timeout bounds the whole action; 0 means none (uploads take as
	// long as they take, and Ctrl-C stops them).
	timeout time.Duration
	// progress shows upload messages and a frame counter.
	progress bool
	// pictures, if set, replaces where the action reads pictures from
	// (the service passes uploaded bytes).
	pictures actions.Pictures
	// quiet asks magpie serve to leave no log line for this run.
	quiet bool
}

// actionTimeout is how long an action may take: device reads and
// settings are quick; an upload takes as long as its frames need, and
// Ctrl-C stops it.
func actionTimeout(name string) time.Duration {
	if name == "show" {
		return 0
	}
	return commandTimeout
}

// runAction checks the input, finds the device and runs one action
// in-process. It returns the target too, for messages that name where
// the address came from.
func runAction(ctx context.Context, s Streams, d deps, g globals, name string, in actions.Input, o runOpts) (actions.Result, target, error) {
	if err := registry.Check(name, in); err != nil {
		return actions.Result{}, target{}, inputError(err)
	}
	// A running service owns the device (ADR-0004), unless this run
	// names a device of its own or asks to go direct. $MAGPIE_DEVICE
	// does not count: set in a shell profile, it would race the service
	// on every command.
	if !g.direct && strings.TrimSpace(g.device) == "" {
		if res, handled, err := viaService(ctx, s, d, name, in, o); handled {
			return res, target{source: viaServe}, err
		}
	}
	// An action that never uses the device (the feed actions) runs
	// without looking for one, so it works before a Pixoo is set up.
	if a, _ := registry.Get(name); a.NoDevice {
		res, err := registry.Run(ctx, baseEnv(s, d), name, in)
		return res, target{}, inputError(err)
	}
	t, err := resolve(s, d, g.device)
	if err != nil {
		return actions.Result{}, t, err
	}
	env := baseEnv(s, d)
	env.Device = t.dev
	if o.pictures != nil {
		env.Pictures = o.pictures
	}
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
		res, err := registry.Run(runCtx, env, name, in)
		// Our own time limit ran out while the device kept silent: that
		// is no answer, not something the user cancelled.
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			err = fmt.Errorf("%w (no answer within %s)", device.ErrUnreachable, o.timeout)
		}
		return res, err
	}
	res, err := run()
	if errors.Is(err, device.ErrUnreachable) && t.source == "saved" && ctx.Err() == nil {
		// The router may have given the Pixoo a new address (ADR-0006):
		// look once, and if exactly one Pixoo answers elsewhere, save
		// it and run the action there.
		if moved, ok := relocate(ctx, s, d, t.addr); ok {
			t.addr = moved
			if t.dev, err = d.open(moved, openOpts{notice: func(msg string) { fmt.Fprintln(s.Err, msg) }}); err != nil {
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

// relocate looks for the saved Pixoo on the local networks after its
// address stopped answering. It saves and returns the new address only
// when a Pixoo with the saved identity answers elsewhere: another
// Pixoo in the house is never taken for it.
func relocate(parent context.Context, s Streams, d deps, old string) (string, bool) {
	oldAt, ok := literalAddr(old)
	if !ok {
		return "", false // a host name: the name follows the device, not us
	}
	path, err := d.configPath()
	if err != nil {
		return "", false
	}
	c, err := config.Load(path)
	if err != nil {
		return "", false
	}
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
	if c.DeviceID == "" {
		// Saved before magpie kept identities: it cannot tell whether a
		// Pixoo it finds is this one.
		if len(found) > 0 {
			fmt.Fprintln(s.Err, "A Pixoo answers elsewhere, but magpie cannot tell whether it is the same one; 'magpie device find' lists what answers.")
		}
		return "", false
	}
	i := slices.IndexFunc(found, func(f pixoo.Found) bool { return f.Status.ID == c.DeviceID })
	if i < 0 {
		if len(found) > 0 {
			fmt.Fprintln(s.Err, "Other Pixoos answer, but not this one; 'magpie device find' lists them.")
		}
		return "", false
	}
	f := found[i]
	if f.Addr == oldAt {
		return "", false // it answers at the same address now; nothing moved
	}
	addr := f.Address()
	if err := saveDevice(Streams{Out: s.Err, Err: s.Err}, d, addr, f.Status.ID); err != nil {
		fmt.Fprintf(s.Err, "Found it at %s but could not save that: %v\n", addr, err)
		return addr, true
	}
	return addr, true
}

// literalAddr reads an IP address, with or without a port, as the
// address and port magpie would talk to; host names are not literal.
func literalAddr(s string) (netip.AddrPort, bool) {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap, true
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.AddrPort{}, false
	}
	port, _ := strconv.Atoi(pixoo.DefaultPort)
	return netip.AddrPortFrom(a, uint16(port)), true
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

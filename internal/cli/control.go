package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

// deviceEnv names the environment variable that picks the device for
// one shell session, between the --device flag and the saved address.
const deviceEnv = "MAGPIE_DEVICE"

// commandTimeout bounds one command's talk with the device, retries
// included (they stop starting after 15 s; see retry.Default). Reads
// take milliseconds; this only matters when the device does not answer.
// It is a variable so tests can shorten it.
var commandTimeout = 25 * time.Second

// target is the device a command talks to and how it was chosen, so
// error messages can say where the address came from.
type target struct {
	dev    device.Device
	addr   string
	source string
	goos   string // the operating system, for its own hints
}

// resolve picks the address: --device, then $MAGPIE_DEVICE, then the
// saved one. Retry messages go to s.Err.
func resolve(s Streams, d deps, flag string) (target, error) {
	addr, source := strings.TrimSpace(flag), "--device"
	if addr == "" {
		addr, source = strings.TrimSpace(d.getenv(deviceEnv)), "$"+deviceEnv
	}
	if addr == "" {
		path, err := d.configPath()
		if err != nil {
			return target{}, err
		}
		c, err := config.Load(path)
		if err != nil {
			return target{}, err
		}
		addr, source = c.Device, "saved"
	}
	if addr == "" {
		return target{}, &Error{Code: exitcode.Failed, Setup: true,
			Message: "no Pixoo yet: run 'magpie device find', or 'magpie device set <address>'"}
	}
	dev, err := d.open(addr, openOpts{notice: func(msg string) { fmt.Fprintln(s.Err, msg) }})
	if err != nil {
		return target{}, &Error{Code: exitcode.Usage, Setup: true, Message: fmt.Sprintf("%s (from %s)", err, source)}
	}
	return target{dev: dev, addr: addr, source: source, goos: d.goos}, nil
}

// explain turns a device error into what the user can do about it.
// It names where the address came from but not the address itself:
// people paste errors into public issues.
func (t target) explain(err error) error {
	var refused *device.Error
	switch {
	case errors.Is(err, device.ErrUnreachable):
		hint := "Check that it is on and on the same Wi-Fi as this computer."
		if t.source == "saved" {
			hint += " Its address may have changed: 'magpie device find' looks for it again."
		}
		if t.goos == "darwin" && blockedByMacOS(err) {
			hint += "\n" + localNetworkHint
		}
		return fmt.Errorf("could not reach the Pixoo (%s address): %w\n%s", t.source, err, hint)
	case errors.As(err, &refused):
		return fmt.Errorf("the Pixoo (%s address) refused: %w", t.source, err)
	default:
		return err
	}
}

// localNetworkHint says where macOS lets magpie talk to the Pixoo.
const localNetworkHint = "On macOS, magpie needs the Local Network permission: System Settings > " +
	"Privacy & Security > Local Network > magpie (or the terminal app you run it from)."

// blockedByMacOS reports whether err looks like macOS's Local Network
// privacy refusing the connection, which shows up as these two errors.
func blockedByMacOS(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "no route to host") || strings.Contains(msg, "host is down")
}

func newStatusCmd(s Streams, d deps, g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show whether the Pixoo answers and what it is showing",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, t, err := runAction(cmd.Context(), s, d, *g, "status", nil, runOpts{timeout: commandTimeout})
			if err != nil {
				return err
			}
			if t.source == viaServe {
				fmt.Fprintln(s.Out, "Pixoo (through magpie serve)")
			} else {
				fmt.Fprintf(s.Out, "Pixoo at %s (%s address)\n", t.addr, t.source)
			}
			for _, l := range strings.Split(res.Text, "\n") {
				fmt.Fprintf(s.Out, "  %s\n", l)
			}
			return nil
		},
	}
}

func newBrightnessCmd(s Streams, d deps, g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "brightness [0-100]",
		Short: "Show or set the screen brightness",
		Args:  maxArgs(1, "give one number from 0 to 100, for example: magpie brightness 60"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return printAction(cmd.Context(), s, d, *g, "brightness", inputFrom("level", args))
		},
	}
}

func newChannelCmd(s Streams, d deps, g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "channel [clock|cloud|visualizer|custom]",
		Short: "Show or switch the Pixoo's own screen",
		Long: "Switches between the Pixoo's own screens: the clock faces, the\n" +
			"cloud gallery, the music visualizer and the custom pages. With no\n" +
			"name, shows which one is on.",
		Args:      maxArgs(1, "give one channel: clock, cloud, visualizer or custom"),
		ValidArgs: []string{"clock", "cloud", "visualizer", "custom"},
		RunE: func(cmd *cobra.Command, args []string) error {
			return printAction(cmd.Context(), s, d, *g, "channel", inputFrom("name", args))
		},
	}
}

// printAction runs a quick action and prints its sentence.
func printAction(ctx context.Context, s Streams, d deps, g globals, name string, in actions.Input) error {
	res, _, err := runAction(ctx, s, d, g, name, in, runOpts{timeout: commandTimeout})
	if err != nil {
		return err
	}
	fmt.Fprintln(s.Out, res.Text)
	return nil
}

// inputFrom puts an optional positional argument under param.
func inputFrom(param string, args []string) actions.Input {
	if len(args) == 0 {
		return nil
	}
	return actions.Input{param: args[0]}
}

// maxArgs is cobra.MaximumNArgs with a message that says what to type.
func maxArgs(n int, hint string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) > n {
			return usageError(hint)
		}
		return nil
	}
}

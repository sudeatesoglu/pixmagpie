package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
)

// deviceEnv names the environment variable that picks the device for
// one shell session, between the --device flag and the saved address.
const deviceEnv = "MAGPIE_DEVICE"

// commandTimeout bounds one command's talk with the device. Reads take
// milliseconds; this only matters when the device does not answer.
const commandTimeout = 15 * time.Second

// target is the device a command talks to and how it was chosen, so
// error messages can say where the address came from.
type target struct {
	dev    device.Device
	addr   string
	source string
}

// resolve picks the address: --device, then $MAGPIE_DEVICE, then the
// saved one.
func resolve(d deps, flag string) (target, error) {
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
		return target{}, errors.New("no Pixoo yet: run 'magpie device find', or 'magpie device set <address>'")
	}
	dev, err := d.open(addr)
	if err != nil {
		return target{}, usageError(fmt.Sprintf("%s (from %s)", err, source))
	}
	return target{dev: dev, addr: addr, source: source}, nil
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
		return fmt.Errorf("could not reach the Pixoo (%s address): %w\n%s", t.source, err, hint)
	case errors.As(err, &refused):
		return fmt.Errorf("the Pixoo (%s address) refused: %w", t.source, err)
	default:
		return err
	}
}

func newStatusCmd(s Streams, d deps, addr *string) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show whether the Pixoo answers and what it is showing",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			t, err := resolve(d, *addr)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), commandTimeout)
			defer cancel()
			st, err := t.dev.Status(ctx)
			if err != nil {
				return t.explain(err)
			}
			fmt.Fprintf(s.Out, "Pixoo at %s (%s address)\n", t.addr, t.source)
			fmt.Fprintln(s.Out, "  answers:    yes")
			fmt.Fprintf(s.Out, "  channel:    %s\n", st.Channel)
			fmt.Fprintf(s.Out, "  brightness: %d\n", st.Brightness)
			return nil
		},
	}
}

func newBrightnessCmd(s Streams, d deps, addr *string) *cobra.Command {
	return &cobra.Command{
		Use:   "brightness [0-100]",
		Short: "Show or set the screen brightness",
		Args:  maxArgs(1, "give one number from 0 to 100, for example: magpie brightness 60"),
		RunE: func(cmd *cobra.Command, args []string) error {
			var want int
			if len(args) == 1 {
				n, err := strconv.Atoi(strings.TrimSuffix(args[0], "%"))
				if err != nil || n < 0 || n > 100 {
					return usageError(fmt.Sprintf("brightness %q: give a number from 0 to 100", args[0]))
				}
				want = n
			}
			t, err := resolve(d, *addr)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), commandTimeout)
			defer cancel()
			if len(args) == 0 {
				st, err := t.dev.Status(ctx)
				if err != nil {
					return t.explain(err)
				}
				fmt.Fprintf(s.Out, "Brightness is %d.\n", st.Brightness)
				return nil
			}
			if err := t.dev.SetBrightness(ctx, want); err != nil {
				return t.explain(err)
			}
			fmt.Fprintf(s.Out, "Brightness set to %d.\n", want)
			return nil
		},
	}
}

func newChannelCmd(s Streams, d deps, addr *string) *cobra.Command {
	return &cobra.Command{
		Use:   "channel [clock|cloud|visualizer|custom]",
		Short: "Show or switch the Pixoo's own screen",
		Long: "Switches between the Pixoo's own screens: the clock faces, the\n" +
			"cloud gallery, the music visualizer and the custom pages. With no\n" +
			"name, shows which one is on.",
		Args:      maxArgs(1, "give one channel: clock, cloud, visualizer or custom"),
		ValidArgs: []string{"clock", "cloud", "visualizer", "custom"},
		RunE: func(cmd *cobra.Command, args []string) error {
			var want device.Channel
			if len(args) == 1 {
				c, err := device.ParseChannel(strings.ToLower(args[0]))
				if err != nil {
					return usageError(err.Error())
				}
				want = c
			}
			t, err := resolve(d, *addr)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), commandTimeout)
			defer cancel()
			if len(args) == 0 {
				st, err := t.dev.Status(ctx)
				if err != nil {
					return t.explain(err)
				}
				fmt.Fprintf(s.Out, "Showing the %s channel.\n", st.Channel)
				return nil
			}
			if err := t.dev.SetChannel(ctx, want); err != nil {
				return t.explain(err)
			}
			fmt.Fprintf(s.Out, "Switched to the %s channel.\n", want)
			return nil
		},
	}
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

package cli

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
)

func newDeviceCmd(s Streams, d deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "device",
		Short: "Find your Pixoo or tell magpie where it is",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(newDeviceFindCmd(s, d), newDeviceSetCmd(s, d))
	return cmd
}

func newDeviceFindCmd(s Streams, d deps) *cobra.Command {
	return &cobra.Command{
		Use:   "find",
		Short: "Look for a Pixoo on your local network",
		Long: "Asks every address on your local network whether it is a Pixoo.\n" +
			"If exactly one answers, magpie saves its address and uses it from\n" +
			"now on. Your computer and the Pixoo must be on the same Wi-Fi.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return deviceFind(cmd.Context(), s, d)
		},
	}
}

func deviceFind(ctx context.Context, s Streams, d deps) error {
	nets, err := d.networks()
	if err != nil {
		return fmt.Errorf("reading this computer's networks: %w", err)
	}
	if len(nets) == 0 {
		return errors.New("this computer is not on a local network (no private IPv4 address); " +
			"connect to the same Wi-Fi as the Pixoo, or give its address with 'magpie device set <address>'")
	}

	var hosts []netip.Addr
	for _, n := range nets {
		fmt.Fprintf(s.Out, "Looking for a Pixoo on %s (%d addresses)...\n", n.Prefix, len(n.Hosts))
		if n.Narrowed {
			fmt.Fprintln(s.Out, "  Your network is bigger than this; only the addresses closest to this computer are checked.")
		}
		hosts = append(hosts, n.Hosts...)
	}
	found := d.find(ctx, hosts)
	if err := ctx.Err(); err != nil {
		return err
	}

	switch len(found) {
	case 0:
		return errors.New("no Pixoo answered. Check that:\n" +
			"  - the Pixoo is switched on and its screen is not off\n" +
			"  - it is on the same Wi-Fi as this computer (guest networks often keep devices apart)\n" +
			"  - no firewall or VPN on this computer blocks local connections\n" +
			"You can also type the address from the Divoom app (device settings): magpie device set <address>")
	case 1:
		f := found[0]
		fmt.Fprintf(s.Out, "Found a Pixoo at %s (%s).\n", f.Address(), describe(f.Status))
		return saveDevice(s, d, f.Address(), f.Status.ID)
	default:
		fmt.Fprintf(s.Out, "Found %d devices that answer like a Pixoo:\n", len(found))
		for _, f := range found {
			fmt.Fprintf(s.Out, "  %s (%s)\n", f.Address(), describe(f.Status))
		}
		fmt.Fprintln(s.Out, "Pick one with: magpie device set <address>")
		return nil
	}
}

func newDeviceSetCmd(s Streams, d deps) *cobra.Command {
	return &cobra.Command{
		Use:   "set <address>",
		Short: "Use the Pixoo at this address",
		Long: "Saves the Pixoo's address: an IP address or host name, with :port\n" +
			"if it is not 9000. The Divoom app shows the IP in the device settings.",
		Args: exactArgs(1, "give the Pixoo's address, for example: magpie device set 192.168.1.50"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return deviceSet(cmd.Context(), s, d, args[0])
		},
	}
}

func deviceSet(ctx context.Context, s Streams, d deps, addr string) error {
	addr = strings.TrimSpace(addr)
	dev, err := d.open(addr, openOpts{once: true}) // a quick look, not a wait
	if err != nil {
		return usageError(err.Error())
	}
	sctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	st, err := dev.Status(sctx)
	// Saved either way: the Pixoo may be off right now. Its identity is
	// known only if it answered.
	if serr := saveDevice(s, d, addr, st.ID); serr != nil {
		return serr
	}
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		err = fmt.Errorf("%w (no answer in time)", device.ErrUnreachable)
	}
	if err != nil {
		fmt.Fprintf(s.Err, "Warning: it did not answer just now (%v).\n"+
			"Check that the Pixoo is on and on the same Wi-Fi as this computer.\n", err)
		return nil
	}
	fmt.Fprintf(s.Out, "It answered: %s.\n", describe(st))
	return nil
}

// saveDevice saves addr, and id when known.
func saveDevice(s Streams, d deps, addr, id string) error {
	path, err := d.configPath()
	if err != nil {
		return err
	}
	c, err := config.Load(path)
	if errors.Is(err, config.ErrInvalid) {
		// Saving is how the user fixes it: start from empty settings.
		fmt.Fprintf(s.Err, "Warning: %v; writing a new one.\n", err)
		c = config.Config{}
	} else if err != nil {
		return err
	}
	old := c.Device
	if id != "" || addr != old {
		// A new address without an answer forgets the old identity,
		// which belonged to whatever was there before; the same address
		// keeps it, so a Pixoo that is off now is still recognised.
		c.DeviceID = id
	}
	c.Device = addr
	if err := config.Save(path, c); err != nil {
		return err
	}
	switch {
	case old == "" || old == addr:
		fmt.Fprintf(s.Out, "Saved %s; magpie will use this Pixoo from now on.\n", addr)
	default:
		fmt.Fprintf(s.Out, "Saved %s in place of %s; magpie will use this Pixoo from now on.\n", addr, old)
	}
	return nil
}

func describe(st device.Status) string {
	return fmt.Sprintf("showing the %s channel, brightness %d", st.Channel, st.Brightness)
}

// exactArgs is cobra.ExactArgs with a message that says what to type.
func exactArgs(n int, hint string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) != n {
			return usageError(hint)
		}
		return nil
	}
}

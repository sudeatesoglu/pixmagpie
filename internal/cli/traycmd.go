package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
)

func newTrayCmd(s Streams, d deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tray",
		Short: "Show or hide the menu bar icon while magpie serve runs (macOS)",
		Long: "While magpie serve runs on macOS, an icon in the menu bar shows its status and\n" +
			"a menu. This turns the icon on (the default) or off. Restart magpie serve\n" +
			"(or 'magpie service install') for it to take effect.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		&cobra.Command{
			Use: "on", Short: "Show the menu bar icon (the default)", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return setTray(s, d, true) },
		},
		&cobra.Command{
			Use: "off", Short: "Show no menu bar icon", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return setTray(s, d, false) },
		},
	)
	return cmd
}

func setTray(s Streams, d deps, on bool) error {
	c, path, err := loadSettings(s, d)
	if err != nil {
		return err
	}
	c.Tray = &on
	if err := config.Save(path, c); err != nil {
		return err
	}
	if on {
		fmt.Fprintln(s.Out, "The menu bar icon is on.")
	} else {
		fmt.Fprintln(s.Out, "The menu bar icon is off.")
	}
	fmt.Fprintln(s.Out, "It applies the next time magpie serve starts.")
	if d.goos != "darwin" {
		fmt.Fprintln(s.Err, "Note: the menu bar icon works on macOS only; this is saved for later.")
	}
	return nil
}

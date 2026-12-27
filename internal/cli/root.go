package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

func newRootCmd(s Streams, d deps) *cobra.Command {
	root := &cobra.Command{
		Use:   "magpie",
		Short: "Work with your Divoom Pixoo from your computer",
		Long: "magpie is the command-line side of pixmagpie. It talks to your\n" +
			"Divoom Pixoo: catch the art you like, turn images into pixel art\n" +
			"and send them to the screen.",
		// Run reports errors itself.
		SilenceErrors: true,
		SilenceUsage:  true,
		// No shell completion command until there is something to complete.
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		// With no command, show help.
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetOut(s.Out)
	root.SetErr(s.Err)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return usageError(err.Error())
	})
	root.SetHelpCommand(newHelpCmd(root))

	var g globals
	root.PersistentFlags().StringVar(&g.device, "device", "",
		"the Pixoo's address for this run (default: $"+deviceEnv+", then the saved one)")
	root.PersistentFlags().BoolVar(&g.direct, "direct", false,
		"talk to the Pixoo from this command even when magpie serve runs")
	root.AddCommand(
		newVersionCmd(s),
		newDeviceCmd(s, d),
		newStatusCmd(s, d, &g),
		newBrightnessCmd(s, d, &g),
		newChannelCmd(s, d, &g),
		newShowCmd(s, d, &g),
		newActionsCmd(s),
		newServeCmd(s, d, &g),
		newRunCmd(s, d, &g),
		newServiceCmd(s, d),
		newHotkeyCmd(s, d),
		newNotificationsCmd(s, d),
		newTrayCmd(s, d),
		newNestCmd(s, d),
		newNowCmd(s, d, &g),
		newNextCmd(s, d, &g),
		newBackCmd(s, d, &g),
		newPinCmd(s, d, &g),
		newKeepCmd(s, d, &g),
	)

	// Last, so it reaches every command added above.
	classifyErrors(root)
	return root
}

// newHelpCmd replaces cobra's help command, which prints "Unknown help
// topic" and exits 0. Here an unknown topic is a usage error.
func newHelpCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		RunE: func(_ *cobra.Command, args []string) error {
			target, rest, err := root.Find(args)
			if err != nil || len(rest) > 0 {
				return usageError(fmt.Sprintf("unknown help topic %q", strings.Join(args, " ")))
			}
			return target.Help()
		},
	}
}

// classifyErrors wraps every error-returning hook of c and its
// subcommands, so that any error they return is an *Error: errors a
// command did not classify become Failed.
//
// Run relies on this: an error that is not an *Error can then only
// come from cobra itself while parsing the command line, which makes
// it a usage error.
func classifyErrors(c *cobra.Command) {
	hooks := []*func(*cobra.Command, []string) error{
		&c.PersistentPreRunE, &c.PreRunE, &c.RunE, &c.PostRunE, &c.PersistentPostRunE,
	}
	for _, hook := range hooks {
		if *hook != nil {
			*hook = asFailed(*hook)
		}
	}
	for _, sub := range c.Commands() {
		classifyErrors(sub)
	}
}

func asFailed(inner func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		err := inner(cmd, args)
		if err == nil {
			return nil
		}
		var cliErr *Error
		if errors.As(err, &cliErr) {
			return cliErr
		}
		return &Error{Code: exitcode.Failed, Message: err.Error()}
	}
}

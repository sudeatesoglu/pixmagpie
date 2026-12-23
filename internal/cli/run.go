package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
)

// newRunCmd runs any action by name, for launchers and hotkey tools
// (Raycast, Shortcuts, skhd) that should not need a command per action.
// parseInputs reads an action's inputs given as name=value.
func parseInputs(args []string) (actions.Input, error) {
	in := actions.Input{}
	for _, a := range args {
		k, v, ok := strings.Cut(a, "=")
		if !ok || k == "" {
			return nil, usageError(fmt.Sprintf("give inputs as name=value, not %q", a))
		}
		if _, dup := in[k]; dup {
			return nil, usageError(fmt.Sprintf("%s is given twice", k))
		}
		in[k] = v
	}
	return in, nil
}

func newRunCmd(s Streams, d deps, g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "run <action> [name=value ...]",
		Short: "Run any action by name (for launchers and hotkey tools)",
		Long: "Runs one action, with its inputs as name=value. 'magpie actions'\n" +
			"lists the actions and their inputs. Goes through magpie serve when\n" +
			"it runs.\n\n" +
			"  magpie run brightness level=40\n" +
			"  magpie run show file=cat.png fit=true",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return usageError("name an action, for example: magpie run brightness level=40 ('magpie actions' lists them)")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			in, err := parseInputs(args[1:])
			if err != nil {
				return err
			}
			name := args[0]
			res, _, err := runAction(cmd.Context(), s, d, *g, name, in, runOpts{timeout: actionTimeout(name), progress: true})
			if err != nil {
				return err
			}
			fmt.Fprintln(s.Out, res.Text)
			return nil
		},
	}
}

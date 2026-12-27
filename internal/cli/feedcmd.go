package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

// The feed commands steer the feed that plays inside magpie serve
// (ADR-0004: the service owns what is on the screen). Run by hand
// without a service they say so, since there is no feed to steer.

func newNowCmd(s Streams, d deps, g *globals) *cobra.Command {
	return feedCmd(s, d, g, "now", "Say which artwork the feed is showing",
		"Says the name, author and gallery id of the artwork the feed is showing.\n"+feedLong)
}

func newNextCmd(s Streams, d deps, g *globals) *cobra.Command {
	return feedCmd(s, d, g, "next", "Show the next artwork from the feed now",
		"Moves the feed on to the next artwork at once.\n"+feedLong)
}

func newBackCmd(s Streams, d deps, g *globals) *cobra.Command {
	return feedCmd(s, d, g, "back", "Show the artwork before this one",
		"Goes back to the artwork shown before this one.\n"+feedLong)
}

func newPinCmd(s Streams, d deps, g *globals) *cobra.Command {
	return feedCmd(s, d, g, "pin", "Keep the feed on this artwork, or let it move on again",
		"Stops the feed moving on by itself; run it again to let it move on.\n"+feedLong)
}

func newKeepCmd(s Streams, d deps, g *globals) *cobra.Command {
	return feedCmd(s, d, g, "keep", "Keep the artwork on screen in the nest",
		"Saves the artwork on screen in the nest ('magpie nest list' shows it).\n"+feedLong)
}

const feedLong = "These work through magpie serve, once the feed runs there."

func feedCmd(s Streams, d deps, g *globals, name, short, long string) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: short,
		Long:  long,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, _, err := runAction(cmd.Context(), s, d, *g, name, nil, runOpts{timeout: commandTimeout})
			if errors.Is(err, actions.ErrFeedOff) {
				return &Error{Code: exitcode.Failed, Message: "the feed is not running. " + feedLong +
					" ('magpie service install' starts magpie serve at login.)"}
			}
			if err != nil {
				return err
			}
			fmt.Fprintln(s.Out, res.Text)
			return nil
		},
	}
}

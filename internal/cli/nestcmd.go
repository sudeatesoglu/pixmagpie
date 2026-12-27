package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

func newNestCmd(s Streams, d deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "nest",
		Short: "The artworks you kept on this computer",
		Long: "The nest is a folder of artworks you kept, so they stay after the gallery\n" +
			"changes. This lists what is in it and removes things. Keeping an artwork\n" +
			"comes in a later version.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		&cobra.Command{
			Use: "list", Short: "List the kept artworks", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error { return nestList(cmd, s, d) },
		},
		&cobra.Command{
			Use: "remove <gallery id>", Short: "Delete a kept artwork", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error { return nestRemove(cmd, s, d, args[0]) },
		},
	)
	return cmd
}

func openNest(d deps) (nest.Store, error) {
	if d.nest == nil {
		return nil, &Error{Code: exitcode.Failed, Message: "the nest is not available here"}
	}
	st, err := d.nest()
	if err != nil {
		return nil, &Error{Code: exitcode.Failed, Message: err.Error()}
	}
	return st, nil
}

// nestError words a store's failure for the person.
func nestError(err error) error {
	switch {
	case errors.Is(err, nest.ErrNotFound):
		return &Error{Code: exitcode.Failed, Message: err.Error()}
	case errors.Is(err, nest.ErrInvalid):
		return &Error{Code: exitcode.Failed, Message: err.Error() + "; magpie left it as it is. Fix or remove the nest's index.json first."}
	}
	return &Error{Code: exitcode.Failed, Message: err.Error()}
}

func nestList(cmd *cobra.Command, s Streams, d deps) error {
	st, err := openNest(d)
	if err != nil {
		return err
	}
	items, err := st.List(cmd.Context())
	if err != nil {
		return nestError(err)
	}
	if len(items) == 0 {
		fmt.Fprintln(s.Out, "The nest is empty.")
		return nil
	}
	var total int64
	w := tabwriter.NewWriter(s.Out, 0, 8, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tAUTHOR\tGALLERY ID\tKEPT")
	for _, it := range items {
		total += it.Size
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", plain(it.Name), plain(it.Author), it.GalleryID, it.Kept.Local().Format("2006-01-02 15:04"))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(s.Out, "%d kept, %s on disk.\n", len(items), byteSize(total))
	return nil
}

func nestRemove(cmd *cobra.Command, s Streams, d deps, arg string) error {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil || id <= 0 {
		return usageError(fmt.Sprintf("%q is not a gallery id; use the number 'magpie nest list' shows", arg))
	}
	st, err := openNest(d)
	if err != nil {
		return err
	}
	if err := st.Remove(cmd.Context(), id); err != nil {
		return nestError(err)
	}
	fmt.Fprintf(s.Out, "Removed artwork %d from the nest.\n", id)
	return nil
}

// plain makes a name from the cloud safe to print: no control
// characters, so it cannot move the cursor or change the terminal.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func byteSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/version"
)

func newVersionCmd(s Streams) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the magpie version",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(s.Out, humanVersion(version.Get()))
			return err
		},
	}
}

// humanVersion formats info as one line, leaving out the parts the
// build did not record.
func humanVersion(info version.Info) string {
	details := []string{"commit " + info.Commit}
	if info.Modified {
		details = append(details, "modified")
	}
	if info.GoVersion != "" {
		details = append(details, info.GoVersion)
	}
	return fmt.Sprintf("magpie %s (%s)", info.Version, strings.Join(details, ", "))
}

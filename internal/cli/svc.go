package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/launchd"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
	"github.com/sudeatesoglu/pixmagpie/internal/service"
)

// agent is what the service commands need from launchd.
type agent interface {
	Install(exe string) error
	Uninstall() (bool, error)
	Status() (launchd.State, error)
	Path() string
	LogPath() string
}

// startWait is how long install waits for the new service to answer.
var startWait = 5 * time.Second

func newServiceCmd(s Streams, d deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Start magpie serve when you log in (macOS)",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "install",
			Short: "Start magpie serve now, at every login, and again if it stops",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, _ []string) error { return serviceInstall(cmd.Context(), s, d) },
		},
		&cobra.Command{
			Use:   "uninstall",
			Short: "Stop magpie serve and no longer start it at login",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, _ []string) error { return serviceUninstall(s, d) },
		},
		&cobra.Command{
			Use:   "status",
			Short: "Show whether magpie serve is installed, running and answering",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, _ []string) error { return serviceStatus(cmd.Context(), s, d) },
		},
	)
	return cmd
}

func macAgent(d deps) (agent, error) {
	if d.goos != "darwin" {
		return nil, &Error{Code: exitcode.Failed, Message: "magpie service works on macOS only for now; " +
			"start 'magpie serve' with your system's own tools (for example a systemd user unit), " +
			"or run it in a terminal"}
	}
	return d.agent()
}

func serviceInstall(ctx context.Context, s Streams, d deps) error {
	a, err := macAgent(d)
	if err != nil {
		return err
	}
	exe, err := d.executable()
	if err != nil {
		return fmt.Errorf("finding this magpie: %w", err)
	}
	if temporaryBuild(exe) {
		return usageError("this magpie is a temporary build (go run); install it first, " +
			"for example with 'go install github.com/sudeatesoglu/pixmagpie/cmd/magpie@latest', then run that one")
	}
	st, err := a.Status()
	if err != nil {
		return err
	}
	if !st.Running && serviceAnswers(ctx, d) {
		return &Error{Code: exitcode.Failed, Message: "a magpie serve you started yourself is running; stop it (Ctrl-C in its terminal), then install"}
	}
	if err := a.Install(exe); err != nil {
		return err
	}
	fmt.Fprintf(s.Out, "Installed: magpie serve now starts when you log in, and again if it stops.\n"+
		"  agent file: %s\n  log:        %s\n", a.Path(), a.LogPath())
	fmt.Fprintln(s.Out, "macOS may ask whether magpie can find devices on your local network: allow it, "+
		"or turn on magpie later in System Settings > Privacy & Security > Local Network. "+
		"Without it, magpie serve cannot reach the Pixoo.")
	deadline := time.Now().Add(startWait)
	for !serviceAnswers(ctx, d) {
		if time.Now().After(deadline) || ctx.Err() != nil {
			fmt.Fprintln(s.Err, "It has not answered yet; 'magpie service status' and the log above say more.")
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	fmt.Fprintln(s.Out, "It is running and answering. Undo with: magpie service uninstall")
	return nil
}

func serviceUninstall(s Streams, d deps) error {
	a, err := macAgent(d)
	if err != nil {
		return err
	}
	removed, err := a.Uninstall()
	if err != nil {
		return err
	}
	if removed {
		fmt.Fprintln(s.Out, "Removed: magpie serve is stopped and no longer starts at login.")
	} else {
		fmt.Fprintln(s.Out, "Nothing to remove: magpie serve was not installed.")
	}
	return nil
}

func serviceStatus(ctx context.Context, s Streams, d deps) error {
	a, err := macAgent(d)
	if err != nil {
		return err
	}
	st, err := a.Status()
	if err != nil {
		return err
	}
	switch {
	case !st.Installed && !st.Loaded:
		fmt.Fprintln(s.Out, "agent:    not installed ('magpie service install' sets it up)")
	case st.Running:
		fmt.Fprintf(s.Out, "agent:    installed, running (process %d)\n", st.PID)
	case st.Loaded:
		fmt.Fprintf(s.Out, "agent:    installed, not running (last exit: %s)\n", orDash(st.LastExit))
	default:
		fmt.Fprintln(s.Out, "agent:    installed, not loaded (it starts at the next login, or run 'magpie service install')")
	}
	if st.Program != "" {
		fmt.Fprintf(s.Out, "program:  %s\n", st.Program)
	}
	answers := "no"
	if serviceAnswers(ctx, d) {
		answers = "yes"
	}
	fmt.Fprintf(s.Out, "answers:  %s\n", answers)
	if st.Installed {
		fmt.Fprintf(s.Out, "log:      %s\n", a.LogPath())
	}
	if exe, err := d.executable(); err == nil && st.Program != "" && st.Program != exe && !temporaryBuild(exe) {
		fmt.Fprintf(s.Err, "Note: the agent runs %s, not this magpie (%s); 'magpie service install' switches it.\n", st.Program, exe)
	}
	return nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// serviceAnswers reports whether magpie serve proves itself right now.
func serviceAnswers(ctx context.Context, d deps) bool {
	path, err := d.servicePath()
	if err != nil {
		return false
	}
	svc, err := config.LoadService(path)
	if err != nil || svc.Addr == "" || svc.Token == "" {
		return false
	}
	return service.NewClient(svc.Addr, svc.Token).Hello(ctx) == nil
}

// temporaryBuild reports whether exe is a build go run made, which is
// gone when it ends.
func temporaryBuild(exe string) bool {
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		tmp = os.TempDir()
	}
	return strings.HasPrefix(exe, tmp+string(filepath.Separator)) ||
		strings.Contains(exe, string(filepath.Separator)+"go-build") || strings.Contains(exe, "/go-build")
}

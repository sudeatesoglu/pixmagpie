package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/notify"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
	"github.com/sudeatesoglu/pixmagpie/internal/service"
)

// The sentences of notices that come from the CLI side (the rest come
// from notify.Describe). Kept here, in one place, so they are easy to
// change.
const (
	noticeBadInput = "That hotkey's action or settings are not valid; see 'magpie hotkey list'."
	noticeSetup    = "magpie is not set up; run 'magpie device find'."
	noticeBusy     = "magpie is busy; try again."
)

func newNotificationsCmd(s Streams, d deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "notifications",
		Short: "Turn the notice after a hotkey action on or off (macOS)",
		Long: "After a hotkey runs, magpie serve shows a short notice saying what happened.\n" +
			"macOS shows it as coming from Script Editor, and may ask once to allow that.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		&cobra.Command{
			Use: "on", Short: "Show a notice after a hotkey action (the default)", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return setNotifications(s, d, true) },
		},
		&cobra.Command{
			Use: "off", Short: "Show no notices", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return setNotifications(s, d, false) },
		},
		&cobra.Command{
			Use: "test", Short: "Show one notice, to see that it gets through", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error { return testNotification(cmd.Context(), s, d) },
		},
	)
	return cmd
}

func setNotifications(s Streams, d deps, on bool) error {
	c, path, err := loadSettings(s, d)
	if err != nil {
		return err
	}
	c.Notifications = &on
	if err := config.Save(path, c); err != nil {
		return err
	}
	if on {
		fmt.Fprintln(s.Out, "Notifications are on.")
	} else {
		fmt.Fprintln(s.Out, "Notifications are off.")
	}
	if d.goos != "darwin" {
		fmt.Fprintln(s.Err, "Note: notifications work on macOS only for now; this is saved for later.")
	}
	return nil
}

func testNotification(ctx context.Context, s Streams, d deps) error {
	if d.goos != "darwin" {
		return &Error{Code: exitcode.Failed, Message: "notifications work on macOS only for now"}
	}
	// Each run of magpie is a new process with a fresh notifier, so two
	// test runs are never taken for a repeat.
	err := d.notifier.Notify(ctx, notify.Message{Title: notify.Title, Body: "This is a test notice."})
	if err != nil {
		return &Error{Code: exitcode.Failed, Message: "could not show a notice: " + err.Error()}
	}
	fmt.Fprintln(s.Out, "Sent a test notice. If you see nothing, allow notifications for Script Editor\n"+
		"in System Settings > Notifications.")
	if !notificationsOn(d) {
		fmt.Fprintln(s.Out, "Notifications are off, so hotkeys will not show one ('magpie notifications on').")
	}
	return nil
}

// notificationsOn reads the setting each time, so a change applies
// without restarting magpie serve. Unreadable settings count as on.
func notificationsOn(d deps) bool {
	path, err := d.configPath()
	if err != nil {
		return true
	}
	c, err := config.Load(path)
	if err != nil {
		return true
	}
	return c.NotificationsOn()
}

// notifyResult tells the person how an action ended: res.Text when it
// worked, a fixed sentence about the kind of failure when it did not.
// The text of err itself is never shown, since it can hold an address.
// source names who asked, for the log line if the notice fails; logf
// may be nil. The menu bar (#28) uses this too. Each notice is one
// osascript child process (up to a few seconds), and Dedup collapses
// only identical text, so callers that can fire in bursts run it in a
// goroutine.
func notifyResult(ctx context.Context, d deps, source string, res actions.Result, err error, logf func(string)) {
	if err != nil {
		notifyText(ctx, d, source, failureText(err), logf)
		return
	}
	notifyText(ctx, d, source, res.Text, logf)
}

// notifyText shows body as a notice, unless they are off.
func notifyText(ctx context.Context, d deps, source, body string, logf func(string)) {
	if d.notifier == nil || ctx.Err() != nil || !notificationsOn(d) {
		return
	}
	if err := d.notifier.Notify(ctx, notify.Message{Title: notify.Title, Body: body}); err != nil && logf != nil {
		logf(source + ": no notice: " + err.Error())
	}
}

// failureText is the sentence for an error an action returned, here
// or through magpie serve.
func failureText(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		switch {
		case ce.Setup, ce.Kind == service.KindSetup:
			return noticeSetup
		case ce.Kind == service.KindBadInput, ce.Kind == service.KindUnknown, ce.Code == exitcode.Usage:
			return noticeBadInput
		case ce.Kind == service.KindUnreachable:
			return notify.Describe(device.ErrUnreachable)
		case ce.Kind == service.KindRefused:
			return notify.Describe(&device.Error{})
		}
	}
	if errors.Is(err, service.ErrBusy) {
		return noticeBusy
	}
	return notify.Describe(err)
}

// shownText is a hotkey's result as a notice says it: for a picture,
// the file's name without its folders.
func shownText(h config.Hotkey, res actions.Result) string {
	if f := h.Input["file"]; f != "" {
		return strings.TrimSuffix(res.Text, ".") + ": " + notify.BaseName(f) + "."
	}
	return res.Text
}

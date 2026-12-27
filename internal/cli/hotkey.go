package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/hotkey"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

func newHotkeyCmd(s Streams, d deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hotkey",
		Short: "Run an action with a key combination (macOS)",
		Long: "magpie serve listens for these keys anywhere on the computer and runs\n" +
			"their action. Changes apply within a few seconds while it runs.\n\n" +
			"  magpie hotkey set brightness ctrl+alt+b level=40\n" +
			"  magpie hotkey set show ctrl+alt+c file=~/Pictures/cat.png\n" +
			"  magpie hotkey list\n" +
			"  magpie hotkey remove ctrl+alt+b",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "set <action> <keys> [name=value ...]",
			Short: "Run an action when keys such as ctrl+alt+b are pressed",
			Args: func(_ *cobra.Command, args []string) error {
				if len(args) < 2 {
					return usageError("give an action and keys, for example: magpie hotkey set brightness ctrl+alt+b level=40")
				}
				return nil
			},
			RunE: func(cmd *cobra.Command, args []string) error {
				return hotkeySet(cmd.Context(), s, d, args[0], args[1], args[2:])
			},
		},
		&cobra.Command{
			Use:   "remove <keys>",
			Short: "Stop listening for a key combination",
			Args:  cobra.ExactArgs(1),
			RunE:  func(_ *cobra.Command, args []string) error { return hotkeyRemove(s, d, args[0]) },
		},
		&cobra.Command{
			Use:   "list",
			Short: "Show the hotkeys and their actions",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, _ []string) error { return hotkeyList(cmd.Context(), s, d) },
		},
	)
	return cmd
}

func hotkeySet(ctx context.Context, s Streams, d deps, action, keys string, args []string) error {
	combo, err := hotkey.Parse(keys)
	if err != nil {
		return usageError(err.Error())
	}
	in, err := parseInputs(args)
	if err != nil {
		return err
	}
	if _, ok := registry.Get(action); !ok {
		return usageError(fmt.Sprintf("there is no action %q ('magpie actions' lists them)", action))
	}
	// magpie serve does not run in this folder: keep the picture's
	// full path.
	if f, ok := in["file"]; ok && f != "" {
		abs, err := absPath(f, d)
		if err != nil {
			return err
		}
		in["file"] = abs
	}
	if err := registry.Check(action, in); err != nil {
		if errors.Is(err, actions.ErrBadInput) {
			return usageError(err.Error())
		}
		return err
	}
	c, path, err := loadSettings(s, d)
	if err != nil {
		return err
	}
	entry := config.Hotkey{Keys: combo.String(), Action: action, Input: in}
	if len(in) == 0 {
		entry.Input = nil
	}
	replaced := false
	for i, h := range c.Hotkeys {
		if sameKeys(h.Keys, entry.Keys) {
			c.Hotkeys[i], replaced = entry, true
		}
	}
	if !replaced {
		c.Hotkeys = append(c.Hotkeys, entry)
	}
	if err := config.Save(path, c); err != nil {
		return err
	}
	verb := "now runs"
	if replaced {
		verb = "now runs (instead of its old action)"
	}
	fmt.Fprintf(s.Out, "%s %s %s.\n", entry.Keys, verb, describeHotkey(entry))
	hotkeyNote(ctx, s, d)
	return nil
}

func hotkeyRemove(s Streams, d deps, keys string) error {
	combo, err := hotkey.Parse(keys)
	if err != nil {
		return usageError(err.Error())
	}
	c, path, err := loadSettings(s, d)
	if err != nil {
		return err
	}
	before := len(c.Hotkeys)
	c.Hotkeys = slices.DeleteFunc(c.Hotkeys, func(h config.Hotkey) bool { return sameKeys(h.Keys, combo.String()) })
	if len(c.Hotkeys) == before {
		return &Error{Code: exitcode.Failed, Message: fmt.Sprintf("no hotkey %s ('magpie hotkey list' shows them)", combo)}
	}
	if err := config.Save(path, c); err != nil {
		return err
	}
	fmt.Fprintf(s.Out, "Removed %s.\n", combo)
	return nil
}

func hotkeyList(ctx context.Context, s Streams, d deps) error {
	path, err := d.configPath()
	if err != nil {
		return err
	}
	c, err := config.Load(path)
	if err != nil {
		return err
	}
	if len(c.Hotkeys) == 0 {
		fmt.Fprintln(s.Out, "No hotkeys yet. For example: magpie hotkey set brightness ctrl+alt+b level=40")
		return nil
	}
	width := 0
	for _, h := range c.Hotkeys {
		width = max(width, len(h.Keys))
	}
	for _, h := range c.Hotkeys {
		fmt.Fprintf(s.Out, "%-*s  %s\n", width, h.Keys, describeHotkey(h))
	}
	hotkeyNote(ctx, s, d)
	return nil
}

// describeHotkey writes a hotkey's action the way magpie run takes it.
func describeHotkey(h config.Hotkey) string {
	parts := []string{h.Action}
	for _, k := range slices.Sorted(maps.Keys(h.Input)) {
		parts = append(parts, k+"="+h.Input[k])
	}
	return strings.Join(parts, " ")
}

// sameKeys compares two saved combinations, whatever way they were written.
func sameKeys(a, b string) bool {
	ca, errA := hotkey.Parse(a)
	cb, errB := hotkey.Parse(b)
	return errA == nil && errB == nil && ca == cb
}

// hotkeyNote says when hotkeys will not work here.
func hotkeyNote(ctx context.Context, s Streams, d deps) {
	if d.goos != "darwin" {
		fmt.Fprintln(s.Err, "Note: hotkeys work on macOS only for now; this one is saved for later.")
		return
	}
	if !serviceAnswers(ctx, d) {
		fmt.Fprintln(s.Err, "Note: hotkeys work while magpie serve runs ('magpie service install' starts it at login).")
	}
}

func loadSettings(s Streams, d deps) (config.Config, string, error) {
	path, err := d.configPath()
	if err != nil {
		return config.Config{}, "", err
	}
	c, err := config.Load(path)
	if errors.Is(err, config.ErrInvalid) {
		return config.Config{}, "", &Error{Code: exitcode.Failed, Message: err.Error() + "; fix or remove it first"}
	} else if err != nil {
		return config.Config{}, "", err
	}
	return c, path, nil
}

// absPath expands ~ and makes a path absolute.
func absPath(p string, d deps) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := d.home()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return filepath.Abs(p)
}

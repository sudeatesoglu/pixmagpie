package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
)

type showFlags struct {
	fit          bool
	colors       int
	dither       bool
	background   string
	preview      string
	previewScale int
}

func newShowCmd(s Streams, d deps, addr *string) *cobra.Command {
	var f showFlags
	cmd := &cobra.Command{
		Use:   "show <file>",
		Short: "Turn a picture or GIF into pixel art and show it on the Pixoo",
		Long: "Shrinks a PNG, JPEG or GIF to the Pixoo's 64x64 screen and sends it.\n" +
			"By default the middle square is kept, every colour is kept and\n" +
			"transparent parts are black (LEDs off).\n\n" +
			"The Pixoo shows a loading screen while an animation arrives (about\n" +
			"1.5 seconds per frame), then plays it in a loop. Ctrl-C stops\n" +
			"between frames.",
		Example: "  magpie show cat.png\n" +
			"  magpie show logo.png --fit --background '#203040'\n" +
			"  magpie show party.gif --colors 32\n" +
			"  magpie show photo.jpg --preview check.png",
		Args: exactArgs(1, "give one picture file, for example: magpie show cat.png"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return show(cmd.Context(), s, d, *addr, args[0], f)
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&f.fit, "fit", false, "fit the whole picture, adding bars, instead of keeping the middle square")
	fl.IntVar(&f.colors, "colors", 0, "limit the picture to this many colours, 2 to 256 (0 keeps them all)")
	fl.BoolVar(&f.dither, "dither", false, "spread colour errors as dots (needs --colors)")
	fl.StringVar(&f.background, "background", "#000000", "colour behind transparent parts and bars, as #rrggbb")
	fl.StringVar(&f.preview, "preview", "", "write the result to this .png or .gif file instead of sending it")
	fl.IntVar(&f.previewScale, "preview-scale", 8, "how many screen pixels each Pixoo pixel takes in the preview")
	return cmd
}

// input turns the flags into the show action's input.
func (f showFlags) input(path string) actions.Input {
	in := actions.Input{"file": path, "background": f.background}
	if f.fit {
		in["fit"] = "true"
	}
	if f.colors != 0 {
		in["colors"] = strconv.Itoa(f.colors)
	}
	if f.dither {
		in["dither"] = "true"
	}
	return in
}

func show(ctx context.Context, s Streams, d deps, addrFlag, path string, f showFlags) error {
	in := f.input(path)
	if f.preview == "" {
		res, _, err := runAction(ctx, s, d, addrFlag, "show", in, runOpts{progress: true})
		if err != nil {
			return err
		}
		fmt.Fprintln(s.Out, res.Text)
		return nil
	}
	// A preview needs no device: read and convert, then write a file.
	if err := registry.Check("show", in); err != nil {
		return inputError(err)
	}
	if sameFile(path, f.preview) {
		return usageError("--preview names the picture itself; give another file name")
	}
	env := baseEnv(s, d)
	o, err := actions.ShowOptions(in, env.MaxFrames)
	if err != nil {
		return inputError(err)
	}
	fr, err := actions.LoadFrames(ctx, env, path, o)
	if err != nil {
		return err
	}
	if err := imagefile.SavePreview(f.preview, fr.Images, fr.Delays, f.previewScale); err != nil {
		return err
	}
	what := "the picture"
	if n := len(fr.Images); n > 1 {
		what = fmt.Sprintf("%d frames", n)
		if !strings.EqualFold(filepath.Ext(f.preview), ".gif") {
			what = "the first of " + what + " (use a .gif name to see them all)"
		}
	}
	fmt.Fprintf(s.Out, "Wrote %s to %s.\n", what, f.preview)
	return nil
}

// sameFile reports whether a and b name the same existing file.
func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

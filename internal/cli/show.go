package cli

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/pixoo"
	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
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

func (f showFlags) options() (converter.Options, error) {
	o := converter.Defaults()
	o.MaxFrames = pixoo.MaxFrames
	if f.fit {
		o.Framing = converter.Fit
	}
	o.Colors, o.Dither = f.colors, f.dither
	bg, err := parseColor(f.background)
	if err != nil {
		return o, err
	}
	o.Background = bg
	return o, o.Validate()
}

func show(ctx context.Context, s Streams, d deps, addrFlag, path string, f showFlags) error {
	o, err := f.options()
	if err != nil {
		return usageError(err.Error())
	}
	// Check the address before the slow part, unless only previewing.
	var t target
	if f.preview == "" {
		if t, err = resolve(d, addrFlag); err != nil {
			return err
		}
	} else if sameFile(path, f.preview) {
		return usageError("--preview names the picture itself; give another file name")
	}

	pic, err := imagefile.Load(path, pixoo.MaxFrames)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	frames, delays, truncated, err := convert(pic, o)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if truncated || pic.Truncated {
		fmt.Fprintf(s.Err, "Note: only the first %d frames are used; the Pixoo takes at most %d.\n", len(frames), pixoo.MaxFrames)
	}

	if f.preview != "" {
		if err := imagefile.SavePreview(f.preview, frames, delays, f.previewScale); err != nil {
			return err
		}
		what := "the picture"
		if len(frames) > 1 {
			what = fmt.Sprintf("%d frames", len(frames))
			if !strings.EqualFold(filepath.Ext(f.preview), ".gif") {
				what = "the first of " + what + " (use a .gif name to see them all)"
			}
		}
		fmt.Fprintf(s.Out, "Wrote %s to %s.\n", what, f.preview)
		return nil
	}

	anim := device.Animation{Frames: frames, Speed: averageDelay(delays)}
	if n := len(frames); n > 1 {
		fmt.Fprintf(s.Out, "Sending %d frames; the Pixoo shows a loading screen for about %d seconds.\n",
			n, int((time.Duration(n)*pixoo.FrameUploadTime).Seconds()+0.5))
		anim.Progress = func(sent, total int) {
			fmt.Fprintf(s.Out, "\rSent %d of %d", sent, total)
			if sent == total {
				fmt.Fprintln(s.Out)
			}
		}
	}
	if err := t.dev.Show(ctx, anim); err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(s.Out)
			return errors.New("stopped. The Pixoo may stay on its loading screen; " +
				"'magpie channel clock' or another 'magpie show' brings it back")
		}
		return t.explain(err)
	}
	fmt.Fprintln(s.Out, "Shown on the Pixoo.")
	return nil
}

// convert runs the converter on a still picture or a GIF.
func convert(pic imagefile.Picture, o converter.Options) (frames []*image.RGBA, delays []time.Duration, truncated bool, err error) {
	if pic.GIF == nil {
		img, err := converter.Image(pic.Still, o)
		if err != nil {
			return nil, nil, false, err
		}
		return []*image.RGBA{img}, []time.Duration{0}, false, nil
	}
	anim, err := converter.GIF(pic.GIF, o)
	if err != nil {
		return nil, nil, false, err
	}
	for _, fr := range anim.Frames {
		frames = append(frames, fr.Image)
		delays = append(delays, fr.Delay)
	}
	return frames, delays, anim.Truncated, nil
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

// averageDelay picks the one speed the Pixoo plays an animation at.
func averageDelay(delays []time.Duration) time.Duration {
	var sum time.Duration
	n := 0
	for _, d := range delays {
		if d > 0 {
			sum += d
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / time.Duration(n)
}

// parseColor reads #rrggbb (the # is optional).
func parseColor(s string) (color.RGBA, error) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	v, err := strconv.ParseUint(h, 16, 32)
	if len(h) != 6 || err != nil {
		return color.RGBA{}, fmt.Errorf("colour %q: write it as #rrggbb, for example #000000 for black", s)
	}
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}, nil
}

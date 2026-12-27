package actions

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
)

// Builtin returns the actions magpie ships with.
func Builtin() []Action {
	return []Action{statusAction(), brightnessAction(), channelAction(), showAction(),
		nowAction(), nextAction(), backAction(), pinAction(), keepAction()}
}

func statusAction() Action {
	return Action{
		Name:    "status",
		Summary: "Show whether the Pixoo answers and what it is showing",
		Run: func(ctx context.Context, env Env, _ Input) (Result, error) {
			st, err := env.Device.Status(ctx)
			if err != nil {
				return Result{}, err
			}
			return Result{
				Text:   fmt.Sprintf("answers:    yes\nchannel:    %s\nbrightness: %d", st.Channel, st.Brightness),
				Values: map[string]any{"channel": st.Channel.String(), "brightness": st.Brightness},
			}, nil
		},
	}
}

func brightnessAction() Action {
	return Action{
		Name:    "brightness",
		Summary: "Show or set the screen brightness",
		Params:  []Param{{Name: "level", Help: "0 to 100; leave out to show the current value"}},
		Check: func(in Input) error {
			_, _, err := parseLevel(in)
			return err
		},
		Run: func(ctx context.Context, env Env, in Input) (Result, error) {
			n, set, err := parseLevel(in)
			if err != nil {
				return Result{}, err
			}
			if !set {
				st, err := env.Device.Status(ctx)
				if err != nil {
					return Result{}, err
				}
				return Result{Text: fmt.Sprintf("Brightness is %d.", st.Brightness), Values: map[string]any{"brightness": st.Brightness}}, nil
			}
			if err := env.Device.SetBrightness(ctx, n); err != nil {
				return Result{}, err
			}
			return Result{Text: fmt.Sprintf("Brightness set to %d.", n), Values: map[string]any{"brightness": n}}, nil
		},
	}
}

func channelAction() Action {
	return Action{
		Name:    "channel",
		Summary: "Show or switch the Pixoo's own screen",
		Params:  []Param{{Name: "name", Help: "clock, cloud, visualizer or custom; leave out to show which one is on"}},
		Check: func(in Input) error {
			_, _, err := parseChannel(in)
			return err
		},
		Run: func(ctx context.Context, env Env, in Input) (Result, error) {
			c, set, err := parseChannel(in)
			if err != nil {
				return Result{}, err
			}
			if !set {
				st, err := env.Device.Status(ctx)
				if err != nil {
					return Result{}, err
				}
				return Result{Text: fmt.Sprintf("Showing the %s channel.", st.Channel), Values: map[string]any{"channel": st.Channel.String()}}, nil
			}
			if err := env.Device.SetChannel(ctx, c); err != nil {
				return Result{}, err
			}
			return Result{Text: fmt.Sprintf("Switched to the %s channel.", c), Values: map[string]any{"channel": c.String()}}, nil
		},
	}
}

// ShowParams are the inputs of the show action. The CLI's --preview
// uses ShowOptions with the same input, so both read them one way.
var ShowParams = []Param{
	{Name: "file", Help: "a PNG, JPEG or GIF file", Required: true},
	{Name: "fit", Help: "true to fit the whole picture with bars instead of keeping the middle square"},
	{Name: "colors", Help: "limit to this many colours, 2 to 256 (0 keeps them all)"},
	{Name: "dither", Help: "true to spread colour errors as dots (needs colors)"},
	{Name: "background", Help: "colour behind transparent parts and bars, as #rrggbb"},
}

// ShowOptions reads the converter options from a show action's input.
func ShowOptions(in Input, maxFrames int) (converter.Options, error) {
	o := converter.Defaults()
	o.MaxFrames = maxFrames
	var errs []error
	if fit, err := parseBool("fit", in["fit"]); err != nil {
		errs = append(errs, err)
	} else if fit {
		o.Framing = converter.Fit
	}
	if raw := strings.TrimSpace(in["colors"]); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			errs = append(errs, badInput("colors %q: give a whole number", raw))
		}
		o.Colors = n
	}
	dither, err := parseBool("dither", in["dither"])
	if err != nil {
		errs = append(errs, err)
	}
	o.Dither = dither
	if raw := strings.TrimSpace(in["background"]); raw != "" {
		bg, err := ParseColor(raw)
		if err != nil {
			errs = append(errs, err)
		}
		o.Background = bg
	}
	if len(errs) > 0 {
		return o, errors.Join(errs...)
	}
	if err := o.Validate(); err != nil {
		return o, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	return o, nil
}

func showAction() Action {
	return Action{
		Name:    "show",
		Summary: "Turn a picture or GIF into pixel art and show it on the Pixoo",
		Params:  ShowParams,
		Check: func(in Input) error {
			_, err := ShowOptions(in, 0)
			return err
		},
		Run: func(ctx context.Context, env Env, in Input) (Result, error) {
			o, err := ShowOptions(in, env.MaxFrames)
			if err != nil {
				return Result{}, err
			}
			fr, err := LoadFrames(ctx, env, in["file"], o)
			if err != nil {
				return Result{}, err
			}
			anim := device.Animation{Frames: fr.Images, Speed: fr.AverageDelay()}
			// A single picture arrives at once: no loading screen, no counter.
			if n := len(fr.Images); n > 1 {
				anim.Progress = env.Progress
				env.info("Sending %d frames; the Pixoo shows a loading screen for about %d seconds.",
					n, int((time.Duration(n)*env.FrameUploadTime).Seconds()+0.5))
			}
			if err := env.Device.Show(ctx, anim); err != nil {
				if errors.Is(err, context.Canceled) {
					return Result{}, fmt.Errorf("stopped. The Pixoo may stay on its loading screen; "+
						"'magpie channel clock' or another 'magpie show' brings it back: %w", err)
				}
				return Result{}, err
			}
			return Result{Text: "Shown on the Pixoo.", Values: map[string]any{"frames": len(fr.Images)}}, nil
		},
	}
}

// LoadFrames reads and converts a picture, checking ctx between the
// slow steps and warning when frames were dropped.
func LoadFrames(ctx context.Context, env Env, path string, o converter.Options) (converter.Frames, error) {
	src, err := env.Pictures.Load(path, env.MaxFrames)
	if err != nil {
		return converter.Frames{}, err
	}
	if err := ctx.Err(); err != nil {
		return converter.Frames{}, err
	}
	fr, err := converter.Convert(src, o)
	if err != nil {
		return converter.Frames{}, err
	}
	if err := ctx.Err(); err != nil {
		return converter.Frames{}, err
	}
	if fr.Truncated {
		env.warn("Note: only the first %d frames are used; the Pixoo takes at most %d.", len(fr.Images), env.MaxFrames)
	}
	return fr, nil
}

// ParseColor reads #rrggbb (the # is optional).
func ParseColor(s string) (color.RGBA, error) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	v, err := strconv.ParseUint(h, 16, 32)
	if len(h) != 6 || err != nil {
		return color.RGBA{}, badInput("colour %q: write it as #rrggbb, for example #000000 for black", s)
	}
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}, nil
}

// parseLevel reads the brightness input; set is false when it is empty.
func parseLevel(in Input) (n int, set bool, err error) {
	raw := strings.TrimSpace(in["level"])
	if raw == "" {
		return 0, false, nil
	}
	n, err = strconv.Atoi(strings.TrimSuffix(raw, "%"))
	if err != nil || n < 0 || n > 100 {
		return 0, false, badInput("brightness %q: give a number from 0 to 100", raw)
	}
	return n, true, nil
}

// parseChannel reads the channel input; set is false when it is empty.
func parseChannel(in Input) (c device.Channel, set bool, err error) {
	raw := strings.ToLower(strings.TrimSpace(in["name"]))
	if raw == "" {
		return 0, false, nil
	}
	c, err = device.ParseChannel(raw)
	if err != nil {
		return 0, false, badInput("%s", err)
	}
	return c, true, nil
}

func parseBool(name, raw string) (bool, error) {
	if strings.TrimSpace(raw) == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false, badInput("%s %q: use true or false", name, raw)
	}
	return b, nil
}

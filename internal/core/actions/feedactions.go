package actions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/sudeatesoglu/pixmagpie/internal/core/cloud"
	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
)

// ErrFeedOff is what every feed action answers when no feed runs.
var ErrFeedOff = errors.New("the feed is not running")

// ErrNothingPlaying is what keep answers when no artwork has been shown.
var ErrNothingPlaying = errors.New("nothing is playing yet, so there is nothing to keep")

// feedAction builds an action that needs the feed and no device.
func feedAction(name, summary string, run func(ctx context.Context, env Env) (Result, error)) Action {
	return Action{
		Name: name, Summary: summary, NoDevice: true,
		Run: func(ctx context.Context, env Env, _ Input) (Result, error) {
			if env.Feed == nil {
				return Result{}, ErrFeedOff
			}
			return run(ctx, env)
		},
	}
}

func nowAction() Action {
	return feedAction("now", "Say which artwork the feed is showing", func(_ context.Context, env Env) (Result, error) {
		a, ok := env.Feed.Current()
		if !ok {
			return Result{Text: "Nothing is playing yet.", Values: map[string]any{"playing": false}}, nil
		}
		return Result{Text: "Now showing " + describe(a) + ".", Values: artworkValues(a)}, nil
	})
}

func nextAction() Action {
	return feedAction("next", "Show the next artwork from the feed now", func(ctx context.Context, env Env) (Result, error) {
		if err := env.Feed.Next(ctx); err != nil {
			return Result{}, err
		}
		return shown(env), nil
	})
}

func backAction() Action {
	return feedAction("back", "Show the artwork before this one", func(ctx context.Context, env Env) (Result, error) {
		if err := env.Feed.Back(ctx); err != nil {
			return Result{}, err // such as feed.ErrNoHistory, which is plain already
		}
		return shown(env), nil
	})
}

func pinAction() Action {
	return feedAction("pin", "Keep the feed on this artwork, or let it move on again", func(ctx context.Context, env Env) (Result, error) {
		on := !env.Feed.Status().Pinned
		if err := env.Feed.Pin(ctx, on); err != nil {
			return Result{}, err
		}
		if on {
			return Result{Text: "Pinned: the feed stays on this artwork.", Values: map[string]any{"pinned": true}}, nil
		}
		return Result{Text: "Released: the feed moves on again.", Values: map[string]any{"pinned": false}}, nil
	})
}

func keepAction() Action {
	return feedAction("keep", "Keep the artwork on screen in the nest", func(ctx context.Context, env Env) (Result, error) {
		if env.Nest == nil {
			return Result{}, errors.New("keep cannot work: there is no nest here")
		}
		if env.Files == nil {
			return Result{}, errors.New("keep cannot work: there is no way to fetch the artwork's file here")
		}
		a, ok := env.Feed.Current()
		if !ok {
			return Result{}, ErrNothingPlaying
		}
		vals := artworkValues(a)
		_, _, err := env.Nest.Get(ctx, a.GalleryID)
		switch {
		case err == nil:
			vals["kept"] = true
			return Result{Text: Clean(a.Name) + " is already in the nest.", Values: vals}, nil
		case !errors.Is(err, nest.ErrNotFound):
			return Result{}, err
		}
		file, err := env.Files.File(ctx, a.FileID)
		if err != nil {
			return Result{}, err
		}
		now := time.Now
		if env.Now != nil {
			now = env.Now
		}
		item := nest.Item{GalleryID: a.GalleryID, FileID: a.FileID, Name: a.Name, Author: a.Author, Kept: now()}
		if err := env.Nest.Add(ctx, item, file); err != nil {
			return Result{}, err
		}
		vals["kept"] = true
		return Result{Text: "Kept " + Clean(a.Name) + ".", Values: vals}, nil
	})
}

// shown says what is on screen after next or back moved it.
func shown(env Env) Result {
	a, ok := env.Feed.Current()
	if !ok {
		return Result{Text: "Done.", Values: map[string]any{"playing": false}}
	}
	return Result{Text: "Now showing " + describe(a) + ".", Values: artworkValues(a)}
}

// artworkValues is what programs get about an artwork: its number, title
// and author, and nothing that identifies a person or reaches the cloud.
func artworkValues(a cloud.Artwork) map[string]any {
	return map[string]any{"playing": true, "gallery_id": a.GalleryID, "name": Clean(a.Name), "author": Clean(a.Author)}
}

func describe(a cloud.Artwork) string {
	s := fmt.Sprintf("%q", Clean(a.Name))
	if au := Clean(a.Author); au != "" {
		s += " by " + au
	}
	return s + fmt.Sprintf(" (gallery id %d)", a.GalleryID)
}

// Clean makes a title from the cloud safe to print: control characters
// (such as an escape that moves the cursor), line and paragraph
// separators, and invisible format characters (such as U+202E, which
// turns the text after it around) become spaces.
func Clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s))
}

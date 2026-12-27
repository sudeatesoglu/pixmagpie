// Package actions holds every operation magpie can run as a named
// action, so the CLI, the service, hotkeys, the menu bar and the web
// panel all run them the same way (the command pattern).
//
// An action takes its input as text (name=value pairs), checks it, and
// reports a result for people (Text) and for programs (Values).
package actions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/cloud"
	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/feed"
	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
)

// ErrUnknown is returned for an action name the registry does not have.
var ErrUnknown = errors.New("no such action")

// ErrBadInput is wrapped by every error about an action's input.
var ErrBadInput = errors.New("bad input")

// Input is an action's input by parameter name, as text.
type Input map[string]string

// Param describes one input an action takes.
type Param struct {
	Name     string
	Help     string
	Required bool
}

// Result is what an action did.
type Result struct {
	// Text is a sentence for people, such as "Brightness set to 60.".
	Text string
	// Values holds the same facts for programs, such as
	// {"brightness": 60}.
	Values map[string]any
}

// Pictures reads picture files. The adapter that reads them from disk
// lives outside core; tests give a fake.
type Pictures interface {
	Load(path string, maxFrames int) (converter.Source, error)
}

// Feed is the part of the feed player the feed actions steer. They ask
// for it as an interface, so tests give a fake and the actions need
// nothing from the player's other methods. *feed.Player satisfies it.
type Feed interface {
	// Current is the artwork on screen, if one has been shown.
	Current() (cloud.Artwork, bool)
	Next(ctx context.Context) error
	Back(ctx context.Context) error
	Pin(ctx context.Context, on bool) error
	Status() feed.Status
}

// Files fetches an artwork's file from the cloud. A cloud.Gallery
// satisfies it.
type Files interface {
	File(ctx context.Context, fileID string) ([]byte, error)
}

// Env is what actions use from the outside world.
type Env struct {
	Device   device.Device
	Pictures Pictures
	// Feed, Nest and Files serve the feed actions (now, next, back, pin,
	// keep). Each may be nil: then the action that needs it says so.
	Feed  Feed
	Nest  nest.Store
	Files Files
	// Now tells the time, for keep; nil means time.Now.
	Now func() time.Time
	// MaxFrames is how many frames the device takes, and
	// FrameUploadTime how long it needs for each; the latter only
	// serves to tell people how long a loading screen lasts.
	MaxFrames       int
	FrameUploadTime time.Duration
	// Info and Warn, if set, receive messages while an action runs,
	// such as how long an upload will take.
	Info, Warn func(msg string)
	// Progress, if set, is called after each frame of an upload. It
	// must not call the device (see device.Animation).
	Progress func(sent, total int)
}

func (e Env) info(format string, a ...any) {
	if e.Info != nil {
		e.Info(fmt.Sprintf(format, a...))
	}
}

func (e Env) warn(format string, a ...any) {
	if e.Warn != nil {
		e.Warn(fmt.Sprintf(format, a...))
	}
}

// Action is one named operation.
type Action struct {
	Name    string
	Summary string
	Params  []Param
	// Check, if set, validates input without touching the device, so
	// a mistyped command fails before any device is looked up.
	Check func(in Input) error
	// NoDevice marks an action that never uses Env.Device, so a caller
	// need not look for a Pixoo before running it.
	NoDevice bool
	Run      func(ctx context.Context, env Env, in Input) (Result, error)
}

// Registry holds actions by name.
type Registry struct {
	byName map[string]Action
	names  []string
}

// NewRegistry registers as. Names must be unique, lowercase words.
func NewRegistry(as ...Action) (*Registry, error) {
	r := &Registry{byName: map[string]Action{}}
	for _, a := range as {
		if a.Name == "" || a.Name != strings.ToLower(a.Name) || strings.ContainsAny(a.Name, " /") || a.Run == nil {
			return nil, fmt.Errorf("action %q: needs a lowercase name without spaces or slashes, and a Run", a.Name)
		}
		if _, dup := r.byName[a.Name]; dup {
			return nil, fmt.Errorf("action %q registered twice", a.Name)
		}
		r.byName[a.Name] = a
		r.names = append(r.names, a.Name)
	}
	slices.Sort(r.names)
	return r, nil
}

// List returns the actions sorted by name.
func (r *Registry) List() []Action {
	out := make([]Action, len(r.names))
	for i, n := range r.names {
		out[i] = r.byName[n]
	}
	return out
}

// Get returns the action called name.
func (r *Registry) Get(name string) (Action, bool) {
	a, ok := r.byName[name]
	return a, ok
}

// Check validates in for the action called name without running it.
func (r *Registry) Check(name string, in Input) error {
	a, ok := r.byName[name]
	if !ok {
		return fmt.Errorf("%w: %q (see 'magpie actions')", ErrUnknown, name)
	}
	if err := a.checkParams(in); err != nil {
		return err
	}
	if a.Check != nil {
		return a.Check(in)
	}
	return nil
}

// Run checks in and runs the action called name.
func (r *Registry) Run(ctx context.Context, env Env, name string, in Input) (Result, error) {
	if err := r.Check(name, in); err != nil {
		return Result{}, err
	}
	return r.byName[name].Run(ctx, env, in)
}

// checkParams reports every unknown or missing parameter at once.
func (a Action) checkParams(in Input) error {
	var errs []error
	known := map[string]bool{}
	for _, p := range a.Params {
		known[p.Name] = true
		if p.Required && strings.TrimSpace(in[p.Name]) == "" {
			errs = append(errs, fmt.Errorf("%w: %s needs %s (%s)", ErrBadInput, a.Name, p.Name, p.Help))
		}
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if !known[k] {
			errs = append(errs, fmt.Errorf("%w: %s does not take %q", ErrBadInput, a.Name, k))
		}
	}
	return errors.Join(errs...)
}

// badInput wraps a message about one parameter in ErrBadInput.
func badInput(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadInput, fmt.Sprintf(format, a...))
}

// Package feed chooses which artwork of the Divoom feed to show next
// and remembers what was shown. It does no I/O: the list comes from a
// cloud.Gallery, showing is a function the caller gives, and time comes
// from a retry.Clock, so tests run without waiting.
package feed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/cloud"
	"github.com/sudeatesoglu/pixmagpie/internal/core/retry"
)

// Show puts an artwork on the device. It is called from the player's
// own goroutine, one call at a time.
type Show func(ctx context.Context, a cloud.Artwork) error

// Options say how a Player behaves. Only Interval is required: it has
// no default, because how long an artwork should stay depends on the
// device and on the person.
type Options struct {
	// Class is the list to play; the zero value plays Recommend.
	Class cloud.Class
	// Interval is how long an artwork stays before the next one. It
	// must be more than zero.
	Interval time.Duration
	// PageSize is how many artworks one list request asks for; 0 means 12.
	PageSize int
	// HistorySize is how many shown artworks are remembered; 0 means 100.
	HistorySize int
	// MaxFailures is how many artworks in a row are tried in one step
	// when showing fails, before the step gives up; 0 means 3.
	MaxFailures int
	// ListRetry is how long to wait after a failed list request before
	// asking again; 0 means one minute.
	ListRetry time.Duration
	// Clock is the time source; nil means the system clock.
	Clock retry.Clock
	// Log, if set, hears about failures, in plain words.
	Log func(string)
}

// ErrNoHistory means there is nothing before the current artwork.
var ErrNoHistory = errors.New("there is no earlier artwork to go back to")

// ErrStopped means Run has returned, so no command can be carried out.
var ErrStopped = errors.New("the feed player has stopped")

// ErrEmpty means the cloud's list has no artworks.
var ErrEmpty = errors.New("the cloud's list is empty")

// Status is what the player is doing, for a client to show.
type Status struct {
	Paused bool
	Pinned bool
	// Playing is true once an artwork has been shown.
	Playing bool
}

// Player plays the feed. Create it with New, run it with Run, and steer
// it with Next, Back, Pin and Pause from any goroutine. Run owns the
// state; the steering methods hand it a command and wait for the answer.
// Before Run starts a command waits for it (or for its own context); once
// Run has returned a command gives ErrStopped. Run does one thing at a
// time, so a command sent during a slow show or list request waits for it.
type Player struct {
	o    Options
	gal  cloud.Gallery
	show Show
	cmds chan command
	done chan struct{} // closed when Run returns
	ran  atomic.Bool   // Run has been called

	mu   sync.Mutex // guards what the readers see
	snap snapshot
}

type snapshot struct {
	hist   []cloud.Artwork
	pos    int
	paused bool
	pinned bool
}

type commandKind int

const (
	cmdNext commandKind = iota
	cmdBack
	cmdPin
	cmdPause
)

type command struct {
	kind  commandKind
	on    bool // for Pin and Pause: set or clear
	reply chan error
}

// New checks the options and makes a Player. It does nothing until Run.
func New(g cloud.Gallery, show Show, o Options) (*Player, error) {
	if g == nil || show == nil {
		return nil, errors.New("feed: a gallery and a show function are required")
	}
	if o.Interval <= 0 {
		return nil, fmt.Errorf("feed: the interval must be more than zero, got %v", o.Interval)
	}
	if o.Class == 0 {
		o.Class = cloud.Recommend
	}
	if o.PageSize <= 0 {
		o.PageSize = 12
	}
	if o.HistorySize <= 0 {
		o.HistorySize = 100
	}
	if o.MaxFailures <= 0 {
		o.MaxFailures = 3
	}
	if o.ListRetry <= 0 {
		o.ListRetry = time.Minute
	}
	if o.Clock == nil {
		o.Clock = retry.RealClock{}
	}
	return &Player{o: o, gal: g, show: show, cmds: make(chan command), done: make(chan struct{})}, nil
}

// Current is the artwork on screen, if one has been shown.
func (p *Player) Current() (cloud.Artwork, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.snap.hist) == 0 {
		return cloud.Artwork{}, false
	}
	return p.snap.hist[p.snap.pos], true
}

// History is the artworks shown, oldest first, at most HistorySize.
func (p *Player) History() []cloud.Artwork {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]cloud.Artwork(nil), p.snap.hist...)
}

// Status says whether the player is paused or pinned.
func (p *Player) Status() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	return Status{Paused: p.snap.paused, Pinned: p.snap.pinned, Playing: len(p.snap.hist) > 0}
}

// Next shows the next artwork now, and waits a full interval before the
// one after. After Back it replays the artworks in order before asking
// the cloud for new ones. It also ends a pause, and keeps a pin.
func (p *Player) Next(ctx context.Context) error { return p.send(ctx, command{kind: cmdNext}) }

// Back shows the artwork before the current one, and does not move on
// again until a full interval has passed. It also ends a pause.
func (p *Player) Back(ctx context.Context) error { return p.send(ctx, command{kind: cmdBack}) }

// Pin stops the player from moving on by itself while on is true. Next
// and Back still work. Unpinning waits a full interval.
func (p *Player) Pin(ctx context.Context, on bool) error {
	return p.send(ctx, command{kind: cmdPin, on: on})
}

// Pause stops the player from moving on and from showing anything, for
// when something else has the screen. Resuming waits a full interval
// and shows nothing by itself; call Next to move on at once.
func (p *Player) Pause(ctx context.Context, on bool) error {
	return p.send(ctx, command{kind: cmdPause, on: on})
}

func (p *Player) send(ctx context.Context, c command) error {
	c.reply = make(chan error, 1)
	select {
	case p.cmds <- c:
	case <-p.done:
		return ErrStopped
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-c.reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Player) logf(format string, a ...any) {
	if p.o.Log != nil {
		p.o.Log(fmt.Sprintf(format, a...))
	}
}

// Run plays until ctx ends and returns its error. It shows the first
// artwork before it looks at any command. It can be called once.
func (p *Player) Run(ctx context.Context) error {
	if !p.ran.CompareAndSwap(false, true) {
		return errors.New("feed: Run was already called")
	}
	defer close(p.done)
	r := &runner{Player: p}
	due := p.o.Clock.Now().Add(r.step(ctx))
	for {
		var tick chan error
		cancelWait := func() {}
		if !r.paused && !r.pinned {
			var wctx context.Context
			wctx, cancelWait = context.WithCancel(ctx)
			tick = make(chan error, 1) // buffered: a late answer is dropped, not waited for
			wait := due.Sub(p.o.Clock.Now())
			go func() { tick <- p.o.Clock.Sleep(wctx, wait) }()
		}
		select {
		case <-ctx.Done():
			cancelWait()
			return ctx.Err()
		case err := <-tick:
			cancelWait()
			if err != nil {
				continue // the wait was cut short; look again
			}
			due = p.o.Clock.Now().Add(r.step(ctx))
		case c := <-p.cmds:
			cancelWait()
			due = r.handle(ctx, c, due)
		}
	}
}

// runner is the state only Run touches.
type runner struct {
	*Player
	queue  []cloud.Artwork // the rest of the page being played
	offset int             // where the next list request starts
	end    bool            // the last page was short: the next one wraps
	paused bool
	pinned bool
}

// handle runs one command and returns when the next automatic step is
// due. A command that changes nothing leaves the timer alone, so a client
// that repeats one cannot hold the player back.
func (r *runner) handle(ctx context.Context, c command, due time.Time) time.Time {
	now := r.o.Clock.Now()
	var err error
	switch c.kind {
	case cmdNext:
		var wait time.Duration
		wait, err = r.advance(ctx)
		due = now.Add(wait)
		if err == nil {
			r.setPaused(false)
		}
	case cmdBack:
		if err = r.back(ctx); err == nil {
			r.setPaused(false)
			due = now.Add(r.o.Interval)
		}
	case cmdPin:
		if r.pinned != c.on {
			r.pinned = c.on
			r.publish()
			due = now.Add(r.o.Interval)
		}
	case cmdPause:
		if r.paused != c.on {
			r.setPaused(c.on)
			due = now.Add(r.o.Interval)
		}
	}
	c.reply <- err
	return due
}

func (r *runner) setPaused(on bool) {
	r.paused = on
	r.publish()
}

func (r *runner) publish() {
	r.mu.Lock()
	r.snap.paused, r.snap.pinned = r.paused, r.pinned
	r.mu.Unlock()
}

// step moves on and returns how long to wait before the next automatic
// step: a full interval, or ListRetry when the list could not be read.
func (r *runner) step(ctx context.Context) time.Duration {
	wait, err := r.advance(ctx)
	if err != nil && ctx.Err() == nil {
		r.logf("feed: %v", err)
	}
	return wait
}

type listError struct{ error }

func (e listError) Unwrap() error { return e.error }

// advance moves to the next artwork: forward in the history if Back was
// used, else a new one. An artwork that cannot be shown is skipped (and
// forgotten, if it was in the history), up to MaxFailures in a row. It
// returns how long to wait before the next automatic step.
func (r *runner) advance(ctx context.Context) (time.Duration, error) {
	var last error
	for fails := 0; fails < r.o.MaxFailures; {
		r.mu.Lock()
		hist, pos := r.snap.hist, r.snap.pos
		r.mu.Unlock()
		var a cloud.Artwork
		replay := pos < len(hist)-1
		if replay { // after Back: replay what was shown
			a = hist[pos+1]
		} else {
			var err error
			if a, err = r.pick(ctx); err != nil {
				var le listError
				if errors.As(err, &le) { // keep what is on screen; ask again later
					return r.o.ListRetry, fmt.Errorf("could not read the list: %w", le.error)
				}
				return r.o.Interval, err
			}
		}
		if err := r.show(ctx, a); err != nil {
			if ctx.Err() != nil {
				return r.o.Interval, ctx.Err()
			}
			last = err
			fails++
			r.logf("feed: could not show %q: %v", a.Name, err)
			if replay {
				r.mu.Lock()
				r.snap.hist = slices.Delete(slices.Clone(r.snap.hist), pos+1, pos+2)
				r.mu.Unlock()
			}
			continue
		}
		if replay {
			r.mu.Lock()
			r.snap.pos++
			r.mu.Unlock()
		} else {
			r.remember(a)
		}
		return r.o.Interval, nil
	}
	return r.o.Interval, fmt.Errorf("could not show %d artworks in a row: %w", r.o.MaxFailures, last)
}

// remember adds a shown artwork to the history, dropping the oldest.
func (r *runner) remember(a cloud.Artwork) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snap.hist = append(r.snap.hist, a)
	if over := len(r.snap.hist) - r.o.HistorySize; over > 0 {
		r.snap.hist = append([]cloud.Artwork(nil), r.snap.hist[over:]...)
	}
	r.snap.pos = len(r.snap.hist) - 1
}

func (r *runner) back(ctx context.Context) error {
	r.mu.Lock()
	hist, pos := r.snap.hist, r.snap.pos
	r.mu.Unlock()
	if pos == 0 {
		return ErrNoHistory
	}
	if err := r.show(ctx, hist[pos-1]); err != nil {
		return fmt.Errorf("could not show %q: %w", hist[pos-1].Name, err)
	}
	r.mu.Lock()
	r.snap.pos--
	r.mu.Unlock()
	return nil
}

// pick takes the next artwork of the list, asking for a new page only
// when the last one is used up, and starting again at the top after the
// end. It skips the artwork on screen, unless that is all there is.
func (r *runner) pick(ctx context.Context) (cloud.Artwork, error) {
	cur, playing := r.Current()
	var same *cloud.Artwork
	wraps := 0
	giveUp := func() (cloud.Artwork, error) {
		if same != nil {
			return *same, nil
		}
		return cloud.Artwork{}, ErrEmpty
	}
	for {
		if len(r.queue) == 0 {
			if r.end { // a short page was the last one: no request needed to know
				r.end, r.offset = false, 0
				if wraps++; wraps > 1 {
					return giveUp()
				}
			}
			page, err := r.gal.List(ctx, r.o.Class, r.offset, r.o.PageSize)
			if err != nil {
				return cloud.Artwork{}, listError{err}
			}
			if len(page) == 0 { // the end fell on a page border, or the list is empty
				if r.offset == 0 {
					return giveUp()
				}
				r.offset = 0
				if wraps++; wraps > 1 {
					return giveUp()
				}
				continue
			}
			r.queue = page
			r.offset += len(page)
			r.end = len(page) < r.o.PageSize
		}
		a := r.queue[0]
		r.queue = r.queue[1:]
		if playing && same == nil && a.GalleryID == cur.GalleryID {
			s := a
			same = &s
			continue
		}
		return a, nil
	}
}

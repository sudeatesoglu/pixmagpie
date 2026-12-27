package feed

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/cloud"
	"github.com/sudeatesoglu/pixmagpie/internal/core/cloud/cloudtest"
)

const interval = 10 * time.Second

// fakeClock moves only when a test calls Advance. A Sleep waits for it.
type fakeClock struct {
	mu       sync.Mutex
	now      time.Time
	sleepers map[*sleeper]struct{}
}

type sleeper struct {
	ctx   context.Context
	until time.Time
	done  chan struct{}
}

func newClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC), sleepers: map[*sleeper]struct{}{}}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	if d <= 0 {
		c.mu.Unlock()
		return nil
	}
	s := &sleeper{ctx: ctx, until: c.now.Add(d), done: make(chan struct{})}
	c.sleepers[s] = struct{}{}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.sleepers, s)
		c.mu.Unlock()
	}()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Advance moves time forward and wakes the sleeps that are due.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for s := range c.sleepers {
		if !s.until.After(c.now) {
			select {
			case <-s.done:
			default:
				close(s.done)
			}
		}
	}
}

// waitFor blocks until some live sleep ends exactly at the time that is d
// from now: the player has settled and is waiting for it.
func (c *fakeClock) waitFor(t *testing.T, d time.Duration) {
	t.Helper()
	want := c.Now().Add(d)
	deadline := time.Now().Add(5 * time.Second)
	for {
		c.mu.Lock()
		found := false
		for s := range c.sleepers {
			if s.until.Equal(want) && s.ctx.Err() == nil { // not one already cancelled
				found = true
			}
		}
		c.mu.Unlock()
		if found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the player never waited until now+%v", d)
		}
		time.Sleep(time.Millisecond)
	}
}

// rig is a Player on a fake clock and a fake gallery that records shows.
type rig struct {
	t      *testing.T
	p      *Player
	clock  *fakeClock
	gal    *cloudtest.Fake
	shown  chan int64
	cancel context.CancelFunc
	once   sync.Once
	done   chan error

	mu      sync.Mutex
	failIDs map[int64]bool
	showErr error // every show fails with this when set
	tries   []int64
}

func list(n int) []cloud.Artwork {
	var out []cloud.Artwork
	for i := 1; i <= n; i++ {
		out = append(out, cloud.Artwork{GalleryID: int64(i), FileID: fmt.Sprintf("f%d", i), Name: fmt.Sprintf("art %d", i)})
	}
	return out
}

// newRig makes the rig; start runs the player.
func newRig(t *testing.T, n int, o Options, errs ...error) *rig {
	t.Helper()
	r := &rig{t: t, clock: newClock(), shown: make(chan int64, 1000), failIDs: map[int64]bool{}}
	r.gal = &cloudtest.Fake{Pages: map[cloud.Class][]cloud.Artwork{cloud.Recommend: list(n)}, ListErrs: errs}
	o.Clock = r.clock
	if o.Interval == 0 {
		o.Interval = interval
	}
	p, err := New(r.gal, r.show, o)
	if err != nil {
		t.Fatal(err)
	}
	r.p = p
	return r
}

func (r *rig) show(_ context.Context, a cloud.Artwork) error {
	r.mu.Lock()
	r.tries = append(r.tries, a.GalleryID)
	err := r.showErr
	if err == nil && r.failIDs[a.GalleryID] {
		err = errors.New("the device refused")
	}
	r.mu.Unlock()
	if err != nil {
		return err
	}
	r.shown <- a.GalleryID
	return nil
}

func (r *rig) setShowErr(err error) {
	r.mu.Lock()
	r.showErr = err
	r.mu.Unlock()
}

func (r *rig) attempts() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int64(nil), r.tries...)
}

func (r *rig) start() {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.done = make(chan error, 1)
	go func() { r.done <- r.p.Run(ctx) }()
	r.t.Cleanup(r.stop)
}

// stop ends Run and waits for it; calling it twice is fine (the test
// cleanup calls it too).
func (r *rig) stop() {
	r.once.Do(func() {
		r.cancel()
		select {
		case err := <-r.done:
			if !errors.Is(err, context.Canceled) {
				r.t.Errorf("Run returned %v", err)
			}
		case <-time.After(5 * time.Second):
			r.t.Error("Run did not return")
		}
	})
}

// expect waits for the next show and checks which artwork it was.
func (r *rig) expect(want int64) {
	r.t.Helper()
	select {
	case got := <-r.shown:
		if got != want {
			r.t.Fatalf("showed %d, want %d", got, want)
		}
	case <-time.After(5 * time.Second):
		r.t.Fatalf("nothing was shown, want %d", want)
	}
}

// quiet checks that nothing is shown for a short while. The player
// reacts to the fake clock on its own goroutine, so the check waits a
// moment: a player that wrongly shows does so within microseconds.
func (r *rig) quiet() {
	r.t.Helper()
	select {
	case got := <-r.shown:
		r.t.Fatalf("showed %d, want nothing", got)
	case <-time.After(30 * time.Millisecond):
	}
}

// eventually waits for ok to hold.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func ctx() context.Context { return context.Background() }

func TestNewNeedsAnInterval(t *testing.T) {
	g := &cloudtest.Fake{}
	noShow := func(context.Context, cloud.Artwork) error { return nil }
	for _, d := range []time.Duration{0, -time.Second} {
		if _, err := New(g, noShow, Options{Interval: d}); err == nil {
			t.Errorf("interval %v was accepted", d)
		}
	}
	if _, err := New(nil, noShow, Options{Interval: time.Second}); err == nil {
		t.Error("no gallery was accepted")
	}
	if _, err := New(g, nil, Options{Interval: time.Second}); err == nil {
		t.Error("no show function was accepted")
	}
}

func TestShowsTheFirstAtOnceThenAdvancesAfterTheInterval(t *testing.T) {
	r := newRig(t, 5, Options{})
	r.start()
	r.expect(1)
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval - time.Millisecond)
	r.quiet() // not yet
	r.clock.Advance(time.Millisecond)
	r.expect(2)
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval)
	r.expect(3)
	// The show function reports before the player records the artwork,
	// so wait for the record.
	eventually(t, "Current to be 3", func() bool {
		a, ok := r.p.Current()
		return ok && a.GalleryID == 3
	})
}

func TestNextShowsAtOnceAndRestartsTheInterval(t *testing.T) {
	r := newRig(t, 5, Options{})
	r.start()
	r.expect(1)
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval - time.Second)
	if err := r.p.Next(ctx()); err != nil {
		t.Fatal(err)
	}
	r.expect(2)
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval - time.Millisecond) // the old timer would have fired by now
	r.quiet()
	r.clock.Advance(time.Millisecond)
	r.expect(3)
}

func TestBackShowsTheEarlierOneAndDoesNotAdvanceBeforeAFullInterval(t *testing.T) {
	r := newRig(t, 5, Options{})
	r.start()
	r.expect(1)
	if err := r.p.Back(ctx()); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("Back at the start: %v", err)
	}
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval)
	r.expect(2)
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval - time.Second)
	if err := r.p.Back(ctx()); err != nil {
		t.Fatal(err)
	}
	r.expect(1)
	if a, _ := r.p.Current(); a.GalleryID != 1 {
		t.Fatalf("Current = %d", a.GalleryID)
	}
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval - time.Millisecond)
	r.quiet() // the earlier timer must not move on early
	r.clock.Advance(time.Millisecond)
	r.expect(2) // forward again through the history, not a new artwork
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval)
	r.expect(3)
	if got := r.gal.Count("List"); got != 1 {
		t.Fatalf("%d list requests", got)
	}
}

func TestPinStopsTheTimer(t *testing.T) {
	r := newRig(t, 5, Options{})
	r.start()
	r.expect(1)
	if err := r.p.Pin(ctx(), true); err != nil {
		t.Fatal(err)
	}
	if !r.p.Status().Pinned {
		t.Fatal("not pinned")
	}
	for i := 0; i < 5; i++ {
		r.clock.Advance(interval)
	}
	r.quiet()
	if err := r.p.Next(ctx()); err != nil { // a person asking still works
		t.Fatal(err)
	}
	r.expect(2)
	for i := 0; i < 3; i++ {
		r.clock.Advance(interval)
	}
	r.quiet() // and stays pinned
	if err := r.p.Pin(ctx(), false); err != nil {
		t.Fatal(err)
	}
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval)
	r.expect(3)
}

func TestPauseAndResume(t *testing.T) {
	r := newRig(t, 5, Options{})
	r.start()
	r.expect(1)
	if err := r.p.Pause(ctx(), true); err != nil {
		t.Fatal(err)
	}
	if !r.p.Status().Paused {
		t.Fatal("not paused")
	}
	for i := 0; i < 5; i++ {
		r.clock.Advance(interval)
	}
	r.quiet()
	if err := r.p.Pause(ctx(), false); err != nil {
		t.Fatal(err)
	}
	r.quiet() // resuming shows nothing by itself
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval)
	r.expect(2)

	// Next ends a pause and moves on.
	if err := r.p.Pause(ctx(), true); err != nil {
		t.Fatal(err)
	}
	if err := r.p.Next(ctx()); err != nil {
		t.Fatal(err)
	}
	r.expect(3)
	if r.p.Status().Paused {
		t.Fatal("still paused after Next")
	}
}

func TestAFailedShowSkipsToTheNextOne(t *testing.T) {
	r := newRig(t, 5, Options{})
	r.failIDs[1], r.failIDs[2] = true, true
	r.start()
	r.expect(3)
	if got := r.attempts(); !reflect.DeepEqual(got, []int64{1, 2, 3}) {
		t.Fatalf("tried %v", got)
	}
	eventually(t, "the history to hold only 3", func() bool {
		h := r.p.History()
		return len(h) == 1 && h[0].GalleryID == 3
	})
}

func TestFailuresInARowAreCapped(t *testing.T) {
	var logged []string
	var mu sync.Mutex
	r := newRig(t, 50, Options{MaxFailures: 3, Log: func(s string) { mu.Lock(); logged = append(logged, s); mu.Unlock() }})
	r.setShowErr(errors.New("the device is off"))
	r.start()
	r.clock.waitFor(t, interval) // the first step gave up and waits an interval
	if got := r.attempts(); len(got) != 3 {
		t.Fatalf("tried %v, want 3 artworks", got)
	}
	r.clock.Advance(interval)
	r.clock.waitFor(t, interval)
	if got := r.attempts(); len(got) != 6 {
		t.Fatalf("after one interval tried %v, want 6 in all", got)
	}
	if _, ok := r.p.Current(); ok {
		t.Fatal("nothing was shown, yet there is a current artwork")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(logged) == 0 {
		t.Fatal("nothing was logged")
	}
	// When the device is back, the next step shows again.
	r.setShowErr(nil)
	r.clock.Advance(interval)
	r.expect(7)
}

func TestAListFailureKeepsTheCurrentArtworkAndTriesAgainLater(t *testing.T) {
	// Pages of two: the first request works, the second is refused.
	r := newRig(t, 6, Options{PageSize: 2, ListRetry: time.Minute}, nil, cloud.ErrRateLimited)
	r.start()
	r.expect(1)
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval)
	r.expect(2)
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval) // the page is used up: the list is asked, and refused
	r.clock.waitFor(t, time.Minute)
	r.quiet()
	if a, _ := r.p.Current(); a.GalleryID != 2 {
		t.Fatalf("Current = %d, the artwork on screen must stay", a.GalleryID)
	}
	if got := r.gal.Count("List"); got != 2 {
		t.Fatalf("%d list requests", got)
	}
	// It does not try again at the interval, only after ListRetry.
	r.clock.Advance(interval)
	r.quiet()
	r.clock.Advance(time.Minute - interval)
	r.expect(3)
	if got := r.gal.Count("List"); got != 3 {
		t.Fatalf("%d list requests", got)
	}
}

func TestAListFailureFromNextIsReturned(t *testing.T) {
	r := newRig(t, 3, Options{PageSize: 1}, nil, cloud.ErrRateLimited)
	r.start()
	r.expect(1)
	err := r.p.Next(ctx())
	if !errors.Is(err, cloud.ErrRateLimited) {
		t.Fatalf("Next = %v", err)
	}
	if a, _ := r.p.Current(); a.GalleryID != 1 {
		t.Fatalf("Current = %d", a.GalleryID)
	}
	r.quiet()
}

func TestOneListRequestPerPage(t *testing.T) {
	r := newRig(t, 7, Options{PageSize: 3})
	r.start()
	r.expect(1)
	for want := int64(2); want <= 7; want++ {
		if err := r.p.Next(ctx()); err != nil {
			t.Fatal(err)
		}
		r.expect(want)
	}
	// Pages: offsets 0, 3, 6. The last page is short, so the wrap needs no extra request.
	want := []string{"List recommend 0 3", "List recommend 3 3", "List recommend 6 3"}
	if got := r.gal.CallList(); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests %q", got)
	}
	if err := r.p.Next(ctx()); err != nil { // back to the top of the list
		t.Fatal(err)
	}
	r.expect(1)
	want = append(want, "List recommend 0 3")
	if got := r.gal.CallList(); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests %q", got)
	}
}

func TestAListThatEndsOnAPageBorderWraps(t *testing.T) {
	r := newRig(t, 4, Options{PageSize: 2})
	r.start()
	r.expect(1)
	for _, want := range []int64{2, 3, 4, 1} {
		if err := r.p.Next(ctx()); err != nil {
			t.Fatal(err)
		}
		r.expect(want)
	}
	want := []string{"List recommend 0 2", "List recommend 2 2", "List recommend 4 2", "List recommend 0 2"}
	if got := r.gal.CallList(); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests %q", got)
	}
}

func TestTheArtworkOnScreenIsNotRepeatedExceptWhenItIsTheOnlyOne(t *testing.T) {
	r := newRig(t, 2, Options{PageSize: 5})
	r.start()
	r.expect(1)
	for _, want := range []int64{2, 1, 2} { // across the wrap, never twice in a row
		if err := r.p.Next(ctx()); err != nil {
			t.Fatal(err)
		}
		r.expect(want)
	}

	one := newRig(t, 1, Options{})
	one.start()
	one.expect(1)
	if err := one.p.Next(ctx()); err != nil {
		t.Fatal(err)
	}
	one.expect(1) // the only artwork there is
}

func TestAnEmptyListIsAnErrorNotALoop(t *testing.T) {
	r := newRig(t, 0, Options{})
	r.start()
	r.clock.waitFor(t, interval)
	if err := r.p.Next(ctx()); !errors.Is(err, ErrEmpty) {
		t.Fatalf("Next = %v", err)
	}
	if got := r.gal.Count("List"); got > 4 {
		t.Fatalf("%d list requests for an empty list", got)
	}
}

func TestHistoryIsBounded(t *testing.T) {
	r := newRig(t, 50, Options{HistorySize: 3})
	r.start()
	r.expect(1)
	for want := int64(2); want <= 10; want++ {
		if err := r.p.Next(ctx()); err != nil {
			t.Fatal(err)
		}
		r.expect(want)
	}
	h := r.p.History()
	if len(h) != 3 || h[0].GalleryID != 8 || h[2].GalleryID != 10 {
		t.Fatalf("History = %+v", h)
	}
	for _, want := range []int64{9, 8} {
		if err := r.p.Back(ctx()); err != nil {
			t.Fatal(err)
		}
		r.expect(want)
	}
	if err := r.p.Back(ctx()); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("a third Back: %v", err)
	}
}

func TestACommandAfterStopGivesErrStoppedAtOnce(t *testing.T) {
	r := newRig(t, 3, Options{})
	r.start()
	r.expect(1)
	r.stop()
	if err := r.p.Next(context.Background()); !errors.Is(err, ErrStopped) { // must not hang
		t.Fatalf("Next after stop = %v", err)
	}
	if err := r.p.Pause(context.Background(), true); !errors.Is(err, ErrStopped) {
		t.Fatalf("Pause after stop = %v", err)
	}
}

func TestACommandBeforeRunWaitsForItsContext(t *testing.T) {
	r := newRig(t, 3, Options{})
	c, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := r.p.Next(c); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Next before Run = %v", err)
	}
}

func TestRunCanBeCalledOnlyOnce(t *testing.T) {
	r := newRig(t, 3, Options{})
	r.start()
	r.expect(1)
	if err := r.p.Run(context.Background()); err == nil {
		t.Fatal("a second Run was accepted")
	}
}

func TestTheFirstArtworkIsShownEvenIfAPinComesFirst(t *testing.T) {
	for i := 0; i < 20; i++ { // the order of two ready events used to be random
		r := newRig(t, 3, Options{})
		r.start()
		if err := r.p.Pin(ctx(), true); err != nil {
			t.Fatal(err)
		}
		r.expect(1)
		r.stop()
	}
}

func TestAFailedReplayIsSkippedAndForgotten(t *testing.T) {
	r := newRig(t, 5, Options{})
	r.start()
	r.expect(1)
	for want := int64(2); want <= 3; want++ {
		if err := r.p.Next(ctx()); err != nil {
			t.Fatal(err)
		}
		r.expect(want)
	}
	for _, want := range []int64{2, 1} {
		if err := r.p.Back(ctx()); err != nil {
			t.Fatal(err)
		}
		r.expect(want)
	}
	r.mu.Lock()
	r.failIDs[2] = true // the device will not show 2 again
	r.mu.Unlock()
	if err := r.p.Next(ctx()); err != nil { // replays 2, fails, goes on to 3
		t.Fatal(err)
	}
	r.expect(3)
	for _, a := range r.p.History() {
		if a.GalleryID == 2 {
			t.Fatalf("an artwork that cannot be shown stayed in the history: %+v", r.p.History())
		}
	}
	if err := r.p.Next(ctx()); err != nil { // and the player is not stuck
		t.Fatal(err)
	}
	r.expect(4)
}

func TestACommandThatChangesNothingDoesNotHoldTheTimerBack(t *testing.T) {
	r := newRig(t, 5, Options{})
	r.start()
	r.expect(1)
	r.clock.waitFor(t, interval)
	r.clock.Advance(interval - time.Second)
	_ = r.p.Pause(ctx(), false) // already running
	_ = r.p.Pin(ctx(), false)   // already unpinned
	if err := r.p.Back(ctx()); !errors.Is(err, ErrNoHistory) {
		t.Fatal(err)
	}
	r.clock.waitFor(t, time.Second) // still waiting for the original time
	r.clock.Advance(time.Second)    // which is up now
	r.expect(2)
}

func TestAFailedBackKeepsAPause(t *testing.T) {
	r := newRig(t, 5, Options{})
	r.start()
	r.expect(1)
	if err := r.p.Pause(ctx(), true); err != nil {
		t.Fatal(err)
	}
	if err := r.p.Back(ctx()); !errors.Is(err, ErrNoHistory) {
		t.Fatal(err)
	}
	if !r.p.Status().Paused {
		t.Fatal("a Back that did nothing ended the pause")
	}
}

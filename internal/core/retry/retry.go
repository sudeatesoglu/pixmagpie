// Package retry runs an operation again when it fails for a reason
// that passes, such as a device dropping off Wi-Fi for a moment, and
// gives up with a reason when it does not (ADR-0006).
//
// It never sleeps past the caller's deadline and stops at once when the
// caller's context is cancelled.
package retry

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

// Policy says how hard to try.
type Policy struct {
	// Attempts is the most tries, the first included; 1 means no retry.
	Attempts int
	// First is the wait before the second try; each wait after that is
	// twice the one before, up to MaxWait.
	First, MaxWait time.Duration
	// Total bounds the time from the first try to the start of the
	// last; 0 means only Attempts and the context bound it.
	Total time.Duration
}

// Default is the policy for one command typed by a person: three tries
// within 15 seconds.
var Default = Policy{Attempts: 3, First: 500 * time.Millisecond, MaxWait: 4 * time.Second, Total: 15 * time.Second}

// Once tries one time: for work that must be quick, such as asking
// every address on a network whether it is a Pixoo.
var Once = Policy{Attempts: 1}

// Clock is the time source; tests give one that does not really wait.
type Clock interface {
	Now() time.Time
	// Sleep waits d, or returns ctx's error if ctx ends first.
	Sleep(ctx context.Context, d time.Duration) error
}

// RealClock is the system clock.
type RealClock struct{}

// Now is time.Now.
func (RealClock) Now() time.Time { return time.Now() }

// Sleep waits d or until ctx ends.
func (RealClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Attempt describes a failed try that will be tried again.
type Attempt struct {
	// Number is the try that just failed (1 for the first); Of is the
	// most there will be.
	Number, Of int
	Err        error
	// Wait is how long until the next try.
	Wait time.Duration
}

// GaveUp is returned when every try failed with a reason worth
// another try. It wraps the last error, so errors.Is and errors.As see
// through it.
type GaveUp struct {
	Tries   int
	Elapsed time.Duration
	Err     error
}

func (g *GaveUp) Error() string {
	return fmt.Sprintf("%v; tried %d times over %s", g.Err, g.Tries, g.Elapsed.Round(100*time.Millisecond))
}

func (g *GaveUp) Unwrap() error { return g.Err }

// Options are the parts of a Do call that are not the policy.
type Options struct {
	// Clock defaults to RealClock.
	Clock Clock
	// Retryable says whether err is worth another try. Context errors
	// never are, whatever it says.
	Retryable func(err error) bool
	// OnRetry, if set, hears about each failed try before the wait.
	OnRetry func(Attempt)
	// Jitter spreads waits so many clients do not retry in step;
	// defaults to a random factor between 0.8 and 1.2. Tests set it to
	// return d unchanged.
	Jitter func(d time.Duration) time.Duration
}

// Do runs fn until it succeeds, fails for a reason not worth another
// try, runs out of tries or time, or ctx ends.
func Do(ctx context.Context, p Policy, o Options, fn func(ctx context.Context) error) error {
	clock := o.Clock
	if clock == nil {
		clock = RealClock{}
	}
	jitter := o.Jitter
	if jitter == nil {
		jitter = func(d time.Duration) time.Duration {
			return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
		}
	}
	attempts := max(p.Attempts, 1)
	start := clock.Now()
	wait := p.First

	for n := 1; ; n++ {
		err := fn(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || o.Retryable == nil || !o.Retryable(err) {
			return err
		}
		elapsed := clock.Now().Sub(start)
		gaveUp := &GaveUp{Tries: n, Elapsed: elapsed, Err: err}
		if n >= attempts {
			if n == 1 {
				return err // no retries were allowed: nothing to explain
			}
			return gaveUp
		}
		w := jitter(wait)
		if p.Total > 0 && elapsed+w > p.Total {
			return gaveUp
		}
		if dl, ok := ctx.Deadline(); ok && clock.Now().Add(w).After(dl) {
			return gaveUp
		}
		if o.OnRetry != nil {
			o.OnRetry(Attempt{Number: n, Of: attempts, Err: err, Wait: w})
		}
		if err := clock.Sleep(ctx, w); err != nil {
			return err
		}
		wait = min(wait*2, max(p.MaxWait, p.First))
	}
}

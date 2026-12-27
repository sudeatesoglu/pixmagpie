package retry

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// fakeClock moves forward only when Sleep is called, so tests of long
// waits finish at once.
type fakeClock struct {
	now   time.Time
	slept []time.Duration
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.slept = append(c.slept, d)
	c.now = c.now.Add(d)
	return nil
}

var (
	errPassing = errors.New("no answer")
	errFinal   = errors.New("refused")
)

func options(c *fakeClock, heard *[]Attempt) Options {
	return Options{
		Clock:     c,
		Retryable: func(err error) bool { return errors.Is(err, errPassing) },
		OnRetry:   func(a Attempt) { *heard = append(*heard, a) },
		Jitter:    func(d time.Duration) time.Duration { return d },
	}
}

// failing returns errs in order, then nil, counting calls.
func failing(calls *int, errs ...error) func(context.Context) error {
	return func(context.Context) error {
		*calls++
		if *calls <= len(errs) {
			return errs[*calls-1]
		}
		return nil
	}
}

func TestSucceedsAfterPassingFailures(t *testing.T) {
	c := &fakeClock{}
	var heard []Attempt
	calls := 0
	err := Do(context.Background(), Default, options(c, &heard), failing(&calls, errPassing, errPassing))
	if err != nil || calls != 3 {
		t.Fatalf("err %v after %d calls", err, calls)
	}
	if len(c.slept) != 2 || c.slept[0] != 500*time.Millisecond || c.slept[1] != time.Second {
		t.Fatalf("slept %v, want 500ms then 1s", c.slept)
	}
	if len(heard) != 2 || heard[0].Number != 1 || heard[0].Of != 3 || heard[1].Wait != time.Second {
		t.Fatalf("heard %+v", heard)
	}
}

func TestGivesUpWithAReason(t *testing.T) {
	c := &fakeClock{}
	var heard []Attempt
	calls := 0
	err := Do(context.Background(), Default, options(c, &heard), failing(&calls, errPassing, errPassing, errPassing, errPassing))
	var g *GaveUp
	if !errors.As(err, &g) || g.Tries != 3 || calls != 3 || !errors.Is(err, errPassing) {
		t.Fatalf("err %v after %d calls", err, calls)
	}
	if !strings.Contains(err.Error(), "; tried 3 times over 1.5s") {
		t.Fatalf("message %q", err)
	}
	if len(heard) != 2 {
		t.Fatalf("heard %d retries", len(heard))
	}
}

func TestDoesNotRetryOtherErrors(t *testing.T) {
	for _, final := range []error{errFinal, context.Canceled} {
		c := &fakeClock{}
		var heard []Attempt
		calls := 0
		err := Do(context.Background(), Default, options(c, &heard), failing(&calls, final))
		if !errors.Is(err, final) || calls != 1 || len(c.slept) != 0 || len(heard) != 0 {
			t.Fatalf("%v: err %v after %d calls, slept %v", final, err, calls, c.slept)
		}
		var g *GaveUp
		if errors.As(err, &g) {
			t.Fatalf("%v: reported as giving up", final)
		}
	}
}

func TestNoRetryWithoutAClassifier(t *testing.T) {
	calls := 0
	err := Do(context.Background(), Default, Options{Clock: &fakeClock{}}, failing(&calls, errPassing))
	if !errors.Is(err, errPassing) || calls != 1 {
		t.Fatalf("err %v after %d calls", err, calls)
	}
}

func TestOnceReturnsThePlainError(t *testing.T) {
	var heard []Attempt
	calls := 0
	err := Do(context.Background(), Once, options(&fakeClock{}, &heard), failing(&calls, errPassing))
	var g *GaveUp
	if err != errPassing || errors.As(err, &g) || calls != 1 {
		t.Fatalf("err %v after %d calls", err, calls)
	}
}

func TestTotalBoundsTheWaiting(t *testing.T) {
	c := &fakeClock{}
	var heard []Attempt
	calls := 0
	slow := func(ctx context.Context) error {
		calls++
		c.now = c.now.Add(5 * time.Second) // each try takes 5 s
		return errPassing
	}
	p := Policy{Attempts: 10, First: time.Second, MaxWait: time.Second, Total: 11 * time.Second}
	err := Do(context.Background(), p, options(c, &heard), slow)
	// The first try ends at 5 s, the second starts at 6 s and ends at
	// 11 s; a third would start at 12 s, past the 11 s total.
	var g *GaveUp
	if !errors.As(err, &g) || calls != 2 {
		t.Fatalf("err %v after %d calls", err, calls)
	}
}

func TestWaitsDoubleUpToTheCap(t *testing.T) {
	c := &fakeClock{}
	var heard []Attempt
	calls := 0
	p := Policy{Attempts: 6, First: time.Second, MaxWait: 3 * time.Second}
	errs := []error{errPassing, errPassing, errPassing, errPassing, errPassing}
	if err := Do(context.Background(), p, options(c, &heard), failing(&calls, errs...)); err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second, 3 * time.Second}
	for i := range want {
		if c.slept[i] != want[i] {
			t.Fatalf("slept %v, want %v", c.slept, want)
		}
	}
}

func TestStopsWhenCancelledWhileWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c := &fakeClock{}
	calls := 0
	o := Options{
		Clock:     c,
		Retryable: func(error) bool { return true },
		OnRetry:   func(Attempt) { cancel() }, // Ctrl-C during the wait
		Jitter:    func(d time.Duration) time.Duration { return d },
	}
	err := Do(ctx, Default, o, failing(&calls, errPassing, errPassing))
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("err %v after %d calls", err, calls)
	}
}

func TestDoesNotWaitPastTheDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	calls := 0
	start := time.Now()
	o := Options{Retryable: func(error) bool { return true }}
	err := Do(ctx, Default, o, failing(&calls, errPassing, errPassing))
	var g *GaveUp
	if !errors.As(err, &g) || calls != 1 || time.Since(start) > 150*time.Millisecond {
		t.Fatalf("err %v after %d calls in %v", err, calls, time.Since(start))
	}
}

func TestRealClockSleep(t *testing.T) {
	if err := (RealClock{}).Sleep(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (RealClock{}).Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

func TestDefaultJitterStaysNear(t *testing.T) {
	for range 50 {
		var heard []Attempt
		calls := 0
		o := Options{Clock: &fakeClock{}, Retryable: func(error) bool { return true }, OnRetry: func(a Attempt) { heard = append(heard, a) }}
		_ = Do(context.Background(), Policy{Attempts: 2, First: time.Second}, o, failing(&calls, errPassing))
		if w := heard[0].Wait; w < 800*time.Millisecond || w > 1200*time.Millisecond {
			t.Fatalf("wait %v outside 0.8–1.2 s", w)
		}
	}
}

package cloud

import (
	"errors"
	"testing"
)

func TestClassNames(t *testing.T) {
	for c, want := range map[Class]string{Recommend: "recommend", New: "new", 0: "unknown", 9: "unknown"} {
		if got := c.String(); got != want {
			t.Errorf("Class(%d) = %q, want %q", int(c), got, want)
		}
	}
}

func TestTheErrorsAreDifferent(t *testing.T) {
	if errors.Is(ErrRateLimited, ErrUnavailable) || errors.Is(ErrUnavailable, ErrRateLimited) {
		t.Fatal("a caller must be able to tell them apart")
	}
}

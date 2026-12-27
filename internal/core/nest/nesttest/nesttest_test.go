package nesttest

import (
	"context"
	"errors"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
)

func TestFakeIsAStore(t *testing.T) {
	Run(t, func(*testing.T) nest.Store { return &Fake{} })
}

func TestFakeErr(t *testing.T) {
	boom := errors.New("boom")
	f := &Fake{Err: boom}
	ctx := context.Background()
	if _, err := f.List(ctx); !errors.Is(err, boom) {
		t.Fatalf("List = %v", err)
	}
	if err := f.Add(ctx, nest.Item{GalleryID: 1}, nil); !errors.Is(err, boom) {
		t.Fatalf("Add = %v", err)
	}
}

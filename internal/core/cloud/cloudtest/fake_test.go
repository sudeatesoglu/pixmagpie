package cloudtest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/core/cloud"
)

var _ cloud.Gallery = (*Fake)(nil) // the fake is a Gallery

func artworks(n int) []cloud.Artwork {
	var out []cloud.Artwork
	for i := 0; i < n; i++ {
		out = append(out, cloud.Artwork{GalleryID: int64(100 + i), FileID: fmt.Sprintf("f%d", i), Name: fmt.Sprintf("art %d", i)})
	}
	return out
}

func TestListPages(t *testing.T) {
	ctx := context.Background()
	f := &Fake{Pages: map[cloud.Class][]cloud.Artwork{cloud.Recommend: artworks(5), cloud.New: artworks(2)}}
	got, err := f.List(ctx, cloud.Recommend, 0, 2)
	if err != nil || len(got) != 2 || got[0].FileID != "f0" || got[1].FileID != "f1" {
		t.Fatalf("first page = %+v, %v", got, err)
	}
	got, err = f.List(ctx, cloud.Recommend, 4, 3) // the last page is short
	if err != nil || len(got) != 1 || got[0].FileID != "f4" {
		t.Fatalf("last page = %+v, %v", got, err)
	}
	got, err = f.List(ctx, cloud.New, 0, 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("new = %+v, %v", got, err)
	}
}

func TestPagingPastTheEndIsEmptyNotAnError(t *testing.T) {
	ctx := context.Background()
	f := &Fake{Pages: map[cloud.Class][]cloud.Artwork{cloud.Recommend: artworks(3)}}
	for _, offset := range []int{3, 4, 100} {
		got, err := f.List(ctx, cloud.Recommend, offset, 5)
		if err != nil || len(got) != 0 {
			t.Errorf("offset %d = %+v, %v", offset, got, err)
		}
	}
	if got, err := f.List(ctx, cloud.New, 0, 5); err != nil || len(got) != 0 {
		t.Errorf("a list with no pages = %+v, %v", got, err)
	}
	if got, err := f.List(ctx, cloud.Recommend, 0, 0); err != nil || len(got) != 0 {
		t.Errorf("n = 0 gave %+v, %v", got, err)
	}
}

func TestAnInjectedErrorComesBack(t *testing.T) {
	ctx := context.Background()
	f := &Fake{Pages: map[cloud.Class][]cloud.Artwork{cloud.Recommend: artworks(3)}, Files: map[string][]byte{"f0": {1}}}
	f.ListErrs = []error{cloud.ErrRateLimited, nil}
	if _, err := f.List(ctx, cloud.Recommend, 0, 1); !errors.Is(err, cloud.ErrRateLimited) {
		t.Fatalf("first call: %v", err)
	}
	if got, err := f.List(ctx, cloud.Recommend, 0, 1); err != nil || len(got) != 1 {
		t.Fatalf("second call: %+v, %v", got, err)
	}
	if _, err := f.List(ctx, cloud.Recommend, 0, 1); err != nil { // the queue is used up
		t.Fatalf("third call: %v", err)
	}
	f.Err = cloud.ErrUnavailable
	if _, err := f.List(ctx, cloud.Recommend, 0, 1); !errors.Is(err, cloud.ErrUnavailable) {
		t.Fatalf("Err: %v", err)
	}
	if _, err := f.File(ctx, "f0"); !errors.Is(err, cloud.ErrUnavailable) {
		t.Fatalf("File with Err: %v", err)
	}
	f.Err = nil
	f.FileErrs = []error{cloud.ErrRateLimited}
	if _, err := f.File(ctx, "f0"); !errors.Is(err, cloud.ErrRateLimited) {
		t.Fatalf("File queue: %v", err)
	}
}

func TestFile(t *testing.T) {
	ctx := context.Background()
	f := &Fake{Files: map[string][]byte{"f0": {1, 2, 3}}}
	b, err := f.File(ctx, "f0")
	if err != nil || !reflect.DeepEqual(b, []byte{1, 2, 3}) {
		t.Fatalf("File = %v, %v", b, err)
	}
	b[0] = 9 // a caller changing the bytes must not change the fake
	if again, _ := f.File(ctx, "f0"); again[0] != 1 {
		t.Fatal("the fake handed out its own bytes")
	}
	if _, err := f.File(ctx, "missing"); !errors.Is(err, cloud.ErrUnavailable) {
		t.Fatalf("missing file: %v", err)
	}
}

func TestCallsAreCountedEvenWhenTheyFail(t *testing.T) {
	ctx := context.Background()
	f := &Fake{Pages: map[cloud.Class][]cloud.Artwork{cloud.Recommend: artworks(3)}, Files: map[string][]byte{"f0": nil}}
	f.ListErrs = []error{cloud.ErrRateLimited}
	_, _ = f.List(ctx, cloud.Recommend, 0, 2) // refused: still a request
	_, _ = f.List(ctx, cloud.New, 2, 4)
	_, _ = f.File(ctx, "f0")
	want := []string{"List recommend 0 2", "List new 2 4", "File f0"}
	if !reflect.DeepEqual(f.Calls, want) {
		t.Fatalf("Calls = %q", f.Calls)
	}
	if f.Count("List") != 2 || f.Count("File") != 1 || f.Count("") != 3 {
		t.Fatalf("counts %d %d %d", f.Count("List"), f.Count("File"), f.Count(""))
	}
}

func TestACancelledContextStopsTheCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &Fake{Pages: map[cloud.Class][]cloud.Artwork{cloud.Recommend: artworks(1)}}
	if _, err := f.List(ctx, cloud.Recommend, 0, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestCallListIsACopy(t *testing.T) {
	f := &Fake{Pages: map[cloud.Class][]cloud.Artwork{cloud.Recommend: artworks(1)}}
	_, _ = f.List(context.Background(), cloud.Recommend, 0, 1)
	got := f.CallList()
	got[0] = "changed"
	if f.CallList()[0] != "List recommend 0 1" {
		t.Fatal("CallList handed out the fake's own slice")
	}
}

// Package nesttest has an in-memory nest.Store for tests of code that
// uses the nest, and Run, the checks every Store must pass (the real one
// in adapters/nestfs runs them too).
package nesttest

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
)

var _ nest.Store = (*Fake)(nil) // the fake is a Store

// Fake keeps items in memory. The zero value is an empty nest. It is
// safe to use from several goroutines.
type Fake struct {
	mu    sync.Mutex
	items map[int64]nest.Item
	files map[int64][]byte
	// Err, if set, is returned by every call.
	Err error
}

// Add keeps the item; an id already there is left as it was.
func (f *Fake) Add(_ context.Context, it nest.Item, file []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	if _, ok := f.items[it.GalleryID]; ok {
		return nil
	}
	if f.items == nil {
		f.items, f.files = map[int64]nest.Item{}, map[int64][]byte{}
	}
	it.Size = int64(len(file))
	f.items[it.GalleryID] = it
	f.files[it.GalleryID] = slices.Clone(file)
	return nil
}

// List returns the items, oldest first.
func (f *Fake) List(context.Context) ([]nest.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	out := make([]nest.Item, 0, len(f.items))
	for _, it := range f.items {
		out = append(out, it)
	}
	nest.Sort(out)
	return out, nil
}

// Get returns the item and a copy of its file.
func (f *Fake) Get(_ context.Context, id int64) (nest.Item, []byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nest.Item{}, nil, f.Err
	}
	it, ok := f.items[id]
	if !ok {
		return nest.Item{}, nil, nest.ErrNotFound
	}
	return it, slices.Clone(f.files[id]), nil
}

// Remove forgets the item.
func (f *Fake) Remove(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	if _, ok := f.items[id]; !ok {
		return nest.ErrNotFound
	}
	delete(f.items, id)
	delete(f.files, id)
	return nil
}

// Run checks that the stores make returns behave as nest.Store says.
// make is called for each check and must give an empty nest.
func Run(t *testing.T, make func(t *testing.T) nest.Store) {
	t.Helper()
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	item := func(id int64, name string, kept time.Time) nest.Item {
		return nest.Item{GalleryID: id, FileID: "f" + name, Name: name, Author: "author " + name, Kept: kept}
	}

	t.Run("empty", func(t *testing.T) {
		s := make(t)
		got, err := s.List(ctx)
		if err != nil || len(got) != 0 {
			t.Fatalf("List = %v, %v; want nothing", got, err)
		}
	})
	t.Run("add, get, list", func(t *testing.T) {
		s := make(t)
		if err := s.Add(ctx, item(7, "owl", at), []byte("owl bytes")); err != nil {
			t.Fatal(err)
		}
		it, file, err := s.Get(ctx, 7)
		if err != nil || !bytes.Equal(file, []byte("owl bytes")) {
			t.Fatalf("Get = %+v, %q, %v", it, file, err)
		}
		if it.Name != "owl" || it.Author != "author owl" || it.FileID != "fowl" || !it.Kept.Equal(at) || it.Size != 9 {
			t.Fatalf("Get item = %+v", it)
		}
		list, err := s.List(ctx)
		if err != nil || len(list) != 1 || list[0].GalleryID != 7 {
			t.Fatalf("List = %+v, %v", list, err)
		}
	})
	t.Run("list is oldest first", func(t *testing.T) {
		s := make(t)
		for _, it := range []nest.Item{item(3, "c", at.Add(time.Hour)), item(9, "a", at), item(2, "b", at)} {
			if err := s.Add(ctx, it, []byte("x")); err != nil {
				t.Fatal(err)
			}
		}
		list, err := s.List(ctx)
		var ids []int64
		for _, it := range list {
			ids = append(ids, it.GalleryID)
		}
		if err != nil || !slices.Equal(ids, []int64{2, 9, 3}) {
			t.Fatalf("order = %v, %v; want [2 9 3]", ids, err)
		}
	})
	t.Run("adding twice keeps the first", func(t *testing.T) {
		s := make(t)
		if err := s.Add(ctx, item(5, "first", at), []byte("one")); err != nil {
			t.Fatal(err)
		}
		if err := s.Add(ctx, item(5, "second", at.Add(time.Hour)), []byte("two")); err != nil {
			t.Fatalf("second Add = %v; want no error", err)
		}
		it, file, err := s.Get(ctx, 5)
		if err != nil || it.Name != "first" || string(file) != "one" {
			t.Fatalf("Get = %+v, %q, %v; want the first", it, file, err)
		}
		if list, _ := s.List(ctx); len(list) != 1 {
			t.Fatalf("List has %d items; want 1", len(list))
		}
	})
	t.Run("the store copies bytes", func(t *testing.T) {
		s := make(t)
		in := []byte("abc")
		if err := s.Add(ctx, item(1, "a", at), in); err != nil {
			t.Fatal(err)
		}
		in[0] = 'X'
		_, out, _ := s.Get(ctx, 1)
		out[1] = 'Y'
		_, again, _ := s.Get(ctx, 1)
		if string(again) != "abc" {
			t.Fatalf("file = %q after the caller changed its copies; want abc", again)
		}
	})
	t.Run("remove", func(t *testing.T) {
		s := make(t)
		if err := s.Add(ctx, item(4, "d", at), []byte("d")); err != nil {
			t.Fatal(err)
		}
		if err := s.Remove(ctx, 4); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Get(ctx, 4); !errors.Is(err, nest.ErrNotFound) {
			t.Fatalf("Get after Remove = %v; want ErrNotFound", err)
		}
		if err := s.Remove(ctx, 4); !errors.Is(err, nest.ErrNotFound) {
			t.Fatalf("second Remove = %v; want ErrNotFound", err)
		}
	})
	t.Run("a missing id", func(t *testing.T) {
		s := make(t)
		if _, _, err := s.Get(ctx, 99); !errors.Is(err, nest.ErrNotFound) {
			t.Fatalf("Get = %v; want ErrNotFound", err)
		}
	})
}

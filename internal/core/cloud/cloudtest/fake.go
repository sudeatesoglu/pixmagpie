// Package cloudtest has an in-memory cloud.Gallery for tests of code
// that reads the feed, so those tests need no network and no Divoom
// servers.
package cloudtest

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/sudeatesoglu/pixmagpie/internal/core/cloud"
)

// Fake answers from its fields and counts what it was asked. It is safe
// to use from several goroutines.
type Fake struct {
	mu sync.Mutex
	// Pages holds each list in full; List cuts the part asked for.
	Pages map[cloud.Class][]cloud.Artwork
	// Files holds the bytes File returns, by file id. An id that is not
	// there gives cloud.ErrUnavailable.
	Files map[string][]byte
	// Err, if set, is returned by every call, which then counts as a call.
	Err error
	// ListErrs are returned by the next List calls, one each, oldest
	// first; a nil entry lets that call succeed. They are used up before
	// Err is looked at.
	ListErrs []error
	// FileErrs is the same for File.
	FileErrs []error
	// Calls lists the calls in order, such as "List recommend 0 12" and
	// "File abc". A call that fails is listed too: a refused request
	// counts against the cloud's limit.
	Calls []string
}

// List returns the part of the class's list asked for. Past the end it
// returns an empty list and no error.
func (f *Fake) List(ctx context.Context, c cloud.Class, offset, n int) ([]cloud.Artwork, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, fmt.Sprintf("List %s %d %d", c, offset, n))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := f.next(&f.ListErrs); err != nil {
		return nil, err
	}
	all := f.Pages[c]
	if offset < 0 {
		offset = 0
	}
	if n <= 0 || offset >= len(all) {
		return []cloud.Artwork{}, nil
	}
	return slices.Clone(all[offset:min(offset+n, len(all))]), nil
}

// File returns the canned bytes of fileID.
func (f *Fake) File(ctx context.Context, fileID string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, "File "+fileID)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := f.next(&f.FileErrs); err != nil {
		return nil, err
	}
	b, ok := f.Files[fileID]
	if !ok {
		return nil, fmt.Errorf("%w: no file %q", cloud.ErrUnavailable, fileID)
	}
	return slices.Clone(b), nil
}

// next takes the next queued error, or falls back to Err.
func (f *Fake) next(queue *[]error) error {
	if len(*queue) > 0 {
		err := (*queue)[0]
		*queue = (*queue)[1:]
		return err
	}
	return f.Err
}

// CallList returns a copy of Calls, taken under the lock. Use it, not
// Calls, while another goroutine may still be calling the fake.
func (f *Fake) CallList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.Calls)
}

// Count is how many calls start with prefix, such as "List" or "File".
func (f *Fake) Count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.Calls {
		if len(c) >= len(prefix) && c[:len(prefix)] == prefix {
			n++
		}
	}
	return n
}

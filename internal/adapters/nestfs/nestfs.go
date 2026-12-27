// Package nestfs keeps the nest on disk: one index.json and one file
// per artwork, in a folder only this user can read.
package nestfs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/atomicfile"
	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
)

// DefaultDir is where the nest lives unless told otherwise: the
// "pixmagpie/nest" folder in the user's config folder, next to the
// settings. It is the default until Sude picks a place; this is the only
// function that knows the location.
func DefaultDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("finding the nest folder: %w", err)
	}
	return filepath.Join(dir, "pixmagpie", "nest"), nil
}

const (
	indexName    = "index.json"
	indexVersion = 1
	// maxIndex stops a damaged or planted index from filling memory.
	maxIndex = 32 << 20
)

// Store is a nest.Store in the folder Dir. The folder is made when the
// first item is added. One Store at a time should use a folder.
type Store struct {
	Dir string
	mu  sync.Mutex
}

var _ nest.Store = (*Store)(nil)

// record is an item as written in index.json. Files are named from
// GalleryID alone, never from these strings.
type record struct {
	GalleryID int64     `json:"gallery_id"`
	FileID    string    `json:"file_id"`
	Name      string    `json:"name"`
	Author    string    `json:"author"`
	Kept      time.Time `json:"kept"`
	Size      int64     `json:"size"`
}

type index struct {
	Version int      `json:"version"`
	Items   []record `json:"items"`
}

func (s *Store) fileFor(id int64) string {
	return filepath.Join(s.Dir, strconv.FormatInt(id, 10)+".bin")
}

// load reads the index. A missing index is an empty nest; one that
// cannot be read as an index is ErrInvalid.
func (s *Store) load() (map[int64]record, error) {
	f, err := os.Open(filepath.Join(s.Dir, indexName))
	if errors.Is(err, fs.ErrNotExist) {
		return map[int64]record{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the nest: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxIndex+1))
	if err != nil {
		return nil, fmt.Errorf("reading the nest: %w", err)
	}
	if len(data) > maxIndex {
		return nil, fmt.Errorf("%w: the index is too large", nest.ErrInvalid)
	}
	var ix index
	if err := json.Unmarshal(data, &ix); err != nil {
		return nil, fmt.Errorf("%w: %v", nest.ErrInvalid, err)
	}
	if ix.Version != indexVersion {
		return nil, fmt.Errorf("%w: unknown index version %d", nest.ErrInvalid, ix.Version)
	}
	m := make(map[int64]record, len(ix.Items))
	for _, r := range ix.Items {
		if r.GalleryID <= 0 {
			return nil, fmt.Errorf("%w: an item has the number %d", nest.ErrInvalid, r.GalleryID)
		}
		if _, dup := m[r.GalleryID]; dup {
			return nil, fmt.Errorf("%w: number %d is listed twice", nest.ErrInvalid, r.GalleryID)
		}
		m[r.GalleryID] = r
	}
	return m, nil
}

func (s *Store) save(m map[int64]record) error {
	ix := index{Version: indexVersion, Items: make([]record, 0, len(m))}
	for _, r := range m {
		ix.Items = append(ix.Items, r)
	}
	slices.SortFunc(ix.Items, func(a, b record) int { return cmp.Compare(a.GalleryID, b.GalleryID) })
	data, err := json.MarshalIndent(ix, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(s.Dir, indexName), data)
}

func (r record) item() nest.Item {
	return nest.Item{GalleryID: r.GalleryID, FileID: r.FileID, Name: r.Name, Author: r.Author, Kept: r.Kept, Size: r.Size}
}

// Add writes the file first and the index second, so the index never
// names a file that is not there.
func (s *Store) Add(ctx context.Context, it nest.Item, file []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if it.GalleryID <= 0 {
		return fmt.Errorf("an artwork's number must be above zero, not %d", it.GalleryID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load()
	if err != nil {
		return err
	}
	if _, ok := m[it.GalleryID]; ok {
		return nil
	}
	if err := atomicfile.WriteFile(s.fileFor(it.GalleryID), file); err != nil {
		return fmt.Errorf("keeping the file: %w", err)
	}
	m[it.GalleryID] = record{
		GalleryID: it.GalleryID, FileID: it.FileID, Name: it.Name, Author: it.Author,
		Kept: it.Kept, Size: int64(len(file)),
	}
	if err := s.save(m); err != nil {
		return fmt.Errorf("saving the nest's index: %w", err)
	}
	return nil
}

// List returns the items, oldest first.
func (s *Store) List(ctx context.Context) ([]nest.Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load()
	if err != nil {
		return nil, err
	}
	out := make([]nest.Item, 0, len(m))
	for _, r := range m {
		out = append(out, r.item())
	}
	nest.Sort(out)
	return out, nil
}

// Get returns the item and its file. An item whose file has gone
// missing is ErrInvalid.
func (s *Store) Get(ctx context.Context, id int64) (nest.Item, []byte, error) {
	if err := ctx.Err(); err != nil {
		return nest.Item{}, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load()
	if err != nil {
		return nest.Item{}, nil, err
	}
	r, ok := m[id]
	if !ok {
		return nest.Item{}, nil, nest.ErrNotFound
	}
	data, err := os.ReadFile(s.fileFor(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nest.Item{}, nil, fmt.Errorf("%w: the file of artwork %d is missing", nest.ErrInvalid, id)
	}
	if err != nil {
		return nest.Item{}, nil, fmt.Errorf("reading the file: %w", err)
	}
	return r.item(), data, nil
}

// Remove takes the item out of the index first and then deletes its
// file, so a crash between them leaves a stray file, never a dangling
// entry.
func (s *Store) Remove(ctx context.Context, id int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load()
	if err != nil {
		return err
	}
	if _, ok := m[id]; !ok {
		return nest.ErrNotFound
	}
	delete(m, id)
	if err := s.save(m); err != nil {
		return fmt.Errorf("saving the nest's index: %w", err)
	}
	if err := os.Remove(s.fileFor(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("deleting the file: %w", err)
	}
	return nil
}

// Package nest is the local library of artworks the user chose to keep.
// It has the shape of the library and the port that stores it; where the
// files live is an adapter's business (adapters/nestfs).
package nest

import (
	"context"
	"errors"
	"slices"
	"time"
)

// Item is one kept artwork. It holds what the gallery's list says about
// the artwork and when it was kept, and nothing that names a person
// beyond the author's shown name: no user id and no addresses.
type Item struct {
	GalleryID int64     // the artwork's number in the gallery; the item's key
	FileID    string    // the cloud's id of the file
	Name      string    // the title
	Author    string    // the author's shown name
	Kept      time.Time // when it was kept
	// Size is the number of bytes of the artwork's file. The store sets
	// it when the item is added.
	Size int64
}

// Store keeps items and their files. An implementation must:
//   - treat GalleryID as the only key, and never build a path or a
//     command from Name, Author or FileID;
//   - keep Add of an id that is already there harmless: the first item
//     stays and no error is returned;
//   - give List oldest first (by Kept, then by GalleryID);
//   - copy the bytes it takes and gives, so callers may change theirs;
//   - answer ErrNotFound for an id it does not have, and ErrInvalid
//     when what it has stored cannot be read, without changing it.
type Store interface {
	// Add keeps the item and its file bytes.
	Add(ctx context.Context, it Item, file []byte) error
	// List returns every kept item.
	List(ctx context.Context) ([]Item, error)
	// Get returns the item and its file.
	Get(ctx context.Context, galleryID int64) (Item, []byte, error)
	// Remove forgets the item and deletes its file.
	Remove(ctx context.Context, galleryID int64) error
}

var (
	// ErrNotFound means the nest has no such artwork.
	ErrNotFound = errors.New("that artwork is not in the nest")
	// ErrInvalid means the nest's records are damaged. They are left as
	// they are, so nothing is lost by a second look.
	ErrInvalid = errors.New("the nest's records are damaged")
)

// Sort puts items in the order List promises: oldest first, then by id.
func Sort(items []Item) {
	slices.SortFunc(items, func(a, b Item) int {
		if c := a.Kept.Compare(b.Kept); c != 0 {
			return c
		}
		switch {
		case a.GalleryID < b.GalleryID:
			return -1
		case a.GalleryID > b.GalleryID:
			return 1
		}
		return 0
	})
}

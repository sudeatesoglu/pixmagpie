// Package cloud is the port for reading the Divoom artwork feed: the
// lists (Recommend, New) and the artwork files. The adapter that talks
// to the Divoom servers lives outside core; tests use cloudtest.Fake.
//
// Reading the feed needs no account. The Divoom servers are not ours,
// so every adapter promises the rules below.
package cloud

import (
	"context"
	"errors"
)

// Class is which list of artworks to read.
type Class int

const (
	// Recommend is the cloud's recommended list.
	Recommend Class = iota + 1
	// New is the list of the newest artworks.
	New
)

func (c Class) String() string {
	switch c {
	case Recommend:
		return "recommend"
	case New:
		return "new"
	}
	return "unknown"
}

// Artwork is one entry of a list. It holds what the feed needs to play
// it and to say what is playing, and nothing that identifies a person
// beyond the name the author chose to show.
type Artwork struct {
	GalleryID int64  // the artwork's number in the gallery
	FileID    string // what the device or File needs to get the picture
	Name      string // the title
	Author    string // the author's shown name
	FileType  int    // the cloud's file type code
	Likes     int    // how many people liked it
}

// Gallery reads the feed. An implementation must:
//   - keep its requests, lists and files together, below the rate the
//     Divoom servers allow, and make a caller wait or fail rather than
//     send more (a refused request counts against the limit too);
//   - answer ErrRateLimited when the server refuses a request for being
//     too many (HTTP 429, or the reply's ReturnCode 12), and
//     ErrUnavailable when it cannot be reached or answers badly;
//   - give up when ctx ends.
type Gallery interface {
	// List returns up to n artworks of the class, starting at offset
	// (0 is the first). It returns fewer than n, or none, at the end of
	// the list; that is not an error.
	List(ctx context.Context, c Class, offset, n int) ([]Artwork, error)
	// File returns the bytes of an artwork's file, as the cloud serves
	// it (see core/divoomfile to read them).
	File(ctx context.Context, fileID string) ([]byte, error)
}

var (
	// ErrRateLimited means the cloud said there were too many requests.
	// Wait before asking again.
	ErrRateLimited = errors.New("the Divoom cloud says there are too many requests")
	// ErrUnavailable means the cloud could not be reached or did not
	// give a usable answer.
	ErrUnavailable = errors.New("the Divoom cloud is not available")
)

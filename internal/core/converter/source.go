package converter

import (
	"image"
	"image/gif"
	"time"
)

// Source is a decoded picture file: a still image, or a GIF with its
// frames. GIFs stay GIFs even with one frame, so their palette
// transparency is handled the same way.
type Source struct {
	Still image.Image
	GIF   *gif.GIF
	// Truncated is true when the file had more frames than were kept
	// while reading it.
	Truncated bool
}

// Frames is a converted picture, ready to send.
type Frames struct {
	Images []*image.RGBA
	// Delays has one entry per image; 0 for a still picture.
	Delays []time.Duration
	// Truncated is true when frames were dropped, while reading the
	// file or by Options.MaxFrames.
	Truncated bool
}

// Convert converts a still picture or every frame of a GIF.
func Convert(src Source, o Options) (Frames, error) {
	if src.GIF == nil {
		img, err := Image(src.Still, o)
		if err != nil {
			return Frames{}, err
		}
		return Frames{Images: []*image.RGBA{img}, Delays: []time.Duration{0}, Truncated: src.Truncated}, nil
	}
	anim, err := GIF(src.GIF, o)
	if err != nil {
		return Frames{}, err
	}
	f := Frames{Truncated: src.Truncated || anim.Truncated}
	for _, fr := range anim.Frames {
		f.Images = append(f.Images, fr.Image)
		f.Delays = append(f.Delays, fr.Delay)
	}
	return f, nil
}

// AverageDelay is the one speed a device that has a single speed per
// animation should play f at: the mean of the delays that are set.
func (f Frames) AverageDelay() time.Duration {
	var sum time.Duration
	n := 0
	for _, d := range f.Delays {
		if d > 0 {
			sum += d
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / time.Duration(n)
}

package converter

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"time"
)

// Frame is one converted animation frame and how long it stays on screen.
type Frame struct {
	Image *image.RGBA
	Delay time.Duration
}

// Animation is a converted GIF.
type Animation struct {
	Frames []Frame
	// Truncated is true when frames were dropped to respect MaxFrames.
	Truncated bool
}

// shortestDelay is the smallest GIF delay taken at face value. Browsers
// show 0 and 10 ms delays at 100 ms, and many GIFs rely on that.
const (
	shortestDelay = 20 * time.Millisecond
	slowDelay     = 100 * time.Millisecond
)

// ErrNoFrames is returned for a GIF without frames.
var ErrNoFrames = errors.New("the GIF has no frames")

// GIF converts every frame of an animated GIF.
//
// GIF frames are often patches that only cover what changed, with a rule
// (disposal) for what happens to that area before the next frame. They
// are put together on a full canvas first, so each converted frame shows
// the whole picture. With a colour limit, all frames share one palette,
// so colours do not flicker from frame to frame.
func GIF(g *gif.GIF, o Options) (Animation, error) {
	if err := o.validate(); err != nil {
		return Animation{}, err
	}
	if len(g.Image) == 0 {
		return Animation{}, ErrNoFrames
	}

	frames := g.Image
	var anim Animation
	if o.MaxFrames > 0 && len(frames) > o.MaxFrames {
		frames, anim.Truncated = frames[:o.MaxFrames], true
	}

	screen := canvasBounds(g)
	if err := checkSource(screen); err != nil {
		return Animation{}, err
	}
	if work := len(frames) * screen.Dx() * screen.Dy(); work > maxAnimationWork {
		return Animation{}, fmt.Errorf("%w: %d frames of %dx%d", ErrTooLarge, len(frames), screen.Dx(), screen.Dy())
	}
	if kept := len(frames) * o.Size * o.Size; kept > maxOutputPixels {
		return Animation{}, fmt.Errorf("%w: %d frames at %dx%d; set MaxFrames", ErrTooLarge, len(frames), o.Size, o.Size)
	}

	canvas := image.NewRGBA(screen)
	var saved *image.RGBA
	resized := make([]*image.RGBA, 0, len(frames))
	for i, frame := range frames {
		disposal := disposalOf(g, i)
		if disposal == gif.DisposalPrevious {
			saved = cloneRGBA(canvas)
		}
		draw.Draw(canvas, frame.Bounds(), frame, frame.Bounds().Min, draw.Over)

		img, err := resize(canvas, o)
		if err != nil {
			return Animation{}, err
		}
		resized = append(resized, img)
		anim.Frames = append(anim.Frames, Frame{Delay: delayOf(g, i)})

		// What this frame leaves behind for the next one.
		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, frame.Bounds(), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			canvas = saved
		}
	}

	if o.Colors > 0 {
		pal := palette(pixelCount(resized...), pixelReader(resized...), o.Colors)
		for i, img := range resized {
			resized[i] = remap(img, pal, o.Dither)
		}
	}
	for i, img := range resized {
		anim.Frames[i].Image = img
	}
	return anim, nil
}

// canvasBounds is the logical screen of the GIF, or the area covered by
// its frames when the header does not say.
func canvasBounds(g *gif.GIF) image.Rectangle {
	if g.Config.Width > 0 && g.Config.Height > 0 {
		return image.Rect(0, 0, g.Config.Width, g.Config.Height)
	}
	var r image.Rectangle
	for _, f := range g.Image {
		r = r.Union(f.Bounds())
	}
	return r
}

func disposalOf(g *gif.GIF, i int) byte {
	if i < len(g.Disposal) {
		return g.Disposal[i]
	}
	return gif.DisposalNone
}

func delayOf(g *gif.GIF, i int) time.Duration {
	if i >= len(g.Delay) {
		return slowDelay
	}
	d := time.Duration(g.Delay[i]) * 10 * time.Millisecond
	if d < shortestDelay {
		return slowDelay
	}
	return d
}

func cloneRGBA(img *image.RGBA) *image.RGBA {
	c := image.NewRGBA(img.Bounds())
	copy(c.Pix, img.Pix)
	return c
}

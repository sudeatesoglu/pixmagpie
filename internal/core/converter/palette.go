package converter

import (
	"cmp"
	"image/color"
	"slices"
)

// Palette picks at most k colours that represent px well.
//
// If px has k colours or fewer, those exact colours are returned, so
// pixel art that already fits keeps its colours. Otherwise median cut
// gives a first guess and a few rounds of k-means move each colour to
// the centre of the pixels closest to it, which keeps gradients smoother
// than median cut alone.
//
// The result depends only on px and k: no randomness.
func Palette(px []color.RGBA, k int) color.Palette {
	return palette(len(px), func(i int) color.RGBA { return px[i] }, k)
}

// palette is Palette over n pixels read through at, so callers with
// pixels spread over many images do not have to copy them into one slice.
func palette(n int, at func(int) color.RGBA, k int) color.Palette {
	if k < 1 || n == 0 {
		return nil
	}
	if distinct := distinctColors(n, at, k); distinct != nil {
		return distinct
	}
	// k-means costs samples × k per round; samples spread evenly over
	// all pixels (every frame of an animation, the whole of an image)
	// keep it fast without changing the result much.
	samples := min(n, maxSamples)
	points := make([]color.RGBA, samples)
	for i := range samples {
		points[i] = at(i * n / samples)
	}
	centres := medianCut(points, k)
	centres = kmeans(points, centres, kmeansRounds)

	pal := make(color.Palette, len(centres))
	for i, c := range centres {
		pal[i] = c
	}
	return pal
}

const (
	maxSamples   = 1 << 14
	kmeansRounds = 8
)

// distinctColors returns the colours of the n pixels in order of first
// use, or nil as soon as there are more than k.
func distinctColors(n int, at func(int) color.RGBA, k int) color.Palette {
	seen := make(map[color.RGBA]bool, k+1)
	var pal color.Palette
	for i := range n {
		c := at(i)
		if seen[c] {
			continue
		}
		if len(seen) == k {
			return nil
		}
		seen[c] = true
		pal = append(pal, c)
	}
	return pal
}

// medianCut splits the colour space into k boxes. Each round splits the
// box with the widest range in any channel at its median; each box's
// average colour becomes one palette entry.
func medianCut(px []color.RGBA, k int) []color.RGBA {
	boxes := [][]color.RGBA{slices.Clone(px)}
	for len(boxes) < k {
		best, channel, widest := -1, 0, 0
		for i, box := range boxes {
			if len(box) < 2 {
				continue
			}
			for ch := range 3 {
				lo, hi := 255, 0
				for _, c := range box {
					v := channelOf(c, ch)
					lo, hi = min(lo, v), max(hi, v)
				}
				if hi-lo > widest {
					best, channel, widest = i, ch, hi-lo
				}
			}
		}
		if best < 0 {
			break // every box holds one colour
		}
		box := boxes[best]
		slices.SortStableFunc(box, func(a, b color.RGBA) int {
			return cmp.Compare(channelOf(a, channel), channelOf(b, channel))
		})
		mid := len(box) / 2
		boxes[best] = box[:mid]
		boxes = append(boxes, box[mid:])
	}
	centres := make([]color.RGBA, 0, len(boxes))
	for _, box := range boxes {
		centres = append(centres, average(box))
	}
	return centres
}

// kmeans moves each centre to the average of the points nearest to it,
// rounds times. A centre that no point is nearest to stays where it is.
func kmeans(px []color.RGBA, centres []color.RGBA, rounds int) []color.RGBA {
	centres = slices.Clone(centres)
	type sum struct{ r, g, b, n int }
	for range rounds {
		sums := make([]sum, len(centres))
		for _, c := range px {
			i := nearest(centres, c)
			sums[i].r += int(c.R)
			sums[i].g += int(c.G)
			sums[i].b += int(c.B)
			sums[i].n++
		}
		moved := false
		for i, s := range sums {
			if s.n == 0 {
				continue
			}
			next := color.RGBA{
				R: uint8((s.r + s.n/2) / s.n),
				G: uint8((s.g + s.n/2) / s.n),
				B: uint8((s.b + s.n/2) / s.n),
				A: 255,
			}
			if next != centres[i] {
				centres[i], moved = next, true
			}
		}
		if !moved {
			break
		}
	}
	return centres
}

func nearest(centres []color.RGBA, c color.RGBA) int {
	best, bestDist := 0, -1
	for i, p := range centres {
		dr, dg, db := int(c.R)-int(p.R), int(c.G)-int(p.G), int(c.B)-int(p.B)
		d := dr*dr + dg*dg + db*db
		if bestDist < 0 || d < bestDist {
			best, bestDist = i, d
		}
	}
	return best
}

func average(px []color.RGBA) color.RGBA {
	var r, g, b int
	for _, c := range px {
		r, g, b = r+int(c.R), g+int(c.G), b+int(c.B)
	}
	n := len(px)
	return color.RGBA{
		R: uint8((r + n/2) / n),
		G: uint8((g + n/2) / n),
		B: uint8((b + n/2) / n),
		A: 255,
	}
}

func channelOf(c color.RGBA, ch int) int {
	switch ch {
	case 0:
		return int(c.R)
	case 1:
		return int(c.G)
	default:
		return int(c.B)
	}
}

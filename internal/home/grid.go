package home

import (
	"math"
	"slices"
)

// Home widget grid dimensions: all cards share a height, and their widths follow the window width.
const (
	CardH   = 344
	CardGap = 20
	HalfMin = 380
)

type Cell struct {
	ID      string
	X, Y, W float32
}

// HalfW computes the width of a half-width card within a content area of width full. If the computed width is below HalfMin, it returns full so each half-width card gets its own row.
func HalfW(full float32) float32 {
	if h := (full - CardGap) / 2; h >= HalfMin {
		return h
	}
	return full
}

// Place lays out cards in order: full-width cards take their own row, and half-width cards fill the left cell first. Another half-width card fills the right cell; a full-width card leaves it empty.
// It returns each card's position and the total grid height.
func Place(ids []string, span func(string) Span, full float32) ([]Cell, float32) {
	half := HalfW(full)
	cells := make([]Cell, 0, len(ids))
	var y float32
	left := false // True when the current row has a half-width card on the left and an empty cell on the right.
	for _, id := range ids {
		if span(id) == Half && half < full {
			if left {
				cells = append(cells, Cell{ID: id, X: half + CardGap, Y: y, W: half})
				left = false
				y += CardH + CardGap
				continue
			}
			cells = append(cells, Cell{ID: id, Y: y, W: half})
			left = true
			continue
		}
		if left {
			y += CardH + CardGap
			left = false
		}
		cells = append(cells, Cell{ID: id, Y: y, W: full})
		y += CardH + CardGap
	}
	if left {
		y += CardH + CardGap
	}
	if y > 0 {
		y -= CardGap
	}
	return cells, y
}

// DropAt tries the dragged card id at every insertion point among the other cards, laying out each candidate with Place.
// It picks the resulting cell center closest to (cx, cy) and returns that insertion index among the other cards, passed to MoveTo as at.
// On a distance tie, prefer the index closest to the original one. When a full-width card follows a half-width pair, moving it between the pair leaves its center unchanged; dropping it back in place should not split the pair.
// If still tied, prefer the earlier index. If id is not in ids, return -1.
func DropAt(ids []string, id string, span func(string) Span, full, cx, cy float32) int {
	i := slices.Index(ids, id)
	if i < 0 {
		return -1
	}
	rest := slices.Delete(slices.Clone(ids), i, i+1)
	best, far := 0, float32(math.Inf(1))
	for at := range len(rest) + 1 {
		cells, _ := Place(slices.Insert(slices.Clone(rest), at, id), span, full)
		c := cells[at]
		dx, dy := c.X+c.W/2-cx, c.Y+CardH/2-cy
		d := dx*dx + dy*dy
		if d < far-0.5 || d <= far+0.5 && abs(at-i) < abs(best-i) {
			best, far = at, min(d, far)
		}
	}
	return best
}

// SnapSpan picks the span when the handle is released at width w. When the half and full widths differ, only widths above their midpoint snap to full width.
// When the window is too narrow for half-width cards to sit side by side, the two spans have the same width, so keep cur.
func SnapSpan(w, full float32, cur Span) Span {
	half := HalfW(full)
	if half >= full {
		return cur
	}
	if w > (half+full)/2 {
		return Full
	}
	return Half
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

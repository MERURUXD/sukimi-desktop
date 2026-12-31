package readahead

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// wholeNum is one chapter number unit; workch.Num stores thousandths.
const wholeNum workch.Num = 1000

// StopReason explains why successor planning stopped.
type StopReason uint8

const (
	StopNone StopReason = iota
	StopCountReached
	StopEnd
	StopAsk
	StopPartial
	StopExtras
	StopUnavailable
	StopCycle
)

func (r StopReason) String() string {
	switch r {
	case StopCountReached:
		return "count_reached"
	case StopEnd:
		return "end"
	case StopAsk:
		return "ask"
	case StopPartial:
		return "partial"
	case StopExtras:
		return "extras"
	case StopUnavailable:
		return "unavailable"
	case StopCycle:
		return "cycle"
	default:
		return "none"
	}
}

// Window describes a planned or active read-ahead window.
// Anchor is the concrete chapter ID currently being read (0 when cleared).
// Chapters holds successor concrete chapter IDs in reading order.
// Refs holds the corresponding workch.Ref entries when planned from a Unified view.
type Window struct {
	Anchor    int
	AnchorRef workch.Ref
	Chapters  []int
	Refs      []workch.Ref
}

// Clone returns a deep copy of w.
func (w Window) Clone() Window {
	return Window{
		Anchor:    w.Anchor,
		AnchorRef: w.AnchorRef,
		Chapters:  slices.Clone(w.Chapters),
		Refs:      slices.Clone(w.Refs),
	}
}

// SkipSaved omits successors already available on this device. Run this
// after planning so a saved successor still consumes one place in the
// requested reading distance. Keep multi-source references in lockstep.
func (w *Window) SkipSaved(saved func(int) bool) {
	n := 0
	for i, id := range w.Chapters {
		if saved(id) {
			continue
		}
		w.Chapters[n] = id
		if len(w.Refs) > 0 {
			w.Refs[n] = w.Refs[i]
		}
		n++
	}
	w.Chapters = w.Chapters[:n]
	if len(w.Refs) > 0 {
		w.Refs = w.Refs[:n]
	}
}

// Plan is the result of planning successor chapters for read-ahead.
type Plan struct {
	Window Window
	Stop   StopReason
	Why    workch.Why    // Populated when Stop == StopAsk.
	Extras []workch.Step // Populated when Stop == StopExtras.
}

// Delta summarizes the difference between two read-ahead windows.
type Delta struct {
	Unchanged bool
	Added     []int
	Removed   []int
}

// Clamp bounds a requested read-ahead count to [0, backend.MaxDownloadAhead].
func Clamp(n int) int {
	if n <= 0 {
		return 0
	}
	if n > backend.MaxDownloadAhead {
		return backend.MaxDownloadAhead
	}
	return n
}

// PlanMulti plans up to Clamp(count) successor chapters starting from cur using
// workch.PlanNextPreferring on a local copy of p, with the reader's own preference among versions.
// The caller's path p is never mutated.
//
// Planning stops immediately on:
//   - workch.End (reported as StopPartial when u.Partial is true)
//   - workch.Ask (Conflict, Boundary, or Choice)
//   - u.Partial uncertainty (source switch GoNotice to a row the stable source lacks, number gap > 1000, or end with missing members)
//   - intervening extras (len(n.Extras) > 0)
//   - unresolvable ref (resolve != nil && !resolve(ref), or non-positive chapter ID)
//   - cycle / duplicate chapter ID
//
// A clamped count of 0 yields an empty Window (signaling window clear).
func PlanMulti(u workch.Unified, p workch.Path, cur workch.Ref, count int, prefer workch.Prefer, resolve func(workch.Ref) bool) Plan {
	limit := Clamp(count)
	if limit == 0 {
		return Plan{Window: Window{}, Stop: StopCountReached}
	}
	if cur.Chapter <= 0 || !containsRef(u, cur) || (resolve != nil && !resolve(cur)) {
		return Plan{Window: Window{}, Stop: StopUnavailable}
	}
	if len(p.Steps()) == 0 {
		return Plan{Window: Window{}, Stop: StopUnavailable}
	}

	win := Window{
		Anchor:    cur.Chapter,
		AnchorRef: cur,
	}
	seen := map[int]bool{cur.Chapter: true}

	// Operate strictly on a local copy of p so the live reader path is never mutated.
	localPath := p
	at := cur

	for len(win.Chapters) < limit {
		n := workch.PlanNextPreferring(u, localPath, at, prefer)
		if len(n.Extras) > 0 {
			return Plan{Window: win, Stop: StopExtras, Extras: slices.Clone(n.Extras)}
		}
		switch n.Kind {
		case workch.End:
			if u.Partial {
				return Plan{Window: win, Stop: StopPartial}
			}
			return Plan{Window: win, Stop: StopEnd}
		case workch.Ask:
			return Plan{Window: win, Stop: StopAsk, Why: n.Why}
		case workch.Go, workch.GoNotice:
			if u.Partial && (n.Kind == workch.GoNotice && !n.SameRow || skipsNumber(u, at, n.Step.Ref)) {
				return Plan{Window: win, Stop: StopPartial}
			}
			nextRef := n.Step.Ref
			if nextRef.Chapter <= 0 {
				return Plan{Window: win, Stop: StopUnavailable}
			}
			if seen[nextRef.Chapter] {
				return Plan{Window: win, Stop: StopCycle}
			}
			if resolve != nil && !resolve(nextRef) {
				return Plan{Window: win, Stop: StopUnavailable}
			}
			seen[nextRef.Chapter] = true
			win.Chapters = append(win.Chapters, nextRef.Chapter)
			win.Refs = append(win.Refs, nextRef)
			localPath = localPath.Enter(u, n.Step)
			at = nextRef
		default:
			return Plan{Window: win, Stop: StopUnavailable}
		}
	}
	return Plan{Window: win, Stop: StopCountReached}
}

// PlanSingle plans up to Clamp(count) successor chapters after anchor along a
// single source's ordered chapter IDs.
// A clamped count of 0 yields an empty Window (signaling window clear).
func PlanSingle(anchor int, ordered []int, count int, resolve func(int) bool) Plan {
	limit := Clamp(count)
	if limit == 0 {
		return Plan{Window: Window{}, Stop: StopCountReached}
	}
	if anchor <= 0 || (resolve != nil && !resolve(anchor)) {
		return Plan{Window: Window{}, Stop: StopUnavailable}
	}
	idx := slices.Index(ordered, anchor)
	if idx < 0 {
		return Plan{Window: Window{}, Stop: StopUnavailable}
	}

	win := Window{Anchor: anchor}
	seen := map[int]bool{anchor: true}

	for i := idx + 1; i < len(ordered) && len(win.Chapters) < limit; i++ {
		id := ordered[i]
		if id <= 0 {
			return Plan{Window: win, Stop: StopUnavailable}
		}
		if seen[id] {
			return Plan{Window: win, Stop: StopCycle}
		}
		if resolve != nil && !resolve(id) {
			return Plan{Window: win, Stop: StopUnavailable}
		}
		seen[id] = true
		win.Chapters = append(win.Chapters, id)
	}
	if len(win.Chapters) == limit {
		return Plan{Window: win, Stop: StopCountReached}
	}
	return Plan{Window: win, Stop: StopEnd}
}

// Diff compares prev and next windows strictly by concrete anchor and chapter IDs.
func Diff(prev, next Window) Delta {
	if prev.Anchor == next.Anchor && slices.Equal(prev.Chapters, next.Chapters) {
		return Delta{Unchanged: true}
	}
	return computeDelta(prev.Chapters, next.Chapters)
}

// DiffUnified compares prev and next windows, treating concrete refs that share
// the same workch.Same unified row as logically identical. Switching source to
// another version of the same logical chapter (with matching logical successors)
// reports Unchanged: true so callers avoid redundant queue calls.
func DiffUnified(u workch.Unified, prev, next Window) Delta {
	if sameAnchor(u, prev, next) && sameChapters(u, prev, next) {
		return Delta{Unchanged: true}
	}
	return computeDelta(prev.Chapters, next.Chapters)
}

func computeDelta(prev, next []int) Delta {
	d := Delta{}
	if len(prev) == 0 && len(next) == 0 {
		return d
	}
	prevSet := make(map[int]bool, len(prev))
	for _, id := range prev {
		prevSet[id] = true
	}
	nextSet := make(map[int]bool, len(next))
	for _, id := range next {
		nextSet[id] = true
		if !prevSet[id] {
			d.Added = append(d.Added, id)
		}
	}
	for _, id := range prev {
		if !nextSet[id] {
			d.Removed = append(d.Removed, id)
		}
	}
	return d
}

func sameAnchor(u workch.Unified, a, b Window) bool {
	if a.Anchor == b.Anchor {
		return true
	}
	if a.AnchorRef != (workch.Ref{}) && b.AnchorRef != (workch.Ref{}) {
		return sameLogicalRow(u, a.AnchorRef, b.AnchorRef)
	}
	return false
}

func sameChapters(u workch.Unified, a, b Window) bool {
	if len(a.Chapters) != len(b.Chapters) {
		return false
	}
	for i := range a.Chapters {
		if a.Chapters[i] == b.Chapters[i] {
			continue
		}
		if i < len(a.Refs) && i < len(b.Refs) && sameLogicalRow(u, a.Refs[i], b.Refs[i]) {
			continue
		}
		return false
	}
	return true
}

// sameLogicalRow reports whether a and b are distinct versions within the same
// workch.Same entry of any sequence in u.
func sameLogicalRow(u workch.Unified, a, b workch.Ref) bool {
	if a == b {
		return true
	}
	for _, q := range u.Sequences {
		i := q.IndexOf(a)
		if i < 0 {
			continue
		}
		j := q.IndexOf(b)
		if i == j && q.Entries[i].Match == workch.Same {
			return true
		}
	}
	return false
}

func containsRef(u workch.Unified, r workch.Ref) bool {
	for _, q := range u.Sequences {
		if q.IndexOf(r) >= 0 {
			return true
		}
	}
	return false
}

// skipsNumber detects a forward gap greater than one between regular chapters
// in the same sequence, season, and volume (matching readerroute.go).
func skipsNumber(u workch.Unified, a, b workch.Ref) bool {
	for _, q := range u.Sequences {
		i, j := q.IndexOf(a), q.IndexOf(b)
		if i < 0 || j < 0 {
			continue
		}
		x, y := q.Entries[i].Key, q.Entries[j].Key
		return x.Kind == workch.Regular && y.Kind == workch.Regular &&
			x.Season == y.Season && x.Volume == y.Volume &&
			y.Num-x.Num > wholeNum
	}
	return false
}

package app

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

type focusEntry struct {
	el    ui.Element
	group string
	order int
}

type focusRequest struct {
	key          string
	group        string
	lastOrder    int
	lastPos      ui.Point
	hasPos       bool
	fallbacks    []string
	expectDetail bool
	attempts     int
}

func readerFocusKey(entry string) string { return "reader:" + entry }

func readerFocusGroup(entry string) string {
	if kind, _, ok := strings.Cut(entry, ":"); ok && kind != "" {
		return "reader:" + kind
	}
	return ""
}

func detailFocusGroup(section string) string {
	if section == "" {
		section = sectionLib
	}
	return "detail:" + section
}

func detailFocusKey(section, id string) string {
	return detailFocusGroup(section) + ":" + id
}

func detailFocusKeyFor(d *detail) string {
	section := d.host()
	if d.slot != "" {
		return detailFocusKey(section, d.slot)
	}
	if d.m != nil {
		return detailFocusKey(section, strconv.Itoa(d.m.id))
	}
	return ""
}

func sectionHeadingKey(section string) string {
	if section == "" {
		section = sectionLib
	}
	return "heading:" + section
}

func (a *app) registerFocusTarget(key, group string, el ui.Element) {
	if key == "" || !el.Valid() {
		return
	}
	if a.focusTargets == nil {
		a.focusTargets = map[string]focusEntry{}
	}
	order := 0
	if group != "" {
		if existing, ok := a.focusTargets[key]; ok && existing.group == group {
			order = existing.order
		} else {
			if a.focusSeq == nil {
				a.focusSeq = map[string]int{}
			}
			order = a.focusSeq[group]
			a.focusSeq[group] = order + 1
		}
	}
	a.focusTargets[key] = focusEntry{el: el, group: group, order: order}
	ui.OnCleanup(func() {
		if cur, ok := a.focusTargets[key]; ok && cur.el == el {
			delete(a.focusTargets, key)
		}
	})
}

// sectionHeading registers a non-tab-stop heading without a visible focus ring as the deterministic fallback focus target when a section's items are gone.
func (a *app) sectionHeading(section string, el ui.Element) ui.Element {
	if !el.Valid() {
		return el
	}
	el.TabStop(false).FocusRing(false)
	a.registerFocusTarget(sectionHeadingKey(section), "", el)
	return el
}

func focusCenter(el ui.Element) (ui.Point, bool) {
	if !el.Valid() {
		return ui.Point{}, false
	}
	b := el.Bounds()
	if b.W <= 0 || b.H <= 0 {
		return ui.Point{}, false
	}
	return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}, true
}

func (a *app) recordReaderFocus(key string) {
	a.entryOrder, a.entryPos, a.entryHasPos = 0, ui.Point{}, false
	if key == "" {
		return
	}
	if cur, ok := a.focusTargets[readerFocusKey(key)]; ok {
		a.entryOrder = cur.order
		a.entryPos, a.entryHasPos = focusCenter(cur.el)
	}
}

func (a *app) recordDetailFocus(d *detail) {
	if d == nil {
		return
	}
	d.focusOrder, d.focusPos, d.focusHasPos = 0, ui.Point{}, false
	if key := detailFocusKeyFor(d); key != "" {
		if cur, ok := a.focusTargets[key]; ok {
			d.focusOrder = cur.order
			d.focusPos, d.focusHasPos = focusCenter(cur.el)
		}
	}
}

func (a *app) requestReaderFocusRestore() {
	if a.entry == "" || a.screen != screenMain {
		return
	}
	expectDetail := a.shownDetail() != nil
	var fallbacks []string
	if expectDetail {
		fallbacks = []string{readerFocusKey(entryHero), readerFocusKey(entryBar), sectionHeadingKey("detail")}
	} else {
		fallbacks = []string{sectionHeadingKey(a.section)}
	}
	a.pendingFocus = &focusRequest{
		key:          readerFocusKey(a.entry),
		group:        readerFocusGroup(a.entry),
		lastOrder:    a.entryOrder,
		lastPos:      a.entryPos,
		hasPos:       a.entryHasPos,
		fallbacks:    fallbacks,
		expectDetail: expectDetail,
	}
}

func (a *app) requestDetailFocusRestore(d *detail) {
	if d == nil || a.screen != screenMain {
		return
	}
	key := detailFocusKeyFor(d)
	if key == "" {
		return
	}
	section := d.host()
	a.pendingFocus = &focusRequest{
		key:          key,
		group:        detailFocusGroup(section),
		lastOrder:    d.focusOrder,
		lastPos:      d.focusPos,
		hasPos:       d.focusHasPos,
		fallbacks:    []string{sectionHeadingKey(section)},
		expectDetail: false,
	}
}

func absFloat32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func afterInReadingOrder(p, ref ui.Point) bool {
	if absFloat32(p.Y-ref.Y) > 4 {
		return p.Y > ref.Y
	}
	return p.X >= ref.X
}

func (a *app) applyPendingFocus() bool {
	req := a.pendingFocus
	if req == nil {
		return false
	}
	if a.screen != screenMain {
		if a.screen == screenReader && a.motion != nil && a.motion.exit {
			return true
		}
		a.pendingFocus = nil
		return false
	}
	if req.expectDetail != (a.shownDetail() != nil) {
		a.pendingFocus = nil
		return false
	}
	if cur, ok := a.focusTargets[req.key]; ok && cur.el.Valid() {
		cur.el.Focus(ui.FocusOptions{PreventScroll: true})
		a.pendingFocus = nil
		return false
	}
	req.attempts++
	if req.attempts < 2 {
		return true
	}
	if req.group != "" {
		var best focusEntry
		haveBest := false
		bestVisual := false
		var bestDistF float32
		var bestPos ui.Point
		bestDist := -1
		for _, cur := range a.focusTargets {
			if cur.group != req.group || !cur.el.Valid() {
				continue
			}
			if req.hasPos {
				if pos, ok := focusCenter(cur.el); ok {
					dist := absFloat32(pos.Y-req.lastPos.Y) + absFloat32(pos.X-req.lastPos.X)
					better := !haveBest || !bestVisual || dist+0.5 < bestDistF
					if !better && bestVisual && absFloat32(dist-bestDistF) <= 0.5 {
						curAfter, bestAfter := afterInReadingOrder(pos, req.lastPos), afterInReadingOrder(bestPos, req.lastPos)
						if curAfter != bestAfter {
							better = curAfter
						} else if pos.Y != bestPos.Y {
							better = pos.Y < bestPos.Y
						} else {
							better = pos.X < bestPos.X
						}
					}
					if better {
						best, haveBest, bestVisual, bestDistF, bestPos = cur, true, true, dist, pos
					}
					continue
				}
			}
			if bestVisual {
				continue
			}
			d := cur.order - req.lastOrder
			if d < 0 {
				d = -d
			}
			if !haveBest || d < bestDist ||
				(d == bestDist && (cur.order >= req.lastOrder) != (best.order >= req.lastOrder) && cur.order >= req.lastOrder) ||
				(d == bestDist && cur.order < best.order) {
				best, haveBest, bestDist = cur, true, d
			}
		}
		if haveBest {
			best.el.Focus(ui.FocusOptions{PreventScroll: true})
			a.pendingFocus = nil
			return false
		}
	}
	for _, fb := range req.fallbacks {
		if cur, ok := a.focusTargets[fb]; ok && cur.el.Valid() {
			cur.el.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
			a.pendingFocus = nil
			return false
		}
	}
	if req.attempts >= 6 {
		a.pendingFocus = nil
		return false
	}
	return true
}

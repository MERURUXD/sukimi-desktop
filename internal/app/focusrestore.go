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
			for k, cur := range a.focusTargets {
				if k != key && cur.group == group && cur.el.Valid() && cur.order >= order {
					order = cur.order + 1
				}
			}
		}
	}
	a.focusTargets[key] = focusEntry{el: el, group: group, order: order}
	ui.OnCleanup(func() {
		if cur, ok := a.focusTargets[key]; ok && cur.el == el {
			delete(a.focusTargets, key)
		}
	})
}

// sectionHeading registers a non-tab-stop heading as the deterministic fallback focus target when a section's items are gone.
func (a *app) sectionHeading(section string, el ui.Element) ui.Element {
	if !el.Valid() {
		return el
	}
	el.Focusable().TabStop(false)
	a.registerFocusTarget(sectionHeadingKey(section), "", el)
	return el
}

func (a *app) recordReaderFocus(key string) {
	if key == "" {
		return
	}
	if cur, ok := a.focusTargets[readerFocusKey(key)]; ok {
		a.entryOrder = cur.order
	}
}

func (a *app) recordDetailFocus(d *detail) {
	if d == nil {
		return
	}
	if key := detailFocusKeyFor(d); key != "" {
		if cur, ok := a.focusTargets[key]; ok {
			d.focusOrder = cur.order
		}
	}
}

func (a *app) requestReaderFocusRestore() {
	if a.entry == "" {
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
		fallbacks:    fallbacks,
		expectDetail: expectDetail,
	}
}

func (a *app) requestDetailFocusRestore(d *detail) {
	if d == nil {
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
		fallbacks:    []string{sectionHeadingKey(section)},
		expectDetail: false,
	}
}

func (a *app) applyPendingFocus() bool {
	req := a.pendingFocus
	if req == nil {
		return false
	}
	if a.screen != screenMain {
		if a.screen == screenReader && (a.motion == nil || !a.motion.exit) {
			a.pendingFocus = nil
			return false
		}
		return true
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
		bestDist := -1
		for _, cur := range a.focusTargets {
			if cur.group != req.group || !cur.el.Valid() {
				continue
			}
			d := cur.order - req.lastOrder
			if d < 0 {
				d = -d
			}
			if bestDist < 0 || d < bestDist ||
				(d == bestDist && (cur.order >= req.lastOrder) != (best.order >= req.lastOrder) && cur.order >= req.lastOrder) ||
				(d == bestDist && cur.order < best.order) {
				best = cur
				bestDist = d
			}
		}
		if bestDist >= 0 {
			best.el.Focus(ui.FocusOptions{PreventScroll: true})
			a.pendingFocus = nil
			return false
		}
	}
	for _, fb := range req.fallbacks {
		if cur, ok := a.focusTargets[fb]; ok && cur.el.Valid() {
			cur.el.Focus(ui.FocusOptions{PreventScroll: true})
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

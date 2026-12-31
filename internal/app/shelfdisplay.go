package app

import (
	"reflect"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// Shelf options decide what covers and Home show. A work is hidden or blurred
// when any of its shelves asks for it. Until the works on a shelf that blurs
// covers have been read, every cover is blurred, and what leaves the app waits
// (see shelfUnread). Ordinary unknowns do not trigger display options. Missing
// downloads can temporarily prevent a decision on a private shelf, so keep the
// affected works private. NSFW has its own checks until the marks are known.

// shelfDisplay caches the shelves with display options, since every cover asks.
type shelfDisplay struct {
	rev  shelfDisplayRev
	hide []bookshelf
	blur []bookshelf
}

type shelfDisplayRev struct {
	shelf         shelfRev
	defs          int
	manual, smart bool // What is missing.
	memory        *shelfMemory
}

func (a *app) shelfDisplay() *shelfDisplay {
	d := &a.shelfShows
	manual, smart := a.shelfOptionsMissing()
	rev := shelfDisplayRev{a.shelfRev(), a.shelfDefs.rev, manual, smart, a.rememberedShelves()}
	if d.rev == rev {
		return d
	}
	*d = shelfDisplay{rev: rev}
	for _, b := range a.bookshelves() {
		if b.system {
			continue // NSFW follows nsfwHides and nsfwBlurs.
		}
		if b.policy[backend.ShelfPolicyHideFromHome] {
			d.hide = append(d.hide, b)
		}
		if b.policy[backend.ShelfPolicyBlurCovers] {
			d.blur = append(d.blur, b)
		}
	}
	missing := func(k shelfKey) bool { return manual && k.kind != shelfSmart || smart && k.kind == shelfSmart }
	if p := rev.memory; p != nil {
		for _, k := range parseShelfKeys(p.Hide) {
			if missing(k) {
				d.hide = append(d.hide, bookshelf{key: k})
			}
		}
		for _, k := range parseShelfKeys(p.Blur) {
			if missing(k) {
				d.blur = append(d.blur, bookshelf{key: k})
			}
		}
	}
	return d
}

func (a *app) onAnyShelf(list []bookshelf, id int) bool {
	for _, b := range list {
		if a.onShelf(b, id) == shelves.MatchYes {
			return true
		}
	}
	return false
}

// shelfUnread reports whether it has not been read which works are on b.
func (a *app) shelfUnread(b bookshelf) bool {
	switch b.key.kind {
	case shelfFavorite, shelfLater:
		f := b.key.kind.markFeature()
		return !a.marks.noUser && !a.marksShown(f) && !a.shelfMarksLoaded(f)
	case shelfSmart:
		if a.smartShelves == nil {
			return true
		}
		_, ok := a.smartShelves.byID[b.key.id]
		return !ok || a.smartShelves.outdated[b.key.id]
	}
	return !a.libraryLoaded
}

// An unread definition blocks all covers. A failed download evaluation
// still knows its explicit overrides, so check it per cover instead.
func (a *app) blurPending() bool {
	return slices.ContainsFunc(a.shelfDisplay().blur, func(b bookshelf) bool {
		if !a.shelfUnread(b) {
			return false
		}
		return b.key.kind != shelfSmart || a.smartShelves == nil || !a.smartShelves.deviceUnavailable(b.key.id)
	})
}

// shelfDisplayPending reports whether the shelves are still on their way. What
// leaves the app, such as widgets, waits for them. It also waits while smart
// shelves are read again after a change, when covers in the app go by what the
// shelves held before rather than blur on every change.
func (a *app) shelfDisplayPending() bool {
	s := a.smartShelves
	d := a.shelfDisplay()
	smart := func(b bookshelf) bool { return b.key.kind == shelfSmart }
	if s != nil && s.stale && (slices.ContainsFunc(d.hide, smart) || slices.ContainsFunc(d.blur, smart)) {
		return true
	}
	if s != nil && len(s.volumeUnknown) != 0 {
		pending := func(b bookshelf) bool { return smart(b) && len(s.volumeUnknown[b.key.id]) > 0 }
		if slices.ContainsFunc(d.hide, pending) || slices.ContainsFunc(d.blur, pending) {
			return true
		}
	}
	return !a.shelfDefs.loaded || slices.ContainsFunc(d.blur, a.shelfUnread) || slices.ContainsFunc(d.hide, a.shelfUnread) ||
		s != nil && s.state == smartShelvesLoading && len(s.raw) == 0
}

// Covers can also belong to works outside the current library. Keep them
// blurred on device failure unless explicitly excluded.
func (a *app) pendingDownloadOn(list []bookshelf, id int) bool {
	s := a.smartShelves
	if s == nil || len(list) == 0 || len(s.downloadOverrides) == 0 {
		return false
	}
	if s.deviceErr == nil && len(s.volumeUnknown) == 0 && len(s.devicePending) == 0 && a.statsWorkGroup(id) == nil {
		return false
	}
	for _, b := range list {
		if b.key.kind != shelfSmart || s.downloadOverrides[b.key.id] == nil {
			continue
		}
		if _, asked := a.shelfAsked(b, id); asked {
			continue
		}
		if _, pending := a.smartShelfDecision(b.key.id, id); pending {
			return true
		}
	}
	return false
}

// offHome reports whether m is kept off Home, whatever Shift+H reveals.
func (a *app) offHome(m *manga) bool {
	if a.nsfwHides() && a.isNSFW(m) {
		return true
	}
	return slices.ContainsFunc(a.shelfDisplay().hide, func(b bookshelf) bool {
		if b.key.kind != shelfSmart {
			return a.onShelf(b, m.id) == shelves.MatchYes
		}
		if on, asked := a.shelfAsked(b, m.id); asked {
			return on
		}
		status, pending := a.smartShelfDecision(b.key.id, m.id)
		return status == shelves.MatchYes || status == shelves.MatchUnknown && pending
	})
}

// coverHidden reports whether the cover of m is blurred, whatever Shift+H reveals.
func (a *app) coverHidden(m *manga) bool {
	return a.nsfwBlurs() && a.isNSFW(m) || a.onAnyShelf(a.shelfDisplay().blur, m.id)
}

// displayReason says what keeps m off Home or blurs its cover in lists, or is
// empty when nothing does or Shift+H has lifted it for now.
func (a *app) displayReason(m locales.Messages, mg *manga) string {
	if a.nsfwRevealed {
		return ""
	}
	names := func(list []bookshelf, nsfw bool) string {
		var out []string
		for _, b := range list {
			// A shelf remembered from last time has no name until it is read.
			if name := b.label(m); name != "" && a.onShelf(b, mg.id) == shelves.MatchYes {
				out = append(out, m.ShelfReasonName(name))
			}
		}
		if nsfw && a.isNSFW(mg) {
			out = append(out, m.ShelfReasonName(m.LibraryFilterNSFW()))
		}
		return strings.Join(out, m.BrowseListSeparator())
	}
	d := a.shelfDisplay()
	hide, blur := names(d.hide, a.nsfwHides()), names(d.blur, a.nsfwBlurs())
	switch {
	case hide == "" && blur == "":
		return ""
	case hide == blur:
		return m.ShelfReasonBoth(hide)
	}
	if hide != "" {
		hide = m.ShelfReasonHide(hide)
	}
	if blur != "" {
		blur = m.ShelfReasonBlur(blur)
	}
	return joinNonEmpty(" · ", hide, blur)
}

// shelfOptionsMissing reports which shelves have not been read yet.
func (a *app) shelfOptionsMissing() (manual, smart bool) {
	if !a.shelfDefs.loaded {
		return true, true
	}
	if !a.managesShelves() {
		return false, false
	}
	s := a.smartShelves
	return false, s == nil || len(s.raw) == 0 && s.state != smartShelvesEmpty && s.state != smartShelvesUnsupported
}

// shelfMemory is what the shelves said last. It holds until they load, which
// can take a while or fail, so that a saved library neither shows covers the
// user had blurred nor blurs those they want to see.
type shelfMemory struct {
	Account backend.Account `json:"account"`
	Hide    []string        `json:"hide,omitempty"`
	Blur    []string        `json:"blur,omitempty"`
	NSFW    bool            `json:"nsfw,omitempty"`      // The NSFW shelf was read.
	Show    bool            `json:"nsfwShow,omitempty"`  // It does not hide works from Home.
	Clear   bool            `json:"nsfwClear,omitempty"` // It does not blur covers.
}

func (a *app) rememberedShelves() *shelfMemory {
	if p := a.cfg.ShelfMemory; p != nil && p.Account == a.cfg.lastAccount() {
		return p
	}
	return nil
}

func (a *app) rememberShelves() {
	if manual, _ := a.shelfOptionsMissing(); manual {
		return
	}
	if !a.managesShelves() {
		if a.rememberedShelves() != nil {
			a.cfg.ShelfMemory = nil
			a.saveConfig()
		}
		return
	}
	names := func(list []bookshelf) (out []string) {
		for _, b := range list {
			out = append(out, b.key.String())
		}
		return out
	}
	d := a.shelfDisplay()
	next := &shelfMemory{Account: a.cfg.lastAccount(), Hide: names(d.hide), Blur: names(d.blur)}
	next.Show, next.Clear, next.NSFW = a.nsfwShelf()
	if p := a.cfg.ShelfMemory; p == nil || !reflect.DeepEqual(p, next) {
		a.cfg.ShelfMemory = next
		a.saveConfig()
	}
}

func policyOn(policy map[string]bool, key string) bool {
	on, ok := policy[key]
	return on || !ok // Hidden and blurred unless the shelf says otherwise.
}

// nsfwShelf returns the options of the NSFW shelf, from the last time it was
// read if need be. Servers that do not let them be edited have none.
func (a *app) nsfwShelf() (show, clear, ok bool) {
	if s := a.smartShelves; s != nil && a.managesShelves() {
		for i := range s.raw {
			if s.raw[i].System == marks.NSFW {
				p := s.raw[i].Policy
				return !policyOn(p, backend.ShelfPolicyHideFromHome), !policyOn(p, backend.ShelfPolicyBlurCovers), true
			}
		}
	}
	if _, smart := a.shelfOptionsMissing(); smart {
		if p := a.rememberedShelves(); p != nil && p.NSFW {
			return p.Show, p.Clear, true
		}
	}
	return false, false, false
}

// nsfwHides and nsfwBlurs combine the NSFW shelf with the preferences from
// before shelves. A preference turned off stays off until the shelf's own
// option is changed.
func (a *app) nsfwHides() bool {
	show, _, _ := a.nsfwShelf()
	return a.cfg.nsfwHide() && !show
}

func (a *app) nsfwBlurs() bool {
	_, clear, _ := a.nsfwShelf()
	return a.cfg.nsfwBlur() && !clear
}

// nsfwShelfKey returns the NSFW shelf, whose options the settings lead to, or
// the zero key while it is not there.
func (a *app) nsfwShelfKey() shelfKey {
	if a.managesShelves() {
		for _, b := range a.bookshelves() {
			if b.system {
				return b.key
			}
		}
	}
	return shelfKey{}
}

// laterRemoves reports whether finished works leave Read Later by themselves.
func (a *app) laterRemoves() bool {
	if !a.managesShelves() {
		return a.cfg.laterAutoRemove()
	}
	b, ok := a.bookshelf(shelfKey{kind: shelfLater})
	return ok && b.policy[backend.ShelfPolicyRemoveAfterRead] && a.cfg.laterAutoRemove()
}

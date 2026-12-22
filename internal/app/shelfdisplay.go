package app

import (
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

// Shelf options decide what covers and Home show. A work is hidden or blurred
// when any of its shelves asks for it. While it is unknown whether a work is on
// a smart shelf it stays visible, except for NSFW, which has its own check that
// hides works until the marks are known.

// shelfDisplay caches the shelves with display options, since every cover asks.
type shelfDisplay struct {
	rev  shelfDisplayRev
	hide []bookshelf
	blur []bookshelf
}

type shelfDisplayRev struct {
	shelf  shelfRev
	defs   int
	loaded bool
}

func (a *app) shelfDisplay() *shelfDisplay {
	d := &a.shelfShows
	rev := shelfDisplayRev{a.shelfRev(), a.shelfDefs.rev, a.shelfDefs.loaded}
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

// shelfDisplayPending reports whether the shelves are still on their way. What
// leaves the app, such as widgets, waits for them.
func (a *app) shelfDisplayPending() bool {
	s := a.smartShelves
	return !a.shelfDefs.loaded || s != nil && s.state == smartShelvesLoading && len(s.raw) == 0
}

// offHome reports whether m is kept off Home, whatever Shift+H reveals.
func (a *app) offHome(m *manga) bool {
	return a.nsfwHides() && a.isNSFW(m) || a.onAnyShelf(a.shelfDisplay().hide, m.id)
}

// coverHidden reports whether the cover of m is blurred, whatever Shift+H reveals.
func (a *app) coverHidden(m *manga) bool {
	return a.nsfwBlurs() && a.isNSFW(m) || a.onAnyShelf(a.shelfDisplay().blur, m.id)
}

// nsfwShelfPolicy is what the NSFW shelf said last. It holds until the shelves
// load, so that a start does not blur covers the user wants to see.
type nsfwShelfPolicy struct {
	Account backend.Account `json:"account"`
	Show    bool            `json:"show,omitempty"`  // Not hidden from Home.
	Clear   bool            `json:"clear,omitempty"` // Covers not blurred.
}

func policyOn(policy map[string]bool, key string) bool {
	on, ok := policy[key]
	return on || !ok // Hidden and blurred unless the shelf says otherwise.
}

// nsfwShelf returns the options of the NSFW shelf on servers that let them be edited.
func (a *app) nsfwShelf() (nsfwShelfPolicy, bool) {
	if a.shelfDefs.loaded && !a.managesShelves() {
		return nsfwShelfPolicy{}, false
	}
	if s := a.smartShelves; s != nil && a.managesShelves() {
		for i := range s.raw {
			if s.raw[i].System == marks.NSFW {
				p := s.raw[i].Policy
				return nsfwShelfPolicy{a.cfg.lastAccount(), !policyOn(p, backend.ShelfPolicyHideFromHome), !policyOn(p, backend.ShelfPolicyBlurCovers)}, true
			}
		}
	}
	if p := a.cfg.NSFWShelf; p != nil && p.Account == a.cfg.lastAccount() {
		return *p, true
	}
	return nsfwShelfPolicy{}, false
}

// nsfwHides and nsfwBlurs combine the NSFW shelf with the preferences from
// before shelves. A preference turned off stays off until the shelf's own
// option is changed.
func (a *app) nsfwHides() bool {
	p, _ := a.nsfwShelf()
	return a.cfg.nsfwHide() && !p.Show
}

func (a *app) nsfwBlurs() bool {
	p, _ := a.nsfwShelf()
	return a.cfg.nsfwBlur() && !p.Clear
}

func (a *app) rememberNSFWShelf() {
	p, ok := a.nsfwShelf()
	if !ok || a.cfg.NSFWShelf != nil && *a.cfg.NSFWShelf == p {
		return
	}
	a.cfg.NSFWShelf = &p
	a.saveConfig()
}

// nsfwShelfKey returns the NSFW shelf, whose options the settings lead to.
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

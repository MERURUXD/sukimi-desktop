package app

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	shelfRowMove = ui.Transition{Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: kitEaseOut}, Position: true}
	shelfRowGrow = ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: kitEaseOut}, Height: true}
)

const (
	shelfIconCell = 36
	shelfIconGap  = 4
)

type shelfRowMode uint8

const (
	shelfRowPlain shelfRowMode = iota
	shelfRowEdit
	shelfRowDelete
)

// shelfDraft is what the user can change about a shelf.
type shelfDraft struct {
	name, icon         string
	pin, quick, check  bool
	hide, blur, remove bool
	remind             bool
}

// shelfManage is the state of the shelf settings page. One row is open at a time.
type shelfManage struct {
	open         shelfKey
	mode         shelfRowMode
	draft        shelfDraft
	base         shelfDraft // The shelf when editing began. Only what differs from it is written.
	newName      string
	checkNewName bool
	checkRename  bool
	busy         bool // Manual shelf write in progress.
	smartBusy    bool // Smart shelf write in progress.
	problem      catalogError
	problemSmart bool     // Group-level problem belongs to the smart shelves section.
	at           shelfKey // The row the problem belongs to, or zero for the page.
	moved        shelfKey // Drawn above the row it passes.
	slide        bool     // Rows glide to their places. Off while a row opens, whose growth already moves the others.
	focus        shelfKey // The row whose edit button takes the focus back.
	jump         shelfKey // The row to open when the page comes up.
	reveal       bool     // Scroll to the open row once it is built.
}

func (s *shelfManage) clearProblem(smart bool) {
	if s.at != (shelfKey{}) || s.problemSmart == smart {
		s.problem, s.problemSmart, s.at = nil, false, shelfKey{}
	}
}

func (s *shelfManage) close() {
	smart := s.open.kind == shelfSmart
	s.focus = s.open
	s.open, s.mode, s.slide = shelfKey{}, shelfRowPlain, false
	s.clearProblem(smart)
}

func (s *shelfManage) show(key shelfKey, mode shelfRowMode) {
	s.open, s.mode, s.slide, s.focus = key, mode, false, shelfKey{}
	s.checkRename = false
	if key == (shelfKey{}) {
		s.checkNewName = false
		s.problem, s.problemSmart, s.at = nil, false, shelfKey{}
		return
	}
	s.clearProblem(key.kind == shelfSmart)
}

func (s *shelfManage) showFor(key shelfKey, mode shelfRowMode, smart bool) {
	s.open, s.mode, s.slide, s.focus = key, mode, false, shelfKey{}
	s.clearProblem(smart)
}

func (s *shelfManage) fail(at shelfKey, smart bool, problem catalogError) {
	s.at, s.problemSmart, s.problem = at, smart, problem
}

// managesShelves reports whether the server stores shelf definitions. Others
// keep the category settings.
func (a *app) managesShelves() bool { return a.shelfDefs.list != nil }

func (a *app) shelfPageShown() bool {
	return a.section == sectionSettings && a.settingsTab == "library" && a.settingsPage == pageShelves
}

func (a *app) manualShelfBusy() bool {
	m := a.categoryManager
	return a.shelfManage.busy || a.libraryWriting || m == nil || m.action != categoryIdle || m.state.loading
}

func (a *app) smartShelfBusy() bool {
	return a.shelfManage.smartBusy || a.smartShelves != nil && a.smartShelves.saving
}

func (a *app) shelfManageBusy() bool {
	return a.manualShelfBusy() || a.smartShelfBusy()
}

// shelfManageOff reports whether the page must not start another change: one is
// under way, or the last read failed and what is shown may be out of date.
func (a *app) shelfManageOff() bool {
	return a.shelfManageBusy() || !a.categoryManager.state.loaded
}

// shelfRowOpen reports whether the page shows an open row. Its shelf may have been deleted elsewhere.
func (a *app) shelfRowOpen() bool {
	_, ok := a.bookshelf(a.shelfManage.open)
	return ok && a.shelfManage.mode != shelfRowPlain
}

func (a *app) shelfDraftOf(b bookshelf) shelfDraft {
	d := shelfDraft{name: b.label(a.messages()), icon: b.icon, check: true,
		pin: b.policy[backend.ShelfPolicyPinFirst], quick: b.policy[backend.ShelfPolicyQuickButton],
		remind: b.policy[backend.ShelfPolicyUpdateNotification],
		hide:   b.policy[backend.ShelfPolicyHideFromHome], blur: b.policy[backend.ShelfPolicyBlurCovers]}
	if b.system {
		d.hide, d.blur = a.nsfwHides(), a.nsfwBlurs()
	}
	if b.key.kind == shelfLater {
		d.remove = a.laterRemoves()
	}
	if b.key.kind == shelfFavorite {
		d.pin = d.pin && a.cfg.favoriteFirst()
	}
	if c, ok := a.shelfDef(b); ok {
		d.check = c.IncludeInUpdate != backend.InclusionExclude
	}
	return d
}

// shelfDef returns the category a manual shelf is defined by.
func (a *app) shelfDef(b bookshelf) (backend.CategoryDetail, bool) {
	if len(b.categories) == 0 {
		return backend.CategoryDetail{}, false
	}
	i := slices.IndexFunc(a.shelfDefs.list, func(c backend.CategoryDetail) bool { return c.ID == b.categories[0] })
	if i < 0 {
		return backend.CategoryDetail{}, false
	}
	return a.shelfDefs.list[i], true
}

func (a *app) editShelf(b bookshelf) {
	if a.shelfManageOff() {
		return
	}
	s := &a.shelfManage
	s.show(b.key, shelfRowEdit)
	s.base = a.shelfDraftOf(b)
	s.draft = s.base
}

// rebase moves the draft onto the shelf as it is now: options the user left
// alone follow it. It reports whether one the user changed was also changed elsewhere.
func (d *shelfDraft) rebase(base, now shelfDraft) (conflict bool) {
	conflict = rebaseField(&d.name, base.name, now.name)
	conflict = rebaseField(&d.icon, base.icon, now.icon) || conflict
	conflict = rebaseField(&d.pin, base.pin, now.pin) || conflict
	conflict = rebaseField(&d.quick, base.quick, now.quick) || conflict
	conflict = rebaseField(&d.hide, base.hide, now.hide) || conflict
	conflict = rebaseField(&d.blur, base.blur, now.blur) || conflict
	conflict = rebaseField(&d.remove, base.remove, now.remove) || conflict
	conflict = rebaseField(&d.remind, base.remind, now.remind) || conflict
	return rebaseField(&d.check, base.check, now.check) || conflict
}

func rebaseField[T comparable](draft *T, base, now T) (conflict bool) {
	if *draft == base {
		*draft = now
	}
	return *draft != now && base != now
}

// sameShelfName reports whether another manual shelf has the name, which the server refuses.
func (a *app) sameShelfName(name string, except shelfKey) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	return slices.ContainsFunc(a.shelfDefs.list, func(c backend.CategoryDetail) bool {
		if c.Name != name {
			return false
		}
		if except == (shelfKey{}) {
			return true
		}
		b, ok := a.bookshelf(except)
		return !ok || !slices.Contains(b.categories, c.ID)
	})
}

// shelfPolicyEdit applies the options the user changed to the stored policy,
// keeping settings this version does not know.
func shelfPolicyEdit(policy map[string]bool, base, draft shelfDraft) (map[string]bool, bool) {
	out, changed := make(map[string]bool, len(policy)+2), false
	for k, v := range policy {
		out[k] = v
	}
	set := func(key string, was, now bool) {
		if v, ok := out[key]; was != now && (v != now || !ok) {
			out[key], changed = now, true
		}
	}
	set(backend.ShelfPolicyPinFirst, base.pin, draft.pin)
	set(backend.ShelfPolicyQuickButton, base.quick, draft.quick)
	set(backend.ShelfPolicyHideFromHome, base.hide, draft.hide)
	set(backend.ShelfPolicyBlurCovers, base.blur, draft.blur)
	set(backend.ShelfPolicyRemoveAfterRead, base.remove, draft.remove)
	set(backend.ShelfPolicyUpdateNotification, base.remind, draft.remind)
	return out, changed
}

func (a *app) saveShelfEdit() {
	s := &a.shelfManage
	if s.mode != shelfRowEdit || a.shelfManageOff() {
		return
	}
	b, ok := a.bookshelf(s.open)
	if !ok {
		s.close()
		return
	}
	draft, base := s.draft, a.shelfDraftOf(b)
	draft.name = strings.TrimSpace(draft.name)
	if draft.name == "" {
		return
	}
	conflict := draft.rebase(s.base, base)
	s.draft, s.base = draft, base
	s.checkRename = false
	switch {
	case conflict:
		// The next save is made knowing of the other change.
		s.fail(b.key, b.key.kind == shelfSmart, func(m locales.Messages) string { return m.ShelfSaveFailed(base.name, m.ShelfErrorChanged()) })
		return
	case draft == base:
		s.close()
		return
	case b.key.kind != shelfSmart && draft.name != base.name && a.sameShelfName(draft.name, b.key):
		s.checkRename = true
		return
	}
	done := func(err error) {
		if now, ok := a.bookshelf(b.key); err != nil && ok && s.open == b.key && s.mode == shelfRowEdit {
			// The failure is about to be shown, so the next save is made knowing what the server has.
			base := a.shelfDraftOf(now)
			s.draft.rebase(s.base, base)
			s.base = base
		}
		if err == nil {
			a.dropShelfPreferences(b, base, draft)
		}
		a.shelfManaged(b.key, b.key.kind == shelfSmart, err, func(m locales.Messages, detail string) string { return m.ShelfSaveFailed(base.name, detail) })
	}
	if b.key.kind == shelfSmart {
		a.saveSmartShelfEdit(b, base, draft, done)
		return
	}
	def, ok := a.shelfDef(b)
	if !ok {
		done(backend.ErrNotFound)
		return
	}
	if def.Revision <= 0 {
		done(errShelfNotReady) // Just created from the menu; the server's definition is on its way.
		return
	}
	// One request, so an edit is saved whole or not at all, and only over the revision it was made on.
	var patch backend.ShelfPatch
	if draft.name != base.name {
		patch.Name = &draft.name
	}
	if draft.icon != base.icon {
		patch.Icon = &draft.icon
	}
	if draft.check != base.check {
		include := backend.InclusionUnset
		if !draft.check {
			include = backend.InclusionExclude
		}
		patch.IncludeInUpdate = &include
	}
	if policy, changed := shelfPolicyEdit(def.Policy, base, draft); changed {
		// Stored separately, and refused for some presets even when unchanged.
		delete(policy, backend.ShelfPolicyAllowOutsideLibrary)
		patch.Policy = policy
	}
	if patch.Name == nil && patch.Icon == nil && patch.IncludeInUpdate == nil && patch.Policy == nil {
		done(nil)
		return
	}
	a.writeShelves(categoryRename, func(ctx context.Context, c backend.Conn) error {
		server, ok := c.(backend.ShelfCategories)
		if !ok {
			return backend.ErrNotSupported
		}
		_, err := server.UpdateShelf(ctx, def.ID, def.Revision, patch)
		return err
	}, func(list []backend.CategoryDetail) bool {
		i := slices.IndexFunc(list, func(c backend.CategoryDetail) bool { return c.ID == def.ID })
		if i < 0 {
			return false
		}
		now := list[i]
		for k, v := range patch.Policy {
			if now.Policy[k] != v {
				return false
			}
		}
		return (patch.Name == nil || now.Name == *patch.Name) && (patch.Icon == nil || now.Icon == *patch.Icon) &&
			(patch.IncludeInUpdate == nil || now.IncludeInUpdate == *patch.IncludeInUpdate)
	}, done)
}

// dropShelfPreferences forgets the preferences from before shelves that options
// of b just replaced.
func (a *app) dropShelfPreferences(b bookshelf, base, draft shelfDraft) {
	drop := func(changed bool, pref *string) {
		if changed && *pref != "" {
			*pref = ""
			a.saveConfig()
			a.libraryRev++
		}
	}
	switch {
	case b.key.kind == shelfFavorite:
		drop(draft.pin != base.pin, &a.cfg.FavoriteFirst)
	case b.key.kind == shelfLater:
		drop(draft.remove != base.remove, &a.cfg.LaterAutoRemove)
		a.sweepLater()
	case b.system:
		drop(draft.hide != base.hide, &a.cfg.NSFWHide)
		drop(draft.blur != base.blur, &a.cfg.NSFWBlur)
	}
}

func (a *app) saveSmartShelfEdit(b bookshelf, base, draft shelfDraft, done func(error)) {
	i := slices.IndexFunc(a.smartShelves.raw, func(r backend.SmartShelfResult) bool { return r.ID == b.key.id })
	if i < 0 {
		done(backend.ErrNotFound)
		return
	}
	stored := a.smartShelves.raw[i]
	def := shelves.CloneDefinition(stored.SmartShelfDefinition)
	if draft.name != base.name {
		def.Name = draft.name
	}
	if draft.icon != base.icon {
		def.Icon = draft.icon
	}
	if b.system {
		// Saving replaces the options as a whole, and one left out would turn off.
		filled := map[string]bool{backend.ShelfPolicyHideFromHome: true, backend.ShelfPolicyBlurCovers: true}
		maps.Copy(filled, def.Policy)
		def.Policy = filled
	}
	def.Policy, _ = shelfPolicyEdit(def.Policy, base, draft)
	a.shelfManage.smartBusy = true
	a.shelfManage.clearProblem(true)
	if err := a.updateSmartShelf(stored.ID, stored.Revision, def, func(saved backend.SmartShelf, err error) {
		if err == nil {
			// Show it before the reload, which also needs the new revision for the next change.
			a.applyUpdatedSmartShelves(a.smartShelves, []backend.SmartShelf{saved})
		}
		done(err)
	}); err != nil {
		done(err)
	}
}

// writeShelves runs one change to the manual shelves and reads them back.
// confirmed checks the result against what was asked for.
func (a *app) writeShelves(action categoryAction, save func(context.Context, backend.Conn) error, confirmed func([]backend.CategoryDetail) bool, done func(error)) {
	started := a.runCategoryWrite(action, save, func(snapshot categorySnapshot, err error) {
		if err == nil && (snapshot.categoryErr != nil || !confirmed(snapshot.details)) {
			err = backend.ErrIncomplete
		}
		done(err)
	})
	if started {
		a.shelfManage.busy = true
		a.shelfManage.clearProblem(false)
	}
}

// shelfManaged ends a change to the shelf at key, or to the page's list when key is zero.
func (a *app) shelfManaged(key shelfKey, smart bool, err error, text func(m locales.Messages, detail string) string) {
	s := &a.shelfManage
	if smart {
		s.smartBusy = false
	} else {
		s.busy = false
	}
	if err == nil {
		if s.open == key && s.mode != shelfRowPlain {
			s.close()
		}
		return
	}
	problem := func(m locales.Messages) string { return text(m, shelfManageError(m, err)) }
	if !a.shelfPageShown() {
		a.fail(problem(a.messages()))
		return
	}
	if s.open != key {
		key = shelfKey{}
	}
	s.fail(key, smart, problem)
}

func shelfManageError(m locales.Messages, err error) string {
	switch {
	case errors.Is(err, backend.ErrShelfConflict):
		return m.ShelfErrorChanged()
	case errors.Is(err, backend.ErrIncomplete):
		return m.ShelfErrorUnconfirmed()
	case errors.Is(err, backend.ErrNotFound):
		return m.ShelfErrorGone()
	case errors.Is(err, errSmartShelfBusy):
		return m.ShelfErrorBusy()
	}
	return errorDetail(m, err)
}

func (a *app) deleteShelf() {
	s := &a.shelfManage
	if s.mode != shelfRowDelete || a.shelfManageOff() {
		return
	}
	b, ok := a.bookshelf(s.open)
	if !ok || b.system {
		s.close()
		return
	}
	smart := b.key.kind == shelfSmart
	done := func(err error) {
		if errors.Is(err, backend.ErrNotFound) {
			err = nil // Someone else deleted it first.
		}
		a.shelfManaged(b.key, smart, err, func(m locales.Messages, detail string) string { return m.ShelfDeleteFailed(b.label(m), detail) })
		if err == nil {
			s.slide, s.focus = true, shelfKey{}
		}
		if b.key.kind.markFeature() != "" {
			a.loadLibraryMarks(false) // Its marks went with it.
		}
	}
	if smart {
		s.smartBusy = true
		s.clearProblem(true)
		if err := a.deleteSmartShelf(b.key.id, b.revision, done); err != nil {
			done(err)
		}
		return
	}
	ids := slices.Clone(b.categories)
	a.writeShelves(categoryDelete, func(ctx context.Context, c backend.Conn) error {
		for _, id := range ids {
			if err := c.DeleteCategory(ctx, id); err != nil && !errors.Is(err, backend.ErrNotFound) {
				return err
			}
		}
		return nil
	}, func(list []backend.CategoryDetail) bool {
		return !slices.ContainsFunc(list, func(c backend.CategoryDetail) bool { return slices.Contains(ids, c.ID) })
	}, done)
}

// shelfGroup returns the manual or the smart shelves, which are ordered separately.
func (a *app) shelfGroup(smart bool) []bookshelf {
	return slices.DeleteFunc(a.bookshelves(), func(b bookshelf) bool { return (b.key.kind == shelfSmart) != smart })
}

func (a *app) moveShelf(key shelfKey, step int) {
	if a.shelfManageOff() {
		return
	}
	smart := key.kind == shelfSmart
	group := a.shelfGroup(smart)
	from := slices.IndexFunc(group, func(b bookshelf) bool { return b.key == key })
	to := from + step
	if from < 0 || to < 0 || to >= len(group) {
		return
	}
	s := &a.shelfManage
	s.showFor(shelfKey{}, shelfRowPlain, smart)
	s.slide, s.moved = true, key
	b, past := group[from], group[to]
	done := func(err error) {
		a.shelfManaged(shelfKey{}, smart, err, func(m locales.Messages, detail string) string { return m.ShelfMoveFailed(b.label(m), detail) })
	}
	if smart {
		group[from], group[to] = past, b
		order := make([]backend.SmartShelfOrder, len(group))
		for i, g := range group {
			order[i] = backend.SmartShelfOrder{ID: g.key.id, Revision: g.revision, Position: i}
		}
		s.smartBusy = true
		if err := a.reorderSmartShelves(order, func(_ []backend.SmartShelf, err error) { done(err) }); err != nil {
			done(err)
		}
		return
	}
	def, ok := a.shelfDef(b)
	other, found := a.shelfDef(past)
	if !ok || !found {
		done(backend.ErrNotFound)
		return
	}
	a.writeShelves(categoryMove, func(ctx context.Context, c backend.Conn) error {
		return c.MoveCategory(ctx, def.ID, other.Order)
	}, func(list []backend.CategoryDetail) bool {
		at := func(id int) int {
			return slices.IndexFunc(list, func(c backend.CategoryDetail) bool { return c.ID == id })
		}
		i, j := at(def.ID), at(other.ID)
		return i >= 0 && j >= 0 && (i > j) == (step > 0)
	}, done)
}

func (a *app) createManagedShelf() {
	s := &a.shelfManage
	name := strings.TrimSpace(s.newName)
	if name == "" || a.shelfManageOff() {
		return
	}
	s.checkNewName = a.sameShelfName(name, shelfKey{})
	if s.checkNewName {
		return
	}
	s.showFor(shelfKey{}, shelfRowPlain, false)
	sent := s.newName
	a.writeShelves(categoryCreate, func(ctx context.Context, c backend.Conn) error {
		_, err := c.CreateCategory(ctx, name, false)
		return err
	}, func(list []backend.CategoryDetail) bool {
		return slices.ContainsFunc(list, func(c backend.CategoryDetail) bool { return c.Name == name })
	}, func(err error) {
		if err == nil && s.newName == sent {
			s.newName = ""
		}
		a.shelfManaged(shelfKey{}, false, err, locales.Messages.ShelfNewFailed)
	})
}

// missingPresets returns the default shelves the user deleted.
func (a *app) missingPresets(m locales.Messages) []string {
	var out []string
	for _, preset := range []string{backend.PresetFavorite, backend.PresetLater, backend.PresetDiscarded} {
		if !slices.ContainsFunc(a.shelfDefs.list, func(c backend.CategoryDetail) bool { return c.Preset == preset }) {
			out = append(out, m.ShelfPresetName(preset))
		}
	}
	return out
}

func (a *app) restorePresetShelves() {
	if a.shelfManageOff() {
		return
	}
	a.shelfManage.showFor(shelfKey{}, shelfRowPlain, false)
	a.writeShelves(categoryCreate, func(ctx context.Context, c backend.Conn) error {
		server, ok := c.(backend.ShelfCategories)
		if !ok {
			return backend.ErrNotSupported
		}
		_, err := server.RestorePresets(ctx)
		return err
	}, func([]backend.CategoryDetail) bool { return len(a.missingPresets(a.messages())) == 0 }, func(err error) {
		a.shelfManaged(shelfKey{}, false, err, locales.Messages.ShelfRestoreFailed)
		a.loadLibraryMarks(false)
	})
}

// shelfSettings is the library tab's entry to the shelf page, or the category
// list on servers without shelves.
func (a *app) shelfSettings() {
	m := locales.In(ui.Current().Locale())
	ui.DynamicOn(live(a.managesShelves), func(shelves bool) {
		if !shelves {
			a.categorySettings()
			return
		}
		settingsSection(m.SettingsShelves(), "", func() {
			a.returnSettingsPageFocus(
				settingsLinkLive("manage-shelves", m.SettingsManageShelves(), "",
					live(func() string { return m.SettingsShelfCount(len(a.bookshelves())) }),
					func() { a.openSettingsPage(pageShelves) }),
				"manage-shelves",
			)
		})
	})
}

// openShelfOptions opens the shelf page with the row at key ready to edit.
func (a *app) openShelfOptions(key shelfKey) {
	a.settingsTab, a.shelfManage.jump = "library", key
	a.openSettingsPage(pageShelves)
}

func (a *app) shelvesPage() {
	m := locales.In(ui.Current().Locale())
	s := &a.shelfManage
	if a.settingsFresh {
		if !s.busy && !s.smartBusy {
			s.show(shelfKey{}, shelfRowPlain)
			if b, ok := a.bookshelf(s.jump); ok {
				s.show(b.key, shelfRowEdit)
				s.reveal = true
				s.base = a.shelfDraftOf(b)
				s.draft = s.base
			}
		}
		s.jump = shelfKey{}
		if a.categoryManager != nil {
			a.loadCategoryManager()
		}
		a.loadSmartShelves()
	}
	manager := a.openCategoryManager()
	ui.DynamicOn(live(a.managesShelves), func(ok bool) {
		if !ok {
			// The session changed under the page, or the library is still loading.
			settingsSection("", "", func() {
				ui.DynamicOn(live(func() string { return manager.problem(m) }), func(text string) {
					if text == "" {
						settingsLoading()
						return
					}
					settingsProblem(text, a.loadCategoryManager)
				})
			})
			return
		}
		settingsBusySection(m.ShelfManual(), "", live(a.manualShelfBusy), func() {
			ui.DynamicOn(live(func() string { return manager.problem(m) }), func(text string) {
				if text != "" {
					settingsProblem(text, a.loadCategoryManager)
				}
			})
			ui.DynamicOn(live(func() string {
				if s.problem == nil || s.at != (shelfKey{}) || s.problemSmart {
					return ""
				}
				return s.problem(m)
			}), func(text string) {
				if text != "" {
					settingsProblem(text, nil)
				}
			})
			ui.Show(live(func() bool {
				return s.checkNewName && a.sameShelfName(s.newName, shelfKey{})
			}), func() { settingsProblem(m.ShelfErrorNameTaken(), nil) })
			a.shelfRows(false)
			settingsForm(func() {
				row, in := kitTextInput(&s.newName, kitInputOpts{Size: sizeSM, Label: m.ShelfNameNew(), Placeholder: m.ShelfNameNew()})
				row.Style(style.Grow(1))
				in.OnSubmit(act(a.createManagedShelf))
				settingsQuietButton(m.SettingsCategoryCreate()).Key("shelf-create").Disabled(live(func() bool {
					return a.shelfManageOff() || strings.TrimSpace(s.newName) == ""
				})).OnClick(act(a.createManagedShelf))
			})
		})
		waiting := live(func() bool {
			return a.smartShelves != nil && a.smartShelves.state == smartShelvesLoading && len(a.shelfGroup(true)) == 0
		})
		failed := live(func() string {
			if st := a.smartShelves; st != nil && st.state == smartShelvesFailed && st.err != nil {
				return m.ShelfSmartLoadFailed(shelfManageError(m, st.err))
			}
			return ""
		})
		some := live(func() bool { return a.smartShelves != nil && a.smartShelves.supported })
		ui.Show(func() bool { return some() || waiting() || failed() != "" }, func() {
			settingsBusySection(m.ShelfSmart(), "", live(a.smartShelfBusy), func() {
				ui.DynamicOn(waiting, func(on bool) {
					if on {
						settingsLoading()
					}
				})
				ui.DynamicOn(failed, func(text string) {
					if text != "" {
						settingsProblem(text, a.loadSmartShelves)
					}
				})
				ui.DynamicOn(live(func() string {
					if s.problem == nil || s.at != (shelfKey{}) || !s.problemSmart {
						return ""
					}
					return s.problem(m)
				}), func(text string) {
					if text != "" {
						settingsProblem(text, nil)
					}
				})
				a.shelfRows(true)
				settingsLinkRow("shelf-smart-new", m.ShelfSmartNew(), m.ShelfSmartNewHint, nil, iconPlus, settingsLinkOpts{}, a.openNewSmartShelf).
					Disabled(live(a.shelfManageBusy))
			})
		})
		ui.DynamicOn(live(func() string {
			return strings.Join(a.missingPresets(m), m.BrowseListSeparator())
		}), func(names string) {
			if names == "" {
				return
			}
			settingsSection("", "", func() {
				settingRowWith(m.ShelfRestore(), "", settingOpts{tip: staticTip("shelf-restore", m.ShelfRestoreHint(names))}, func() {
					settingsQuietButton(m.ShelfRestoreAction()).Key("shelf-restore").Disabled(live(a.shelfManageOff)).OnClick(act(a.restorePresetShelves))
				})
			})
		})
	})
}

// problem describes a failed read of the shelves.
func (m *categoryManager) problem(msgs locales.Messages) string {
	if m.state.err == nil || m.state.loading {
		return ""
	}
	return m.state.err(msgs)
}

func (a *app) shelfRows(smart bool) {
	keys := live(func() []shelfKey {
		var out []shelfKey
		for _, b := range a.shelfGroup(smart) {
			out = append(out, b.key)
		}
		return out
	})
	ui.For(keys, func(k shelfKey) shelfKey { return k }, a.manageShelfRow)
}

// shelfRowLook is what an unopened row shows.
type shelfRowLook struct {
	name, icon, note string
	system           bool
}

func (a *app) manageShelfRow(key shelfKey) {
	m := locales.In(ui.Current().Locale())
	s := &a.shelfManage
	tile := settingsTile().Key(key)
	// The row clips what its growing height has yet to reveal.
	tile.Style(style.Overflow(style.Clip), style.Dynamic(func() style.Attr {
		if live(func() bool { return s.slide })() {
			return ui.Animate(&shelfRowMove)
		}
		return ui.Animate(&shelfRowGrow)
	}))
	hovered := ui.NewSignal(false)
	tile.OnHover(hovered.Set)
	reveal := func() bool { return hovered.Get() || tile.FocusWithin() }
	mode := live(func() shelfRowMode {
		if s.open != key {
			return shelfRowPlain
		}
		return s.mode
	})
	tile.Style(style.ZIndex(func() int { return b2i(live(func() bool { return s.moved == key })()) }), style.Background(func() style.Color {
		tk := kitTokens()
		if mode() == shelfRowPlain && reveal() { // An open row stands on its own.
			return tk.Surface.Mix(tk.Ink, 0.04)
		}
		return tk.Surface
	}))
	tile.Children(func() {
		ui.DynamicOn(mode, func(mode shelfRowMode) {
			switch mode {
			case shelfRowEdit:
				a.shelfEditForm(key)
				ui.Show(live(func() bool {
					return s.checkRename && a.sameShelfName(s.draft.name, key)
				}), func() { settingsBare(func() { settingsProblem(m.ShelfErrorNameTaken(), nil) }) })
			case shelfRowDelete:
				a.shelfDeleteRow(key)
			default:
				a.shelfPlainRow(key, reveal)
			}
			if mode != shelfRowPlain {
				ui.DynamicOn(live(func() string {
					if s.problem == nil || s.at != key {
						return ""
					}
					return s.problem(m)
				}), func(text string) {
					if text != "" {
						settingsBare(func() { settingsProblem(text, nil) })
					}
				})
			}
		})
	})
}

func (a *app) shelfPlainRow(key shelfKey, reveal func() bool) {
	m := locales.In(ui.Current().Locale())
	s := &a.shelfManage
	look := live(func() shelfRowLook {
		b, _ := a.bookshelf(key)
		l := shelfRowLook{name: b.label(m), icon: b.icon, system: b.system}
		if f := key.kind.markFeature(); f == "" || a.shelfMarksLoaded(f) {
			l.note = m.SettingsCategoryCount(len(a.shelfCards(key)))
		}
		if key.kind == shelfCategory && !a.shelfDraftOf(b).check {
			l.note += m.SettingsNoUpdateSuffix()
		}
		return l
	})
	place := live(func() [2]bool {
		group := a.shelfGroup(key.kind == shelfSmart)
		i := slices.IndexFunc(group, func(b bookshelf) bool { return b.key == key })
		return [2]bool{i <= 0, i == len(group)-1}
	})
	ui.DynamicOn(look, func(l shelfRowLook) {
		tk := kitTokens()
		ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Icon(shelfSVG(l.icon, false)).Style(style.Width(18), style.Height(18), style.NoShrink(true))
			rowText(l.name, l.note, mutedTextColor(tk))
			// Hidden with opacity, so Tab still reaches the buttons and reveals them.
			ui.Row().Style(style.Gap(2), style.NoShrink(true), style.Opacity(func() float32 { return float32(b2i(reveal())) }), ui.Animate(&popPeekTransition)).Children(func() {
				tool := func(name, label string, icon *ui.SVG, off func() bool, do func()) ui.Element {
					return kitIconButton(label, icon, kitButtonOpts{Variant: btnGhost, Size: sizeSM, DisabledFn: off}).Key(name).OnClick(act(do))
				}
				tool("up", m.SettingsMoveCategoryUp(l.name), iconUp, func() bool { return place()[0] }, func() { a.moveShelf(key, -1) })
				tool("down", m.SettingsMoveCategoryDown(l.name), iconDown, func() bool { return place()[1] }, func() { a.moveShelf(key, 1) })
				edit := tool("edit", m.ShelfEdit(l.name), iconPencil, nil, func() {
					b, ok := a.bookshelf(key)
					switch {
					case ok && key.kind == shelfSmart && !b.system:
						a.editSmartShelf(b)
					case ok:
						a.editShelf(b) // The conditions of a system shelf are fixed.
					}
				})
				if s.focus == key {
					edit.AutoFocus()
				}
				if !l.system {
					tool("delete", m.SettingsDeleteCategory(l.name), iconTrash, nil, func() {
						if !a.shelfManageOff() {
							s.show(key, shelfRowDelete)
						}
					})
				}
			})
		})
	})
}

func (a *app) shelfDeleteRow(key shelfKey) {
	m := locales.In(ui.Current().Locale())
	b, _ := a.bookshelf(key)
	hint := m.ShelfDeleteHint()
	switch key.kind {
	case shelfSmart:
		hint = m.ShelfDeleteSmartHint()
	case shelfDiscarded:
		hint = m.ShelfDeleteDiscardedHint()
	}
	tk := kitTokens()
	ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
		rowText(m.SettingsCategoryDeletePrompt(b.label(m)), hint, mutedTextColor(tk))
		settingsQuietButton(m.CommonCancel()).Key("shelf-delete-cancel").OnClick(act(a.shelfManage.close)).AutoFocus()
		onConfirmClick(kitButton(m.SettingsActionDelete(), kitButtonOpts{Variant: btnDanger, Size: sizeSM, DisabledFn: live(a.shelfManageOff)}).
			Key("shelf-delete-confirm"), act(a.deleteShelf))
	})
}

func (a *app) shelfEditForm(key shelfKey) {
	m := locales.In(ui.Current().Locale())
	s := &a.shelfManage
	saving := live(a.shelfManageBusy) // Changes made now would not be in the save, which closes the row.
	form := ui.Column().Style(style.Gap(14), style.Padding(6, 0))
	if s.reveal {
		s.reveal = false
		form.ScrollIntoView(ui.ScrollIntoViewOptions{})
	}
	form.Children(func() {
		_, in := kitTextInput(&s.draft.name, kitInputOpts{Size: sizeSM, Label: m.ShelfName(), DisabledFn: saving})
		in.OnSubmit(act(a.saveShelfEdit)).AutoFocus()
		shelfIconPicker(m, &s.draft.icon, saving, nil)
		ui.Column().Style(style.Margin(0, -rowPadX)).Children(func() {
			check := func(name, label string, on *bool) {
				checkRow(name, label, "", live(func() bool { return *on }), saving, func() { *on = !*on }, nil)
			}
			if key.kind == shelfCategory {
				check("shelf-check", m.ShelfOptionCheck(), &s.draft.check)
			}
			if key.kind == shelfLater {
				check("shelf-remove", m.ShelfOptionRemove(), &s.draft.remove)
			}
			if key.kind != shelfDiscarded { // It gets no updates.
				check("shelf-remind", m.ShelfOptionRemind(), &s.draft.remind)
			}
			shelfDisplayOptions(m, &s.draft, check)
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			settingsQuietButton(m.CommonCancel()).Key("shelf-edit-cancel").OnClick(act(s.close))
			settingsSolidButtonLive("shelf-edit-save", func() string { return m.SettingsActionSave() },
				live(func() bool { return a.shelfManageOff() || strings.TrimSpace(s.draft.name) == "" }), a.saveShelfEdit)
		})
	})
}

// shelfDisplayOptions lists the options every shelf has.
func shelfDisplayOptions(m locales.Messages, d *shelfDraft, check func(name, label string, on *bool)) {
	check("shelf-pin", m.ShelfOptionPin(), &d.pin)
	check("shelf-quick", m.ShelfOptionQuick(), &d.quick)
	check("shelf-hide", m.ShelfOptionHide(), &d.hide)
	check("shelf-blur", m.ShelfOptionBlur(), &d.blur)
}

// shelfIconPicker offers the shelf icons. picked, which may be nil, runs after a choice.
func shelfIconPicker(m locales.Messages, icon *string, off func() bool, picked func()) {
	tk := kitTokens()
	ui.Row().Role(ui.RoleRadioGroup).Label(m.ShelfIcon()).FocusGroup(ui.Horizontal|ui.Vertical).Style(style.Wrap(true), style.Gap(shelfIconGap)).Children(func() {
		for _, name := range shelfIconNames {
			on := live(func() bool { return *icon == name })
			label := m.ShelfIconName(strings.ReplaceAll(name, "-", "")) // Message cases are single words.
			hovered := ui.NewSignal(false)
			b := ui.ButtonBase().Key("shelf-icon-"+name).Role(ui.RoleRadio).Label(label).Checked(on).Style(
				style.Width(shelfIconCell), style.Height(shelfIconCell), style.Radius(shelfIconCell/2), style.Align(style.Center), style.Justify(style.Center),
				style.TextColor(tk.InkSecondary), style.Hover(style.Background(tk.SurfaceHover)),
				style.When(on, style.Background(tk.Accent), style.TextColor(tk.InkOnAccent)), ui.Animate(&kitColorTransition))
			if tk.HighContrast {
				// Reserve a 1 DIP border in idle state so hover/selected border swaps do not shift neighboring icons.
				b.Style(style.BorderWidth(1), style.BorderColor(style.Transparent),
					style.Hover(style.BorderColor(tk.Border)),
					style.When(on, style.BorderColor(tk.Border)))
			}
			// Keep pointer hover tooltips while suppressing keyboard-focus tooltips that obscure neighbors.
			b.Tooltip(func() string {
				if hovered.Get() && !b.FocusVisible() {
					return label
				}
				return ""
			})
			b.OnHover(hovered.Set)
			b.Disabled(off).OnClick(act(func() {
				*icon = name
				if picked != nil {
					picked()
				}
			}))
			b.Children(func() { ui.Icon(shelfSVG(name, false)).Style(style.Width(18), style.Height(18)) })
		}
	})
}

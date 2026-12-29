package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Several page bookmarks can be picked to remove or export them together. The bar at the bottom leads through it: what it
// shows is the stage of the bookmarkPick.

const (
	pickChoosing   uint8 = iota
	pickLoading          // The rest of the list is being fetched, to be picked.
	pickConfirming       // Removal was asked for.
	pickRemoving
	pickRemoved // Some could not be removed. Those are still picked.
	pickFolder  // The system asks where to export to.
	pickExporting
	pickExported // As far as possible, see out.
)

const bookmarkBarW = 620

type bookmarkPick struct {
	stage        uint8
	on           map[bookmarkmedia.Key]bool
	anchor       bookmarkmedia.Key // Where a range picked with Shift starts.
	rest         string            // The group to pick once it is loaded; empty for all.
	roll         digitRoll
	run          int // Counts the actions, as a result can follow another without a frame between them.
	total        int // Pages the running or last action is about.
	done         int // Those it is through with.
	dir          string
	stop         context.CancelFunc
	out          bookmarkExportResult
	focusRemove  bool
	focusBack    bool
	restoreFocus bool
	retryBtn     ui.Element
}

// busy reports whether the picked pages must stay as they are.
func (p *bookmarkPick) busy() bool {
	return p.stage == pickRemoving || p.stage == pickFolder || p.stage == pickExporting
}

func (a *app) togglePickingBookmarks(h *history) {
	switch p := h.marks.pick; {
	case p == nil:
		h.marks.focusPickBtn = false
		h.marks.pick = &bookmarkPick{on: map[bookmarkmedia.Key]bool{}}
	case !p.busy():
		h.marks.pick = nil
	}
}

// bookmarkPickBack is one step back: out of the question, or of picking.
func (a *app) bookmarkPickBack(h *history) {
	a.bookmarkPickBackStep(h, true)
}

func (a *app) bookmarkPickBackStep(h *history, restoreFocus bool) {
	if p := h.marks.pick; p.stage == pickConfirming || p.stage == pickLoading {
		if restoreFocus && p.stage == pickConfirming {
			p.focusRemove = true
		}
		p.stage = pickChoosing
		return
	}
	a.togglePickingBookmarks(h)
	if restoreFocus && h.marks.pick == nil && h.marks.pickBtn.Valid() {
		h.marks.focusPickBtn = true
	}
}

// shownBookmarks are the bookmarks of the page in the order they show. Hidden works are not among them.
func (a *app) shownBookmarks(h *history) []BookmarkGalleryItem {
	var out []BookmarkGalleryItem
	for _, g := range a.buildBookmarkPage(h).groups {
		out = append(out, g.items...)
	}
	return out
}

// pickedBookmarks returns the picked bookmarks that show, and whether nothing is left to pick.
func (a *app) pickedBookmarks(h *history) (out []BookmarkGalleryItem, all bool) {
	shown := a.shownBookmarks(h)
	for _, it := range shown {
		if h.marks.pick.on[it.Key] {
			out = append(out, it)
		}
	}
	return out, len(out) > 0 && len(out) == len(shown) && !a.bookmarkGallery.hasMore
}

func (a *app) pickBookmark(h *history, key bookmarkmedia.Key, shift bool) {
	p := h.marks.pick
	if p.busy() || p.stage == pickLoading {
		return
	}
	p.stage = pickChoosing
	shown := a.shownBookmarks(h)
	at := func(k bookmarkmedia.Key) int {
		return slices.IndexFunc(shown, func(it BookmarkGalleryItem) bool { return it.Key == k })
	}
	if from, to := at(p.anchor), at(key); shift && from >= 0 && to >= 0 {
		for _, it := range shown[min(from, to) : max(from, to)+1] {
			p.on[it.Key] = true
		}
	} else {
		p.on[key] = !p.on[key]
	}
	p.anchor = key
}

func allPicked(p *bookmarkPick, items []BookmarkGalleryItem) bool {
	return len(items) > 0 && !slices.ContainsFunc(items, func(it BookmarkGalleryItem) bool { return !p.on[it.Key] })
}

// pickBookmarks picks a group, or all with an empty name, or none of them if they already are. What has not been loaded
// yet is fetched first.
func (a *app) pickBookmarks(h *history, group string) {
	p := h.marks.pick
	if p.busy() || p.stage == pickLoading {
		return
	}
	p.stage = pickChoosing
	items, open, ok := a.bookmarksIn(h, group)
	switch {
	case !ok:
	case !open && allPicked(p, items):
		for _, it := range items {
			delete(p.on, it.Key)
		}
	default:
		p.stage, p.rest = pickLoading, group
		if open {
			a.retryBookmarkPage() // If the last attempt to load more failed.
		}
		a.pickLoadedBookmarks(h)
	}
}

func (a *app) bookmarksIn(h *history, group string) (items []BookmarkGalleryItem, open, ok bool) {
	if group == "" {
		return a.shownBookmarks(h), a.bookmarkGallery.hasMore, true
	}
	for _, g := range a.buildBookmarkPage(h).groups {
		if g.key == group {
			return g.items, g.open, true
		}
	}
	return nil, false, false
}

// pickLoadedBookmarks goes on with pickLoading: it fetches the next part, or picks the pages if none is missing.
func (a *app) pickLoadedBookmarks(h *history) {
	p, g := h.marks.pick, a.bookmarkGallery
	if p == nil || p.stage != pickLoading || g == nil {
		return
	}
	items, open, ok := a.bookmarksIn(h, p.rest)
	if ok && open && g.next != "" {
		switch g.state {
		case bookmarkGalleryFailed:
			p.stage = pickChoosing
			m := a.messages()
			a.fail(m.GalleryLoadFailed(errorDetail(m, g.err)))
		case bookmarkGalleryReady:
			if !g.stale { // Otherwise the page is about to reload the list.
				a.loadBookmarkGallery(g.filter, true)
			}
		}
		return
	}
	for _, it := range items {
		p.on[it.Key] = true
	}
	p.stage = pickChoosing
}

func (a *app) removePickedBookmarks(h *history) {
	p := h.marks.pick
	items, _ := a.pickedBookmarks(h)
	if p.busy() {
		return
	}
	if len(items) == 0 { // They went away meanwhile.
		p.stage = pickChoosing
		return
	}
	p.run++
	p.stage, p.total = pickRemoving, len(items)
	type chapter struct{ manga, id int }
	at, targets := map[chapter]int{}, []bookmarkRemovalTarget(nil)
	for _, it := range items {
		c := chapter{it.MangaID, it.ChapterID}
		i, ok := at[c]
		if !ok {
			i = len(targets)
			at[c] = i
			targets = append(targets, bookmarkRemovalTarget{MangaID: it.MangaID, ChapterID: it.ChapterID})
		}
		targets[i].Pages = append(targets[i].Pages, it.Page)
	}
	a.removeBookmarkPages(targets, func(res bookmarkRemovalResult) {
		if a.history != h || h.marks.pick != p {
			return
		}
		m := a.messages()
		p.on = map[bookmarkmedia.Key]bool{}
		for _, r := range slices.Concat(res.Failed, res.Busy) {
			for _, page := range targets[at[chapter{r.MangaID, r.ChapterID}]].Pages {
				p.on[bookmarkmedia.Key{MangaID: r.MangaID, ChapterID: r.ChapterID, Page: page}] = true
			}
		}
		if p.done = p.total - len(p.on); len(p.on) == 0 {
			h.marks.pick = nil
			if p.restoreFocus && h.marks.pickBtn.Valid() {
				h.marks.focusPickBtn = true
			}
			a.done(m.GalleryRemovedPages(p.total))
			return
		}
		p.stage = pickRemoved
		if len(res.Failed) > 0 {
			a.fail(pageBookmarkError(m, res.Failed[0].Err))
		} else {
			a.fail(m.DetailBookmarkSyncing())
		}
	})
}

// chooseExportFolder asks for a folder. done gets none if the question was dismissed or could not be asked.
func (a *app) chooseExportFolder(done func(dir string)) {
	dialog, title := a.openDialog(), a.messages().GalleryExportFolder()
	a.later(func() func() {
		dirs, err := dialog(mygo.OpenDialogOptions{Title: title, Directory: true})
		return func() {
			dir := ""
			switch m := a.messages(); {
			case errors.Is(err, errFileDialogBusy):
				a.fail(m.CommonFileDialogBusy())
			case err != nil:
				a.fail(m.SettingsRestoreOpenDialogFailed())
			case len(dirs) > 0:
				dir = dirs[0]
			}
			done(dir)
		}
	})
}

func (a *app) exportPickedBookmarks(h *history) {
	p := h.marks.pick
	if items, _ := a.pickedBookmarks(h); p.busy() || len(items) == 0 {
		return
	}
	p.stage = pickFolder
	a.chooseExportFolder(func(dir string) {
		if a.history != h || h.marks.pick != p {
			return
		}
		if p.stage = pickChoosing; dir != "" {
			a.exportPickedTo(h, dir)
		}
	})
}

func (a *app) exportPickedTo(h *history, dir string) {
	p := h.marks.pick
	items, _ := a.pickedBookmarks(h)
	if p.busy() || len(items) == 0 {
		return
	}
	p.run++
	p.stage, p.dir, p.total, p.done = pickExporting, dir, len(items), 0
	p.stop = a.exportBookmarks(items, dir, func(done int) { p.done = done }, func(res bookmarkExportResult) {
		if a.history != h || h.marks.pick != p {
			return
		}
		p.stage, p.stop, p.out = pickExported, nil, res
		if rest := slices.Concat(res.missed, res.left); len(rest) > 0 {
			p.on = map[bookmarkmedia.Key]bool{}
			for _, k := range rest {
				p.on[k] = true
			}
		}
	})
}

// exportBookmark exports a single page, without picking.
func (a *app) exportBookmark(it BookmarkGalleryItem) {
	a.chooseExportFolder(func(dir string) {
		if dir == "" {
			return
		}
		a.exportBookmarks([]BookmarkGalleryItem{it}, dir, nil, func(res bookmarkExportResult) {
			switch m := a.messages(); {
			case res.dirErr != nil:
				a.toast(ui.Toast{Title: m.GalleryExportFolderFailed(), Type: toastError, Timeout: failLife, Action: m.GalleryExportOtherFolder(), OnAction: func() { a.exportBookmark(it) }})
			case res.files == 0:
				a.fail(m.GalleryNoImage())
			default:
				a.sayAction(m.GalleryExported(res.files), m.SettingsActionOpenFolder(), 0, func() { a.openDirectory(dir, "", storageError) })
			}
		})
	})
}

func (a *app) bookmarkPickButton(h *history) {
	c := ui.Current()
	m := locales.In(c.Locale())
	picking := live(func() bool { return h.marks.pick != nil })
	disabled := live(func() bool {
		if p := h.marks.pick; p != nil {
			return p.busy()
		}
		return len(a.buildBookmarkPage(h).groups) == 0
	})
	b := kitIconButton(m.LibraryMultiSelect(), iconMulti, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Toggle: true, DisabledFn: disabled}).
		Checked(picking).Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true))
	b.Ref(&h.marks.pickBtn)
	ui.Watch(live(func() bool { return h.marks.focusPickBtn && h.marks.pick == nil }), func(want, _ bool) {
		if !want {
			return
		}
		h.marks.focusPickBtn = false
		if !a.bookmarksShown() {
			return
		}
		opts := ui.FocusOptions{PreventScroll: true, FocusVisible: true}
		if b.Valid() && !disabled() {
			b.AutoFocus(opts)
			return
		}
		if h.marks.arrangeBtn.Valid() {
			h.marks.arrangeBtn.AutoFocus(opts)
		} else if h.marks.tabBtn.Valid() {
			h.marks.tabBtn.AutoFocus(opts)
		}
	})
	glassToggle(b, ui.Untrack(c.Theme), picking)
	b.OnClick(act(func() { a.togglePickingBookmarks(h) }))
}

// bookmarkGroupPick is the button of a group's head. It is taller than the head, which must not grow for it.
func (a *app) bookmarkGroupPick(h *history, group, label string) {
	m := locales.In(ui.Current().Locale())
	ui.Show(live(func() bool { return h.marks.pick != nil }), func() {
		picked := func() bool {
			if p := h.marks.pick; p != nil {
				if items, open, _ := a.bookmarksIn(h, group); !open && allPicked(p, items) {
					return true
				}
			}
			return false
		}
		softButtonLive(live(func() string {
			if picked() {
				return m.DetailSelectNone()
			}
			return m.DetailSelectAll()
		})).Label(live(func() string {
			if picked() {
				return m.GallerySelectGroupNone(label)
			}
			return m.GallerySelectGroupAll(label)
		})).Key("pick-"+group).Style(style.Height(28), style.Margin(-6, 0), style.NoShrink(true)).OnClick(act(func() {
			if h.marks.pick != nil {
				a.pickBookmarks(h, group)
			}
		}))
	})
}

type bookmarkBarKey struct {
	p            *bookmarkPick
	stage        uint8
	run          int
	count, total int
	all          bool
	compact      bool
}

func (a *app) bookmarkPickBar(h *history, w float32) {
	c := ui.Current()
	size := c.Size()
	ui.Show(live(func() bool {
		p := h.marks.pick
		return p != nil && h.marks.on && (p.busy() || len(a.buildBookmarkPage(h).groups) > 0)
	}), func() {
		a.raiseFloor(20 + barH)
		width := func() float32 {
			if now := size.Get().Width; now > 0 {
				return now
			}
			return w
		}
		m := locales.In(c.Locale())
		actionLabels := []string{m.GalleryExport(), m.GalleryRemove()}
		var haveCompact bool
		var lastW float32
		var lastCount int
		var lastAll, lastCompact bool
		bar := selectionShell(a.sideRoom, width, bookmarkBarW, m.LibrarySelectionActions(), func(barW func() float32) {
			ui.DynamicOn(live(func() bookmarkBarKey {
				p := h.marks.pick
				if p == nil {
					return bookmarkBarKey{}
				}
				k := bookmarkBarKey{p: p, stage: p.stage, run: p.run, total: p.total}
				if p.stage == pickChoosing || p.stage == pickFolder || p.stage == pickConfirming {
					items, all := a.pickedBookmarks(h)
					k.count, k.all = len(items), all
					if p.stage == pickChoosing || p.stage == pickFolder {
						bw := barW()
						if !haveCompact || bw != lastW || k.count != lastCount || all != lastAll {
							toggle := m.DetailSelectAll()
							if all {
								toggle = m.DetailSelectNone()
							}
							lastCompact = pickBarNeedsCompact(bw, bookmarkBarW, m.GallerySelected(k.count), toggle, actionLabels)
							lastW, lastCount, lastAll, haveCompact = bw, k.count, all, true
						}
						k.compact = lastCompact
					}
				}
				return k
			}), func(k bookmarkBarKey) {
				if k.p != nil {
					a.bookmarkBarStage(h, k)
				}
			})
		})
		tr := &ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: kitEaseOut}, ExitDuration: 140 * time.Millisecond}
		enter := style.Of(style.Opacity(0))
		if !kitPrefs().ReduceMotion {
			tr.Pose = true
			enter = style.Of(enter, style.Y(14))
		}
		bar.Style(style.Enter(enter), style.Exit(enter), ui.Animate(tr))
	})
}

func (a *app) bookmarkBarStage(h *history, k bookmarkBarKey) {
	m, p := locales.In(ui.Current().Locale()), k.p
	// Handlers of a bar on its way out must not reach what came after it.
	do := func(f func()) func() {
		return act(func() {
			if h.marks.pick == p && p.stage == k.stage {
				f()
			}
		})
	}
	note := func(text string, weight int) {
		ui.Text(text).Role(ui.RoleStatus).Style(style.FontSize(fontBody), style.FontWeight(weight), style.SingleLine(true), style.MinWidth(0), style.Shrink(1), style.Margin(0, 6, 0, 12), style.FontFeatures("tnum"))
	}
	button := func(key, label string, variant kitButtonVariant, f func()) ui.Element {
		return kitButton(label, kitButtonOpts{Variant: variant, Size: sizeSM}).Key(key).Style(style.NoShrink(true)).OnClick(do(f))
	}
	exit := func() {
		var btn ui.Element
		btn = selectionExit(m.LibraryExitSelection(), m.LibraryExitSelectionShortcut(), do(func() {
			visible := btn.Valid() && ui.Untrack(btn.FocusVisible)
			a.togglePickingBookmarks(h)
			if visible && h.marks.pick == nil && h.marks.pickBtn.Valid() {
				h.marks.focusPickBtn = true
			}
		}))
	}
	openFolder := func() {
		button("open-folder", m.SettingsActionOpenFolder(), btnSecondary, func() { a.openDirectory(p.dir, "", storageError) })
	}
	switch k.stage {
	case pickChoosing, pickFolder:
		toggle := m.DetailSelectAll()
		if k.all {
			toggle = m.DetailSelectNone()
		}
		status := m.GallerySelected(k.count)
		labels := []string{m.GalleryExport(), m.GalleryRemove()}
		none := k.count == 0 || k.stage == pickFolder
		selectionTools(&p.roll, status, toggle, nil, do(func() { a.pickBookmarks(h, "") }), func() {
			barAction("export", labels[0], iconPush, false, none, k.compact).OnClick(do(func() { a.exportPickedBookmarks(h) }))
			var rm ui.Element
			rm = barAction("remove", labels[1], iconBookmarkOutline, true, none, k.compact).OnClick(do(func() {
				p.focusBack = rm.Valid() && ui.Untrack(rm.FocusVisible)
				p.stage = pickConfirming
			}))
			if k.stage == pickChoosing && p.focusRemove {
				p.focusRemove = false
				rm.AutoFocus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
			}
		})
		exit()
	case pickLoading:
		note(m.GalleryLoadingRest(), 600)
		ui.Spacer()
		exit()
	case pickConfirming:
		note(m.GalleryRemoveNote(), 400)
		ui.Spacer()
		var back ui.Element
		back = button("back", m.SettingsActionBack(), btnGhost, func() {
			a.bookmarkPickBackStep(h, back.Valid() && ui.Untrack(back.FocusVisible))
		})
		if p.focusBack {
			p.focusBack = false
			back.AutoFocus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
		} else {
			back.AutoFocus()
		}
		var confirm ui.Element
		confirm = onConfirmClick(kitButton(m.GalleryRemoveConfirm(k.count), kitButtonOpts{Variant: btnDanger, Size: sizeSM}).Key("confirm").Style(style.NoShrink(true)),
			do(func() {
				p.restoreFocus = confirm.Valid() && ui.Untrack(confirm.FocusVisible)
				a.removePickedBookmarks(h)
			}))
	case pickRemoving:
		note(m.GalleryRemoving(k.total), 600)
	case pickRemoved:
		text := m.GalleryRemovePartly(p.done, p.total-p.done)
		if p.done == 0 {
			text = m.GalleryRemoveNone(p.total)
		}
		note(text, 600)
		ui.Spacer()
		var retry ui.Element
		retry = button("retry", m.CommonRetry(), btnSecondary, func() {
			p.restoreFocus = retry.Valid() && ui.Untrack(retry.FocusVisible)
			a.removePickedBookmarks(h)
		})
		retry.Ref(&p.retryBtn)
		if p.restoreFocus {
			p.restoreFocus = false
			retry.AutoFocus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
		}
		exit()
	case pickExporting:
		// Progress changes too often to roll its digits.
		ui.Text(live(func() string { return m.GalleryExporting(p.done, k.total) })).Role(ui.RoleStatus).
			Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true), style.Margin(0, 6, 0, 12))
		kitProgressBarLive(live(func() float32 { return float32(p.done) / float32(max(k.total, 1)) }), 4)
		button("stop", m.GalleryExportStop(), btnSecondary, func() {
			if p.stop != nil {
				p.stop()
			}
		})
	case pickExported:
		out := p.out
		text := m.GalleryExported(out.files)
		switch {
		case out.dirErr != nil:
			text = m.GalleryExportFolderFailed()
		case out.stopped:
			text = m.GalleryExportStopped(out.files)
		case len(out.missed) > 0 && out.files > 0:
			text = m.GalleryExportPartly(out.files, len(out.missed))
		case len(out.missed) > 0:
			text = m.GalleryExportMissed(len(out.missed))
		}
		note(text, 600)
		ui.Spacer()
		if out.dirErr != nil {
			button("other-folder", m.GalleryExportOtherFolder(), btnSecondary, func() { a.exportPickedBookmarks(h) })
		} else {
			if len(out.missed) > 0 && !out.stopped {
				button("retry", m.CommonRetry(), btnSecondary, func() { a.exportPickedTo(h, p.dir) })
			}
			if out.files > 0 {
				openFolder()
			}
		}
		exit()
	}
}

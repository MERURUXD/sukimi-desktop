package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type workSheetMode uint8

const (
	workSheetSources workSheetMode = iota
	workSheetLink
	workSheetUnlink
	workSheetDissolve
	workSheetChooseRead
	workSheetActivity
)

const (
	workPanelShare float32 = 0.82 // The most of the window's height the source panel takes.
	workPanelInset float32 = 34   // Its padding and border, which its pages do not have for themselves.
)

type workDetail struct {
	ctx    context.Context
	cancel context.CancelFunc

	supported bool
	checked   bool
	loading   bool
	writing   bool
	reading   bool
	query     int
	work      backend.Work
	members   []backend.Manga
	loadErr   error
	actionErr catalogError

	open              bool
	mode              workSheetMode
	search            string
	unlinkID          int
	unlinkPick        int // proposed replacement for the primary after unlinking it
	activitySupported bool
	activity          *workActivity

	// The panel's pages change in place; these keep the way back.
	opener  string          // The control that opened a page from the source list, which takes the focus again on return.
	refocus bool            // Returned to the list, until opener has the focus again.
	fresh   bool            // A page just opened from another: its back button takes the focus once.
	scroll  *ui.ScrollState // The source list's position, kept for the return.

	// Search all sources for entries to link.
	link       *workLinkSearch
	linkAll    bool         // include sources in all languages
	linking    int          // manga ID being linked; zero when idle
	linkAdding bool         // add the candidate to the library before linking it
	linked     map[int]bool // optimistic membership until a server refresh arrives

	// Combined chapter view for works with multiple members.
	view     int             // zero shows all sources; a member manga ID shows its original list
	others   map[int]*detail // other members' details, fetched on demand by loadMembers
	pending  []int           // member manga IDs queued for chapter loading
	expanded map[int]bool    // expanded version rows keyed by chapterLine.key.id
	base     chapterBase     // cached chapter unification, refreshed when the member inputs change
}

func (a *app) initWorkDetail(d *detail) {
	if _, ok := a.conn.(backend.Works); ok {
		ctx, cancel := context.WithCancel(a.sessionCtx)
		d.work = &workDetail{ctx: ctx, cancel: cancel}
		a.refreshWorkDetail(d)
	}
}

func (d *detail) cancelWorkDetail() {
	if d != nil && d.work != nil {
		d.work.cancel()
		for _, md := range d.work.others {
			md.cancelLoad()
		}
	}
}

func workForManga(ctx context.Context, works backend.Works, mangaID int) (backend.Work, error) {
	w, err := works.WorkForManga(ctx, mangaID)
	if errors.Is(err, backend.ErrNotFound) {
		return backend.Work{}, nil
	}
	return w, err
}

func (a *app) refreshWorkDetail(d *detail) {
	w := d.work
	if w == nil || w.ctx.Err() != nil || w.writing || !a.hosts(d) {
		return
	}
	conn := a.conn
	works := conn.(backend.Works)
	w.query++
	query, ctx, mangaID := w.query, w.ctx, d.m.id
	w.loading, w.loadErr = true, nil
	a.later(func() func() {
		supported, err := works.WorksSupported(ctx)
		membershipKnown := err == nil
		var group backend.Work
		var activitySupported bool
		var members []backend.Manga
		if err == nil && supported {
			if activity, ok := conn.(backend.WorkReading); ok {
				activitySupported, _ = activity.WorkReadingSupported(ctx)
			}
			group, err = workForManga(ctx, works, mangaID)
			membershipKnown = err == nil
			if membershipKnown && group.ID != 0 {
				members, err = conn.MangaSummaries(ctx, group.MangaIDs)
			}
		}
		return func() {
			if !a.hosts(d) || query != w.query || w.writing {
				return
			}
			defer a.settleTimelineLookBack()
			defer a.resumeCheck()
			defer a.resumeDetail(d)
			// At a source's last chapter, onward can be waiting for membership. Recheck it after this lookup succeeds or fails.
			if r := a.reader; r != nil && r.home == d && len(r.pages) > 0 {
				defer a.readerSettled()
			}
			w.loading, w.loadErr = false, err
			if !membershipKnown {
				w.supported = w.supported || supported
				// Treat a failed lookup as checked only while group support is unconfirmed; otherwise membership remains unresolved.
				w.checked = !w.supported
				return
			}
			changed := w.work.ID != group.ID || w.work.Revision != group.Revision
			w.checked, w.supported, w.activitySupported = true, supported, activitySupported
			w.work, w.members = group, members
			w.linked = nil // The server's membership now replaces the optimistic overlay.
			a.learnWork(d)
			if a.detail == d && group.ID != 0 && changed {
				a.reloadDetailInfoForWork(d, group.ID)
			}
			if w.view != 0 && !slices.Contains(group.MangaIDs, w.view) {
				w.view = 0
			}
			a.loadMembers(d)
			if w.open && err == nil {
				switch w.mode {
				case workSheetActivity:
					a.showWorkActivity(d)
				case workSheetDissolve, workSheetUnlink:
					if changed {
						w.mode, w.actionErr = workSheetSources, locales.Messages.WorkChanged
					}
				}
			}
		}
	})
}

func (a *app) openWorkSources(d *detail) {
	if d == nil || a.shownDetail() != d || d.work == nil {
		return
	}
	w := d.work
	a.closeWorkLink(d)
	w.open, w.search = true, ""
	w.opener, w.refocus, w.fresh, w.scroll = "", false, false, ui.NewScrollState()
	if !w.loading {
		a.refreshWorkDetail(d)
	}
}

type workWrite func(context.Context, backend.Works) error

func (a *app) writeWork(d *detail, write workWrite) {
	w := d.work
	if a.shownDetail() != d || w == nil || !w.supported || w.writing {
		return
	}
	// A background refresh need not block an action already offered; the server checks the revision the user confirmed.
	w.writing, w.actionErr = true, nil
	// Leaving the detail cancels w.ctx but must not cancel a change the user already confirmed.
	works, ctx := a.conn.(backend.Works), a.sessionCtx
	a.workWrites++
	a.later(func() func() {
		err := write(ctx, works)
		return func() {
			a.workWrites--
			defer a.finishTrackingQuit()
			a.reloadPersonalMembership()
			a.loadLibrary()
			w.writing = false
			if a.detail != d {
				if err != nil {
					m := a.messages()
					a.fail(m.WorkSaveFailed(workWriteError(err)(m)))
				}
				// The write may commit after navigation. Refresh the new detail's own membership rather than applying the old result to it.
				if next := a.detail; next != nil {
					a.refreshWorkDetail(next)
				}
				return
			}
			w.mode = workSheetSources
			if err != nil {
				w.actionErr = func(m locales.Messages) string { return m.WorkSaveFailed(errorDetail(m, err)) }
				if ce, ok := err.(catalogError); ok {
					w.actionErr = ce
				} else if errors.Is(err, backend.ErrRejected) {
					w.actionErr = locales.Messages.WorkChanged
				}
			}
			a.refreshWorkDetail(d)
		}
	})
}

func replaceWorkMembers(ctx context.Context, works backend.Works, w backend.Work, primary int, ids []int) error {
	_, err := works.ReplaceWork(ctx, w.ID, backend.WorkEdit{Revision: w.Revision, PrimaryMangaID: primary, MangaIDs: ids})
	return err
}

func linkWorkMembers(ctx context.Context, works backend.Works, current, candidate, primary int) error {
	_, err := linkWork(ctx, works, current, candidate, primary)
	return err
}

// linked records the post-write revision. Older servers use joined and created to undo the membership change.
type workLinkChange struct {
	joined  int
	linked  backend.Work
	created bool
}

// linkWork leaves existing group mates together, adds a standalone entry to an existing group, or groups two standalone entries.
// Use primary only for creation. Adding to an existing group keeps its primary; joining two existing groups requires merge support.
func linkWork(ctx context.Context, works backend.Works, current, candidate, primary int) (workLinkChange, error) {
	w, err := workForManga(ctx, works, current)
	if err != nil {
		return workLinkChange{}, err
	}
	other, err := workForManga(ctx, works, candidate)
	if err != nil {
		return workLinkChange{}, err
	}
	switch {
	case w.ID != 0 && other.ID != 0:
		if w.ID == other.ID {
			return workLinkChange{}, nil
		}
		if personal, ok := works.(backend.WorkMarks); ok {
			merged, err := personal.MergeWorks(ctx, w, other)
			if !errors.Is(err, backend.ErrNotSupported) {
				return workLinkChange{linked: merged}, err
			}
		}
		return workLinkChange{}, catalogError(locales.Messages.WorkDifferentGroups)
	case w.ID != 0:
		linked, err := works.ReplaceWork(ctx, w.ID, backend.WorkEdit{Revision: w.Revision, PrimaryMangaID: w.PrimaryMangaID, MangaIDs: append(slices.Clone(w.MangaIDs), candidate)})
		return workLinkChange{joined: candidate, linked: linked}, err
	case other.ID != 0:
		linked, err := works.ReplaceWork(ctx, other.ID, backend.WorkEdit{Revision: other.Revision, PrimaryMangaID: other.PrimaryMangaID, MangaIDs: append(slices.Clone(other.MangaIDs), current)})
		return workLinkChange{joined: current, linked: linked}, err
	default:
		ids := []int{current, candidate}
		if primary == candidate {
			ids[0], ids[1] = ids[1], ids[0]
		}
		linked, err := works.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: primary, MangaIDs: ids})
		return workLinkChange{joined: candidate, linked: linked, created: err == nil}, err
	}
}

func (a *app) preferWorkSource(d *detail, id int) {
	w := d.work.work
	if id == w.PrimaryMangaID || !slices.Contains(w.MangaIDs, id) {
		return
	}
	a.writeWork(d, func(ctx context.Context, works backend.Works) error {
		return replaceWorkMembers(ctx, works, w, id, w.MangaIDs)
	})
}

func (a *app) unlinkWorkSource(d *detail, id, primary int) {
	w := d.work.work
	if !slices.Contains(w.MangaIDs, id) {
		return
	}
	remaining := slices.DeleteFunc(slices.Clone(w.MangaIDs), func(member int) bool { return member == id })
	if len(remaining) == 0 {
		d.work.mode = workSheetDissolve
		return
	}
	if w.PrimaryMangaID != id {
		primary = w.PrimaryMangaID
	} else if len(remaining) == 1 {
		primary = remaining[0]
	} else if !slices.Contains(remaining, primary) {
		d.work.mode, d.work.unlinkID, d.work.unlinkPick = workSheetUnlink, id, remaining[0]
		return
	}
	a.writeWork(d, func(ctx context.Context, works backend.Works) error {
		return replaceWorkMembers(ctx, works, w, primary, remaining)
	})
}

func (a *app) dissolveWork(d *detail) {
	w := d.work.work
	if w.ID != 0 {
		a.writeWork(d, func(ctx context.Context, works backend.Works) error {
			return works.DeleteWork(ctx, w.ID, w.Revision)
		})
	}
}

func (a *app) switchWorkSource(d *detail, sum backend.Manga) {
	if a.shownDetail() != d {
		return
	}
	if d.m.id == sum.ID {
		d.work.open = false
		return
	}
	if next := a.openDetail(a.workManga(sum)); next != nil {
		a.persistDetail(d)
		next.from = d.from
	}
}

func (a *app) workManga(sum backend.Manga) *manga {
	if m := a.mangaByID(sum.ID); m != nil {
		return m
	}
	return a.laterRef(libraryManga(sum))
}

func workSourceName(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

// Use server membership even when a summary is missing so the row can still be unlinked.
func workSheetMembers(w *workDetail) []backend.Manga {
	members := make([]backend.Manga, 0, len(w.work.MangaIDs))
	for _, id := range w.work.MangaIDs {
		if i := slices.IndexFunc(w.members, func(sum backend.Manga) bool { return sum.ID == id }); i >= 0 {
			members = append(members, w.members[i])
		} else {
			members = append(members, backend.Manga{ID: id})
		}
	}
	if i := slices.IndexFunc(members, func(m backend.Manga) bool { return m.ID == w.work.PrimaryMangaID }); i > 0 {
		primary := members[i]
		copy(members[1:i+1], members[:i])
		members[0] = primary
	}
	return members
}

func (a *app) workDetailSheet(d *detail) {
	w := d.work
	if w == nil {
		return
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	win := c.Size()
	openDialog(&w.open, func(backdrop, panel ui.Element) {
		backdrop.Key("work-sources")
		sheetEnter(backdrop, panel, sheetDim(t))
		maxH := func() float32 { return win.Get().Height * workPanelShare }
		panelGlass(panel.Style(style.Width(520), style.MaxWidth(style.Percent(92)), style.MaxHeight(maxH), style.Padding(16, 12), style.Radius(sheetR))).Label(m.WorkSources())
		shown, back, moved := w.mode, false, false
		level := func() workSheetMode {
			epoch.Get()
			if w.mode != shown {
				shown, back, moved = w.mode, w.mode == workSheetSources, true
				w.fresh, w.refocus = !back, back
			}
			return shown
		}
		drillBox("work-pages", level, func() bool { return back }, func(layer ui.Element, mode workSheetMode) {
			// A page keeps its own height while the window changes to it, so it is not squeezed on the way.
			layer.Style(style.NoShrink(true), style.MaxHeight(func() float32 { return maxH() - workPanelInset }), style.Gap(12))
			a.workPage(layer, d, mode, moved, m)
		}).Style(style.ClipInset(style.Inset{Left: -12, Right: -12, Top: -4, Bottom: -4}))
	})
}

// workPage fills one page of the source panel. Every page but the source list leads back to it. Escape goes back too,
// except on a page the panel opened on: there it closes, as it does on any popup raised by something else.
func (a *app) workPage(layer ui.Element, d *detail, mode workSheetMode, moved bool, m locales.Messages) {
	w := d.work
	header := sheetHeaderSpec{
		titleFn:    live(func() string { return a.workSheetTitle(d, mode, m) }),
		closeLabel: m.LibraryCloseSheet(),
		onClose:    act(func() { w.open = false }),
		padX:       8,
	}
	if mode != workSheetSources {
		back := act(func() { a.backWorkSheet(d) })
		header.onBack, header.backKey = back, "work-back"
		header.focusBack = w.fresh
		if header.focusBack {
			w.fresh = false
		}
		if moved {
			layer.OverlayShortcut(0, ui.KeyEscape, back)
			layer.OverlayShortcut(0, ui.KeyBack, back)
			layer.OverlayShortcut(backMods, backKey, back)
		}
	}
	sheetHeader(header)
	ui.DynamicOn(live(func() bool { return w.writing }), func(writing bool) {
		if writing {
			spinner().Label(m.CommonLoading())
			return
		}
		switch mode {
		case workSheetLink:
			a.workLinkView(d, m)
		case workSheetUnlink:
			a.workUnlinkView(d, m)
		case workSheetChooseRead:
			a.workPickView(d, m)
		case workSheetDissolve:
			a.workDissolveView(d, m)
		case workSheetActivity:
			a.workActivityView(d, m)
		default:
			a.workSourcesView(d, m)
		}
	})
}

// backWorkSheet returns to the source list. A source search left behind stops.
func (a *app) backWorkSheet(d *detail) {
	switch d.work.mode {
	case workSheetLink, workSheetUnlink:
		a.closeWorkLink(d)
	default:
		d.work.mode = workSheetSources
	}
}

// returnFocus gives b the focus once if it opened the page that was just left.
func (w *workDetail) returnFocus(b ui.Element, key string) {
	if w.refocus && w.opener == key {
		w.refocus = false
		b.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
}

func (a *app) workSheetTitle(d *detail, mode workSheetMode, m locales.Messages) string {
	w := d.work
	switch mode {
	case workSheetLink:
		return m.WorkLinkSource()
	case workSheetUnlink:
		for _, sum := range workSheetMembers(w) {
			if sum.ID == w.unlinkID {
				return m.WorkUnlinkNamed(workSourceName(sum.SourceName, sum.SourceID))
			}
		}
		return m.WorkChoosePrimary()
	case workSheetDissolve:
		return m.WorkDissolve()
	case workSheetChooseRead:
		return m.WorkChooseSource()
	case workSheetActivity:
		return m.WorkActivity()
	}
	return m.WorkSources()
}

func mixHashString(h uint64, s string) uint64 {
	h = mixHashUint64(h, uint64(len(s)))
	for i := 0; i < len(s); i++ {
		h = mixHashUint64(h, uint64(s[i]))
	}
	return h
}

func (a *app) workSourcesView(d *detail, m locales.Messages) {
	w := d.work
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	type workSourcesKey struct {
		locale            string
		title             string
		actionProblem     string
		loadingUnchecked  bool
		loadProblem       string
		supported         bool
		workID            int64
		primaryID         int
		currentID         int
		activitySupported bool
		linking           int
		listHash          uint64
	}
	ui.DynamicOn(live(func() workSourcesKey {
		loc := c.Locale()
		msg := locales.In(loc)
		k := workSourcesKey{
			locale:            loc,
			title:             d.m.title,
			loadingUnchecked:  w.loading && !w.checked,
			supported:         w.supported,
			workID:            w.work.ID,
			primaryID:         w.work.PrimaryMangaID,
			currentID:         d.m.id,
			activitySupported: w.activitySupported,
			linking:           w.linking,
		}
		if w.actionErr != nil {
			k.actionProblem = w.actionErr(msg)
		}
		if w.loadErr != nil {
			k.loadProblem = errorDetail(msg, w.loadErr)
		}
		if k.loadingUnchecked || k.loadProblem != "" || !k.supported {
			return k
		}
		var h uint64 = 14695981039346656037
		members := workSheetMembers(w)
		h = mixHashUint64(h, uint64(len(members)))
		hashSummary := func(sum backend.Manga) {
			h = mixHashUint64(h, uint64(sum.ID))
			h = mixHashString(h, sum.Title)
			h = mixHashString(h, sum.SourceID)
			h = mixHashString(h, sum.SourceName)
			h = mixHashUint64(h, uint64(sum.Chapters))
			h = mixHashUint64(h, uint64(sum.Unread))
			h = mixHashString(h, sum.Cover)
			h = mixHashString(h, sum.CoverVersion)
			if sum.Title != "" {
				h = mixHashString(h, a.workSourceMeta(d, sum.ID, msg))
			}
		}
		if len(members) == 0 {
			hashSummary(a.workCurrentSummary(d))
		}
		for _, sum := range members {
			hashSummary(sum)
		}
		if len(members) <= 1 {
			cands := a.workSameTitleCandidates(d)
			h = mixHashUint64(h, uint64(len(cands)))
			for _, cand := range cands {
				h = mixHashUint64(h, uint64(cand.id))
				h = mixHashString(h, cand.title)
				h = mixHashString(h, cand.source)
				h = mixHashString(h, cand.sourceName)
				h = mixHashUint64(h, uint64(cand.total))
			}
		}
		k.listHash = h
		return k
	}), func(k workSourcesKey) {
		msg := locales.In(k.locale)
		if w.actionErr != nil {
			problemLine(w.actionErr(msg), nil)
		}
		switch {
		case w.loading && !w.checked:
			spinner().Label(msg.CommonLoading())
		case w.loadErr != nil:
			problemLine(msg.WorkLoadFailed(errorDetail(msg, w.loadErr)), act(func() { a.refreshWorkDetail(d) }))
		case !w.supported:
			panelEmpty(msg.WorkUnavailable(), "")
		default:
			members := workSheetMembers(w)
			multi := len(members) > 1
			if multi {
				ui.Text(msg.WorkSourcesCount(len(members))).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.Margin(-6, 8, 0, 8))
			}
			workList(w.scroll, func() {
				if len(members) == 0 {
					a.workSourceRow(d, a.workCurrentSummary(d), msg)
				}
				for _, sum := range members {
					a.workSourceRow(d, sum, msg)
				}
				if !multi {
					if candidates := a.workSameTitleCandidates(d); len(candidates) > 0 {
						workLinkLabel(msg.WorkMaybeSame())
						for _, cand := range candidates {
							a.workCandidateRow(d, cand, msg)
						}
					}
				}
			})
			link := func() { w.opener = "add"; a.startWorkLink(d) }
			if multi {
				w.returnFocus(workAddRow(msg.WorkLinkMore(), act(link)), "add")
			} else {
				w.returnFocus(workAddRow(msg.WorkSearchOtherSources(), act(link)), "add")
				ui.Text(msg.WorkLinkHint()).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(panelMuted()), style.Margin(0, 8))
			}
			// A group with one member can still be dissolved.
			if w.work.ID != 0 {
				ui.Box().Style(style.Height(1), style.Background(kitTokens().Border), style.Margin(0, 8))
				ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
					if w.activitySupported {
						b := kitButton(msg.WorkActivity(), kitButtonOpts{Variant: btnLink, Icon: iconHistory})
						b.OnClick(act(func() { w.opener = "activity"; a.showWorkActivity(d) }))
						w.returnFocus(b, "activity")
					}
					ui.Spacer()
					w.returnFocus(workDangerLink(msg.WorkDissolve(), errText(t), func() { w.opener, w.mode = "dissolve", workSheetDissolve }), "dissolve")
				})
			}
		}
	})
}

// workCurrentSummary represents the current entry before it belongs to a group, using the same fields as server members.
func (a *app) workCurrentSummary(d *detail) backend.Manga {
	return backend.Manga{
		ID: d.m.id, Title: d.m.title, SourceID: cmp.Or(d.sourceID, d.m.source), SourceName: cmp.Or(d.source, d.m.sourceName),
		Chapters: len(d.chapters), Unread: d.m.unread,
	}
}

// Use the standard link-button dimensions with the destructive text color.
func workDangerLink(label string, fg style.Color, do func()) ui.Element {
	tk := kitTokens()
	b := ui.ButtonBase().Label(label).Style(style.Height(28), style.Padding(0, 8), style.Radius(14),
		style.Align(style.Center), style.NoShrink(true), ui.Animate(&kitColorTransition))
	stateFill(b, style.Transparent, tk.DangerWash, tk.DangerWash.Mix(tk.Danger, 0.14))
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
	b.OnClick(act(do))
	return b
}

// workList scrolls a page's rows. st keeps the position across pages; nil starts at the top.
func workList(st *ui.ScrollState, rows func()) {
	if st == nil {
		st = ui.NewScrollState()
	}
	// Out to the panel's edges on both sides, so the lines above and below the rows run its full width.
	scrollEdgeAt(ui.ScrollView().Style(style.Shrink(1), style.MaxHeight(400), style.Margin(0, -12), style.Padding(0, 12)), st).Children(func() {
		ui.Column().Style(style.Gap(4), style.Padding(0, 4)).Children(rows)
	})
}

// workSourceMeta shows progress for this source and, when reliable, its gap from the combined chapter sequence.
// Do not fetch chapters for this row. Leave it blank if this member's chapters are unavailable.
// Omit the gap if the combined result is partial, this member's coverage is uncertain, or the member is outside the main sequence.
func (a *app) workSourceMeta(d *detail, id int, m locales.Messages) string {
	md := d.member(id)
	if md == nil || md.loading || len(md.chapters) == 0 {
		return ""
	}
	// Use cached headings from the combined result for multiple sources or from the member's own chapters for a single source.
	// The headings do not depend on which source's list is currently shown.
	w := d.work
	var heads map[int]workch.Heading
	if w.multi() {
		d.unify()
		heads = w.base.heads
	} else {
		md.base.update([]*detail{md}, 0, nil, false)
		heads = md.base.heads
	}
	var parts []string
	if i := lastReadIn(md.chapters); i >= 0 {
		ch := md.chapters[i]
		parts = append(parts, m.WorkSourceReadTo(chapterTitle(m, heads[ch.id], ch.name)))
	} else {
		parts = append(parts, m.WorkSourceNotStarted())
	}
	if u := w.base.unified; w.multi() && !u.Partial {
		if c := u.CoverageOf(id); c.In && !c.Unsure && c.Missing() > 0 {
			lacks := m.WorkSourceLacks(c.Missing())
			if c.Scheme == workch.Volumes {
				lacks = m.WorkSourceLacksVolumes(c.Missing())
			}
			parts = append(parts, lacks)
		}
	}
	return strings.Join(parts, " · ")
}

// lastReadIn returns the index with the latest positive reading timestamp, or the last read or partially read entry in list order.
// A bulk mark-as-read action may leave no timestamp. Return -1 if there is no reading state.
func lastReadIn(chs []chapter) int {
	recent, marked := -1, -1
	for i, c := range chs {
		if c.lastReadAt > 0 && (recent < 0 || c.lastReadAt > chs[recent].lastReadAt) {
			recent = i
		}
		if c.read || c.lastPage > 0 {
			marked = i
		}
	}
	if recent >= 0 {
		return recent
	}
	return marked
}

// A source row keeps its progress and chapter coverage alongside the summary;
// less common operations live in the overflow menu.
func (a *app) workSourceRow(d *detail, sum backend.Manga, m locales.Messages) {
	w := d.work
	tk := kitTokens()
	missing := sum.Title == ""
	current := sum.ID == d.m.id
	grouped := w.work.ID != 0
	title := workMemberTitle(sum, m)
	source := workSourceName(sum.SourceName, sum.SourceID)
	info, meta := source, ""
	if !missing {
		if sum.Chapters > 0 {
			info = joinNonEmpty(" · ", info, m.LibraryChapterCount(sum.Chapters))
		}
		if sum.Unread > 0 {
			info = joinNonEmpty(" · ", info, m.BrowseUnreadCount(sum.Unread))
		}
		meta = a.workSourceMeta(d, sum.ID, m)
	}
	row := ui.Row().Key(sum.ID).Style(style.Gap(12), style.Align(style.Center), style.Padding(8, rowPadX), style.Radius(rowR))
	if current {
		row.Style(style.Background(tk.SurfaceSubtle))
	}
	row.Children(func() {
		var mg *manga
		switch {
		case current:
			mg = d.m // Reuse the current detail's manga so rebuilding from the summary does not discard its cover.
		case !missing:
			mg = a.workManga(sum)
		}
		a.workMiniCover(mg, 36, 48)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.Text(title).TooltipTruncated().Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
				if grouped && sum.ID == w.work.PrimaryMangaID {
					kitBadge(m.WorkPrimaryTag(), toneAccent)
				}
				if current {
					kitBadge(m.WorkCurrent(), toneNeutral)
				}
			})
			if info != "" {
				ui.Text(info).TooltipTruncated().Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true), style.MinWidth(0))
			}
			if meta != "" {
				ui.Text(meta).TooltipTruncated().Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true), style.MinWidth(0))
			}
		})
		if !grouped {
			return
		}
		if !missing {
			if current {
				kitButton(m.WorkRead(), kitButtonOpts{Variant: btnPrimary, Size: sizeSM}).Label(m.WorkReadThisSource()).
					OnClick(act(func() { a.readWorkSource(d, sum) }))
			} else {
				kitButton(m.WorkSwitch(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM}).
					OnClick(act(func() { a.switchWorkSource(d, sum) }))
			}
		}
		name := joinNonEmpty(" · ", title, source)
		more := kitIconButton(m.WorkSourceActions(name), iconMore, kitButtonOpts{Variant: btnGhost, Size: sizeSM})
		more.OnClick(act(func() {
			var items []menuItem
			if !missing && sum.ID != w.work.PrimaryMangaID {
				items = append(items, menuItem{label: m.WorkMakePrimary(), icon: iconPin, do: func() { a.preferWorkSource(d, sum.ID) }})
			}
			if !missing {
				items = append(items, menuItem{label: m.WorkReadThisSource(), icon: iconPlay, do: func() { a.readWorkSource(d, sum) }})
			}
			items = append(items, menuItem{label: m.WorkUnlinkSource(), icon: iconLink, danger: true, do: func() {
				w.opener = "more-" + strconv.Itoa(sum.ID)
				a.unlinkWorkSource(d, sum.ID, 0)
			}})
			a.openMenuBelow(more, "work-source-"+strconv.Itoa(sum.ID), m.WorkSourceActions(name), items)
		}))
		w.returnFocus(more, "more-"+strconv.Itoa(sum.ID))
	})
}

// Render a library candidate whose title matched after traditional/simplified normalization.
func (a *app) workCandidateRow(d *detail, cand *manga, m locales.Messages) {
	w := d.work
	source := workSourceName(cand.sourceName, cand.source)
	info := source
	if cand.total > 0 {
		info = joinNonEmpty(" · ", info, m.LibraryChapterCount(cand.total))
	}
	ui.Row().Key("cand-"+strconv.Itoa(cand.id)).Style(style.Gap(12), style.Align(style.Center), style.Padding(6, rowPadX), style.Radius(rowR)).Children(func() {
		a.workMiniCover(cand, 36, 48)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.Text(cand.title).TooltipTruncated().Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
				if plainTitleKey(cand.title) != plainTitleKey(d.m.title) {
					kitBadge(m.WorkVariantTitle(), toneNeutral)
				}
			})
			ui.Text(info).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true), style.MinWidth(0))
		})
		if w.linking == cand.id {
			spinner().Label(m.WorkLinking()).Style(style.Width(14), style.Height(14))
			return
		}
		kitButton(m.WorkLink(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Disabled: w.linking != 0}).
			Label(m.WorkLinkNamed(joinNonEmpty(" · ", cand.title, source))).
			OnClick(act(func() { a.linkWorkCandidate(d, cand, true) }))
	})
}

func workAddRow(title string, click func()) ui.Element {
	tk := kitTokens()
	row := ui.ButtonBase().Key("work-add").Label(title).Style(
		style.Gap(12), style.Align(style.Center), style.Padding(10, rowPadX), style.Radius(rowR), style.Margin(0, 4),
	)
	stateFill(row, style.Transparent, tk.SurfaceSubtle, tk.SurfaceSelected)
	hov := ui.NewSignal(false)
	row.OnHover(hov.Set)
	row.Children(func() {
		ui.Box().Style(style.Width(36), style.Height(36), style.Radius(18), style.Align(style.Center), style.Justify(style.Center), style.Background(tk.SurfaceSubtle), style.NoShrink(true)).Children(func() {
			animIcon(iconSearch, 16, iconAnimOpts{Hovered: hov.Get})
		})
		ui.Text(title).Style(style.Grow(1), style.MinWidth(0), style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
		animIcon(iconChevron, 14, iconAnimOpts{Hovered: hov.Get, Opacity: 0.5})
	}).OnClick(click)
	return row
}

func workMemberTitle(sum backend.Manga, m locales.Messages) string {
	if sum.Title != "" {
		return sum.Title
	}
	return m.WorkMissingSource(strconv.Itoa(sum.ID))
}

func workSourceButton(key int, title, info string, disabled bool, click func()) {
	tk := kitTokens()
	label := joinNonEmpty(" · ", title, info)
	row := ui.ButtonBase().Key(key).Label(label).Disabled(disabled).DimDisabled(false).Style(
		style.Align(style.Stretch), style.Direction(style.Vertical), style.Gap(2), style.Padding(8), style.Radius(rowR), style.Width(style.Fill),
	)
	stateFill(row, style.Transparent, tk.SurfaceSubtle, tk.SurfaceSelected)
	// Keep source information (including primary/current labels) on a separate line from the title.
	row.Children(func() {
		ui.Text(title).TooltipTruncated().Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0))
		if info != "" {
			ui.Text(info).TooltipTruncated().Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true), style.MinWidth(0))
		}
	}).OnClick(click)
}

// On confirmation, dissolve the group without deleting its source entries.
func (a *app) workDissolveView(d *detail, m locales.Messages) {
	ui.Text(m.WorkDissolveHint()).Style(style.Margin(0, 8), style.FontSize(fontBody))
	ui.Row().Style(style.Justify(style.End)).Children(func() {
		onConfirmClick(kitButton(m.WorkDissolve(), kitButtonOpts{Variant: btnDanger, Size: sizeMD}), act(func() { a.dissolveWork(d) }))
	})
}

// workUnlinkView asks for a replacement primary before unlinking the current primary source.
func (a *app) workUnlinkView(d *detail, m locales.Messages) {
	w := d.work
	name := ""
	for _, sum := range workSheetMembers(w) {
		if sum.ID == w.unlinkID {
			name = workSourceName(sum.SourceName, sum.SourceID)
		}
	}
	ui.Text(m.WorkUnlinkPrimaryHint()).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.Margin(-6, 8, 0, 8))
	ui.RadioGroup(func() {
		for _, sum := range workSheetMembers(w) {
			if sum.ID == w.unlinkID {
				continue
			}
			kitRadioRow("primary-"+strconv.Itoa(sum.ID), &w.unlinkPick, sum.ID, workMemberTitle(sum, m), workSourceName(sum.SourceName, sum.SourceID), false)
		}
	}).Style(style.Gap(2))
	ui.Text(m.WorkUnlinkKeeps(name)).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(panelMuted()), style.Margin(0, 8))
	ui.Row().Style(style.Justify(style.End)).Children(func() {
		onConfirmClick(kitButton(m.WorkUnlinkSource(), kitButtonOpts{Variant: btnDanger, Size: sizeMD}),
			act(func() { a.unlinkWorkSource(d, w.unlinkID, w.unlinkPick) }))
	})
}

func (a *app) workPickView(d *detail, m locales.Messages) {
	w := d.work
	c := ui.Current()
	ui.Text(m.WorkLastReadUnavailable()).Style(style.FontSize(fontBody), style.Margin(0, 8))
	type workPickErrKey struct {
		locale  string
		problem string
	}
	ui.DynamicOn(live(func() workPickErrKey {
		loc := c.Locale()
		k := workPickErrKey{locale: loc}
		if w.actionErr != nil {
			k.problem = w.actionErr(locales.In(loc))
		}
		return k
	}), func(k workPickErrKey) {
		if k.problem != "" {
			problemLine(k.problem, nil)
		}
	})
	workList(nil, func() {
		type workPickListKey struct {
			locale   string
			listHash uint64
		}
		ui.DynamicOn(live(func() workPickListKey {
			var h uint64 = 14695981039346656037
			members := workSheetMembers(w)
			h = mixHashUint64(h, uint64(len(members)))
			for _, sum := range members {
				h = mixHashUint64(h, uint64(sum.ID))
				h = mixHashString(h, sum.Title)
				h = mixHashString(h, sum.SourceName)
				h = mixHashString(h, sum.SourceID)
			}
			return workPickListKey{locale: c.Locale(), listHash: h}
		}), func(k workPickListKey) {
			msg := locales.In(k.locale)
			for _, sum := range workSheetMembers(w) {
				workSourceButton(sum.ID, workMemberTitle(sum, msg), workSourceName(sum.SourceName, sum.SourceID), sum.Title == "", act(func() {
					a.readWorkSource(d, sum)
				}))
			}
		})
	})
}

type workReadTarget struct {
	manga       backend.Manga
	detail      backend.MangaDetail
	chapterID   int
	chapter     chapter
	sourceID    string
	unavailable bool
	// after is the chapter just finished. For a multi-source resume, resumeWork chooses the next step instead of using this source's chapterID.
	after int
	// begin marks a work with several sources and no reading record: resumeWork may start with a stored version of this chapter from
	// another source, so chapter has not been checked for readability.
	begin bool
}

func (a *app) readWorkSource(d *detail, sum backend.Manga) {
	a.startWorkRead(d, sum.ID, 0, entryHero)
}

func (a *app) startWorkRead(d *detail, mangaID, chapterID int, entry string) {
	w := d.work
	if a.shownDetail() != d || a.screen != screenMain || w == nil || w.work.ID == 0 || w.reading || w.writing {
		return
	}
	w.reading, w.actionErr = true, nil
	request, open, mode := a.readerRequest, w.open, w.mode
	// During target resolution, member loading, and readability checks, discard stale results after a detail, reader request, or source sheet change.
	valid := func() bool {
		return a.shownDetail() == d && a.screen == screenMain && a.readerRequest == request && w.open == open && w.mode == mode
	}
	conn, store, ctx, current := a.conn, a.offStore(), w.ctx, d.m.id
	hasLocal := func(id int) bool { return store != nil && store.Has(id) }
	bookmarkRevision, downloadRevision, progressRevision := a.bookmarkSnapshot(), a.downloadSnapshot(), a.progressSnapshot()
	a.later(func() func() {
		target, err := resolveWorkRead(ctx, conn, current, mangaID, chapterID, hasLocal)
		return func() {
			w.reading = false
			if !valid() {
				return
			}
			m := a.messages()
			switch {
			case errors.Is(err, backend.ErrNotFound):
				a.refreshWorkDetail(d)
				a.fail(m.WorkChanged())
			case target.unavailable || errors.Is(err, backend.ErrUnavailable):
				if w.mode == workSheetChooseRead && w.open {
					w.actionErr = locales.Messages.WorkSelectedReadUnavailable
				} else {
					w.open, w.mode = true, workSheetChooseRead
				}
				a.refreshWorkDetail(d)
			case err != nil:
				a.fail(m.WorkContinueFailed(errorDetail(m, err)))
			case a.progressChanges.mangas[target.manga.ID].revision > progressRevision:
				a.startWorkRead(d, mangaID, chapterID, entry)
			case (target.after != 0 || target.begin) && w.multi():
				// Apply the newly resolved detail before planning; the displayed list may not include newly released chapters.
				if md := d.member(target.manga.ID); md != nil {
					a.applyDetail(md, target.detail, bookmarkRevision, downloadRevision)
				}
				w.reading = true
				var last workch.Ref
				if target.after != 0 {
					last = workch.Ref{Manga: target.manga.ID, Chapter: target.after}
				}
				a.resumeWork(&resume{
					home: d, last: last, begin: workch.Ref{Manga: target.manga.ID, Chapter: target.chapterID}, from: entry,
					done:  func() { w.reading = false },
					open:  func(to step, st readerStart) { a.openWorkStep(d, to, st, entry, valid) },
					valid: valid,
					single: func(done func()) {
						a.checkWorkReadable(d, target.chapter, target.sourceID, valid, done, func() {
							a.openWorkTarget(d, target, entry, bookmarkRevision, downloadRevision)
						})
					},
					unsure: func() { a.say(a.messages().WorkResumeUnsure()) },
				})
			case target.begin:
				a.checkWorkReadable(d, target.chapter, target.sourceID, valid, func() { w.reading = false }, func() {
					a.openWorkTarget(d, target, entry, bookmarkRevision, downloadRevision)
				})
			default:
				a.openWorkTarget(d, target, entry, bookmarkRevision, downloadRevision)
			}
		}
	})
}

// openWorkStep checks the planned chapter before opening it. Offer a source choice if it is unavailable; report check errors instead.
func (a *app) openWorkStep(d *detail, to step, st readerStart, entry string, valid func() bool) {
	// Capture the requested source before the library refresh can replace manga fields in place.
	a.checkWorkReadable(d, to.chapter(), to.d.m.source, valid, func() { d.work.reading = false }, func() {
		a.openReaderAt(to.d, to.d.indexOf(to.id), entry, st)
	})
}

// checkWorkReadable verifies ch is readable before calling open. Offer a source choice if it is unavailable; report check errors instead.
func (a *app) checkWorkReadable(d *detail, ch chapter, sourceID string, valid func() bool, done, open func()) {
	w, conn, store := d.work, a.conn, a.offStore()
	hasLocal := func(id int) bool { return store != nil && store.Has(id) }
	w.reading = true
	a.later(func() func() {
		ok, err := readable(w.ctx, conn, ch, sourceID, hasLocal)
		return func() {
			done()
			if !valid() {
				return
			}
			m := a.messages()
			switch {
			case err != nil:
				a.fail(m.WorkContinueFailed(errorDetail(m, err)))
			case !ok:
				w.open, w.mode = true, workSheetChooseRead
				a.refreshWorkDetail(d)
			default:
				open()
			}
		}
	})
}

// If the resolved chapter belongs to a different member, switch to that member's detail before opening it.
func (a *app) openWorkTarget(d *detail, target workReadTarget, entry string, bookmarkRevision, downloadRevision uint64) {
	m, w := a.messages(), d.work
	next := d
	if target.manga.ID != d.m.id {
		next = a.showDetail(a.workManga(target.manga))
		if next == nil {
			return
		}
		next.from = d.from
		a.persistDetail(d)
	} else if a.libraryWriting {
		a.say(m.DetailLibraryUpdating())
		return
	}
	w.open = false
	a.applyDetail(next, target.detail, bookmarkRevision, downloadRevision)
	a.openChapter(next, next.indexOf(target.chapterID), entry)
}

func resolveWorkRead(ctx context.Context, conn backend.Conn, current, mangaID, chapterID int, hasLocal func(int) bool) (workReadTarget, error) {
	var target workReadTarget
	works := conn.(backend.Works)
	group, err := workForManga(ctx, works, current)
	if err != nil {
		return target, err
	}
	if group.ID == 0 || mangaID != 0 && !slices.Contains(group.MangaIDs, mangaID) {
		return target, backend.ErrNotFound
	}
	var latest backend.WorkChapter
	pinned := mangaID != 0
	if mangaID == 0 {
		latest, err = works.LatestWorkChapter(ctx, group)
		if err != nil {
			return target, err
		}
		mangaID = group.PrimaryMangaID
		if latest.MangaID != 0 {
			mangaID = latest.MangaID
		}
	}
	sums, err := conn.MangaSummaries(ctx, []int{mangaID})
	if err != nil {
		return target, err
	}
	i := slices.IndexFunc(sums, func(m backend.Manga) bool { return m.ID == mangaID })
	if i < 0 {
		return workReadTarget{unavailable: true}, nil
	}
	sum := sums[i]
	data, err := conn.MangaDetail(ctx, mangaID, false)
	if errors.Is(err, backend.ErrUnavailable) || errors.Is(err, backend.ErrNotFound) || errors.Is(err, backend.ErrUpstream) {
		return workReadTarget{unavailable: true}, nil
	}
	if err != nil {
		return target, err
	}
	d := detail{m: &manga{id: mangaID, title: sum.Title}}
	d.fill(data)
	if latest.ChapterID != 0 {
		d.lastRead = latest.ChapterID
	}
	selected := d.indexOf(chapterID)
	if chapterID == 0 {
		selected, _ = d.nextToRead(hasLocal)
	}
	if selected < 0 {
		return workReadTarget{unavailable: true}, nil
	}
	toRead := d.chapters[selected]
	sourceID := data.SourceID
	if sourceID == "" {
		sourceID = sum.SourceID
	}
	// Ask the reader if the last-read chapter is absent, or withdrawn without a download or local copy. The same number in another edition may identify different content.
	last := -1
	if latest.ChapterID != 0 {
		last = d.indexOf(latest.ChapterID)
		if last < 0 || d.chapters[last].missing && !d.chapters[last].downloaded && !hasLocal(latest.ChapterID) {
			return workReadTarget{unavailable: true}, nil
		}
	}
	// After a completed chapter, defer the availability check until the combined route chooses the next chapter; this source can skip one that another source has.
	if chapterID == 0 && latest.ChapterID != 0 && (toRead.id != latest.ChapterID || last >= 0 && d.chapters[last].read) && len(group.MangaIDs) > 1 {
		return workReadTarget{manga: sum, detail: data, chapterID: toRead.id, chapter: toRead, sourceID: sourceID, after: latest.ChapterID}, nil
	}
	// Before anything has been read, any source's version of the first chapter will do. An explicit choice of source stands.
	if !pinned && chapterID == 0 && latest.ChapterID == 0 && !toRead.inProgress() && len(group.MangaIDs) > 1 {
		return workReadTarget{manga: sum, detail: data, chapterID: toRead.id, chapter: toRead, sourceID: sourceID, begin: true}, nil
	}
	if ok, err := readable(ctx, conn, toRead, sourceID, hasLocal); err != nil || !ok {
		return workReadTarget{unavailable: err == nil}, err
	}
	return workReadTarget{manga: sum, detail: data, chapterID: toRead.id}, nil
}

// readable accepts a download or local copy immediately. Otherwise the chapter must not be withdrawn, and any nonempty source ID must be installed. Return lookup failures as errors.
func readable(ctx context.Context, conn backend.Conn, ch chapter, sourceID string, hasLocal func(int) bool) (bool, error) {
	if ch.downloaded || hasLocal(ch.id) {
		return true, nil
	}
	if ch.missing {
		return false, nil
	}
	if sourceID == "" {
		return true, nil
	}
	sources, err := conn.Sources(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(sources, func(src backend.Source) bool { return src.ID == sourceID }), nil
}

type workActivity struct {
	workID     int64
	items      []backend.Read
	cursor     string
	loading    bool
	loaded     bool
	historyErr error
	stats      backend.WorkReadingSummary
	statsErr   error
}

func (a *app) showWorkActivity(d *detail) {
	w := d.work
	if w.work.ID == 0 || !w.activitySupported {
		w.mode = workSheetSources
		return
	}
	w.mode = workSheetActivity
	w.activity = &workActivity{workID: w.work.ID}
	a.loadWorkActivity(d, w.activity)
}

func (a *app) loadWorkActivity(d *detail, activity *workActivity) {
	w := d.work
	reading, ok := a.conn.(backend.WorkReading)
	if !ok || activity.loading {
		return
	}
	activity.loading, activity.historyErr = true, nil
	ctx, workID, cursor := w.ctx, activity.workID, activity.cursor
	loadStats := !activity.loaded || activity.statsErr != nil
	a.later(func() func() {
		page, err := reading.WorkHistory(ctx, workID, backend.ReadsQuery{Cursor: cursor, Limit: 25})
		var stats backend.WorkReadingSummary
		var statsErr error
		if loadStats && !errors.Is(err, backend.ErrNotSupported) {
			stats, statsErr = reading.WorkReadingStats(ctx, workID)
		}
		return func() {
			if a.detail != d || w.activity != activity || w.mode != workSheetActivity {
				return
			}
			activity.loading, activity.historyErr = false, err
			if err == nil {
				activity.items, activity.cursor = append(activity.items, page.Items...), page.Next
				activity.loaded = true
			}
			if loadStats {
				activity.stats, activity.statsErr = stats, statsErr
			}
		}
	})
}

func (a *app) workActivityView(d *detail, m locales.Messages) {
	w := d.work
	c := ui.Current()
	type workActivityKey struct {
		locale         string
		present        bool
		notSupported   bool
		loading        bool
		loaded         bool
		cursor         string
		statsProblem   string
		historyProblem string
		stats          backend.WorkReadingSummary
		itemsHash      uint64
	}
	ui.DynamicOn(live(func() workActivityKey {
		loc := c.Locale()
		msg := locales.In(loc)
		activity := w.activity
		if activity == nil {
			return workActivityKey{locale: loc}
		}
		k := workActivityKey{
			locale:       loc,
			present:      true,
			notSupported: errors.Is(activity.historyErr, backend.ErrNotSupported),
			loading:      activity.loading,
			loaded:       activity.loaded,
			cursor:       activity.cursor,
			stats:        activity.stats,
		}
		if activity.statsErr != nil {
			k.statsProblem = errorDetail(msg, activity.statsErr)
		}
		if activity.historyErr != nil {
			k.historyProblem = errorDetail(msg, activity.historyErr)
		}
		if k.notSupported {
			return k
		}
		var h uint64 = 14695981039346656037
		h = mixHashUint64(h, uint64(len(activity.items)))
		for _, r := range activity.items {
			name := r.Manga.SourceName
			if i := slices.IndexFunc(w.members, func(sum backend.Manga) bool { return sum.ID == r.Manga.ID }); i >= 0 {
				name = w.members[i].SourceName
			}
			info := joinNonEmpty(" · ", r.Manga.Title, workSourceName(name, r.Manga.SourceID), chapterDate(msg, r.Chapter.LastReadAt, a.now))
			h = mixHashUint64(h, uint64(r.Manga.ID))
			h = mixHashUint64(h, uint64(r.Chapter.ID))
			h = mixHashString(h, r.Chapter.Name)
			h = mixHashString(h, info)
		}
		k.itemsHash = h
		return k
	}), func(k workActivityKey) {
		msg := locales.In(k.locale)
		activity := w.activity
		if activity == nil {
			return
		}
		switch {
		case errors.Is(activity.historyErr, backend.ErrNotSupported):
			panelEmpty(msg.WorkActivityUnavailable(), "")
		default:
			if activity.statsErr != nil {
				problemLine(msg.WorkLoadFailed(errorDetail(msg, activity.statsErr)), act(func() { a.showWorkActivity(d) }))
			} else if activity.loaded {
				totals := activity.stats
				metrics := []string{msg.WorkActivityChapters(totals.ChaptersRead)}
				if totals.Sessions > 0 {
					ui.Text(msg.WorkActivityTime(workDuration(totals.Duration))).Style(style.FontSize(fontBody), style.Margin(0, 8))
					metrics = append(metrics, msg.WorkActivitySessions(totals.Sessions))
				}
				if totals.SessionsWithPages > 0 {
					metrics = append(metrics, msg.WorkActivityPages(int(totals.UniquePages)))
				}
				ui.Text(strings.Join(metrics, " · ")).
					Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.Margin(0, 8))
			}
			if len(activity.items) > 0 {
				workList(nil, func() {
					for _, r := range activity.items {
						name := r.Manga.SourceName
						if i := slices.IndexFunc(w.members, func(sum backend.Manga) bool { return sum.ID == r.Manga.ID }); i >= 0 {
							name = w.members[i].SourceName
						}
						info := joinNonEmpty(" · ", r.Manga.Title, workSourceName(name, r.Manga.SourceID), chapterDate(msg, r.Chapter.LastReadAt, a.now))
						workSourceButton(r.Chapter.ID, r.Chapter.Name, info, false, act(func() { a.startWorkRead(d, r.Manga.ID, r.Chapter.ID, entryHero) }))
					}
				})
			}
			switch {
			case activity.loading:
				spinner().Label(msg.CommonLoading())
			case activity.historyErr != nil:
				problemLine(msg.WorkLoadFailed(errorDetail(msg, activity.historyErr)), act(func() { a.loadWorkActivity(d, activity) }))
			case len(activity.items) == 0:
				panelEmpty(msg.WorkNoHistory(), "")
			case activity.cursor != "":
				textButton(msg.WorkMoreHistory(), kitButtonOpts{}).OnClick(act(func() { a.loadWorkActivity(d, activity) }))
			}
		}
	})
}

func workDuration(elapsed time.Duration) string {
	seconds := int64(elapsed / time.Second)
	return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}

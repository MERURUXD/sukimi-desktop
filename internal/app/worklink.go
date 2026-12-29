package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/hanzi"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// workLinkSearch represents one Link Source search. Changing the query or language scope starts a new object; pointer identity rejects stale responses.
type workLinkSearch struct {
	q         string
	spellings []string // Try the original spelling first, then Simplified and Traditional Chinese variants.
	all       bool
	currentID string
	lang      string // Current entry's source language, or empty if unknown.
	srcState  loadState
	hits      []*searchHit // Search the current source last.

	ctx    context.Context
	cancel context.CancelFunc
	slots  chan struct{}
}

// workLinkGroupSize caps results per source; put likely matches in a separate leading group.
const workLinkGroupSize = 5

// workLinkToastLife is the time window for undoing a link.
const workLinkToastLife = 10 * time.Second

func (a *app) startWorkLink(d *detail) {
	w := d.work
	if w == nil {
		return
	}
	w.mode, w.search, w.linkAll, w.actionErr = workSheetLink, d.m.title, false, nil
	a.searchWorkLink(d)
}

func (a *app) closeWorkLink(d *detail) {
	w := d.work
	if w.link != nil {
		w.link.cancel()
		w.link = nil
	}
	w.mode, w.actionErr = workSheetSources, nil
}

func (a *app) searchWorkLink(d *detail) {
	w := d.work
	if a.shownDetail() != d || w == nil {
		return
	}
	var slots chan struct{}
	if prev := w.link; prev != nil {
		// Let old requests hold their slots until they exit so rapid retyping does not multiply requests.
		slots = prev.slots
		prev.cancel()
	}
	w.link = nil
	sess, q := a.conn, strings.TrimSpace(w.search)
	if sess == nil || q == "" {
		return
	}
	if slots == nil {
		slots = make(chan struct{}, searchParallel)
	}
	ctx, cancel := context.WithCancel(w.ctx)
	s := &workLinkSearch{
		q: q, spellings: hanzi.Spellings(q), all: w.linkAll, currentID: cmp.Or(d.sourceID, d.m.source),
		srcState: loadState{loading: true}, ctx: ctx, cancel: cancel, slots: slots,
	}
	w.link = s
	a.later(func() func() {
		r, err := sess.Sources(ctx)
		return func() { a.finishWorkLinkSources(d, s, r, err) }
	})
}

func (a *app) finishWorkLinkSources(d *detail, s *workLinkSearch, r []backend.Source, err error) {
	if d.work.link != s || s.ctx.Err() != nil {
		return
	}
	if err != nil {
		s.srcState = loadState{err: func(m locales.Messages) string { return m.MigrationSourcesLoadFailed(errorDetail(m, err)) }}
		return
	}
	s.srcState = loadState{loaded: true}
	sources := sourcesOf(r)
	if i := slices.IndexFunc(sources, func(src source) bool { return src.id == s.currentID }); i >= 0 {
		s.lang = sources[i].lang
	}
	for _, h := range workLinkTargets(sources, s.currentID, s.all) {
		s.hits = append(s.hits, h)
		a.fetchWorkLinkHit(d, s, h)
	}
}

// workLinkTargets defaults to sources in the current source's language and puts the current source last.
func workLinkTargets(sources []source, currentID string, all bool) []*searchHit {
	list := make([]migration.Source, 0, len(sources))
	byID := make(map[string]source, len(sources))
	for _, src := range sources {
		list = append(list, migration.Source{ID: src.id, Lang: src.lang})
		byID[src.id] = src
	}
	var hits []*searchHit
	lang := byID[currentID].lang
	if byID[currentID].local() {
		lang = "" // Local titles have no source language, so search all sources.
	}
	for _, src := range migration.Sources(list, currentID, lang, all) {
		hits = append(hits, &searchHit{src: byID[src.ID], state: searchWait})
	}
	if current, ok := byID[currentID]; ok && !current.local() {
		hits = append(hits, &searchHit{src: current, state: searchWait})
	}
	return hits
}

func (a *app) retryWorkLink(d *detail) {
	s := d.work.link
	if a.shownDetail() != d || s == nil {
		return
	}
	if s.srcState.err != nil {
		a.searchWorkLink(d)
		return
	}
	for _, h := range s.hits {
		if h.state == searchFail {
			h.state, h.err, h.items = searchWait, nil, nil
			a.fetchWorkLinkHit(d, s, h)
		}
	}
}

// fetchWorkLinkHit searches each spelling in one source and combines hits. Hits from any spelling take precedence over request errors.
func (a *app) fetchWorkLinkHit(d *detail, s *workLinkSearch, hit *searchHit) {
	sess, ctx, slots := a.conn, s.ctx, s.slots
	src, spellings, timeout := hit.src, s.spellings, searchWaitFor
	a.later(func() func() {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}
		var found []backend.Manga
		var firstErr error
		seen := map[int]bool{}
		for _, q := range spellings {
			reqCtx, cancel := context.WithTimeout(ctx, timeout)
			r, err := sess.Browse(reqCtx, backend.BrowseQuery{Source: src.id, Listing: backend.Search, Query: q})
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				firstErr = cmp.Or(firstErr, err)
				continue
			}
			for _, n := range r.Items {
				if !seen[n.ID] {
					seen[n.ID] = true
					found = append(found, n)
				}
			}
		}
		return func() {
			if d.work.link != s || ctx.Err() != nil {
				return
			}
			switch {
			case len(found) == 0 && firstErr != nil && ctxTimedOut(firstErr):
				hit.state, hit.err = searchFail, func(m locales.Messages) string { return m.MigrationSearchTimeout(int(timeout.Seconds())) }
			case len(found) == 0 && firstErr != nil:
				hit.state, hit.err = searchFail, func(m locales.Messages) string { return m.MigrationSearchFailed(errorDetail(m, firstErr)) }
			default:
				hit.state, hit.inLib = searchNone, map[int]bool{}
				for _, n := range found {
					if n.ID == d.m.id {
						continue
					}
					m := a.strayFrom(a.mangaRef(n.ID, n.Title, n.Cover), src.id)
					if m.sourceName == "" {
						m.sourceName = src.name
					}
					hit.items = append(hit.items, m)
					hit.inLib[n.ID] = n.InLibrary || a.inLibrary(m)
				}
				if len(hit.items) > 0 {
					hit.state = searchOK
				}
			}
		}
	})
}

type workLinkRow struct {
	m       *manga
	inLib   bool
	variant bool // The title differs in spelling from the current one but matches after Simplified/Traditional normalization.
}

type workLinkGroup struct {
	src     source
	current bool
	rows    []workLinkRow
}

// workLinkResults starts with unlinked title matches after Simplified/Traditional normalization, then library matches on title or source name.
// This lets local entries or differently named titles absent from source search still be linked. Group remaining results by source without repeating prior entries.
// cur is the open entry; members are entries already linked into this work.
func workLinkResults(hits []*searchHit, currentID string, cur *manga, members []int, library []*manga, q string) (best, lib []workLinkRow, groups []workLinkGroup) {
	key := titleKey(cur.title)
	plain := plainTitleKey(cur.title)
	same := func(m *manga) bool {
		return key != "" && titleKey(m.title) == key && !slices.Contains(members, m.id)
	}
	listed := map[int]bool{}
	for _, h := range hits {
		for _, m := range h.items {
			if same(m) && !listed[m.id] {
				listed[m.id] = true
				best = append(best, workLinkRow{m: m, inLib: h.inLib[m.id], variant: plainTitleKey(m.title) != plain})
			}
		}
	}
	qk := titleKey(q)
	for _, m := range library {
		if m.id == cur.id || listed[m.id] || slices.Contains(members, m.id) {
			continue
		}
		switch {
		case same(m):
			listed[m.id] = true
			best = append(best, workLinkRow{m: m, inLib: true, variant: plainTitleKey(m.title) != plain})
		case qk != "" && len(lib) < workLinkGroupSize && (strings.Contains(titleKey(m.title), qk) || strings.Contains(titleKey(m.sourceName), qk)):
			listed[m.id] = true
			lib = append(lib, workLinkRow{m: m, inLib: true})
		}
	}
	for _, h := range hits {
		g := workLinkGroup{src: h.src, current: h.src.id == currentID}
		for _, m := range h.items {
			if !listed[m.id] && len(g.rows) < workLinkGroupSize {
				g.rows = append(g.rows, workLinkRow{m: m, inLib: h.inLib[m.id]})
			}
		}
		if len(g.rows) > 0 {
			groups = append(groups, g)
		}
	}
	return best, lib, groups
}

// plainTitleKey uses titleKey without Simplified/Traditional conversion to distinguish exact spelling from a script-normalized match.
func plainTitleKey(title string) string {
	return titleKeyWith(title, false)
}

type workLinkUndo struct {
	current, candidate int
	workLinkChange     // Undo removes only the entry joined by this operation.
	added              bool
}

// linkWorkCandidate updates grouping. For older backends only, add the candidate first if it is not already in the library.
// inLib is the backend's membership flag. An entry added elsewhere but missing from the local cache does not get re-added or removed on undo.
func (a *app) linkWorkCandidate(d *detail, cand *manga, inLib bool) {
	w := d.work
	if a.shownDetail() != d || w == nil || !w.supported || w.writing || w.linking != 0 || cand == nil || cand.id == d.m.id {
		return
	}
	linkOnly := a.workEditor != nil
	add := !linkOnly && !inLib && !a.inLibrary(cand)
	if add && !a.startLibraryWrite() {
		return
	}
	w.linking, w.linkAdding, w.actionErr = cand.id, add, nil
	// Leaving the detail cancels w.ctx. That must not stop the link, least of all between adding the candidate and linking it.
	conn, works, ctx := a.conn, a.conn.(backend.Works), a.sessionCtx
	current, candidate, currentInLib := d.m.id, cand.id, a.inLibrary(d.m)
	downloadRevision := a.downloadSnapshot()
	a.workWrites++
	a.later(func() func() {
		var added backend.Manga
		var addErr, linkErr error
		if add {
			added, addErr = conn.AddToLibrary(ctx, candidate)
		}
		var change workLinkChange
		if addErr == nil {
			primary := candidate
			if linkOnly || currentInLib {
				primary = current
			}
			change, linkErr = linkWork(ctx, works, current, candidate, primary)
		}
		return func() {
			a.workWrites--
			defer a.finishTrackingQuit()
			if add {
				a.endLibraryWrite()
			}
			if w.linking == candidate {
				w.linking = 0
			}
			if errors.Is(addErr, backend.ErrIncomplete) {
				addErr = catalogError(locales.Messages.LibraryAddIncomplete)
			}
			if add && addErr == nil {
				a.acceptLibraryManga(libraryManga(added), cand, downloadRevision)
			}
			a.reloadPersonalMembership()
			a.loadLibrary()
			switch {
			case addErr != nil:
				w.actionErr = func(m locales.Messages) string { return m.LibraryAddFailed(errorDetail(m, addErr)) }
			case linkErr != nil:
				reason := workWriteError(linkErr)
				if add {
					w.actionErr = func(m locales.Messages) string {
						name := joinNonEmpty(" · ", cand.title, a.workLinkSourceName(w.link, cand, m))
						return m.WorkLinkAddedButFailed(name, reason(m))
					}
				} else {
					w.actionErr = func(m locales.Messages) string { return m.WorkSaveFailed(reason(m)) }
				}
			default:
				if w.linked == nil {
					w.linked = map[int]bool{}
				}
				w.linked[candidate] = true
				undo := workLinkUndo{current: current, candidate: candidate, workLinkChange: change, added: add}
				m := a.messages()
				toast := ui.Toast{
					ID:      "work-link-" + strconv.Itoa(candidate),
					Title:   m.WorkLinkedToast(a.workLinkSourceName(w.link, cand, m)),
					Timeout: workLinkToastLife,
				}
				toast.Action, toast.OnAction = m.WorkUndo(), func() { a.undoWorkLink(undo) }
				a.toast(toast)
			}
			if a.detail != d {
				if w.actionErr != nil {
					a.fail(w.actionErr(a.messages()))
				}
				// The new detail may show either entry.
				if next := a.detail; next != nil {
					a.refreshWorkDetail(next)
				}
				return
			}
			a.refreshWorkDetail(d)
		}
	})
}

// workWriteError expresses grouping failures in terms the user can act on.
func workWriteError(err error) catalogError {
	if ce, ok := err.(catalogError); ok {
		return ce
	}
	if errors.Is(err, backend.ErrRejected) {
		return locales.Messages.WorkChanged
	}
	return func(m locales.Messages) string { return errorDetail(m, err) }
}

// undoWorkLink unlinks the entry just added to the work. Also remove it from the library if this operation was what added it there.
func (a *app) undoWorkLink(u workLinkUndo) {
	works, ok := a.conn.(backend.Works)
	if !ok || u.added && !a.startLibraryWrite() {
		return
	}
	conn, ctx := a.conn, a.sessionCtx
	a.workWrites++
	a.later(func() func() {
		err := unlinkWorkMember(ctx, works, u)
		removed := false
		if err == nil && u.added {
			err = conn.RemoveFromLibrary(ctx, []int{u.candidate})
			removed = err == nil
		}
		return func() {
			a.workWrites--
			defer a.finishTrackingQuit()
			if u.added {
				a.endLibraryWrite()
			}
			m := a.messages()
			if removed {
				a.droppedFromLibrary([]int{u.candidate})
			}
			if err != nil {
				a.fail(m.WorkUndoFailed(workWriteError(err)(m)))
			} else {
				a.done(m.WorkUndone())
			}
			a.reloadPersonalMembership()
			a.loadLibrary()
			if d := a.detail; d != nil && d.work != nil {
				delete(d.work.linked, u.candidate)
				a.refreshWorkDetail(d)
			}
		}
	})
}

func unlinkWorkMember(ctx context.Context, works backend.Works, u workLinkUndo) error {
	if personal, ok := works.(backend.WorkMarks); ok && u.linked.ID != 0 {
		if err := personal.UndoWorkLink(ctx, u.linked); !errors.Is(err, backend.ErrNotSupported) {
			return err
		}
	}
	if u.joined == 0 {
		return nil // The entries were already in the same work, so linking did not change anything.
	}
	w, err := workForManga(ctx, works, u.candidate)
	if err != nil {
		return err
	}
	if w.ID == 0 || !slices.Contains(w.MangaIDs, u.current) {
		return backend.ErrRejected
	}
	if u.linked.ID != 0 && (u.linked.ID != w.ID || u.linked.Revision != w.Revision) {
		return backend.ErrRejected
	}
	remaining := slices.DeleteFunc(slices.Clone(w.MangaIDs), func(id int) bool { return id == u.joined })
	if len(remaining) == 0 || u.created && len(remaining) == 1 {
		return works.DeleteWork(ctx, w.ID, w.Revision)
	}
	primary := w.PrimaryMangaID
	if primary == u.joined {
		primary = remaining[0]
		if slices.Contains(remaining, u.current) {
			primary = u.current
		}
	}
	return replaceWorkMembers(ctx, works, w, primary, remaining)
}

// workSameTitleCandidates returns unlinked library entries whose titles match after Simplified/Traditional normalization.
func (a *app) workSameTitleCandidates(d *detail) []*manga {
	key := titleKey(d.m.title)
	if key == "" {
		return nil
	}
	var out []*manga
	for _, m := range a.mangas {
		if m.id != d.m.id && !slices.Contains(d.work.work.MangaIDs, m.id) && titleKey(m.title) == key {
			out = append(out, m)
		}
	}
	return out
}

func (a *app) workLinkView(d *detail, m locales.Messages) {
	w := d.work
	row, input := kitTextInput(&w.search, kitInputOpts{Search: true, Placeholder: m.WorkSearchSources(), Label: m.WorkSearchSources()})
	row.Style(style.Margin(0, 8))
	input.OnSubmit(act(func() { a.searchWorkLink(d) }))
	ui.Dynamic(func() {
		epoch.Get()
		s := w.link
		if s == nil {
			return
		}
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Margin(0, 8)).Children(func() {
			if g := langGroup(s.lang); s.srcState.loaded && g != "all" {
				filterChip(languageName(m, g), chipIs(!s.all), chipOpts{}).OnClick(act(func() {
					w.linkAll = false
					a.searchWorkLink(d)
				}))
				filterChip(m.BrowseAllLanguages(), chipIs(s.all), chipOpts{}).OnClick(act(func() {
					w.linkAll = true
					a.searchWorkLink(d)
				}))
			}
			ui.Spacer()
			if done, total := workLinkProgress(s); total > 0 {
				ui.Text(m.WorkSearchProgress(done, total)).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
			}
		})
		if len(s.spellings) > 1 {
			ui.Text(m.WorkAlsoSearching(strings.Join(s.spellings[1:], m.BrowseListSeparator()))).
				Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.Margin(0, 8))
		}
	})
	ui.Dynamic(func() {
		epoch.Get()
		if w.actionErr != nil {
			problemLine(w.actionErr(m), nil)
		}
	})
	ui.ScrollView().Style(style.Shrink(1), style.MaxHeight(380), barLane(0, 12)).Children(func() {
		ui.Column().Style(style.Gap(2), style.Padding(0, 4)).Children(func() {
			ui.Dynamic(func() {
				epoch.Get()
				a.workLinkResultsView(d, m)
			})
		})
	})
}

func workLinkProgress(s *workLinkSearch) (done, total int) {
	for _, h := range s.hits {
		if h.state != searchWait {
			done++
		}
	}
	return done, len(s.hits)
}

func (a *app) workLinkResultsView(d *detail, m locales.Messages) {
	w := d.work
	s := w.link
	if s == nil {
		return
	}
	// Library matches do not depend on remote source search and remain available when source loading fails.
	best, lib, groups := workLinkResults(s.hits, s.currentID, d.m, w.work.MangaIDs, a.mangas, s.q)
	if len(best) > 0 {
		workLinkLabel(m.WorkBestMatches())
		for _, row := range best {
			a.workLinkRowView(d, row, true, m)
		}
	}
	if len(lib) > 0 {
		workLinkLabel(m.WorkLibraryGroup())
		for _, row := range lib {
			a.workLinkRowView(d, row, false, m)
		}
	}
	switch {
	case s.srcState.err != nil:
		problemLine(s.srcState.err(m), act(func() { a.retryWorkLink(d) }))
		return
	case s.srcState.loading:
		spinner().Label(m.CommonLoading())
		return
	case len(s.hits) == 0:
		if len(best)+len(lib) == 0 {
			panelEmpty(m.WorkNoSources(), "")
		}
		return
	}
	for _, g := range groups {
		name := g.src.displayName(m)
		label := name
		if g.current {
			label = m.WorkCurrentSourceGroup(name)
		}
		workLinkLabel(label)
		for _, row := range g.rows {
			a.workLinkRowView(d, row, false, m)
		}
	}
	done, total := workLinkProgress(s)
	var failed []string
	for _, h := range s.hits {
		if h.state == searchFail {
			failed = append(failed, h.src.displayName(m))
		}
	}
	if len(failed) > 0 {
		problemLine(m.WorkSearchFailedSources(len(failed), strings.Join(failed, m.LibraryListSeparator())), act(func() { a.retryWorkLink(d) }))
	}
	switch {
	case done < total && len(best)+len(lib)+len(groups) == 0:
		spinner().Label(m.CommonLoading()).Style(style.Margin(12, 0))
	case done == total && len(best)+len(lib)+len(groups) == 0:
		panelEmpty(m.WorkSearchEmpty(total, s.q), "")
	}
}

func workLinkLabel(text string) {
	ui.Text(text).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(panelMuted()), style.SingleLine(true), style.Margin(10, rowPadX, 4, rowPadX))
}

func (a *app) workLinkSourceName(s *workLinkSearch, cand *manga, m locales.Messages) string {
	if s != nil {
		for _, h := range s.hits {
			if h.src.id == cand.source {
				if name := h.src.displayName(m); name != "" {
					return name
				}
			}
		}
	}
	if name, ok := a.managedLocalSourceName(cand.source, m); ok {
		return name
	}
	return workSourceName(cand.sourceName, cand.source)
}

func (a *app) workLinkRowView(d *detail, row workLinkRow, best bool, m locales.Messages) {
	w := d.work
	cand := row.m
	source := a.workLinkSourceName(w.link, cand, m)
	member := slices.Contains(w.work.MangaIDs, cand.id) || w.linked[cand.id]
	info := source
	if row.inLib {
		info = joinNonEmpty(" · ", info, m.MigrationUiInLibrary())
	}
	ui.Row().Key("link-"+strconv.Itoa(cand.id)).Style(style.Gap(12), style.Align(style.Center), style.Padding(6, rowPadX), style.Radius(rowR)).Children(func() {
		a.workMiniCover(cand, 33, 44)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.Text(cand.title).TooltipTruncated().Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
				if best && row.variant {
					kitBadge(m.WorkVariantTitle(), toneNeutral)
				}
			})
			ui.Text(info).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
		})
		switch {
		case member:
			kitBadge(m.WorkLinked(), toneSuccess)
		case w.linking == cand.id:
			label := m.WorkLinking()
			if w.linkAdding {
				label = m.WorkLinkingAdd()
			}
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				spinner().Style(style.Width(14), style.Height(14))
				ui.Text(label).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
			})
		default:
			kitButton(m.WorkLink(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Disabled: w.linking != 0}).
				Label(m.WorkLinkNamed(joinNonEmpty(" · ", cand.title, source))).
				OnClick(act(func() { a.linkWorkCandidate(d, cand, row.inLib) }))
		}
	})
}

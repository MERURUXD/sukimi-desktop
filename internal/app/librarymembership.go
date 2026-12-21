package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/hanzi"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

type libraryAddPhase uint8

const (
	libraryAddChecking libraryAddPhase = iota
	libraryAddConfirm
	libraryAddSaving
	libraryAddFailed
	libraryAddLinkFailed // The library add succeeded, but linking failed.
)

// Same-title checks never trigger migration; migration is a separate action.
type libraryAddition struct {
	target     *manga
	membership backend.WorkLibraryTarget
	phase      libraryAddPhase
	matches    []*manga
	err        catalogError
	sheet      bool
	// When works is true, the server supports grouping entries into works, so the same-title dialog offers linking as its primary action.
	works   bool
	pick    int  // The library entry selected for linking.
	linking bool // The pending write is linking, not just a library add.
}

// titleKey normalizes titles for duplicate matching: NFKC, lowercasing, Traditional-to-Simplified conversion, then removal of punctuation, symbols, and web-style whitespace.
// Empty keys never match. Other than Traditional-to-Simplified conversion, matching follows the web client.
func titleKey(title string) string {
	return titleKeyWith(title, true)
}

func titleKeyWith(title string, simplify bool) string {
	title = cases.Lower(language.Und).String(norm.NFKC.String(title))
	if simplify {
		title = hanzi.Simplified(title)
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r) && r != '\u0085' || r == '\uFEFF' {
			return -1
		}
		return r
	}, title)
}

func sameTitleMangas(library []*manga, target *manga) []*manga {
	key := titleKey(target.title)
	if key == "" {
		return nil
	}
	var matches []*manga
	for _, m := range library {
		if m.id != target.id && titleKey(m.title) == key {
			matches = append(matches, m)
		}
	}
	return matches
}

func (a *app) prepareLibraryAdd(target *manga) {
	if target == nil || target.id <= 0 || a.conn == nil || a.libraryCard(target.id) != nil || a.libraryAdd != nil || !a.startLibraryAction() {
		return
	}
	op := &libraryAddition{target: target, phase: libraryAddChecking, membership: backend.WorkLibraryTarget{MangaID: target.id}}
	editor := a.workEditor
	a.libraryAdd = op
	s, ctx, id := a.conn, a.sessionCtx, target.id
	downloadRevision := a.downloadSnapshot()
	a.later(func() func() {
		if w, ok := s.(backend.Works); ok && editor != nil {
			group, err := w.WorkForManga(ctx, id)
			if !errors.Is(err, backend.ErrNotFound) {
				return func() {
					if a.libraryAdd != op {
						return
					}
					a.endLibraryWrite()
					if err != nil {
						a.libraryAdd = nil
						a.fail(a.messages().LibraryAddFailed(errorDetail(a.messages(), err)))
						return
					}
					op.membership.WorkID, op.membership.Revision = group.ID, group.Revision
					op.phase = libraryAddConfirm
					a.confirmLibraryAdd(op)
				}
			}
		}
		lib, err := s.Library(ctx)
		works := false
		if w, ok := s.(backend.Works); ok && err == nil {
			works, _ = w.WorksSupported(ctx)
		}
		return func() {
			if a.libraryAdd != op {
				return
			}
			a.endLibraryWrite()
			if ctx.Err() != nil {
				a.libraryAdd = nil
				return
			}
			if err == nil {
				var library []*manga
				for _, n := range lib.Manga {
					m := libraryManga(n)
					if m.id == id {
						a.acceptLibraryManga(m, target, downloadRevision)
						a.libraryAdd = nil
						a.loadLibrary()
						return
					}
					library = append(library, m)
				}
				op.matches = sameTitleMangas(library, target)
			} else {
				// Like the web client, allow adding despite a failed same-title lookup; cached library entries can still flag a possible duplicate.
				op.matches = sameTitleMangas(a.mangas, target)
			}
			op.phase = libraryAddConfirm
			op.sheet = len(op.matches) > 0
			op.works = works
			if choices := a.sameTitleChoices(op.matches); len(choices) > 0 {
				op.pick = choices[0].id
			}
			if len(op.matches) == 0 {
				a.confirmLibraryAdd(op)
			}
		}
	})
}

func (a *app) cancelLibraryAdd() {
	if op := a.libraryAdd; op != nil && op.phase != libraryAddSaving {
		if op.phase == libraryAddChecking {
			a.endLibraryWrite()
		}
		a.libraryAdd = nil
	}
}

func (a *app) confirmLibraryAdd(op *libraryAddition) {
	if op == nil || a.libraryAdd != op || op.phase != libraryAddConfirm && op.phase != libraryAddFailed {
		return
	}
	// Before retrying, read work membership and revision again instead of repeatedly submitting a stale revision.
	if a.workEditor != nil && op.phase == libraryAddFailed && !op.sheet {
		a.cancelLibraryAdd()
		a.prepareLibraryAdd(op.target)
		return
	}
	if !a.startLibraryWrite() {
		return
	}
	op.phase, op.err, op.linking = libraryAddSaving, nil, false
	s, ctx, id := a.conn, a.sessionCtx, op.target.id
	editor, membership := a.workEditor, op.membership
	m := a.messages()
	downloadRevision := a.downloadSnapshot()
	a.later(func() func() {
		var added backend.Manga
		var err error
		if editor != nil {
			err = editor.EditWorkLibrary(ctx, backend.WorkLibraryEdit{Action: "add", Targets: []backend.WorkLibraryTarget{membership}})
		} else {
			added, err = s.AddToLibrary(ctx, id)
		}
		return func() {
			a.endLibraryWrite()
			if errors.Is(err, backend.ErrIncomplete) {
				err = catalogError(locales.Messages.LibraryAddIncomplete)
			}
			if err != nil {
				if editor != nil && errors.Is(err, backend.ErrRejected) {
					op.sheet = false
				}
				op.phase, op.err = libraryAddFailed, func(m locales.Messages) string { return m.LibraryAddFailed(strings.TrimSpace(errorDetail(m, err))) }
				// The title's detail action and the same-title dialog surface errors inline; do not also raise a page-level error there.
				if d := a.shownDetail(); !op.sheet && (d == nil || d.m.id != op.target.id) {
					a.fail(op.err(m))
				}
				a.loadLibrary()
				return
			}
			a.libraryAdd = nil
			if editor != nil {
				a.refreshLibraryEdit([]backend.WorkLibraryTarget{membership})
				return
			}
			a.acceptLibraryManga(libraryManga(added), op.target, downloadRevision)
			a.loadLibrary()
		}
	})
}

func (a *app) acceptLibraryManga(fresh, target *manga, downloadRevision uint64) {
	a.restoreLibraryDownloads([]*manga{fresh}, downloadRevision)
	refs := append(a.libraryMangaRefs(fresh.id), target)
	for _, old := range refs {
		if old != nil {
			keepCovers([]*manga{old}, []*manga{fresh})
		}
	}
	for _, old := range refs {
		if old != nil {
			*old = *fresh
		}
	}
	if a.mangaByID(fresh.id) == nil {
		a.mangas = append(a.mangas, target)
	}
	delete(a.removedLibrary, fresh.id)
	delete(a.strays, fresh.id)
	a.indexTags()
}

func (a *app) libraryMangaRefs(id int) []*manga {
	var refs []*manga
	for _, m := range []*manga{a.mangaByID(id), a.strays[id]} {
		if m != nil {
			refs = append(refs, m)
		}
	}
	if a.detail != nil && a.detail.m.id == id {
		refs = append(refs, a.detail.m)
	}
	if a.reader != nil && a.reader.d.m.id == id {
		refs = append(refs, a.reader.d.m)
	}
	return refs
}

type libraryCategoryChoice struct {
	category
	inAll bool
}

func (a *app) libraryCategoryChoices(ids []int) []libraryCategoryChoice {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if a.libraryCard(id) == nil {
			return nil
		}
	}
	var choices []libraryCategoryChoice
	for _, c := range a.categories {
		if c.isDefault {
			continue
		}
		all := true
		for _, id := range ids {
			all = all && slices.Contains(a.libraryCard(id).categories, c.id)
		}
		choices = append(choices, libraryCategoryChoice{category: c, inAll: all})
	}
	return choices
}

func (a *app) changeLibraryCategory(ids []int, categoryID int, add bool) {
	if len(ids) == 0 || a.conn == nil {
		return
	}
	if !slices.ContainsFunc(a.libraryCategoryChoices(ids), func(c libraryCategoryChoice) bool { return c.id == categoryID }) {
		a.fail(a.messages().LibraryStaleCategorySelection())
		return
	}
	if !a.startLibraryWrite() {
		return
	}
	a.categoryWrite = categoryWrite{id: categoryID, add: add, pending: true}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	var additions, removals []int
	if add {
		additions = []int{categoryID}
	} else {
		removals = []int{categoryID}
	}
	s, ctx := a.conn, a.sessionCtx
	m := a.messages()
	selection := a.librarySelection(ids)
	a.later(func() func() {
		changed, err := selection.changeCategories(ctx, s, additions, removals)
		return func() {
			a.endLibraryWrite()
			a.categoryWrite.pending = false
			if selection.editor != nil {
				defer a.refreshLibraryEdit(selection.targets)
			}
			if errors.Is(err, backend.ErrIncomplete) {
				err = catalogError(locales.Messages.LibraryCategoryChangeNotConfirmed)
			}
			if err != nil {
				a.categoryWrite.failed = true
				// Show the error in the category dialog when it is open.
				if a.catSheet == nil {
					a.fail(m.LibraryCategoryChangeFailedDetail(strings.TrimSpace(errorDetail(a.messages(), err))))
				}
				return
			}
			a.categoryWrite.failed = false
			if selection.editor != nil {
				return
			}
			for _, n := range changed {
				categories, presets, shelved := splitShelf(n.Categories)
				for _, m := range a.libraryMangaRefs(n.Manga) {
					m.categories, m.presets, m.shelved = slices.Clone(categories), slices.Clone(presets), shelved
				}
			}
			a.libraryRev++
			a.leaveEmptyLibraryCategory()
		}
	})
}

// sameTitleChoices lists one candidate per grouped work and uses its primary entry when that entry is among the matches.
func (a *app) sameTitleChoices(matches []*manga) []*manga {
	var out []*manga
	seen := map[int64]int{}
	for _, m := range matches {
		card := a.shelfWorks[m.id]
		if card == nil || !card.work.multi() {
			out = append(out, m)
			continue
		}
		if i, ok := seen[card.work.ID]; ok {
			if m.id == card.work.PrimaryMangaID {
				out[i] = m
			}
			continue
		}
		seen[card.work.ID] = len(out)
		out = append(out, m)
	}
	return out
}

// sameTitleSources counts all sources in the candidate's grouped work, or returns zero for a standalone entry.
func (a *app) sameTitleSources(m *manga) int {
	if card := a.shelfWorks[m.id]; card != nil && card.work.multi() {
		return len(card.work.MangaIDs)
	}
	return 0
}

// On servers with work-level library support, link the new entry directly with linkWork; older servers add it to the library first.
func (a *app) linkLibraryAdd(op *libraryAddition) {
	if op == nil || a.libraryAdd != op || !op.works {
		return
	}
	// The candidates come from the library read when the dialog opened; some may not be in the local library list yet.
	i := slices.IndexFunc(op.matches, func(m *manga) bool { return m.id == op.pick })
	works, ok := a.conn.(backend.Works)
	if i < 0 || !ok {
		return
	}
	to := op.matches[i]
	linkOnly := a.workEditor != nil
	add := false
	switch op.phase {
	case libraryAddConfirm, libraryAddFailed:
		if !a.startLibraryWrite() {
			return
		}
		add = !linkOnly
	case libraryAddLinkFailed:
	default:
		return
	}
	op.phase, op.err, op.linking = libraryAddSaving, nil, true
	s, ctx, target := a.conn, a.sessionCtx, op.target
	targetID, toID := target.id, to.id
	downloadRevision := a.downloadSnapshot()
	a.later(func() func() {
		var added backend.Manga
		var addErr, linkErr error
		if add {
			added, addErr = s.AddToLibrary(ctx, targetID)
		}
		if addErr == nil {
			_, linkErr = linkWork(ctx, works, targetID, toID, toID)
		}
		return func() {
			if add || linkOnly {
				a.endLibraryWrite()
			}
			if errors.Is(addErr, backend.ErrIncomplete) {
				addErr = catalogError(locales.Messages.LibraryAddIncomplete)
			}
			defer a.loadLibrary()
			if addErr == nil {
				a.reloadPersonalMembership()
			}
			if addErr != nil {
				op.phase, op.linking = libraryAddFailed, false
				op.err = func(m locales.Messages) string { return m.LibraryAddFailed(strings.TrimSpace(errorDetail(m, addErr))) }
				return
			}
			if add {
				a.acceptLibraryManga(libraryManga(added), target, downloadRevision)
			}
			if linkErr != nil {
				reason := workWriteError(linkErr)
				if linkOnly {
					op.phase, op.linking, op.err = libraryAddFailed, false, reason
					if a.libraryAdd == op {
						op.sheet = true
					}
					return
				}
				op.phase, op.linking = libraryAddLinkFailed, false
				op.err = func(m locales.Messages) string { return m.LibrarySameTitleLinkFailed(target.title, reason(m)) }
				// If the dialog was dismissed during linking, reopen it for this operation so the user can retry or dismiss the failure and unblock later adds.
				if a.libraryAdd == op {
					op.sheet = true
				}
				return
			}
			if a.libraryAdd == op {
				a.libraryAdd = nil
			}
			m := a.messages()
			t := ui.Toast{Title: m.LibrarySameTitleLinked(to.title)}
			if linkOnly {
				t.Title = m.WorkLinkedToast(workSourceName(target.sourceName, target.source))
			}
			if d := a.shownDetail(); d == nil || d.m.id != target.id && d.m.id != to.id {
				t.Action, t.OnAction = m.LibrarySameTitleOpenWork(), func() { a.openDetailFrom(to, a.section) }
			}
			a.toast(t)
			if d := a.detail; d != nil && (d.m.id == target.id || d.m.id == to.id) {
				a.refreshWorkDetail(d)
			}
		}
	})
}

func (sel librarySelection) changeCategories(ctx context.Context, s backend.Conn, add, remove []int) ([]backend.MangaCategories, error) {
	if sel.editor == nil {
		return s.ChangeCategories(ctx, sel.ids, add, remove)
	}
	return nil, sel.editor.EditWorkLibrary(ctx, backend.WorkLibraryEdit{Action: "change", Targets: sel.targets, Categories: add, Remove: remove})
}

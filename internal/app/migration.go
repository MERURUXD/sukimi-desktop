package app

import (
	"context"
	"errors"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type migrationPhase uint8

const (
	migrationLoading migrationPhase = iota
	migrationReady
	migrationRunning
	migrationFailed
	migrationDone
)

type migrationOptions struct {
	read, bookmarks, categories, tracks, later, favorite bool
	keepOld, deleteDownloads                             bool
}

func defaultMigrationOptions() migrationOptions {
	return migrationOptions{read: true, bookmarks: true, categories: true, tracks: true, later: true, favorite: true}
}

type migrationPair struct{ from, to int }

func chapterPlan(b backend.MigrationBook) []migration.Chapter {
	out := make([]migration.Chapter, 0, len(b.Chapters))
	for _, ch := range b.Chapters {
		out = append(out, migration.Chapter{ID: ch.ID, Number: ch.Number, Read: ch.Read, Bookmarked: ch.Bookmarked})
	}
	return out
}

type migrationPreview struct {
	from, to        backend.MigrationBook
	chapters        migration.Plan
	categories      []int
	shelves         []int
	downloaded      []int
	tracks          int
	later, favorite bool
	serverMarks     bool
}

type migrationText func(locales.Messages) string

func (text migrationText) String() string {
	if text == nil {
		return ""
	}
	return text(locales.In(""))
}

type migrationState struct {
	pair    migrationPair
	phase   migrationPhase
	preview migrationPreview
	options migrationOptions
	migrationRecovery
	step, message                 migrationText
	warnings                      []migrationText
	refreshError                  migrationText
	pendingRead, pendingBookmarks []int
	cancelPreview                 context.CancelFunc
}

// migrationRecovery records how to resume an incomplete move, for both single-title and whole-source migration.
type migrationRecovery struct {
	sourceRemoved   bool // The server-confirmed removal allows a retry to clean up the old marks only.
	removeAttempted bool // A removal request was not confirmed; reread before deciding whether removal is still needed.
	cleanupKeys     []string
}

// record updates recovery from the current result. If cleanup failed before reading marks, keep the previous list of keys.
func (r *migrationRecovery) record(result migrationResult) {
	r.removeAttempted = result.removalNeedsRead()
	if result.err != nil && (r.sourceRemoved || result.removeAttempted && result.removed || r.removeAttempted) {
		r.sourceRemoved = r.sourceRemoved || result.removed
		if result.cleanupKeys != nil {
			r.cleanupKeys = slices.Clone(result.cleanupKeys)
		}
	} else {
		r.sourceRemoved, r.cleanupKeys = false, nil
	}
}

func readMigrationBook(ctx context.Context, s backend.Conn, id int, fetch bool) (backend.MigrationBook, error) {
	b, err := s.MigrationBook(ctx, id, fetch)
	if errors.Is(err, backend.ErrIncomplete) {
		if fetch {
			return b, catalogError(locales.Messages.MigrationErrorMissingTargetChapters)
		}
		return b, catalogError(locales.Messages.MigrationErrorMissingManga)
	}
	return b, err
}

func validateMigrationPair(from, to backend.MigrationBook, sourceRemoved bool) error {
	if !from.InLibrary && !sourceRemoved {
		return catalogError(locales.Messages.MigrationErrorOriginalRemoved)
	}
	if sourceRemoved && !to.InLibrary {
		return catalogError(locales.Messages.MigrationErrorTargetRemoved)
	}
	if from.SourceID == to.SourceID || to.SourceID == "0" {
		return catalogError(locales.Messages.MigrationErrorChooseOtherSource)
	}
	if !to.SourceInstalled {
		return catalogError(locales.Messages.MigrationErrorTargetSourceUnavailable)
	}
	return nil
}

func makeMigrationPreview(from, to backend.MigrationBook) migrationPreview {
	p := migrationPreview{from: from, to: to, chapters: migration.PlanChapters(chapterPlan(from), chapterPlan(to))}
	existing := make(map[int]bool, len(to.Categories))
	for _, c := range to.Categories {
		existing[c.ID] = true
	}
	for _, c := range from.Categories {
		if c.Default || existing[c.ID] {
			continue
		}
		if _, shelved := c.Meta[marks.ShelfKey]; shelved {
			p.shelves = append(p.shelves, c.ID)
		} else {
			p.categories = append(p.categories, c.ID)
		}
	}
	for _, ch := range from.Chapters {
		if ch.Downloaded {
			p.downloaded = append(p.downloaded, ch.ID)
		}
	}
	return p
}

func (a *app) prepareMigration(from, to int) *migrationState {
	if a.conn == nil || from <= 0 || to <= 0 || from == to || a.migrationActive() {
		return nil
	}
	pair := migrationPair{from, to}
	previous := a.migration
	retry := previous != nil && previous.pair == pair && previous.phase == migrationFailed &&
		(previous.preview.to.ID == to || previous.sourceRemoved || previous.removeAttempted)
	if retry && previous.removeAttempted {
		return previous
	}
	a.cancelMigration()
	m := &migrationState{pair: pair, options: defaultMigrationOptions()}
	fetch := true
	if retry {
		m.options = previous.options
		m.sourceRemoved = previous.sourceRemoved
		m.cleanupKeys = slices.Clone(previous.cleanupKeys)
		fetch = false
	}
	a.migration = m
	ctx, cancel := context.WithCancel(a.sessionCtx)
	m.cancelPreview = cancel
	s := a.conn
	a.later(func() func() {
		defer cancel()
		old, err := readMigrationBook(ctx, s, from, false)
		var p migrationPreview
		if err == nil && !old.InLibrary && !m.sourceRemoved {
			err = catalogError(locales.Messages.MigrationErrorOriginalMissing)
		}
		if err == nil {
			target, targetErr := readMigrationBook(ctx, s, to, false)
			err = targetErr
			if err == nil {
				err = validateMigrationPair(old, target, m.sourceRemoved)
			}
			if err == nil && fetch {
				target, err = readMigrationBook(ctx, s, to, true)
				if err == nil {
					err = validateMigrationPair(old, target, m.sourceRemoved)
				}
			}
			if err == nil {
				p = makeMigrationPreview(old, target)
				if marks, markErr := readMigrationMarks(ctx, s, pair); markErr == nil {
					p.later, p.favorite, p.serverMarks = marks.later, marks.favorite, marks.serverMarks
				}
				if n, trackErr := countMigrationTracks(ctx, s, pair); trackErr == nil {
					p.tracks = n
				}
			}
		}
		return func() {
			if a.migration != m {
				return
			}
			m.cancelPreview = nil
			if err != nil {
				m.phase = migrationFailed
				m.message = func(msg locales.Messages) string { return msg.MigrationPreviewError(errorDetail(msg, err)) }
				return
			}
			m.preview, m.phase = p, migrationReady
		}
	})
	return m
}

// migrationActive reports a single-title or whole-source migration currently performing writes.
func (a *app) migrationActive() bool {
	return a.migration != nil && a.migration.phase == migrationRunning || a.batchMig.running()
}

func (a *app) migrationOwns(id int) bool {
	if m := a.migration; m != nil && m.phase == migrationRunning && (m.pair.from == id || m.pair.to == id) {
		return true
	}
	return a.batchMig.owns(id)
}

func (a *app) cancelMigration() {
	if m := a.migration; m != nil && m.phase != migrationRunning {
		if m.cancelPreview != nil {
			m.cancelPreview()
		}
		a.migration = nil
	}
}

func (a *app) confirmMigration(m *migrationState, options migrationOptions) {
	if m == nil || m != a.migration || m.phase != migrationReady || a.conn == nil || a.quitting != quitRunning {
		return
	}
	if options.keepOld {
		options.deleteDownloads = false
	}
	if conflict := a.migrationConflict(m.pair); conflict != nil {
		m.message = conflict
		return
	}
	if !a.startLibraryWrite() {
		m.message = locales.Messages.MigrationBusy
		return
	}
	m.options, m.phase, m.message = options, migrationRunning, nil
	m.step = locales.Messages.MigrationValidatePair
	s, ctx, gen := a.conn, a.sessionCtx, a.gen
	pair := m.pair
	dl, progress := a.downloadSnapshot(), a.progressSnapshot()
	sendUnsent := a.unsentProgress(pair.from)
	a.later(func() func() {
		report := func(step migrationText) {
			a.post(func() {
				if gen == a.gen && a.migration == m && m.phase == migrationRunning {
					m.step = step
				}
			})
		}
		var result migrationResult
		if m.sourceRemoved {
			result = executeMigrationCleanup(ctx, s, pair, m.cleanupKeys, report)
		} else if err := sendUnsent(); err != nil {
			step := locales.Messages.MigrationCopyReadStatus
			result.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationStepFailed(step(m), errorDetail(m, err)) }, err}
		} else {
			result = executeMigration(ctx, s, pair, options, report)
		}
		return func() {
			a.settleMigration(m, result, dl, progress)
			a.endLibraryWrite()
			m.step = nil
			m.phase, m.message = migrationDone, locales.Messages.MigrationDone
			if options.keepOld {
				m.message = locales.Messages.MigrationCopied
			}
			if result.err != nil {
				m.phase, m.message = migrationFailed, func(msg locales.Messages) string { return errorDetail(msg, result.err) }
			}
			a.settleQuit()
		}
	})
}

func (a *app) migrationConflict(pair migrationPair) migrationText {
	if a.downloadBusy() {
		return locales.Messages.MigrationDownloadBusy
	}
	if a.writesPending() {
		return locales.Messages.MigrationBusy // Reading progress is still on its way to the old entry.
	}
	for _, state := range a.bookmarks.chapters {
		if state.pending {
			return locales.Messages.MigrationBookmarkBusy
		}
	}
	for _, id := range []int{pair.from, pair.to} {
		// The move reads the marks first and would miss one still on its way.
		if a.markPending(marks.Later, id) || a.markPending(marks.Favorite, id) {
			return locales.Messages.MigrationBusy
		}
	}
	if a.tracking != nil {
		if a.tracking.discovering > 0 {
			return locales.Messages.MigrationTrackingBusy
		}
		for _, id := range []int{pair.from, pair.to} {
			if t := a.tracking.mangas[id]; t != nil && (t.running || len(t.queue) > 0) {
				return locales.Messages.MigrationTrackingBusy
			}
		}
	}
	return nil
}

func (a *app) refreshMigration(m *migrationState) {
	if m == nil || a.migration != m || m.refreshError == nil || a.migrationActive() || a.conn == nil || a.quitting != quitRunning || a.migrationConflict(m.pair) != nil || !a.startLibraryWrite() {
		return
	}
	phase := m.phase
	m.phase, m.step = migrationRunning, locales.Messages.MigrationReloadResult
	s, ctx, pair := a.conn, a.sessionCtx, m.pair
	dl, progress := a.downloadSnapshot(), a.progressSnapshot()
	result := migrationResult{plannedRead: m.pendingRead, plannedBookmarks: m.pendingBookmarks, removeAttempted: m.removeAttempted}
	a.later(func() func() {
		result.refresh(ctx, s, pair)
		return func() {
			a.applyMigrationResult(m, result, dl, progress)
			a.endLibraryWrite()
			m.phase, m.step = phase, nil
			m.removeAttempted = result.removalNeedsRead()
			if result.removed {
				a.loadLibraryMarks(false)
				if len(m.cleanupKeys) > 0 {
					m.sourceRemoved = true
					m.phase, m.message = migrationFailed, locales.Messages.MigrationNeedsCleanup
				} else {
					m.phase, m.message = migrationDone, locales.Messages.MigrationDone
				}
			} else if !m.removeAttempted && !m.sourceRemoved {
				m.cleanupKeys = nil
			}
			if len(result.readIDs()) > 0 {
				m.warnings = append(m.warnings, locales.Messages.MigrationStatusReloaded)
			}
			a.settleQuit()
		}
	})
}

// settleMigration applies library and chapter changes, recovery state, and warnings to the UI and m after a move or cleanup.
// It reloads marks and target tracking information as needed and syncs read progress. Both migration modes use it per title.
func (a *app) settleMigration(m *migrationState, result migrationResult, dl, progress uint64) {
	a.applyMigrationResult(m, result, dl, progress)
	m.warnings = result.warnings
	m.record(result)
	for _, f := range []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags} {
		a.loadMarks(f)
	}
	if result.tracksAttempted && a.tracking != nil {
		if t := a.tracking.mangas[m.pair.to]; t != nil {
			t.loaded = false
			a.reloadMangaTracks(m.pair.to)
		}
	}
	if len(result.readIDs()) > 0 {
		a.syncTrackProgressMany([]int{m.pair.to})
	}
	a.kickShelfWrites()
}

func (a *app) applyMigrationResult(m *migrationState, r migrationResult, dl, progress uint64) {
	pair := m.pair
	if len(r.marks) > 0 {
		k := &a.marks
		if k.values == nil {
			k.values = map[string]string{}
		}
		if k.wrote == nil {
			k.wrote = map[string]int{}
		}
		k.seq++
		k.rev++
		// Shelf writes to the target waited, so these are current. Tags and the
		// adult mark can be edited meanwhile and come from the reload.
		for _, feature := range []string{marks.Later, marks.Favorite} {
			key := marks.Key(feature, pair.to)
			if value, ok := r.marks[key]; ok && k.inflight[key] == 0 {
				k.values[key], k.wrote[key] = value, k.seq
			}
		}
	}
	if r.added != nil && r.library == nil {
		target := a.mangaRef(r.added.id, r.added.title, r.added.path)
		a.acceptLibraryManga(r.added, target, dl)
	}
	left := r.removed || r.from != nil && !r.from.InLibrary
	if left {
		if a.removedLibrary == nil {
			a.removedLibrary = map[int]bool{}
		}
		a.removedLibrary[pair.from] = true
		if old := a.mangaByID(pair.from); old != nil {
			if a.strays == nil {
				a.strays = map[int]*manga{}
			}
			a.strays[old.id] = old
			a.mangas = slices.DeleteFunc(a.mangas, func(x *manga) bool { return x.id == old.id })
			a.indexTags()
		}
	}
	// A move can be confirmed by a reread after the write response was lost.
	bindingsChanged := r.tracksAttempted || r.removeAttempted && r.removed || r.attempted && r.err != nil
	if bindingsChanged {
		a.invalidateSimilarBindings()
	}
	if r.library != nil {
		cats, books := libraryOf(*r.library)
		a.acceptLibrarySnapshot(books, cats, r.library.AdultSources, dl, progress)
		a.startCoverWorkers()
	} else if left || r.added != nil || bindingsChanged {
		a.trimSimilarMatches()
		a.syncSimilarLinks()
	}
	a.savedDownloads(r.deleted)
	for _, book := range []*backend.MigrationBook{r.from, r.to} {
		if book == nil {
			continue
		}
		refs := a.libraryMangaRefs(book.ID)
		for _, ref := range refs {
			ref.unread, ref.downloaded = book.Unread, book.Downloaded
			ref.categories = nil
			for _, c := range book.Categories {
				if !c.Default {
					ref.categories = append(ref.categories, c.ID)
				}
			}
		}
		a.restoreLibraryDownloads(refs, dl)
		a.restoreLibraryProgress(refs, progress)
		a.applyMigrationChapters(book)
		a.libraryRev++
	}
	if r.removed {
		a.moveShelfWrites(pair.from, pair.to)
	}
	for _, d := range a.liveDetails() {
		a.restoreDetailDownloads(d, dl)
	}
	if u := a.updates; u != nil && (r.library != nil || r.added != nil || r.removeAttempted) {
		u.invalidate()
	}
	m.pendingRead, m.pendingBookmarks = nil, nil
	read, bookmarks := r.readIDs(), r.bookmarkIDs()
	if r.refreshErr != nil {
		m.pendingRead = unconfirmedMigrationChapters(r.plannedRead, read)
		m.pendingBookmarks = unconfirmedMigrationChapters(r.plannedBookmarks, bookmarks)
	}
	if len(read) > 0 {
		count := r.unread
		if r.to != nil {
			count = r.to.Unread
		}
		a.saved(backend.Unread{Manga: pair.to, Count: count}, read, func(c *chapter) { c.read = true })
	}
	if len(bookmarks) > 0 {
		since := a.bookmarkSnapshot()
		for _, id := range bookmarks {
			a.bookmarks.revision++
			a.bookmarks.chapters[id] = chapterBookmarkState{bookmarked: true, revision: a.bookmarks.revision}
		}
		a.syncBookmarks(nil, since)
	}
	m.refreshError = nil
	if r.refreshErr != nil {
		m.refreshError = func(msg locales.Messages) string {
			return msg.MigrationRefreshError(errorDetail(msg, r.refreshErr))
		}
	}
}

func unconfirmedMigrationChapters(planned, confirmed []int) []int {
	seen := make(map[int]bool, len(confirmed))
	for _, id := range confirmed {
		seen[id] = true
	}
	var pending []int
	for _, id := range planned {
		if !seen[id] {
			pending = append(pending, id)
		}
	}
	return pending
}

func (a *app) applyMigrationChapters(book *backend.MigrationBook) {
	states := make(map[int]backend.MigrationChapter, len(book.Chapters))
	for _, ch := range book.Chapters {
		states[ch.ID] = ch
	}
	for _, d := range a.liveDetails() {
		if d.m.id != book.ID {
			continue
		}
		for i := range d.chapters {
			ch := &d.chapters[i]
			if n, ok := states[ch.id]; ok {
				ch.read, ch.bookmarked, ch.downloaded = n.Read, n.Bookmarked, n.Downloaded
			}
		}
	}
}

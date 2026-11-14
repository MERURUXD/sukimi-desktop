package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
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

type migrationBook struct {
	api.MigrationMangaFields
	chapters []api.MigrationChapterFields
}

func (b migrationBook) chapterPlan() []migration.Chapter {
	out := make([]migration.Chapter, 0, len(b.chapters))
	for _, ch := range b.chapters {
		out = append(out, migration.Chapter{ID: ch.Id, Number: ch.ChapterNumber, Read: ch.User.IsRead, Bookmarked: ch.User.IsBookmarked})
	}
	return out
}

type migrationPreview struct {
	from, to        migrationBook
	chapters        migration.Plan
	categories      []int
	shelves         []int
	downloaded      []int
	tracks          int
	later, favorite bool
}

type migrationState struct {
	pair                          migrationPair
	phase                         migrationPhase
	preview                       migrationPreview
	options                       migrationOptions
	sourceRemoved                 bool
	cleanupKeys                   []string
	step, message                 string
	warnings                      []string
	refreshError                  string
	removeAttempted               bool
	pendingRead, pendingBookmarks []int
	cancelPreview                 context.CancelFunc
}

func readMigrationBook(ctx context.Context, s *api.Session, id int, fetch bool) (migrationBook, error) {
	if err := ctx.Err(); err != nil {
		return migrationBook{}, err
	}
	var out migrationBook
	if fetch {
		r, err := api.MigrationTarget(ctx, s, id)
		if err != nil {
			return out, err
		}
		if r.FetchMangaAndChapters == nil || r.FetchMangaAndChapters.Chapters == nil {
			return out, errors.New("服务端未返回目标章节")
		}
		out.MigrationMangaFields = r.FetchMangaAndChapters.Manga.MigrationMangaFields
		for _, ch := range r.FetchMangaAndChapters.Chapters {
			out.chapters = append(out.chapters, ch.MigrationChapterFields)
		}
	} else {
		r, err := api.MigrationManga(ctx, s, id)
		if err != nil {
			return out, err
		}
		if r.Chapters.Nodes == nil {
			return out, errors.New("服务端未返回章节列表")
		}
		out.MigrationMangaFields = r.Manga.MigrationMangaFields
		for _, ch := range r.Chapters.Nodes {
			out.chapters = append(out.chapters, ch.MigrationChapterFields)
		}
	}
	if out.Id != id || out.SourceId == "" || out.Categories.Nodes == nil {
		return migrationBook{}, errors.New("服务端未返回完整作品信息")
	}
	return out, nil
}

func validateMigrationPair(from, to migrationBook, sourceRemoved bool) error {
	if !from.User.InLibrary && !sourceRemoved {
		return errors.New("旧作品已不在书库，请重新选择")
	}
	if sourceRemoved && !to.User.InLibrary {
		return errors.New("目标作品不在书库，请重新选择")
	}
	if from.SourceId == to.SourceId || to.SourceId == "0" {
		return errors.New("请选择其他非本地图源的作品")
	}
	if to.Source == nil {
		return errors.New("目标图源已不可用，请重新选择")
	}
	return nil
}

func makeMigrationPreview(from, to migrationBook) migrationPreview {
	p := migrationPreview{from: from, to: to, chapters: migration.PlanChapters(from.chapterPlan(), to.chapterPlan())}
	existing := make(map[int]bool, len(to.Categories.Nodes))
	for _, c := range to.Categories.Nodes {
		existing[c.Id] = true
	}
	for _, c := range from.Categories.Nodes {
		if c.Default || existing[c.Id] {
			continue
		}
		shelved := false
		for _, meta := range c.Meta {
			shelved = shelved || meta.Key == "sukimi.shelf"
		}
		if shelved {
			p.shelves = append(p.shelves, c.Id)
		} else {
			p.categories = append(p.categories, c.Id)
		}
	}
	for _, ch := range from.chapters {
		if ch.User.IsDownloaded {
			p.downloaded = append(p.downloaded, ch.Id)
		}
	}
	return p
}

func (a *app) prepareMigration(from, to int) *migrationState {
	if a.session == nil || from <= 0 || to <= 0 || from == to || a.migrationActive() {
		return nil
	}
	pair := migrationPair{from, to}
	previous := a.migration
	retry := previous != nil && previous.pair == pair && previous.phase == migrationFailed &&
		(previous.preview.to.Id == to || previous.sourceRemoved || previous.removeAttempted)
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
	s := a.session
	a.later(func() func() {
		defer cancel()
		old, err := readMigrationBook(ctx, s, from, false)
		var p migrationPreview
		if err == nil && !old.User.InLibrary && !m.sourceRemoved {
			err = errors.New("旧作品不在书库")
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
				if _, marks, markErr := readMigrationMarks(ctx, s, pair); markErr == nil {
					p.later, p.favorite = marks.later, marks.favorite
				}
				if tracks, trackErr := readMigrationTracks(ctx, s, pair); trackErr == nil {
					p.tracks = len(tracks.copy)
				}
			}
		}
		return func() {
			if a.migration != m {
				return
			}
			m.cancelPreview = nil
			if err != nil {
				m.phase, m.message = migrationFailed, "迁移预览没载入："+err.Error()
				return
			}
			m.preview, m.phase = p, migrationReady
		}
	})
	return m
}

func (a *app) migrationActive() bool {
	return a.migration != nil && a.migration.phase == migrationRunning
}

func (a *app) migrationOwns(id int) bool {
	return a.migrationActive() && (a.migration.pair.from == id || a.migration.pair.to == id)
}

func (a *app) cancelMigration() {
	if m := a.migration; m != nil && !a.migrationActive() {
		if m.cancelPreview != nil {
			m.cancelPreview()
		}
		a.migration = nil
	}
}

func (a *app) confirmMigration(m *migrationState, options migrationOptions) {
	if m == nil || m != a.migration || m.phase != migrationReady || a.session == nil || a.quitting != quitRunning {
		return
	}
	if options.keepOld {
		options.deleteDownloads = false
	}
	if conflict := a.migrationConflict(m.pair); conflict != "" {
		m.message = conflict
		return
	}
	if !a.startLibraryWrite() {
		m.message = "有书库或进度操作正在进行，请稍后再迁移"
		return
	}
	m.options, m.phase, m.message = options, migrationRunning, ""
	m.step = "核对新旧作品"
	s, ctx, gen := a.session, a.sessionCtx, a.gen
	pair := m.pair
	dl, progress := a.downloadSnapshot(), a.progressSnapshot()
	a.later(func() func() {
		report := func(step string) {
			a.post(func() {
				if gen == a.gen && a.migration == m && m.phase == migrationRunning {
					m.step = step
				}
			})
		}
		var result migrationResult
		if m.sourceRemoved {
			result = executeMigrationCleanup(ctx, s, pair, m.cleanupKeys, report)
		} else {
			result = executeMigration(ctx, s, pair, options, report)
		}
		return func() {
			a.applyMigrationResult(m, result, dl, progress)
			a.libraryWriting = false
			a.loadMarks(marks.Later) // 稍后再看、特别关心的标记可能搬到了新作品上
			a.loadMarks(marks.Favorite)
			a.loadMarks(marks.NSFW) // 手动标记搬到了新作品上
			m.warnings, m.step = result.warnings, ""
			m.removeAttempted = result.removalNeedsRead()
			if result.err != nil && (m.sourceRemoved || result.removeAttempted && result.removed || m.removeAttempted) {
				m.sourceRemoved = m.sourceRemoved || result.removed
				if result.cleanupKeys != nil {
					m.cleanupKeys = slices.Clone(result.cleanupKeys)
				}
			} else {
				m.sourceRemoved, m.cleanupKeys = false, nil
			}
			m.phase, m.message = migrationDone, "迁移完成"
			if options.keepOld {
				m.message = "已复制到新图源"
			}
			if result.err != nil {
				m.phase, m.message = migrationFailed, result.err.Error()
			}
			if result.tracksAttempted && a.tracking != nil {
				if t := a.tracking.mangas[pair.to]; t != nil {
					t.loaded = false
					a.loadMangaTracks(pair.to)
				}
			}
			if len(result.readIDs()) > 0 {
				a.syncTrackProgressMany([]int{pair.to})
			}
			a.finishMigrationQuit()
		}
	})
}

func (a *app) migrationConflict(pair migrationPair) string {
	if a.downloadBusy() {
		return "正在处理下载，请稍后再迁移"
	}
	for _, state := range a.bookmarks.chapters {
		if state.pending {
			return "正在保存章节书签，请稍后再迁移"
		}
	}
	if a.tracking != nil {
		if a.tracking.discovering > 0 {
			return "正在同步追踪，请稍后再迁移"
		}
		for _, id := range []int{pair.from, pair.to} {
			if t := a.tracking.mangas[id]; t != nil && (t.running || len(t.queue) > 0) {
				return "正在同步追踪，请稍后再迁移"
			}
		}
	}
	return ""
}

func (a *app) refreshMigration(m *migrationState) {
	if m == nil || a.migration != m || m.refreshError == "" || a.migrationActive() || a.session == nil || a.quitting != quitRunning || a.migrationConflict(m.pair) != "" || !a.startLibraryWrite() {
		return
	}
	phase := m.phase
	m.phase, m.step = migrationRunning, "重读迁移结果"
	s, ctx, pair := a.session, a.sessionCtx, m.pair
	dl, progress := a.downloadSnapshot(), a.progressSnapshot()
	result := migrationResult{plannedRead: m.pendingRead, plannedBookmarks: m.pendingBookmarks, removeAttempted: m.removeAttempted}
	a.later(func() func() {
		result.refresh(ctx, s, pair)
		return func() {
			a.applyMigrationResult(m, result, dl, progress)
			a.libraryWriting = false
			m.phase, m.step = phase, ""
			m.removeAttempted = result.removalNeedsRead()
			if result.removed {
				if len(m.cleanupKeys) > 0 {
					m.sourceRemoved = true
					m.phase, m.message = migrationFailed, "迁移结果已确认，请重试清理旧标记"
				} else {
					m.phase, m.message = migrationDone, "迁移完成"
				}
			} else if !m.removeAttempted && !m.sourceRemoved {
				m.cleanupKeys = nil
			}
			if len(result.readIDs()) > 0 {
				m.warnings = append(m.warnings, "已读状态已重读，追踪进度可手动同步")
			}
			a.finishMigrationQuit()
		}
	})
}

func (a *app) applyMigrationResult(m *migrationState, r migrationResult, dl, progress uint64) {
	pair := m.pair
	if r.added != nil && r.library == nil {
		target := a.mangaRef(r.added.id, r.added.title, r.added.path)
		a.acceptLibraryManga(r.added, target, dl)
	}
	if r.removed || r.from != nil && !r.from.User.InLibrary {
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
			a.libraryRev++
		}
	}
	if r.library != nil {
		var cats []category
		for _, c := range r.library.Categories.Nodes {
			cats = append(cats, category{id: c.Id, name: c.Name, isDefault: c.Default})
		}
		var books []*manga
		for _, b := range r.library.Mangas.Nodes {
			books = append(books, libraryManga(b.LibraryMangaFields))
		}
		a.acceptLibrarySnapshot(books, cats, dl, progress)
		a.startCoverWorkers()
	}
	a.savedDownloads(r.deleted)
	for _, book := range []*migrationBook{r.from, r.to} {
		if book == nil {
			continue
		}
		refs := a.libraryMangaRefs(book.Id)
		for _, ref := range refs {
			ref.unread, ref.downloaded = book.User.UnreadCount, book.User.DownloadCount
			ref.categories = nil
			for _, c := range book.Categories.Nodes {
				if !c.Default {
					ref.categories = append(ref.categories, c.Id)
				}
			}
		}
		a.restoreLibraryDownloads(refs, dl)
		a.restoreLibraryProgress(refs, progress)
		a.applyMigrationChapters(book)
		a.libraryRev++
	}
	a.restoreDetailDownloads(a.detail, dl)
	if d := a.readerDetail(); d != a.detail {
		a.restoreDetailDownloads(d, dl)
	}
	if u := a.updates; u != nil && (r.library != nil || r.added != nil || r.removeAttempted) {
		u.stale = true
		if u.loading {
			u.gen++
			u.loading = false
		}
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
			count = r.to.User.UnreadCount
		}
		a.saved(unreadCount{pair.to, count}, read, func(c *chapter) { c.read = true })
	}
	if len(bookmarks) > 0 {
		since := a.bookmarkSnapshot()
		for _, id := range bookmarks {
			a.bookmarks.revision++
			a.bookmarks.chapters[id] = chapterBookmarkState{bookmarked: true, revision: a.bookmarks.revision}
		}
		a.syncBookmarks(nil, since)
	}
	m.refreshError = ""
	if r.refreshErr != nil {
		m.refreshError = fmt.Sprintf("迁移结果没读全：%v；请重读，写入不会重放", r.refreshErr)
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

func (a *app) applyMigrationChapters(book *migrationBook) {
	states := make(map[int]api.MigrationChapterFields, len(book.chapters))
	for _, ch := range book.chapters {
		states[ch.Id] = ch
	}
	for _, d := range []*detail{a.detail, a.readerDetail()} {
		if d == nil || d.m.id != book.Id {
			continue
		}
		for i := range d.chapters {
			ch := &d.chapters[i]
			if n, ok := states[ch.id]; ok {
				ch.read, ch.bookmarked, ch.downloaded = n.User.IsRead, n.User.IsBookmarked, n.User.IsDownloaded
			}
		}
	}
}

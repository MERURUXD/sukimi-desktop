package app

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

const (
	bookmarkGalleryPageSize = 40
	// bookmarkGalleryMaxHops caps consecutive cursor hops in a single batch load
	// when server-side privacy/hidden-source filters strip entire pages.
	bookmarkGalleryMaxHops = 64
)

var (
	errBookmarkRestoreRunning = errors.New("bookmark gallery: backup restore may be running")
	errBookmarkChapterPending = errors.New("bookmark gallery: chapter bookmark write already pending")
	errBookmarkChapterMissing = errors.New("bookmark gallery: chapter not found in fresh manga detail")
	errBookmarkAccountUnknown = errors.New("bookmark gallery: page bookmarks account unknown")
	errBookmarkInvalidTarget  = errors.New("bookmark gallery: invalid removal target")
	errBookmarkNoSession      = errors.New("bookmark gallery: no active session")
	errBookmarkCursorLoop     = errors.New("bookmark gallery: repeated pagination cursor")
	errBookmarkMaxHops        = errors.New("bookmark gallery: pagination exceeded empty-page limit")
	errBookmarkPageOutOfRange = errors.New("bookmark gallery: page index out of range")
	errBookmarkOriginalEmpty  = errors.New("bookmark gallery: fetched page image is empty")
)

type bookmarkGalleryState int

const (
	bookmarkGalleryUnloaded bookmarkGalleryState = iota
	bookmarkGalleryLoading
	bookmarkGalleryLoadingMore
	bookmarkGalleryReady
	bookmarkGalleryEmpty
	bookmarkGalleryUnsupported
	bookmarkGalleryFailed
)

func (s bookmarkGalleryState) String() string {
	switch s {
	case bookmarkGalleryUnloaded:
		return "unloaded"
	case bookmarkGalleryLoading:
		return "loading"
	case bookmarkGalleryLoadingMore:
		return "loading_more"
	case bookmarkGalleryReady:
		return "ready"
	case bookmarkGalleryEmpty:
		return "empty"
	case bookmarkGalleryUnsupported:
		return "unsupported"
	case bookmarkGalleryFailed:
		return "failed"
	default:
		return fmt.Sprintf("bookmarkGalleryState(%d)", int(s))
	}
}

type bookmarkGalleryGroupBy int

const (
	groupByNone bookmarkGalleryGroupBy = iota
	groupByWork
	groupBySource
)

type bookmarkGallerySort int

const (
	sortNewest bookmarkGallerySort = iota
	sortOldest
	sortWork
	sortPage
)

// BookmarkOriginalState describes the optional local original-image save state
// for one bookmark key.
type BookmarkOriginalState int

const (
	bookmarkOriginalNone BookmarkOriginalState = iota
	bookmarkOriginalSaving
	bookmarkOriginalSaved
	bookmarkOriginalDuplicate
	bookmarkOriginalFailed
)

// BookmarkJumpTarget identifies the exact bookmarked page on its original
// edition so opening it always lands on the saved 0-based page index.
type BookmarkJumpTarget struct {
	WorkID          int64
	MangaID         int
	SourceID        string
	ChapterID       int
	Page            int
	ChapterName     string
	ChapterMissing  bool
	SourceName      string
	SourceAvailable bool
	CreatedAt       time.Time
}

// BookmarkGalleryItem is a privacy-checked gallery entry prepared for UI use.
// It deliberately excludes server keys, tokens, cookies, auth headers, local
// filesystem paths, and raw image URLs.
type BookmarkGalleryItem struct {
	Key             bookmarkmedia.Key
	WorkID          int64
	MangaID         int
	Title           string
	ChapterID       int
	ChapterName     string
	ChapterMissing  bool
	SourceID        string
	SourceName      string
	SourceAvailable bool
	Page            int // 0-based page index
	CreatedAt       time.Time

	HasCover   bool
	NSFWReason marks.NSFWReason
	Blurred    bool

	HasLocalOriginal bool
	OriginalState    BookmarkOriginalState
	OriginalBytes    int64
	OriginalSavedAt  time.Time
	OriginalErr      error

	// Unexported sanitized relative server path and shared manga ref for cover caching.
	cover string
	manga *manga
}

// JumpTarget returns the exact localization target for this bookmark.
func (it BookmarkGalleryItem) JumpTarget() BookmarkJumpTarget {
	return BookmarkJumpTarget{
		WorkID:          it.WorkID,
		MangaID:         it.MangaID,
		SourceID:        it.SourceID,
		ChapterID:       it.ChapterID,
		Page:            it.Page,
		ChapterName:     it.ChapterName,
		ChapterMissing:  it.ChapterMissing,
		SourceName:      it.SourceName,
		SourceAvailable: it.SourceAvailable,
		CreatedAt:       it.CreatedAt,
	}
}

// BookmarkGalleryGroup holds deterministically ordered items for one group.
type BookmarkGalleryGroup struct {
	Key    string
	WorkID int64
	Label  string
	Source string
	Items  []BookmarkGalleryItem
}

type bookmarkGalleryFilter struct {
	WorkID  int64
	MangaID int
	Limit   int
}

func (f bookmarkGalleryFilter) sameScope(other bookmarkGalleryFilter) bool {
	return f.WorkID == other.WorkID && f.MangaID == other.MangaID
}

func (f bookmarkGalleryFilter) pageSize() int {
	if f.Limit > 0 {
		return f.Limit
	}
	return bookmarkGalleryPageSize
}

type bookmarkMangaMeta struct {
	title      string
	cover      string // sanitized opaque server path starting with "/"
	sourceID   string
	sourceName string
}

type bmPendingDeleteKey struct {
	dir string
	key bookmarkmedia.Key
}

type bookmarkMediaItemState struct {
	seq    uint64
	state  BookmarkOriginalState
	err    error
	cancel context.CancelFunc
}

type bookmarkGallery struct {
	state      bookmarkGalleryState
	seq        uint64
	cancelLoad context.CancelFunc

	filter  bookmarkGalleryFilter
	groupBy bookmarkGalleryGroupBy
	sortBy  bookmarkGallerySort

	raw        []backend.PageBookmark
	seen       map[bookmarkmedia.Key]struct{}
	meta       map[int]bookmarkMangaMeta
	metaFailed map[int]bool
	next       string
	hasMore    bool
	stale      bool
	err        error
	errMore    bool // err came from loading further pages, not the list itself.
	rev        int  // Changes with raw and meta, for views that keep what they built.
	// sizes tells which pages are wider than tall, as far as known: from the originals kept on this device, or once a
	// thumbnail arrives. wide is what the grid goes by. It follows sizes only on the way in, see arrangeBookmarkSpreads,
	// so that a page never takes another room while it shows.
	sizes, wide map[bookmarkmedia.Key]bool
	// paired tells which pages are half of a split spread. They are wide only while the reader joins those.
	paired        map[bookmarkmedia.Key]bool
	spreads       map[bookmarkmedia.Key]*bookmarkSpread
	spreadBytes   int
	spreadSeenSeq uint64
	spreadSlots   chan struct{}

	removeOps int

	media       *bookmarkmedia.Store
	mediaOwner  string
	mediaRoot   string
	mediaSeq    uint64
	mediaStates map[bookmarkmedia.Key]bookmarkMediaItemState

	// beforeOriginalCommit is a test hook run on the save worker just before
	// the store commit; nil in production.
	beforeOriginalCommit func()
}

type bookmarkGallerySnapshot struct {
	State          bookmarkGalleryState
	Items          []BookmarkGalleryItem
	Groups         []BookmarkGalleryGroup
	TotalLoaded    int
	HiddenCount    int
	PrivacyPending bool
	HasMore        bool
	Stale          bool
	Removing       bool
	Err            error
	MediaErr       error
	MateMediaErr   error
	Filter         bookmarkGalleryFilter
	GroupBy        bookmarkGalleryGroupBy
	Sort           bookmarkGallerySort
}

type bookmarkSpreadInfo struct {
	ActualPage int
	SpreadPos  int
	IsSpread   bool
	Pages      []int
}

type bookmarkRemovalTarget struct {
	MangaID   int
	ChapterID int
	Pages     []int
}

type bookmarkChapterRemovalResult struct {
	MangaID   int
	ChapterID int
	Removed   []int
	Skipped   []int
	Remaining []int
	Err       error
}

type bookmarkRemovalResult struct {
	Succeeded []bookmarkChapterRemovalResult
	Failed    []bookmarkChapterRemovalResult
	Busy      []bookmarkChapterRemovalResult
}

func (r bookmarkRemovalResult) Partial() bool {
	return len(r.Succeeded) > 0 && (len(r.Failed) > 0 || len(r.Busy) > 0)
}

type bookmarkOriginalResult struct {
	Key     bookmarkmedia.Key
	State   BookmarkOriginalState
	Entry   bookmarkmedia.Entry
	Created bool
	Err     error
}

type bookmarkGalleryFetchResult struct {
	items      []backend.PageBookmark
	meta       map[int]bookmarkMangaMeta
	metaFailed map[int]bool
	sizes      map[bookmarkmedia.Key]bool
	paired     map[bookmarkmedia.Key]bool
	next       string
	err        error
}

// bookmarkKeyOf maps a backend bookmark entry to the single canonical
// (MangaID, ChapterID, Page) identity shared with internal/bookmarkmedia.
func bookmarkKeyOf(item backend.PageBookmark) bookmarkmedia.Key {
	return bookmarkmedia.Key{
		MangaID:   item.MangaID,
		ChapterID: item.ChapterID,
		Page:      item.Page,
	}
}

// resolveSpreadBookmarkPage validates and returns the actual 0-based page index
// selected inside a single- or dual-page spread (works for both LTR and RTL).
func resolveSpreadBookmarkPage(spreadPages []int, selectedPage int) (int, bool) {
	if len(spreadPages) == 0 || selectedPage < 0 {
		return 0, false
	}
	for _, p := range spreadPages {
		if p < 0 {
			continue
		}
		if p == selectedPage {
			return selectedPage, true
		}
	}
	return 0, false
}

// resolveBookmarkSpread returns spread positioning details for selectedPage
// while preserving its actual 0-based page index.
func resolveBookmarkSpread(spreadPages []int, selectedPage int) (bookmarkSpreadInfo, bool) {
	if len(spreadPages) == 0 || selectedPage < 0 {
		return bookmarkSpreadInfo{}, false
	}
	for i, p := range spreadPages {
		if p < 0 {
			continue
		}
		if p == selectedPage {
			return bookmarkSpreadInfo{
				ActualPage: selectedPage,
				SpreadPos:  i,
				IsSpread:   len(spreadPages) > 1,
				Pages:      slices.Clone(spreadPages),
			}, true
		}
	}
	return bookmarkSpreadInfo{}, false
}

func (a *app) ensureBookmarkGallery() *bookmarkGallery {
	if a.bookmarkGallery == nil {
		a.bookmarkGallery = &bookmarkGallery{
			state:       bookmarkGalleryUnloaded,
			seen:        map[bookmarkmedia.Key]struct{}{},
			meta:        map[int]bookmarkMangaMeta{},
			metaFailed:  map[int]bool{},
			mediaStates: map[bookmarkmedia.Key]bookmarkMediaItemState{},
		}
	}
	return a.bookmarkGallery
}

func (g *bookmarkGallery) cancelInflightLoad() {
	g.seq++
	if g.cancelLoad != nil {
		g.cancelLoad()
		g.cancelLoad = nil
	}
}

func retireBookmarkMedia(g *bookmarkGallery) {
	if g == nil {
		return
	}
	for _, ms := range g.mediaStates {
		if ms.cancel != nil {
			ms.cancel()
		}
	}
	g.mediaStates = map[bookmarkmedia.Key]bookmarkMediaItemState{}
	g.media, g.mediaOwner, g.mediaRoot = nil, "", ""
}

func (a *app) pendingBookmarkDelete(dir string, key bookmarkmedia.Key) <-chan struct{} {
	if a.bmPendingDeletes == nil || dir == "" {
		return nil
	}
	pk := bmPendingDeleteKey{dir: dir, key: key}
	ch := a.bmPendingDeletes[pk]
	if ch == nil {
		return nil
	}
	select {
	case <-ch:
		delete(a.bmPendingDeletes, pk)
		return nil
	default:
		return ch
	}
}

func (a *app) resetBookmarkGallery() {
	if g := a.bookmarkGallery; g != nil {
		g.cancelInflightLoad()
		for k := range g.spreads {
			g.deleteSpread(k)
		}
		retireBookmarkMedia(g)
		g.mediaStates = nil
	}
	for pk, ch := range a.bmPendingDeletes {
		select {
		case <-ch:
			delete(a.bmPendingDeletes, pk)
		default:
		}
	}
	a.bookmarkGallery = nil
}

func (a *app) markBookmarkGalleryStale() {
	g := a.bookmarkGallery
	if g == nil {
		return
	}
	g.stale = true
	if g.state == bookmarkGalleryLoading || g.state == bookmarkGalleryLoadingMore {
		g.cancelInflightLoad()
		if len(g.raw) > 0 {
			g.state = bookmarkGalleryReady
		} else {
			g.state = bookmarkGalleryUnloaded
		}
	}
}

func (a *app) cancelBookmarkGalleryLoad() {
	g := a.bookmarkGallery
	if g == nil {
		return
	}
	if g.state != bookmarkGalleryLoading && g.state != bookmarkGalleryLoadingMore {
		return
	}
	wasMore := g.state == bookmarkGalleryLoadingMore
	g.cancelInflightLoad()
	if wasMore || len(g.raw) > 0 {
		g.state = bookmarkGalleryReady
	} else {
		g.state = bookmarkGalleryUnloaded
	}
}

func (a *app) loadBookmarkGallery(filter bookmarkGalleryFilter, more bool) {
	g := a.ensureBookmarkGallery()
	if a.conn == nil || a.sessionCtx == nil {
		g.cancelInflightLoad()
		g.state = bookmarkGalleryFailed
		g.err = errBookmarkNoSession
		return
	}
	if more {
		if !g.hasMore || g.next == "" {
			return
		}
		if g.state == bookmarkGalleryLoading || g.state == bookmarkGalleryLoadingMore || g.state == bookmarkGalleryUnsupported {
			return
		}
		// Preserve active scope filters when passing Next back as Cursor.
		filter = g.filter
		g.state = bookmarkGalleryLoadingMore
		g.err = nil
	} else {
		if !g.filter.sameScope(filter) {
			g.raw = nil
			g.seen = map[bookmarkmedia.Key]struct{}{}
			g.meta = map[int]bookmarkMangaMeta{}
			g.metaFailed = map[int]bool{}
			g.next = ""
			g.hasMore = false
		}
		g.filter = filter
		g.stale = false
		g.err = nil
		g.state = bookmarkGalleryLoading
	}

	g.cancelInflightLoad()
	seq := g.seq
	gen := a.gen
	conn := a.conn
	reqCtx, cancel := context.WithCancel(a.sessionCtx)
	g.cancelLoad = cancel

	cursor := ""
	var seenSnapshot map[bookmarkmedia.Key]struct{}
	knownMeta := map[int]struct{}{}
	if more {
		cursor = g.next
		seenSnapshot = maps.Clone(g.seen)
		for id := range g.meta {
			knownMeta[id] = struct{}{}
		}
	} else {
		seenSnapshot = map[bookmarkmedia.Key]struct{}{}
	}
	// A refresh reads as far as the list already goes; a shorter one would drop the page someone returns to.
	atLeast := 0
	if !more {
		atLeast = len(g.raw)
	}
	media, _ := a.bookmarkMediaStore()
	mates, _ := a.bookmarkMateStore()
	sizes := maps.Clone(g.sizes)
	if sizes == nil {
		sizes = map[bookmarkmedia.Key]bool{}
	}

	a.later(func() func() {
		defer cancel()
		res := fetchBookmarkGalleryBatch(reqCtx, conn, filter, cursor, seenSnapshot, knownMeta, !more, atLeast)
		if res.err == nil {
			res.sizes = widePages(reqCtx, media, res.items, sizes)
			res.paired = pairedPages(mates, res.items)
		}
		return func() {
			if gen != a.gen || g != a.bookmarkGallery || seq != g.seq {
				return
			}
			g.cancelLoad = nil
			if res.err != nil {
				switch {
				case errors.Is(res.err, context.Canceled):
					if more || len(g.raw) > 0 {
						g.state = bookmarkGalleryReady
					} else {
						g.state = bookmarkGalleryUnloaded
					}
				case errors.Is(res.err, backend.ErrNotSupported):
					g.state = bookmarkGalleryUnsupported
					g.err = res.err
					g.hasMore = false
					g.next = ""
				default:
					g.state = bookmarkGalleryFailed
					g.err, g.errMore = res.err, more
					g.stale = true
				}
				return
			}

			before := maps.Clone(g.seen)
			if !more {
				g.meta = map[int]bookmarkMangaMeta{}
				g.metaFailed = map[int]bool{}
				g.raw = nil
				g.seen = map[bookmarkmedia.Key]struct{}{}
			} else {
				if g.meta == nil {
					g.meta = map[int]bookmarkMangaMeta{}
				}
				if g.metaFailed == nil {
					g.metaFailed = map[int]bool{}
				}
			}
			for id, m := range res.meta {
				g.meta[id] = m
				delete(g.metaFailed, id)
			}
			for id, failed := range res.metaFailed {
				if failed {
					g.metaFailed[id] = true
				}
			}
			for _, it := range res.items {
				key := bookmarkKeyOf(it)
				if !key.Valid() {
					continue
				}
				if _, dup := g.seen[key]; dup {
					continue
				}
				g.seen[key] = struct{}{}
				g.raw = append(g.raw, it)
			}
			if g.sizes == nil {
				g.sizes = map[bookmarkmedia.Key]bool{}
			}
			maps.Copy(g.sizes, res.sizes)
			for key := range res.paired {
				if _, known := g.paired[key]; !known {
					a.pairBookmark(key, true)
				}
			}
			wide := a.bookmarkRooms()
			for key := range g.seen {
				if _, had := before[key]; had && a.bookmarksOpen() {
					wide[key] = g.wide[key] // Pages on screen keep the room they have.
				}
			}
			g.wide = wide
			g.rev++
			g.next = res.next
			g.hasMore = res.next != ""
			g.err = nil
			g.stale = false
			if !more {
				a.clearFailedBookmarkThumbs()
			}
			if len(g.raw) == 0 && !g.hasMore {
				g.state = bookmarkGalleryEmpty
			} else {
				g.state = bookmarkGalleryReady
			}
		}
	})
}

func fetchBookmarkGalleryBatch(
	ctx context.Context,
	conn backend.Conn,
	filter bookmarkGalleryFilter,
	startCursor string,
	seen map[bookmarkmedia.Key]struct{},
	knownMeta map[int]struct{},
	checkSupport bool,
	atLeast int,
) bookmarkGalleryFetchResult {
	pb, ok := conn.(backend.PageBookmarks)
	if !ok {
		return bookmarkGalleryFetchResult{err: backend.ErrNotSupported}
	}
	if checkSupport {
		supported, err := pb.PageBookmarksSupported(ctx)
		if err != nil {
			return bookmarkGalleryFetchResult{err: err}
		}
		if !supported {
			return bookmarkGalleryFetchResult{err: backend.ErrNotSupported}
		}
	}

	limit := filter.pageSize()
	want := max(limit, atLeast)
	cursor := startCursor
	seenCursors := map[string]struct{}{}
	if cursor != "" {
		seenCursors[cursor] = struct{}{}
	}

	var items []backend.PageBookmark
	var next string
	for hops := 0; hops < bookmarkGalleryMaxHops; hops++ {
		if err := ctx.Err(); err != nil {
			return bookmarkGalleryFetchResult{err: err}
		}
		page, err := pb.PageBookmarks(ctx, backend.PageBookmarkQuery{
			WorkID:  filter.WorkID,
			MangaID: filter.MangaID,
			Cursor:  cursor,
			Limit:   limit,
		})
		if err != nil {
			return bookmarkGalleryFetchResult{err: err}
		}
		for _, it := range page.Items {
			key := bookmarkKeyOf(it)
			if !key.Valid() {
				continue
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			items = append(items, it)
		}

		next = page.Next
		if next == "" {
			break
		}
		if _, repeated := seenCursors[next]; repeated {
			return bookmarkGalleryFetchResult{err: errBookmarkCursorLoop}
		}
		seenCursors[next] = struct{}{}
		cursor = next
		if len(items) >= want {
			break
		}
		if hops == bookmarkGalleryMaxHops-1 && len(items) == 0 {
			return bookmarkGalleryFetchResult{err: errBookmarkMaxHops}
		}
	}

	meta, metaFailed := fetchMissingBookmarkMeta(ctx, conn, items, knownMeta)
	if err := ctx.Err(); err != nil {
		return bookmarkGalleryFetchResult{err: err}
	}
	return bookmarkGalleryFetchResult{
		items:      items,
		meta:       meta,
		metaFailed: metaFailed,
		next:       next,
	}
}

// pairedPages tells for which items the other half of a spread is stored. A half stored for the page after next counts
// too; comparing the pages, once they show, settles that.
func pairedPages(mates *bookmarkmedia.Store, items []backend.PageBookmark) map[bookmarkmedia.Key]bool {
	if mates == nil {
		return nil
	}
	out := map[bookmarkmedia.Key]bool{}
	for _, it := range items {
		key := bookmarkKeyOf(it)
		for _, by := range []int{-1, 1} {
			if _, ok := mates.Lookup(bookmarkNeighbor(key, by)); ok {
				out[key] = true
			}
		}
	}
	return out
}

// widePages adds the pages of items kept on this device to known, with whether they are wider than tall.
func widePages(ctx context.Context, st *bookmarkmedia.Store, items []backend.PageBookmark, known map[bookmarkmedia.Key]bool) map[bookmarkmedia.Key]bool {
	if st == nil {
		return known
	}
	for _, it := range items {
		if ctx.Err() != nil {
			break
		}
		key := bookmarkKeyOf(it)
		if _, ok := known[key]; ok {
			continue
		}
		data, _, err := st.OpenImage(key)
		if err != nil {
			continue
		}
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			known[key] = cfg.Width > cfg.Height
		}
	}
	return known
}

// fetchMissingBookmarkMeta batch-fetches MangaSummaries once per unique MangaID
// in the batch to avoid N+1 requests.
func fetchMissingBookmarkMeta(
	ctx context.Context,
	conn backend.Conn,
	items []backend.PageBookmark,
	knownMeta map[int]struct{},
) (map[int]bookmarkMangaMeta, map[int]bool) {
	if len(items) == 0 {
		return nil, nil
	}
	need := map[int]struct{}{}
	for _, it := range items {
		if it.MangaID <= 0 {
			continue
		}
		if _, have := knownMeta[it.MangaID]; have {
			continue
		}
		need[it.MangaID] = struct{}{}
	}
	if len(need) == 0 {
		return nil, nil
	}
	ids := make([]int, 0, len(need))
	for id := range need {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	summaries, err := conn.MangaSummaries(ctx, ids)
	if err != nil {
		failed := make(map[int]bool, len(ids))
		for _, id := range ids {
			failed[id] = true
		}
		return nil, failed
	}
	out := make(map[int]bookmarkMangaMeta, len(summaries))
	for _, s := range summaries {
		if s.ID <= 0 {
			continue
		}
		out[s.ID] = bookmarkMangaMeta{
			title:      s.Title,
			cover:      sanitizeCoverPath(s.Cover),
			sourceID:   s.SourceID,
			sourceName: s.SourceName,
		}
	}
	return out, nil
}

// bookmarkGalleryView projects loaded bookmarks through privacy/NSFW checks,
// local original-image status, sorting, and grouping. Hidden items are omitted
// completely so no titles, covers, or group labels leak.
func (a *app) bookmarkGalleryView() bookmarkGallerySnapshot {
	g := a.bookmarkGallery
	if g == nil {
		return bookmarkGallerySnapshot{
			State:          bookmarkGalleryUnloaded,
			PrivacyPending: a.homeHidePending(),
		}
	}

	snap := bookmarkGallerySnapshot{
		State:          g.state,
		PrivacyPending: a.homeHidePending(),
		HasMore:        g.hasMore,
		Stale:          g.stale,
		Removing:       g.removeOps > 0,
		Err:            g.err,
		Filter:         g.filter,
		GroupBy:        g.groupBy,
		Sort:           g.sortBy,
	}

	st, mediaErr := a.bookmarkMediaStore()
	_, mateMediaErr := a.bookmarkMateStore()
	snap.MediaErr = mediaErr
	snap.MateMediaErr = mateMediaErr

	hideNSFW := a.nsfwHides() && !a.nsfwRevealed
	anyMarkedSource := false
	if hideNSFW {
		anyMarkedSource = hasAnyMarkedSource(a.nsfwMarks())
	}

	items := make([]BookmarkGalleryItem, 0, len(g.raw))
	for _, raw := range g.raw {
		meta := g.meta[raw.MangaID]
		sourceID := raw.SourceID
		if sourceID == "" {
			sourceID = meta.sourceID
		}
		// Probe privacy via the library entry or a stack-local manga value so
		// hidden items never pollute a.strays.
		lib := a.mangaByID(raw.MangaID)
		var probe *manga
		if lib != nil {
			probe = lib
		} else {
			if hideNSFW && sourceID == "" && (anyMarkedSource || g.metaFailed[raw.MangaID]) {
				snap.PrivacyPending = true
				snap.HiddenCount++
				continue
			}
			probe = &manga{id: raw.MangaID, source: sourceID}
		}
		if a.homeHidden(probe) {
			snap.HiddenCount++
			continue
		}

		title := raw.Title
		if title == "" {
			title = meta.title
		}
		sourceName := raw.SourceName
		if sourceName == "" {
			sourceName = meta.sourceName
		}
		cover := sanitizeCoverPath(meta.cover)
		ref := lib
		if ref == nil {
			ref = a.strayFrom(a.mangaRef(raw.MangaID, title, cover), sourceID)
			if ref.title == "" && title != "" {
				ref.title = title
				ref.search = strings.ToLower(title)
			}
			if ref.path == "" && cover != "" {
				ref.path = cover
			}
		}
		if cover == "" {
			cover = sanitizeCoverPath(ref.path)
		}

		key := bookmarkKeyOf(raw)
		it := BookmarkGalleryItem{
			Key:             key,
			WorkID:          raw.WorkID,
			MangaID:         raw.MangaID,
			Title:           title,
			ChapterID:       raw.ChapterID,
			ChapterName:     raw.ChapterName,
			ChapterMissing:  raw.ChapterMissing,
			SourceID:        sourceID,
			SourceName:      sourceName,
			SourceAvailable: raw.SourceAvailable,
			Page:            raw.Page,
			CreatedAt:       raw.CreatedAt,
			HasCover:        cover != "",
			NSFWReason:      a.nsfwReason(ref),
			Blurred:         a.nsfwBlurred(ref),
			cover:           cover,
			manga:           ref,
		}

		if st != nil {
			if entry, ok := st.Lookup(key); ok {
				it.HasLocalOriginal = true
				it.OriginalBytes = entry.Bytes
				it.OriginalSavedAt = entry.SavedAt
			}
		}
		if ms, ok := g.mediaStates[key]; ok && ms.state != bookmarkOriginalNone {
			it.OriginalState = ms.state
			it.OriginalErr = ms.err
		} else if it.HasLocalOriginal {
			it.OriginalState = bookmarkOriginalSaved
		}
		items = append(items, it)
	}

	sortBookmarkGalleryItems(items, g.sortBy)
	snap.Items = items
	snap.TotalLoaded = len(items)
	snap.Groups = groupBookmarkGalleryItems(items, g.groupBy)
	return snap
}

func hasAnyMarkedSource(k marks.NSFWMarks) bool {
	for _, on := range k.AdultSources {
		if on {
			return true
		}
	}
	for _, on := range k.Sources {
		if on {
			return true
		}
	}
	return false
}

func sortBookmarkGalleryItems(items []BookmarkGalleryItem, order bookmarkGallerySort) {
	slices.SortFunc(items, func(a, b BookmarkGalleryItem) int {
		switch order {
		case sortOldest:
			if c := compareBookmarkTime(a.CreatedAt, b.CreatedAt, false); c != 0 {
				return c
			}
		case sortWork:
			if (a.WorkID == 0) != (b.WorkID == 0) {
				if a.WorkID == 0 {
					return 1
				}
				return -1
			}
			if c := cmp.Compare(a.WorkID, b.WorkID); c != 0 {
				return c
			}
			if c := cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); c != 0 {
				return c
			}
		case sortPage:
			// Falls through to canonical (MangaID, ChapterID, Page) order below.
		default: // sortNewest
			if c := compareBookmarkTime(a.CreatedAt, b.CreatedAt, true); c != 0 {
				return c
			}
		}
		return compareBookmarkIdentity(a, b)
	})
}

// compareBookmarkTime keeps undated legacy bookmarks (zero CreatedAt) after
// dated ones in both newest-first and oldest-first views.
func compareBookmarkTime(a, b time.Time, desc bool) int {
	aZero, bZero := a.IsZero(), b.IsZero()
	if aZero != bZero {
		if aZero {
			return 1
		}
		return -1
	}
	if aZero {
		return 0
	}
	if desc {
		return b.Compare(a)
	}
	return a.Compare(b)
}

func compareBookmarkIdentity(a, b BookmarkGalleryItem) int {
	if c := cmp.Compare(a.MangaID, b.MangaID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.ChapterID, b.ChapterID); c != 0 {
		return c
	}
	return cmp.Compare(a.Page, b.Page)
}

func groupBookmarkGalleryItems(items []BookmarkGalleryItem, by bookmarkGalleryGroupBy) []BookmarkGalleryGroup {
	if len(items) == 0 {
		return nil
	}
	if by == groupByNone {
		return []BookmarkGalleryGroup{{
			Key:   "all",
			Items: slices.Clone(items),
		}}
	}

	var groups []BookmarkGalleryGroup
	index := map[string]int{}
	for _, it := range items {
		var key, label, source string
		var workID int64
		switch by {
		case groupByWork:
			if it.WorkID != 0 {
				key = fmt.Sprintf("work:%d", it.WorkID)
				workID = it.WorkID
			} else {
				key = fmt.Sprintf("manga:%d", it.MangaID)
			}
			label = it.Title
		case groupBySource:
			key = "source:" + it.SourceID
			source = it.SourceID
			label = it.SourceName
			if label == "" {
				label = it.SourceID
			}
		}
		idx, ok := index[key]
		if !ok {
			idx = len(groups)
			index[key] = idx
			groups = append(groups, BookmarkGalleryGroup{
				Key:    key,
				WorkID: workID,
				Label:  label,
				Source: source,
			})
		}
		groups[idx].Items = append(groups[idx].Items, it)
	}
	return groups
}

// removeBookmarkPages safely removes requested pages across chapters and works.
//
// Because SetPageBookmarks is a full-list replacement, it NEVER derives the new
// list from a partial backend.PageBookmarks gallery page: it uses either a
// verified writable live detail (pageMarksWritable) or a freshly fetched
// MangaDetail guarded by bookmarkSnapshot/restoreBookmarks fences.
func (a *app) removeBookmarkPages(targets []bookmarkRemovalTarget, done func(bookmarkRemovalResult)) {
	var res bookmarkRemovalResult
	finish := func() {
		sortRemovalResult(&res)
		if done != nil {
			done(res)
		}
	}

	grouped, invalid := groupRemovalTargets(targets)
	res.Failed = append(res.Failed, invalid...)
	if len(grouped) == 0 {
		finish()
		return
	}
	if a.conn == nil || a.sessionCtx == nil {
		for _, g := range grouped {
			for _, ch := range g.chapters {
				res.Failed = append(res.Failed, bookmarkChapterRemovalResult{
					MangaID:   g.mangaID,
					ChapterID: ch.chapterID,
					Err:       errBookmarkNoSession,
				})
			}
		}
		finish()
		return
	}
	if a.restoreMayWrite() {
		for _, g := range grouped {
			for _, ch := range g.chapters {
				res.Busy = append(res.Busy, bookmarkChapterRemovalResult{
					MangaID:   g.mangaID,
					ChapterID: ch.chapterID,
					Err:       errBookmarkRestoreRunning,
				})
			}
		}
		finish()
		return
	}

	a.bookmarkSnapshot()
	g := a.ensureBookmarkGallery()
	gen := a.gen
	conn, ctx := a.conn, a.sessionCtx

	type writeJob struct {
		mangaID   int
		chapterID int
		pages     []int
		live      *detail
	}
	var directJobs []writeJob
	var fetchGroups []mangaRemovalGroup

	for _, mg := range grouped {
		var toFetch []chapterRemovalGroup
		for _, ch := range mg.chapters {
			if a.bookmarks.pages[ch.chapterID].pending {
				res.Busy = append(res.Busy, bookmarkChapterRemovalResult{
					MangaID:   mg.mangaID,
					ChapterID: ch.chapterID,
					Err:       errBookmarkChapterPending,
				})
				continue
			}
			if live := a.findWritableDetailForChapter(mg.mangaID, ch.chapterID); live != nil {
				directJobs = append(directJobs, writeJob{
					mangaID:   mg.mangaID,
					chapterID: ch.chapterID,
					pages:     ch.pages,
					live:      live,
				})
				continue
			}
			toFetch = append(toFetch, ch)
		}
		if len(toFetch) > 0 {
			fetchGroups = append(fetchGroups, mangaRemovalGroup{
				mangaID:  mg.mangaID,
				chapters: toFetch,
			})
		}
	}

	remainingOps := len(directJobs) + len(fetchGroups)
	if remainingOps == 0 {
		finish()
		return
	}

	g.removeOps++
	settled := false
	stepDone := func() {
		remainingOps--
		if remainingOps == 0 && !settled {
			settled = true
			if g == a.bookmarkGallery && g.removeOps > 0 {
				g.removeOps--
			}
			finish()
		}
	}

	issueWrite := func(d *detail, mangaID, chapterID int, toRemove []int) {
		idx := d.indexOf(chapterID)
		if idx < 0 {
			a.releaseChapterPending(chapterID)
			res.Failed = append(res.Failed, bookmarkChapterRemovalResult{
				MangaID:   mangaID,
				ChapterID: chapterID,
				Err:       errBookmarkChapterMissing,
			})
			stepDone()
			return
		}
		remaining, removed, skipped := subtractBookmarkPages(d.chapters[idx].pageMarks, toRemove)
		if len(removed) == 0 {
			a.releaseChapterPending(chapterID)
			a.pruneRemovedBookmarks(mangaID, chapterID, skipped)
			res.Succeeded = append(res.Succeeded, bookmarkChapterRemovalResult{
				MangaID:   mangaID,
				ChapterID: chapterID,
				Skipped:   skipped,
				Remaining: remaining,
			})
			stepDone()
			return
		}
		if remaining == nil {
			remaining = []int{}
		}
		writePages := slices.Clone(remaining)
		a.later(func() func() {
			err := conn.SetPageBookmarks(ctx, chapterID, writePages)
			return func() {
				if gen != a.gen {
					return
				}
				state := a.bookmarks.pages[chapterID]
				state.pending = false
				since := a.bookmarks.revision
				if err == nil {
					a.bookmarks.revision++
					state.pages = slices.Clone(writePages)
					state.revision = a.bookmarks.revision
				}
				a.bookmarks.pages[chapterID] = state
				defer a.pageWritesSettled()

				if err != nil {
					if live := a.findLiveDetailForManga(mangaID); live != nil {
						a.distrustPageMarks(live, errors.Is(err, backend.ErrAccountUnknown))
					} else {
						// Fence future fetches without issuing a redundant refetch on a discarded transient detail.
						a.bookmarkSnapshot()
						a.bookmarks.revision++
						a.bookmarks.pagesDistrusted[mangaID] = a.bookmarks.revision
					}
					if g == a.bookmarkGallery {
						g.stale = true
					}
					res.Failed = append(res.Failed, bookmarkChapterRemovalResult{
						MangaID:   mangaID,
						ChapterID: chapterID,
						Err:       err,
					})
					stepDone()
					return
				}

				a.syncBookmarks(d, since)
				a.pruneRemovedBookmarks(mangaID, chapterID, removed)
				a.pruneRemovedBookmarks(mangaID, chapterID, skipped)
				a.deleteBookmarkMediaForPages(mangaID, chapterID, removed...)
				res.Succeeded = append(res.Succeeded, bookmarkChapterRemovalResult{
					MangaID:   mangaID,
					ChapterID: chapterID,
					Removed:   removed,
					Skipped:   skipped,
					Remaining: writePages,
				})
				stepDone()
			}
		})
	}

	// Mark all chapters pending upfront so concurrent toggles or restores cannot race.
	for _, job := range directJobs {
		a.markChapterPending(job.chapterID)
		issueWrite(job.live, job.mangaID, job.chapterID, job.pages)
	}

	for _, fg := range fetchGroups {
		fg := fg
		for _, ch := range fg.chapters {
			a.markChapterPending(ch.chapterID)
		}
		since := a.bookmarkSnapshot()
		restore := a.restoreMark()
		a.later(func() func() {
			detailResp, err := conn.MangaDetail(ctx, fg.mangaID, false)
			return func() {
				if gen != a.gen {
					return
				}
				if err != nil {
					for _, ch := range fg.chapters {
						a.releaseChapterPending(ch.chapterID)
						res.Failed = append(res.Failed, bookmarkChapterRemovalResult{
							MangaID:   fg.mangaID,
							ChapterID: ch.chapterID,
							Err:       err,
						})
					}
					stepDone()
					return
				}
				if detailResp.PageBookmarksUnknown {
					for _, ch := range fg.chapters {
						a.releaseChapterPending(ch.chapterID)
						res.Failed = append(res.Failed, bookmarkChapterRemovalResult{
							MangaID:   fg.mangaID,
							ChapterID: ch.chapterID,
							Err:       errBookmarkAccountUnknown,
						})
					}
					stepDone()
					return
				}
				if a.restoreMayWrite() || a.restoredSince(restore) {
					for _, ch := range fg.chapters {
						a.releaseChapterPending(ch.chapterID)
						res.Busy = append(res.Busy, bookmarkChapterRemovalResult{
							MangaID:   fg.mangaID,
							ChapterID: ch.chapterID,
							Err:       errBookmarkRestoreRunning,
						})
					}
					stepDone()
					return
				}

				transient := &detail{m: a.mangaRef(fg.mangaID, detailResp.Title, "")}
				transient.fill(detailResp)
				a.restoreBookmarks(transient, since)
				if !a.pageMarksWritable(transient) {
					for _, ch := range fg.chapters {
						a.releaseChapterPending(ch.chapterID)
						res.Failed = append(res.Failed, bookmarkChapterRemovalResult{
							MangaID:   fg.mangaID,
							ChapterID: ch.chapterID,
							Err:       errBookmarkChapterPending,
						})
					}
					stepDone()
					return
				}

				// Expand this fetch group into per-chapter write steps.
				remainingOps += len(fg.chapters) - 1
				for _, ch := range fg.chapters {
					issueWrite(transient, fg.mangaID, ch.chapterID, ch.pages)
				}
			}
		})
	}
}

func (a *app) markChapterPending(chapterID int) {
	a.bookmarkSnapshot()
	state := a.bookmarks.pages[chapterID]
	state.pending = true
	a.bookmarks.pages[chapterID] = state
}

func (a *app) releaseChapterPending(chapterID int) {
	state := a.bookmarks.pages[chapterID]
	state.pending = false
	a.bookmarks.pages[chapterID] = state
	a.pageWritesSettled()
}

func (a *app) pruneRemovedBookmarks(mangaID, chapterID int, pages []int) {
	g := a.bookmarkGallery
	if g == nil || len(pages) == 0 {
		return
	}
	// A load still in flight may have read the list before this removal reached
	// the server; applying it later would bring the pruned pages back.
	if g.state == bookmarkGalleryLoading || g.state == bookmarkGalleryLoadingMore {
		a.markBookmarkGalleryStale()
	}
	drop := make(map[bookmarkmedia.Key]struct{}, len(pages))
	for _, p := range pages {
		k := bookmarkmedia.Key{MangaID: mangaID, ChapterID: chapterID, Page: p}
		drop[k] = struct{}{}
		delete(g.seen, k)
	}
	g.raw = slices.DeleteFunc(g.raw, func(it backend.PageBookmark) bool {
		_, rm := drop[bookmarkKeyOf(it)]
		return rm
	})
	g.rev++
	if a.bookmarksShown() && !a.reduceMotion {
		a.history.marks.closeUp = a.now.Add(sideFold.Duration)
	}
	if g.state == bookmarkGalleryReady && len(g.raw) == 0 && !g.hasMore {
		g.state = bookmarkGalleryEmpty
	}
}

func (a *app) findWritableDetailForChapter(mangaID, chapterID int) *detail {
	for _, d := range a.liveDetails() {
		if d.m == nil || d.m.id != mangaID {
			continue
		}
		if a.pageMarksWritable(d) && d.indexOf(chapterID) >= 0 {
			return d
		}
	}
	return nil
}

func (a *app) findLiveDetailForManga(mangaID int) *detail {
	for _, d := range a.liveDetails() {
		if d.m != nil && d.m.id == mangaID {
			return d
		}
	}
	return nil
}

type chapterRemovalGroup struct {
	chapterID int
	pages     []int
}

type mangaRemovalGroup struct {
	mangaID  int
	chapters []chapterRemovalGroup
}

func groupRemovalTargets(targets []bookmarkRemovalTarget) ([]mangaRemovalGroup, []bookmarkChapterRemovalResult) {
	type chKey struct {
		mangaID   int
		chapterID int
	}
	merged := map[chKey][]int{}
	var invalid []bookmarkChapterRemovalResult
	for _, t := range targets {
		if t.MangaID <= 0 || t.ChapterID <= 0 {
			invalid = append(invalid, bookmarkChapterRemovalResult{
				MangaID:   t.MangaID,
				ChapterID: t.ChapterID,
				Err:       errBookmarkInvalidTarget,
			})
			continue
		}
		pages := normalizePageList(t.Pages)
		if len(pages) == 0 || slices.ContainsFunc(t.Pages, func(p int) bool { return p < 0 }) {
			invalid = append(invalid, bookmarkChapterRemovalResult{
				MangaID:   t.MangaID,
				ChapterID: t.ChapterID,
				Err:       errBookmarkInvalidTarget,
			})
			continue
		}
		k := chKey{mangaID: t.MangaID, chapterID: t.ChapterID}
		merged[k] = normalizePageList(append(merged[k], pages...))
	}

	byManga := map[int][]chapterRemovalGroup{}
	for k, pages := range merged {
		byManga[k.mangaID] = append(byManga[k.mangaID], chapterRemovalGroup{
			chapterID: k.chapterID,
			pages:     pages,
		})
	}
	out := make([]mangaRemovalGroup, 0, len(byManga))
	for mangaID, chs := range byManga {
		slices.SortFunc(chs, func(a, b chapterRemovalGroup) int {
			return cmp.Compare(a.chapterID, b.chapterID)
		})
		out = append(out, mangaRemovalGroup{
			mangaID:  mangaID,
			chapters: chs,
		})
	}
	slices.SortFunc(out, func(a, b mangaRemovalGroup) int {
		return cmp.Compare(a.mangaID, b.mangaID)
	})
	return out, invalid
}

func sortRemovalResult(res *bookmarkRemovalResult) {
	less := func(a, b bookmarkChapterRemovalResult) int {
		if c := cmp.Compare(a.MangaID, b.MangaID); c != 0 {
			return c
		}
		return cmp.Compare(a.ChapterID, b.ChapterID)
	}
	slices.SortFunc(res.Succeeded, less)
	slices.SortFunc(res.Failed, less)
	slices.SortFunc(res.Busy, less)
}

func subtractBookmarkPages(authoritative, toRemove []int) (remaining, removed, skipped []int) {
	auth := normalizePageList(authoritative)
	drop := make(map[int]struct{}, len(toRemove))
	for _, p := range normalizePageList(toRemove) {
		drop[p] = struct{}{}
	}
	for _, p := range auth {
		if _, rm := drop[p]; rm {
			removed = append(removed, p)
			delete(drop, p)
		} else {
			remaining = append(remaining, p)
		}
	}
	for p := range drop {
		skipped = append(skipped, p)
	}
	slices.Sort(skipped)
	return remaining, removed, skipped
}

func normalizePageList(pages []int) []int {
	var out []int
	for _, p := range pages {
		if p >= 0 && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// --- Optional local original-image storage (reusing internal/bookmarkmedia) ---

func (a *app) bookmarkMediaRoot() string {
	if a.cfg == nil || strings.TrimSpace(a.cfg.path) == "" {
		return ""
	}
	return filepath.Dir(a.cfg.path)
}

// bookmarkMediaStore lazily opens (and reuses per directory) the account-isolated
// original-image store. It never falls back to another account or an unresolved location.
func (a *app) bookmarkMediaStore() (*bookmarkmedia.Store, error) {
	g := a.ensureBookmarkGallery()
	root := a.bookmarkMediaRoot()
	owner := a.offlineOwner().Key()
	dir := bookmarkmedia.Dir(root, owner)
	if dir == "" {
		if g.media != nil || g.mediaOwner != "" || g.mediaRoot != "" {
			retireBookmarkMedia(g)
		}
		return nil, bookmarkmedia.ErrNoLocation
	}
	if g.media != nil && g.mediaOwner == owner && g.mediaRoot == root {
		err := g.media.ManifestError()
		if isRecoverableManifestErr(err) {
			a.maybeAutoRebuildBookmarkMedia(g.media)
		}
		return g.media, err
	}
	retireBookmarkMedia(g)
	if a.bmMediaStores == nil {
		a.bmMediaStores = map[string]*bookmarkmedia.Store{}
	}
	if st := a.bmMediaStores[dir]; st != nil {
		g.media, g.mediaOwner, g.mediaRoot = st, owner, root
		err := st.ManifestError()
		if isRecoverableManifestErr(err) {
			a.maybeAutoRebuildBookmarkMedia(st)
		}
		return st, err
	}
	st, err := bookmarkmedia.Open(root, owner)
	if st == nil {
		g.media, g.mediaOwner, g.mediaRoot = nil, owner, root
		return nil, err
	}
	a.bmMediaStores[dir] = st
	g.media, g.mediaOwner, g.mediaRoot = st, owner, root
	merr := st.ManifestError()
	if isRecoverableManifestErr(merr) {
		a.maybeAutoRebuildBookmarkMedia(st)
	}
	return st, merr
}

type bookmarkMediaHealth struct {
	MainErr        error
	MateErr        error
	Recoverable    bool
	UnsupportedVer bool
	Unquarantined  bool
	Rebuilding     bool
}

type bookmarkMediaBannerKey struct {
	shown       bool
	canRebuild  bool
	rebuilding  bool
	text        string
	actionLabel string
}

func isRecoverableManifestErr(err error) bool {
	var me *bookmarkmedia.ManifestError
	return errors.As(err, &me) && me.Quarantined && !me.UnsupportedVer
}

func isUnsupportedManifestErr(err error) bool {
	var me *bookmarkmedia.ManifestError
	return errors.As(err, &me) && me.UnsupportedVer
}

func isUnquarantinedManifestErr(err error) bool {
	var me *bookmarkmedia.ManifestError
	return errors.As(err, &me) && !me.Quarantined && !me.UnsupportedVer
}

func (a *app) bookmarkMediaHealth() bookmarkMediaHealth {
	mainSt, mainErr := a.bookmarkMediaStore()
	mateSt, mateErr := a.bookmarkMateStore()
	// Ignore ErrNoLocation when no config path or owner is configured.
	if errors.Is(mainErr, bookmarkmedia.ErrNoLocation) {
		mainErr = nil
	}
	if errors.Is(mateErr, bookmarkmedia.ErrNoLocation) {
		mateErr = nil
	}
	h := bookmarkMediaHealth{
		MainErr:        mainErr,
		MateErr:        mateErr,
		Recoverable:    isRecoverableManifestErr(mainErr) || isRecoverableManifestErr(mateErr),
		UnsupportedVer: isUnsupportedManifestErr(mainErr) || isUnsupportedManifestErr(mateErr),
		Unquarantined:  isUnquarantinedManifestErr(mainErr) || isUnquarantinedManifestErr(mateErr),
	}
	if mainSt != nil && a.bmMediaRebuilding[mainSt.Dir()] {
		h.Rebuilding = true
	}
	if mateSt != nil && a.bmMediaRebuilding[mateSt.Dir()] {
		h.Rebuilding = true
	}
	return h
}

func (a *app) bookmarkMediaBanner(m locales.Messages) bookmarkMediaBannerKey {
	h := a.bookmarkMediaHealth()
	switch {
	case h.Recoverable:
		label := m.BookmarkMediaRebuild()
		if h.Rebuilding {
			label = m.BookmarkMediaRebuilding()
		}
		return bookmarkMediaBannerKey{
			shown:       true,
			canRebuild:  true,
			rebuilding:  h.Rebuilding,
			text:        m.BookmarkMediaCorrupt(),
			actionLabel: label,
		}
	case h.UnsupportedVer:
		return bookmarkMediaBannerKey{
			shown: true,
			text:  m.BookmarkMediaUnsupportedVersion(),
		}
	case h.Unquarantined:
		return bookmarkMediaBannerKey{
			shown: true,
			text:  m.BookmarkMediaQuarantineFailed(),
		}
	default:
		return bookmarkMediaBannerKey{}
	}
}

// maybeAutoRebuildBookmarkMedia triggers at most one background Rebuild per
// directory when Open quarantined a corrupt manifest, avoiding retry loops on
// read-only disks while leaving manual rebuild available.
func (a *app) maybeAutoRebuildBookmarkMedia(st *bookmarkmedia.Store) {
	if st == nil || st.Dir() == "" || a.post == nil {
		return
	}
	if !isRecoverableManifestErr(st.ManifestError()) {
		return
	}
	dir := st.Dir()
	if a.bmMediaAutoTried[dir] || a.bmMediaRebuilding[dir] {
		return
	}
	if a.bmMediaAutoTried == nil {
		a.bmMediaAutoTried = map[string]bool{}
	}
	a.bmMediaAutoTried[dir] = true
	a.startBookmarkMediaRebuild([]*bookmarkmedia.Store{st}, false)
}

// rebuildBookmarkMediaStores manually rebuilds any current-account bookmark media
// store whose manifest was quarantined. Unsupported newer versions and manifests
// that failed to quarantine are never overwritten.
func (a *app) rebuildBookmarkMediaStores() {
	mainSt, mainErr := a.bookmarkMediaStore()
	mateSt, mateErr := a.bookmarkMateStore()
	var targets []*bookmarkmedia.Store
	if mainSt != nil && isRecoverableManifestErr(mainErr) {
		targets = append(targets, mainSt)
	}
	if mateSt != nil && isRecoverableManifestErr(mateErr) {
		targets = append(targets, mateSt)
	}
	a.startBookmarkMediaRebuild(targets, true)
}

func (a *app) startBookmarkMediaRebuild(targets []*bookmarkmedia.Store, manual bool) {
	if a.post == nil || len(targets) == 0 {
		return
	}
	var pending []*bookmarkmedia.Store
	seen := map[string]struct{}{}
	for _, st := range targets {
		if st == nil {
			continue
		}
		dir := st.Dir()
		if dir == "" {
			continue
		}
		if _, dup := seen[dir]; dup {
			continue
		}
		if !isRecoverableManifestErr(st.ManifestError()) || a.bmMediaRebuilding[dir] {
			continue
		}
		seen[dir] = struct{}{}
		pending = append(pending, st)
	}
	if len(pending) == 0 {
		return
	}
	if a.bmMediaRebuilding == nil {
		a.bmMediaRebuilding = map[string]bool{}
	}
	dirs := make([]string, 0, len(pending))
	for _, st := range pending {
		dir := st.Dir()
		a.bmMediaRebuilding[dir] = true
		dirs = append(dirs, dir)
	}
	owner := a.offlineOwner().Key()
	root := a.bookmarkMediaRoot()
	mateDir := bookmarkmedia.Dir(bookmarkMateRoot(root), owner)
	gen := a.gen
	ctx := a.sessionCtx

	a.bmMediaWork.Add(1)
	a.later(func() func() {
		defer a.bmMediaWork.Done()
		var rebuiltAny bool
		var rebuiltMate *bookmarkmedia.Store
		var rebuiltCount int
		var firstErr error
		for _, st := range pending {
			if ctx != nil && ctx.Err() != nil {
				return nil
			}
			if !isRecoverableManifestErr(st.ManifestError()) {
				continue
			}
			n, err := st.Rebuild()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			rebuiltAny = true
			rebuiltCount += n
			if mateDir != "" && st.Dir() == mateDir {
				rebuiltMate = st
			}
		}
		return func() {
			if gen != a.gen {
				return
			}
			for _, dir := range dirs {
				delete(a.bmMediaRebuilding, dir)
			}
			if owner != a.offlineOwner().Key() || root != a.bookmarkMediaRoot() {
				touch()
				return
			}
			if rebuiltAny {
				a.resetBookmarkThumbs()
				if g := a.bookmarkGallery; g != nil {
					for k := range g.spreads {
						g.deleteSpread(k)
					}
					if rebuiltMate != nil {
						g.paired = pairedPages(rebuiltMate, g.raw)
						if !a.bookmarksOpen() {
							a.arrangeBookmarkSpreads()
						}
						if (g.state == bookmarkGalleryLoading || g.state == bookmarkGalleryLoadingMore) && a.conn != nil && a.sessionCtx != nil {
							a.loadBookmarkGallery(g.filter, false)
						}
					}
					g.rev++
				}
				if manual {
					a.scanStorage()
				} else {
					a.refreshStorageIfShown()
				}
			}
			if manual {
				m := a.messages()
				if firstErr != nil {
					a.fail(m.BookmarkMediaRebuildFailed(errorDetail(m, firstErr)))
				} else if rebuiltAny {
					a.say(m.BookmarkMediaRebuildDone(rebuiltCount))
				}
			}
			touch()
		}
	})
}

// saveBookmarkOriginal fetches the target page image and persists it in the
// account-scoped bookmarkmedia store, tracking saving/saved/duplicate/failed state.
func (a *app) saveBookmarkOriginal(ctx context.Context, item BookmarkGalleryItem, done func(bookmarkOriginalResult)) {
	key := item.Key
	if !key.Valid() {
		key = bookmarkmedia.Key{MangaID: item.MangaID, ChapterID: item.ChapterID, Page: item.Page}
	}
	finish := func(res bookmarkOriginalResult) {
		if done != nil {
			done(res)
		}
	}
	if !key.Valid() {
		finish(bookmarkOriginalResult{Key: key, State: bookmarkOriginalFailed, Err: bookmarkmedia.ErrInvalidKey})
		return
	}

	g := a.ensureBookmarkGallery()
	if g.mediaStates == nil {
		g.mediaStates = map[bookmarkmedia.Key]bookmarkMediaItemState{}
	}
	if cur := g.mediaStates[key]; cur.state == bookmarkOriginalSaving {
		finish(bookmarkOriginalResult{Key: key, State: bookmarkOriginalSaving})
		return
	}

	st, storeErr := a.bookmarkMediaStore()
	if st == nil {
		finish(bookmarkOriginalResult{Key: key, State: bookmarkOriginalFailed, Err: storeErr})
		return
	}
	waitDel := a.pendingBookmarkDelete(st.Dir(), key)
	// If already saved locally (even offline or when source is unavailable), mark duplicate without hitting the network.
	if waitDel == nil && st.Has(key) {
		if entry, ok := st.Lookup(key); ok {
			g.mediaSeq++
			g.mediaStates[key] = bookmarkMediaItemState{seq: g.mediaSeq, state: bookmarkOriginalDuplicate}
			finish(bookmarkOriginalResult{Key: key, State: bookmarkOriginalDuplicate, Entry: entry, Created: false})
			return
		}
	}
	if storeErr != nil {
		finish(bookmarkOriginalResult{Key: key, State: bookmarkOriginalFailed, Err: storeErr})
		return
	}
	if item.ChapterMissing {
		g.mediaSeq++
		g.mediaStates[key] = bookmarkMediaItemState{seq: g.mediaSeq, state: bookmarkOriginalFailed, err: errBookmarkChapterMissing}
		finish(bookmarkOriginalResult{Key: key, State: bookmarkOriginalFailed, Err: errBookmarkChapterMissing})
		return
	}
	if a.conn == nil || a.sessionCtx == nil {
		g.mediaSeq++
		g.mediaStates[key] = bookmarkMediaItemState{seq: g.mediaSeq, state: bookmarkOriginalFailed, err: errBookmarkNoSession}
		finish(bookmarkOriginalResult{Key: key, State: bookmarkOriginalFailed, Err: errBookmarkNoSession})
		return
	}

	g.mediaSeq++
	reqSeq := g.mediaSeq
	baseCtx := a.sessionCtx
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithCancel(baseCtx)
	g.mediaStates[key] = bookmarkMediaItemState{seq: reqSeq, state: bookmarkOriginalSaving, cancel: cancel}
	owner := g.mediaOwner
	gen := a.gen
	conn := a.conn
	commitHook := g.beforeOriginalCommit

	a.later(func() func() {
		defer cancel()
		stop := context.AfterFunc(ctx, cancel)
		defer stop()

		var res bookmarkOriginalResult
		res.Key = key

		pages, err := conn.ChapterPages(reqCtx, key.ChapterID)
		if err != nil {
			res.State, res.Err = bookmarkOriginalFailed, err
		} else if key.Page < 0 || key.Page >= len(pages) {
			res.State, res.Err = bookmarkOriginalFailed, errBookmarkPageOutOfRange
		} else if pages[key.Page] == "" {
			res.State, res.Err = bookmarkOriginalFailed, backend.ErrInvalidFilePath
		} else {
			data, err := conn.Fetch(reqCtx, pages[key.Page])
			if err != nil {
				res.State, res.Err = bookmarkOriginalFailed, err
			} else if len(data) == 0 {
				res.State, res.Err = bookmarkOriginalFailed, errBookmarkOriginalEmpty
			} else {
				if commitHook != nil {
					commitHook()
				}
				if waitDel != nil {
					select {
					case <-waitDel:
					case <-reqCtx.Done():
					}
				}
				// The store rechecks reqCtx under its lock, so deleteBookmarkMediaForPages
				// (cancel, then async DeleteContext) cannot be undone by this save committing late.
				entry, created, err := st.SaveContext(reqCtx, key, bookmarkmedia.Meta{
					WorkID:   item.WorkID,
					SourceID: item.SourceID,
					Ext:      pageExtFromPath(pages[key.Page]),
				}, data)
				if err != nil {
					res.State, res.Err = bookmarkOriginalFailed, err
				} else if created {
					res.State, res.Entry, res.Created = bookmarkOriginalSaved, entry, true
				} else {
					res.State, res.Entry, res.Created = bookmarkOriginalDuplicate, entry, false
				}
			}
		}

		return func() {
			if gen != a.gen || g != a.bookmarkGallery || g.mediaOwner != owner {
				return
			}
			if cur := g.mediaStates[key]; cur.seq != reqSeq {
				return
			}
			g.mediaStates[key] = bookmarkMediaItemState{seq: reqSeq, state: res.State, err: res.Err}
			finish(res)
		}
	})
}

// lookupBookmarkOriginal checks the account-scoped local original-image store
// without requiring an active connection or available source.
func (a *app) lookupBookmarkOriginal(key bookmarkmedia.Key) (entry bookmarkmedia.Entry, hasFile bool, ok bool) {
	st, _ := a.bookmarkMediaStore()
	if st == nil || !key.Valid() {
		return bookmarkmedia.Entry{}, false, false
	}
	entry, ok = st.Lookup(key)
	if !ok {
		return bookmarkmedia.Entry{}, false, false
	}
	return entry, st.Has(key), true
}

func (a *app) bookmarkMediaStats() (bookmarkmedia.Stats, error) {
	st, err := a.bookmarkMediaStore()
	if st == nil {
		return bookmarkmedia.Stats{}, err
	}
	return st.Stats(), err
}

func (a *app) cancelBookmarkOriginalSaves(keys ...bookmarkmedia.Key) {
	if g := a.bookmarkGallery; g != nil && g.mediaStates != nil {
		for _, k := range keys {
			if cur, tracked := g.mediaStates[k]; tracked {
				if cur.cancel != nil {
					cur.cancel()
				}
				g.mediaSeq++
				g.mediaStates[k] = bookmarkMediaItemState{seq: g.mediaSeq, state: bookmarkOriginalNone}
			}
		}
	}
}

func (a *app) exportBookmarkOriginal(key bookmarkmedia.Key, destDir, suggestedName string) (string, error) {
	st, err := a.bookmarkMediaStore()
	if st == nil {
		return "", err
	}
	return st.Export(key, destDir, suggestedName)
}

func sanitizeCoverPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return ""
	}
	if strings.ContainsAny(raw, "?#@\\\r\n\x00") || strings.Contains(raw, "://") {
		return ""
	}
	return raw
}

func pageExtFromPath(p string) string {
	clean, _, _ := strings.Cut(p, "?")
	clean, _, _ = strings.Cut(clean, "#")
	return path.Ext(clean)
}

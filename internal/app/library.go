package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// manga timestamps are in seconds; zero means absent.
type manga struct {
	id                  int
	work                *shelfWork // only set on grouped library cards
	title, author, path string
	search              string
	categories          []int // excludes the shelved category
	presets             []int // hidden Favorite and Read Later preset categories; they still count for category NSFW marks
	shelved             bool
	genre               []string
	filterTags          []string
	unread, downloaded  int
	added, read         int64
	updated             int64 // later of the latest chapter fetch and upload timestamps
	fetched             int64 // latest chapter fetch time; the favorite-update check after an absence does not use upload time
	total               int
	status              backend.MangaStatus
	source, sourceName  string
	// The home page uses these fields to distinguish unread works from hidden history and works only marked as read.
	readName     string
	readHiddenAt int64
	everRead     bool

	image     *ui.Bitmap
	requested bool
	// Stop animating the placeholder if this session could not fetch or decode the cover.
	coverFailed bool
	// Keep the fade state on the manga so rebuilding the tile cannot interrupt it. coverWaited means a tile saw it without a cover.
	coverWaited  bool
	coverShownAt time.Time
	// Enable disk caching only for library covers, using the server's cover version (coverStamp).
	// imageStamp and imagePath identify the bitmap on hand; a library refresh can update coverStamp and path in place before the bitmap changes.
	coverDisk                         bool
	coverStamp, imageStamp, imagePath string
	// tinted is false until a dominant color is available.
	hue, sat float32
	tinted   bool
	palette  flowPalette
}

type category struct {
	id        int
	name      string
	isDefault bool
}

type shelf struct {
	category int
	query    string
	sort     string
	desc     bool
	filter   shelfFilter
}

const allCategories = -1

type librarySort struct {
	key  string
	desc bool
	of   func(m *manga) int64 // nil sorts by title
}

// Keep zero-valued sort keys last in both directions, as in the web app.
var librarySorts = []librarySort{
	{"updated", true, func(m *manga) int64 { return m.updated }},
	{"read", true, func(m *manga) int64 { return m.read }},
	{"added", true, func(m *manga) int64 { return m.added }},
	{"title", false, nil},
	{"unread", true, func(m *manga) int64 { return int64(m.unread) }},
}

func librarySortLabel(m locales.Messages, key string) string {
	switch key {
	case "read":
		return m.LibrarySortRead()
	case "added":
		return m.LibrarySortAdded()
	case "title":
		return m.LibrarySortTitle()
	case "unread":
		return m.LibrarySortUnread()
	default:
		return m.LibrarySortUpdated()
	}
}

func sortIndex(key string) int {
	return max(0, slices.IndexFunc(librarySorts, func(s librarySort) bool { return s.key == key }))
}

func parseSort(s string) (string, bool) {
	key, dir, _ := strings.Cut(s, ":")
	ls := librarySorts[sortIndex(key)]
	switch dir {
	case "asc":
		return ls.key, false
	case "desc":
		return ls.key, true
	}
	return ls.key, ls.desc
}

func formatSort(key string, desc bool) string {
	if desc {
		return key + ":desc"
	}
	return key + ":asc"
}

// As in the web app, uncategorized manga appear in the default category.
func (m *manga) inCategory(id, defaultID int) bool {
	if id == allCategories {
		return true
	}
	if id == defaultID && len(m.categories) == 0 {
		return true
	}
	return slices.Contains(m.categories, id)
}

func (s shelf) apply(all []*manga, defaultID int) []*manga { return s.applyBy(all, defaultID, nil) }

// matcher applies search, non-NSFW filters, and ordinary category filtering. Read Later and Favorites use caller-provided pools and skip category filtering.
func (s shelf) matcher(defaultID int) func(*manga) bool {
	q := strings.ToLower(strings.TrimSpace(s.query))
	category := s.category
	if category == laterCategory || category == favoriteCategory {
		category = allCategories
	}
	filter := s.filter.compile()
	return func(m *manga) bool {
		return m.inCategory(category, defaultID) && (q == "" || strings.Contains(m.search, q)) && filter.pass(m)
	}
}

// Read Later and Favorites have their own candidate lists. Read Later can include manga outside the library.
func (a *app) shelfPool() []*manga {
	switch a.shelf.category {
	case laterCategory:
		return a.laterItems()
	case favoriteCategory:
		return a.favoriteItems()
	}
	return a.libraryShelfManga()
}

// added overrides the date-added sort key when non-nil.
func (s shelf) applyBy(all []*manga, defaultID int, added func(*manga) int64) []*manga {
	match := s.matcher(defaultID)
	var out []*manga
	for _, m := range all {
		if match(m) {
			out = append(out, m)
		}
	}
	value := librarySorts[sortIndex(s.sort)].of
	if s.sort == "added" && added != nil {
		value = added
	}
	slices.SortStableFunc(out, func(a, b *manga) int {
		if value != nil {
			va, vb := value(a), value(b)
			if (va == 0) != (vb == 0) {
				return cmp.Compare(vb, va)
			}
			if c := cmp.Compare(va, vb); c != 0 {
				if s.desc {
					return -c
				}
				return c
			}
			return naturalCompare(a.title, b.title)
		}
		c := naturalCompare(a.title, b.title)
		if s.desc {
			return -c
		}
		return c
	})
	return out
}

// Order Han characters by Unicode code point, not pinyin. Avoid heap allocations on this hot path.
func naturalCompare(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if isDigit(a[i]) && isDigit(b[j]) {
			si, sj := i, j
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			na := strings.TrimLeft(a[si:i], "0")
			nb := strings.TrimLeft(b[sj:j], "0")
			if c := cmp.Compare(len(na), len(nb)); c != 0 {
				return c
			}
			if c := strings.Compare(na, nb); c != 0 {
				return c
			}
			continue
		}
		ra, wa := utf8.DecodeRuneInString(a[i:])
		rb, wb := utf8.DecodeRuneInString(b[j:])
		if la, lb := unicode.ToLower(ra), unicode.ToLower(rb); la != lb {
			return cmp.Compare(la, lb)
		}
		i += wa
		j += wb
	}
	return cmp.Compare(len(a)-i, len(b)-j)
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

const (
	coverWorkers = 4
	coverQueue   = 64
)

// seconds normalizes Suwayomi's numeric timestamps for pages that still read GraphQL results directly.
func seconds(s string, ms bool) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	if ms {
		n /= 1000
	}
	return n
}

func (a *app) loadLibrary() {
	if a.libraryWriting {
		// Replay the reload after the write so the return-to-window check is not lost.
		a.libraryPending = true
		return
	}
	a.libraryQuery++
	query := a.libraryQuery
	downloadRevision := a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	s, ctx := a.conn, a.sessionCtx
	a.busy = true
	a.later(func() func() {
		lib, works, err := loadLibraryWithWorks(ctx, s)
		if errors.Is(err, backend.ErrIncomplete) {
			err = catalogError(locales.Messages.LibraryLibraryLoadIncomplete)
		}
		if err != nil {
			return func() {
				if query == a.libraryQuery {
					a.busy = false
					a.libraryErr = func(m locales.Messages) string { return m.LibraryLibraryLoadFailed(errorDetail(m, err)) }
					// The library page shows the error inline. Surface it separately when that notice is not visible.
					if a.section != sectionLib || a.shownDetail() != nil {
						a.fail(a.libraryErr(a.messages()))
					}
					a.flushNotices()
				}
			}
		}
		cats, mangas := libraryOf(lib)
		return func() {
			if query != a.libraryQuery {
				return
			}
			wasStale := a.libraryStale
			a.busy, a.libraryLoaded, a.libraryErr = false, true, nil
			a.acceptShelfWorks(works)
			a.acceptLibrarySnapshot(mangas, cats, lib.AdultSources, downloadRevision, progressRevision)
			a.acceptShelfDefs(lib.Shelves)
			edited := works.Editor != nil || a.shelfWrites.awaitingLibrary()
			a.shelfStoreReloaded(shelfStoreLibrary, "")
			if a.smartShelves == nil {
				a.loadSmartShelves()
			}
			if edited {
				a.leaveEmptyLibraryCategory()
			}
			a.saveLibrarySnap(lib)
			a.trimDetailSnaps()
			a.startCoverWorkers()
			a.loadLibraryMarks(wasStale)
			if wasStale && a.marksReady(marks.Later) {
				// Read Later entries synced against a local snapshot can still hold snapshot objects for manga no longer in the library.
				// Resync those references and recheck automatic removal, which sweepLater skips while the library is stale.
				a.syncLater(true)
			}
			// Compare updates here as well: unchanged marks do not trigger marksChanged.
			a.checkAway()
			a.flushNotices()
		}
	})
}

// acceptLibrarySnapshot updates matching manga objects in place so cover jobs, details, and the reader keep their references.
// The input is normally a full server snapshot. showLibrarySnap reuses this path and then marks the result stale.
func (a *app) acceptLibrarySnapshot(mangas []*manga, cats []category, adult map[string]bool, downloadRevision, progressRevision uint64) {
	if adult != nil {
		a.marks.adult = adult
		a.marks.rev++
	}
	a.libraryStale = false
	a.restoreLibraryDownloads(mangas, downloadRevision)
	a.restoreLibraryProgress(mangas, progressRevision)
	byID := make(map[int][]*manga, len(a.mangas))
	for _, old := range a.mangas {
		byID[old.id] = append(byID[old.id], old)
	}
	for _, old := range a.strays {
		byID[old.id] = append(byID[old.id], old)
	}
	if a.detail != nil {
		byID[a.detail.m.id] = append(byID[a.detail.m.id], a.detail.m)
	}
	if a.reader != nil {
		byID[a.reader.d.m.id] = append(byID[a.reader.d.m.id], a.reader.d.m)
	}
	for i, fresh := range mangas {
		refs := byID[fresh.id]
		keepCovers(refs, []*manga{fresh})
		for _, old := range refs {
			*old = *fresh
		}
		if len(refs) > 0 {
			mangas[i] = refs[0]
		}
		delete(a.removedLibrary, fresh.id)
	}
	a.mangas, a.categories = mangas, cats
	a.indexTags()
	a.pruneCategoryRefs()
	a.validateLibraryCategory()
}

func (a *app) pruneCategoryRefs() {
	valid := make(map[int]bool, len(a.categories))
	for _, c := range a.categories {
		valid[c.id] = true
	}
	refs := slices.Clone(a.mangas)
	for id, card := range a.shelfWorks {
		if id == card.id {
			refs = append(refs, card)
		}
	}
	for _, m := range a.strays {
		refs = append(refs, m)
	}
	if a.detail != nil {
		refs = append(refs, a.detail.m)
	}
	if a.reader != nil {
		refs = append(refs, a.reader.d.m)
	}
	for _, m := range refs {
		m.categories = slices.DeleteFunc(slices.Clone(m.categories), func(id int) bool { return !valid[id] })
	}
}

func (a *app) validateLibraryCategory() {
	if a.shelf.category != laterCategory && a.shelf.category != favoriteCategory && !slices.ContainsFunc(a.categories, func(c category) bool { return c.id == a.shelf.category }) {
		a.shelf.category = allCategories
	}
}

// Fall back to All if the active category becomes empty and its tab disappears, so selection and filtering still agree.
func (a *app) leaveEmptyLibraryCategory() {
	cat := a.shelf.category
	if cat == allCategories || cat == laterCategory || cat == favoriteCategory {
		return
	}
	def := a.defaultCategory()
	if !slices.ContainsFunc(a.libraryShelfManga(), func(m *manga) bool { return m.inCategory(cat, def) }) {
		a.shelf.category = allCategories
	}
}

func libraryManga(n backend.Manga) *manga {
	m := &manga{
		id: n.ID, title: n.Title,
		unread: n.Unread, downloaded: n.Downloaded,
		added: n.AddedAt, total: n.Chapters, status: n.Status,
		source: n.SourceID, sourceName: n.SourceName, path: n.Cover,
		// Read Later and statistics also use this conversion for one-off lookups; do not persist their covers unless the manga is in the library.
		coverDisk: n.InLibrary, coverStamp: n.CoverVersion,
		everRead: n.EverRead, fetched: n.LatestFetchedAt,
		updated: max(n.LatestFetchedAt, n.LatestUploadedAt),
	}
	m.author = strings.Join(slices.DeleteFunc([]string{n.Author, n.Artist}, func(s string) bool { return s == "" }), " / ")
	m.search = strings.ToLower(m.title + "\n" + m.author)
	m.genre = n.Genre
	m.categories, m.presets, m.shelved = splitShelf(n.Categories)
	if c := n.LastRead; c != nil {
		m.read, m.readName = c.ReadAt, c.Name
		m.readHiddenAt = c.HiddenAt
	}
	return m
}

// keepCovers carries decoded covers across reloads, but not requests still waiting for a bitmap:
// an in-flight callback still targets the old object, so marking the new object requested could leave it waiting indefinitely.
// Keep showing the old bitmap while a changed cover path or disk-backed version is fetched again.
// If the new cover is not disk-backed, a matching path is enough to reuse the bitmap without fetching again.
func keepCovers(old, fresh []*manga) {
	byID := make(map[int]*manga, len(old))
	for _, m := range old {
		if m.image != nil {
			byID[m.id] = m
		}
	}
	for _, m := range fresh {
		if o := byID[m.id]; o != nil && m.path != "" {
			imgPath := o.imagePath
			if imgPath == "" {
				imgPath = o.path
			}
			m.image, m.imageStamp, m.imagePath = o.image, o.imageStamp, imgPath
			m.requested = imgPath == m.path && (!m.coverDisk || o.imageStamp == m.coverStamp)
			m.hue, m.sat, m.tinted = o.hue, o.sat, o.tinted
			m.palette = o.palette
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type coverJob struct {
	m    *manga
	src  coverSrc
	maxW int
}

// coverSrc identifies the cover path and, for disk-backed entries, the version used to validate the cached copy.
type coverSrc struct {
	path, stamp string
	disk        bool
}

func (m *manga) coverSrc() coverSrc { return coverSrc{m.path, m.coverStamp, m.coverDisk} }

func (a *app) coverCache() *diskcache.Cache {
	c := &a.pageCache.cover
	c.limit.Store(a.imageLimit(true))
	root := a.imageRoot()
	disk := diskcache.Open(root, diskcache.Covers, a.serverInstance())
	return disk.Guarded(&c.mu, func(n int64) {
		c.wrote(root, diskcache.Covers, n, c.limit.Load())
	})
}

// Default on-disk cover budget shared across server instances.
const coverDiskLimit = 512 << 20

type decodedCover struct {
	bmp      *ui.Bitmap
	size     int
	hue, sat float32
	tinted   bool
	palette  flowPalette
}

// Reuse workers for the session; resetSession cancels their context when the session changes.
func (a *app) startCoverWorkers() {
	if a.coverJobs != nil {
		return
	}
	s, ctx, gen, disk := a.conn, a.sessionCtx, a.gen, a.coverCache()
	a.pageCache.cover.trim(a.imageRoot(), diskcache.Covers, a.imageLimit(true))
	a.pageCache.limit.Store(a.imageLimit(false))
	a.pageCache.trim(a.imageRoot(), diskcache.Pages, a.imageLimit(false))
	jobs := make(chan coverJob, coverQueue)
	a.coverJobs = jobs
	for range coverWorkers {
		go func() {
			for {
				var j coverJob
				select {
				case j = <-jobs:
				case <-ctx.Done():
					return
				}
				c, err := readCover(ctx, s, disk, j.src, func(data []byte) (decodedCover, error) {
					bmp, size, hue, sat, tinted, pal, err := makeCover(data, j.maxW)
					return decodedCover{bmp, size, hue, sat, tinted, pal}, err
				})
				if err != nil && ctx.Err() != nil {
					continue
				}
				a.post(func() {
					if gen != a.gen || j.m.path != j.src.path || j.m.coverStamp != j.src.stamp {
						return
					}
					if err != nil {
						j.m.coverFailed = true
						return
					}
					j.m.coverFailed = false
					j.m.hue, j.m.sat, j.m.tinted = c.hue, c.sat, c.tinted
					j.m.palette, j.m.imageStamp, j.m.imagePath = c.palette, j.src.stamp, j.src.path
					a.replaceCover(j.m, c.bmp, c.size)
				})
			}
		}()
	}
}

// readCover tries the disk cache for library covers, drops a copy rejected by use, and falls back to the server.
// Only cache server bytes that use accepts. Disk errors are not fatal to the fetch.
func readCover[T any](ctx context.Context, s backend.Conn, disk *diskcache.Cache, src coverSrc, use func([]byte) (T, error)) (T, error) {
	epoch := disk.Epoch()
	if src.disk {
		if data, ok := disk.Get(src.path, src.stamp); ok {
			if v, err := use(data); err == nil {
				return v, nil
			}
			disk.Drop(src.path)
		}
	}
	data, err := s.Fetch(ctx, src.path)
	if err != nil {
		var zero T
		return zero, err
	}
	v, err := use(data)
	if err == nil && src.disk {
		if err := disk.PutAt(epoch, src.path, src.stamp, data); err != nil {
			log.Printf("Could not cache the cover on disk: %v", err)
		}
	}
	return v, err
}

func (a *app) wantCover(m *manga) {
	if u := a.covers[m.image]; u != nil {
		u.seen = a.now
	}
	if m.requested || m.path == "" || a.coverJobs == nil {
		return
	}
	select {
	case a.coverJobs <- coverJob{m: m, src: m.coverSrc(), maxW: a.thumbPx()}:
		m.requested = true
	default:
	}
}

// Identify the default category by its flag, not its ID, which can vary by account.
func (a *app) defaultCategory() int {
	for _, c := range a.categories {
		if c.isDefault {
			return c.id
		}
	}
	return 0
}

type tab struct {
	id    int
	name  string
	count int
	kind  tabKind
}

type tabKind uint8

const (
	tabCategory tabKind = iota
	tabAll
	tabFavorite
	tabLater
)

func (t tab) label(m locales.Messages) string {
	switch t.kind {
	case tabAll:
		return m.LibraryAllTab(t.count)
	case tabFavorite:
		return m.LibraryFavoriteTab(t.count)
	case tabLater:
		return m.LibraryLaterTab(t.count)
	case tabCategory:
		name := t.name
		if name == "" {
			name = m.LibraryDefaultCategory()
		}
		return m.LibraryCategoryTab(t.count, name)
	default:
		return t.name
	}
}

// Reuse shelf results across frames. Increment libraryRev when changing manga data that affects those results.
type shelfCache struct {
	shelf   shelf
	rev     int
	marks   int
	picking bool
	visible []*manga
	tabs    []tab
}

func (a *app) refreshShelf() {
	if a.cache.rev == a.libraryRev && a.cache.marks == a.marks.rev && a.cache.shelf == a.shelf && a.cache.picking == a.picking && a.cache.rev != 0 {
		return
	}
	def := a.defaultCategory()
	later, favorites := a.laterItems(), a.favoriteItems()
	var added func(*manga) int64
	if a.shelf.category == laterCategory {
		times := a.markTimes(marks.Later)
		added = func(m *manga) int64 { return times[m.id] }
	}
	visible := a.shelf.applyBy(a.shelfPool(), def, added)
	if f := a.shelf.filter; f.nsfw != triAny {
		visible = slices.DeleteFunc(visible, func(m *manga) bool { return !f.passNSFW(a, m) })
	}
	if a.shelf.category != favoriteCategory && a.cfg.favoriteFirst() {
		// Only library manga are eligible for the Favorites-first sort.
		visible = favoritesFirst(visible, a.markTimes(marks.Favorite))
	}
	a.cache = shelfCache{shelf: a.shelf, rev: a.libraryRev, marks: a.marks.rev, picking: a.picking, visible: visible, tabs: a.tabs(def, len(favorites), len(later))}
	a.visible = a.cache.visible
}

func (a *app) tabs(def, favorites, later int) []tab {
	books := a.libraryShelfManga()
	tabs := []tab{{id: allCategories, count: len(books), kind: tabAll}}
	onlyDefault := true
	for _, c := range a.categories {
		n := 0
		for _, m := range books {
			if m.inCategory(c.id, def) {
				n++
			}
		}
		if n == 0 {
			continue
		}
		name := c.name
		if c.isDefault {
			name = ""
		} else {
			onlyDefault = false
		}
		tabs = append(tabs, tab{id: c.id, name: name, count: n, kind: tabCategory})
	}
	showFavorite := favorites > 0 || a.shelf.category == favoriteCategory
	showLater := later > 0 || a.shelf.category == laterCategory
	if showFavorite || showLater {
		if onlyDefault {
			tabs = tabs[:1] // The default-only tab duplicates All.
		}
		if showFavorite {
			tabs = append(tabs, tab{id: favoriteCategory, count: favorites, kind: tabFavorite})
		}
		if showLater {
			tabs = append(tabs, tab{id: laterCategory, count: later, kind: tabLater})
		}
		return tabs
	}
	if onlyDefault {
		return nil
	}
	return tabs
}

// Interpolate the minimum tile width with content width to balance density in narrow and wide windows.
const (
	tileMinW   = 150
	tileMaxW   = 200
	tileGapX   = 24
	tileGapY   = 32
	shelfTop   = 34
	shelfRight = 32
)

func tileCols(w float32) int {
	least := min(max(tileMinW+(w-600)/30, tileMinW), tileMaxW)
	return max(1, int((w+tileGapX)/(least+tileGapX)))
}

type shelfListRow struct {
	key   int
	kind  uint8 // 0=header, 1=empty, 2=tiles, 3=footer
	idx   int   // tile row index (0-based)
	cols  int
	tileW float32
}

func (a *app) hasShelfItems() bool {
	return len(a.mangas) > 0 || len(a.laterItems()) > 0
}

// Use a List-backed grid so the toolbar can track when row zero scrolls out of view.
func (a *app) libraryView() {
	c := ui.Current()
	m := locales.In(c.Locale())

	hasAny := live(a.hasShelfItems)
	ui.Show(func() bool { return !hasAny() }, func() {
		ui.Column().Style(style.Grow(1), style.Padding(shelfTop, shelfRight, 0, pageLeft), style.Gap(16)).Children(func() {
			pageTitle(m.LibraryTitle(), "")
			ui.DynamicOn(live(func() int {
				switch {
				case a.busy:
					return 1
				case a.libraryErr != nil:
					return 2
				default:
					return 0
				}
			}), func(state int) {
				switch state {
				case 1:
					spinner()
				case 2:
					failBlock(a.libraryErr(m), act(a.loadLibrary))
				default:
					ui.Column().Style(style.Gap(12), style.Align(style.Start)).Children(func() {
						emptyBlock(m.LibraryEmpty(), "")
						softButton(m.LibraryEmptyAction()).OnClick(act(func() { a.section = sectionBrowse }))
					})
				}
			})
		})
	})

	ui.Show(hasAny, func() {
		box := ui.Box().Style(style.Grow(1))
		boxSize := box.Size()
		winSize := c.Size()
		scroll := a.shelfList.state()

		rowsMemo := ui.NewMemoFunc(func() []shelfListRow {
			epoch.Get()
			a.refreshShelf()
			bw := boxSize.Get().Width
			if bw <= 0 {
				bw = winSize.Get().Width
			}
			if w := bw - pageLeft - shelfRight; w > 0 {
				a.shelfCols = tileCols(w)
			}
			cols := max(a.shelfCols, 1)
			tileW := float32(0)
			if w := bw - pageLeft - shelfRight; w > 0 {
				tileW = max((w-float32(cols-1)*tileGapX)/float32(cols), 0)
			}
			out := make([]shelfListRow, 0, 4+(len(a.visible)+cols-1)/cols)
			out = append(out, shelfListRow{key: 0, kind: 0})
			if len(a.visible) == 0 {
				out = append(out, shelfListRow{key: -1, kind: 1})
			} else {
				nRows := (len(a.visible) + cols - 1) / cols
				for r := range nRows {
					out = append(out, shelfListRow{key: r + 1, kind: 2, idx: r, cols: cols, tileW: tileW})
				}
			}
			out = append(out, shelfListRow{key: -2, kind: 3})
			return out
		}, slices.Equal)

		box.Children(func() {
			list := ui.List(rowsMemo.Get, func(r shelfListRow) int { return r.key }, func(r shelfListRow, _ ui.ListRow) {
				switch r.kind {
				case 0:
					count := live(func() string {
						if a.shelf.query != "" {
							return m.LibrarySearchResultsCount(len(a.visible))
						}
						return m.LibraryResultCount(len(a.visible))
					})
					ui.Column().Style(style.Padding(shelfTop, shelfRight, 20, pageLeft), style.Gap(14)).Children(func() {
						ui.Row().Style(style.Gap(10), style.Align(style.Baseline)).Children(func() {
							ui.Text(m.LibraryTitle()).Style(style.FontSize(fontPage), style.FontWeight(style.Bold))
							ui.Text(count).Style(style.FontSize(fontSmall), style.TextColor(func() style.Color { return kitTokens().InkSecondary }))
						})
						ui.Show(live(func() bool { return a.libraryErr != nil && !a.busy }), func() {
							pageProblem(a.libraryErr(m), act(a.loadLibrary))
						})
						var sortW func() float32
						tools := a.shelfBar.inFlow(&a.shelfList, "shelf-ctrl", shelfToolsFixedW, a.libraryTabs, func() { sortW = a.libraryTools() })
						// Reserve the sort button's measured width because it changes with the label.
						tools.Style(style.MinWidth(func() float32 { return shelfToolsFixedW + sortW() }))
					})
				case 1:
					ui.Dynamic(func() {
						epoch.Get()
						empty := m.LibraryNoMatch()
						noLibrary := false
						switch {
						case a.shelf.category == laterCategory && len(a.laterItems()) == 0:
							empty = m.LibraryNoReadLater()
						case a.shelf.category == favoriteCategory && len(a.favoriteItems()) == 0:
							empty = m.LibraryNoFavorites()
						case a.shelf.category != laterCategory && len(a.mangas) == 0:
							empty = m.LibraryNoLibrary()
							noLibrary = true
						}
						if noLibrary {
							ui.Column().Style(style.Gap(12), style.Align(style.Start), style.Padding(60, shelfRight, 0, pageLeft)).Children(func() {
								ui.Text(empty).Style(style.TextColor(func() style.Color { return kitTokens().InkSecondary }))
								softButton(m.LibraryEmptyAction()).OnClick(act(func() { a.section = sectionBrowse }))
							})
						} else if a.shelf.query != "" || a.shelf.filter != (shelfFilter{}) {
							clearLabel := m.FilterClearGroup(m.LibraryFilter())
							if a.shelf.query != "" && a.shelf.filter == (shelfFilter{}) {
								clearLabel = m.CommonClearSearch()
							}
							ui.Column().Style(style.Gap(12), style.Align(style.Start), style.Padding(60, shelfRight, 0, pageLeft)).Children(func() {
								ui.Text(empty).Style(style.TextColor(func() style.Color { return kitTokens().InkSecondary }))
								softButton(clearLabel).OnClick(act(func() {
									if a.shelf.filter == (shelfFilter{}) {
										a.shelf.query = ""
										return
									}
									a.shelf.filter = shelfFilter{}
									a.filterDraft = shelfFilter{}
									a.filterOpen = false
								}))
							})
						} else {
							ui.Text(empty).Style(style.TextColor(func() style.Color { return kitTokens().InkSecondary }), style.Padding(60, shelfRight, 0, pageLeft))
						}
					})
				case 3:
					ui.Box().Style(style.Height(live(func() style.Length {
						if a.picking {
							return style.Px(20 + barH + 16)
						}
						return style.Px(16)
					})))
				default:
					ui.Row().Style(style.Gap(tileGapX), style.Padding(0, shelfRight, tileGapY, pageLeft), style.Align(style.Start)).Children(func() {
						cols := max(r.cols, 1)
						for k := range cols {
							a.shelfSlot(r.idx*cols+k, r.tileW)
						}
					})
				}
			}).Style(style.Width(style.Fill), style.Height(style.Fill))
			list.TrackScroll(scroll)
			a.shelfList.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		})
	})
}

// Draw this after the flying cover in mainView so a cover returning to the bottom row passes behind it.
func (a *app) libraryFloat(w float32) {
	c := ui.Current()
	winSize := c.Size()
	ui.Show(live(func() bool { return a.picking && a.hasShelfItems() }), func() {
		width := func() float32 {
			if ww := winSize.Get().Width; ww > 0 {
				return ww
			}
			return w
		}
		// Rebuild only when the bar would look different, so that its open shelf menu stays put while shelves change.
		ui.DynamicOn(live(func() string { return fmt.Sprintf("%v %s", width(), a.shelfPickSignature(locales.In(c.Locale()))) }), func(string) {
			a.shelfPickBar(ui.Untrack(width))
		})
	})
}

func (a *app) shelfScrollTop() {
	a.shelfBar.scrollTop(&a.shelfList)
}

func (a *app) shelfStuck() bool {
	return a.shelfBar.stuck(&a.shelfList)
}

func (a *app) shelfScrollTo(i int, align style.Alignment) {
	a.shelfList.ScrollTo(1+i/max(a.shelfCols, 1), align)
}

// Rebuild a tile only when its tileFace key changes; rebuilding loses the hover lift and focus.
type tileFace struct {
	m             *manga
	title, locale string
	unread, total int
	read          int64
	// Member count and the origin of the displayed unread count for a grouped card.
	sources int
	from    unreadFrom
	// Retain the last return flight after landing so clearing it does not rebuild the tile again.
	back  *flight
	since time.Time
}

func (a *app) shelfSlot(i int, tileW float32) {
	c := ui.Current()
	var back *flight
	ui.DynamicOn(live(func() tileFace {
		if i >= len(a.visible) {
			return tileFace{}
		}
		m := a.visible[i]
		if f := a.flight; f != nil && !f.toDetail {
			back = f
		}
		face := tileFace{m: m, title: m.title, locale: c.Locale(), read: m.read, unread: m.unread, total: m.total, back: back}
		if w := m.work; w.multi() {
			face.sources, face.from = len(w.MangaIDs), w.from
		}
		if back != nil {
			face.since = back.start
		}
		return face
	}), func(face tileFace) {
		if face.m == nil {
			ui.Box().Style(style.Grow(1), style.Basis(0))
			return
		}
		a.shelfTile(face.m, face.since, tileW)
	})
}

func (a *app) shelfTile(m *manga, since time.Time, tileW float32) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	key := "tile" + strconv.Itoa(m.id)
	if m.work != nil {
		key = "work-tile" + strconv.FormatInt(m.work.ID, 10)
	}
	statusText, originTip, useUnreadLine := shelfTileStatus(msgs, m)
	label := joinNonEmpty(msgs.LibraryListSeparator(), m.title, statusText, originTip)
	picked := live(func() bool { return a.picking && a.picked[m.id] })
	hov := ui.NewSignal(false)
	tile := accessibleWorkCard(label, picked).Style(style.Gap(8), style.Grow(1), style.Basis(0), style.MinWidth(0))
	tile.OnHover(hov.Set)
	a.rowMenu(tile, key, msgs.LibraryItemActions(m.title), func() []menuItem { return a.tileMenu(m) })
	menuOpen := a.rowMenuOpen(key)

	var coverEl ui.Element
	var getSh func() coverShadow
	tile.Children(func() {
		cover := ui.Box().Style(
			style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
			style.Opacity(live(func() float32 {
				if a.picking && !a.picked[m.id] {
					return 0.55
				}
				return 1
			})),
			style.Dynamic(func() style.Attr {
				if picked() {
					return style.Of(style.BorderWidth(2), style.BorderColor(style.Palette.Text))
				}
				return style.Of(style.BorderWidth(0))
			}),
		)
		if tileW > 0 {
			cover.Style(style.Height(tileW * 4 / 3))
		} else {
			cover.Style(style.AspectRatio(3.0 / 4))
		}
		coverEl = cover
		cover.Children(func() {
			a.coverArtLive(cover, m, func() bool { return hov.Get() || menuOpen() || tile.FocusWithin() }, m.title)
			ui.Show(live(func() bool { return a.picking }), func() {
				pickDotLive(picked, 8)
			})
			ui.Show(live(func() bool { return !a.picking }), func() {
				// A change still on its way counts, as on the detail page this cover may have come from.
				fav := live(func() bool {
					return a.onShelf(bookshelf{key: shelfKey{kind: shelfFavorite}}, m.id) == shelves.MatchYes && a.favoriteInLibrary(m.id)
				})
				dl := live(func() bool { return m.downloaded > 0 })
				ui.Show(func() bool { return fav() || dl() }, func() {
					ui.Column().Style(style.Position(style.Absolute), style.Right(8), style.Top(8), style.Gap(4)).Children(func() {
						ui.Show(fav, func() { coverBadge(msgs.LibraryFavoriteBadge(), iconFavorite) })
						ui.Show(dl, func() { coverBadge(msgs.LibraryDownloadedBadge(), iconDownloaded) })
					})
				})
				if w := m.work; w.multi() {
					sourcesBadge(msgs.LibraryWorkSources(len(w.MangaIDs)), len(w.MangaIDs))
				}
			})
		})
		getSh = liftCover(cover, func() bool { return !live(func() bool { return a.picking })() && (hov.Get() || menuOpen()) })
		a.flyingTo(m, false, "", cover, getSh)
		a.registerFocusTarget(detailFocusKey(sectionLib, strconv.Itoa(m.id)), detailFocusGroup(sectionLib), tile)
		if m.work != nil {
			if src := a.shelfWorkSource(m); src != nil && src.id != m.id {
				a.registerFocusTarget(detailFocusKey(sectionLib, strconv.Itoa(src.id)), detailFocusGroup(sectionLib), tile)
			}
		}
		ui.Text(m.title).Style(style.SingleLine(true), style.FontSize(fontBody), style.FontWeight(500))
		var status ui.Element
		if useUnreadLine {
			status = unreadLineText(statusText, m.unread > 0)
		} else {
			status = ui.Text(statusText).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
		if originTip != "" {
			status.Tooltip(originTip)
		}
	})
	tile.OnClick(act(func() {
		if a.picking {
			if a.picked == nil {
				a.picked = map[int]bool{}
			}
			a.picked[m.id] = !a.picked[m.id]
			return
		}
		target := m
		if m.work != nil {
			target = a.shelfWorkSource(m)
		}
		if d := a.openDetail(target); d != nil {
			var sh coverShadow
			if getSh != nil {
				sh = getSh()
			}
			a.flight = &flight{m: target, from: coverEl.Bounds(), toDetail: true, cellShadow: sh}
		}
	}))
	if !since.IsZero() && a.flight != nil && a.flight.m.id != m.id {
		rise(tile, since, 0, 0)
	}
}

func coverBadge(label string, icon *ui.SVG) {
	ui.Box().Label(label).Style(
		style.Width(22), style.Height(22), style.Radius(11),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(style.RGBA(0, 0, 0, 0.42)), style.TextColor(style.Hex("#ffffff")),
	).Children(func() { ui.Icon(icon).Style(style.Width(12), style.Height(12)) })
}

// Match the browse page's in-library badge background so the count remains legible on light covers.
func sourcesBadge(label string, count int) {
	ui.Row().Label(label).Tooltip(label).Style(
		style.Position(style.Absolute), style.Right(8), style.Bottom(8), style.Height(22), style.Padding(0, 8), style.Gap(4), style.Radius(11), style.Align(style.Center),
		style.Background(style.RGBA(0, 0, 0, 0.5)), style.TextColor(style.Hex("#ffffff")),
	).Children(func() {
		ui.Icon(iconVersions).Style(style.Width(12), style.Height(12))
		// The row label already includes the count; do not announce the number a second time.
		ui.Text(strconv.Itoa(count)).AccessHidden(true).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(style.Hex("#ffffff")))
	})
}

func pickDot(on bool, inset float32) {
	pickDotLive(func() bool { return on }, inset)
}

func pickDotLive(on func() bool, inset float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	label := func() string {
		if on() {
			return m.LibrarySelected()
		}
		return m.LibraryNotSelected()
	}
	d := ui.Box().Label(label).Style(
		style.Position(style.Absolute), style.Right(inset), style.Top(inset),
		style.Width(22), style.Height(22), style.Radius(11),
		style.Align(style.Center), style.Justify(style.Center),
		style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 4, Color: style.RGBA(0, 0, 0, 0.3)}),
		style.Dynamic(func() style.Attr {
			if on() {
				return style.Of(style.Background(style.Hex("#ffffff")), style.TextColor(style.Hex("#111111")), style.BorderWidth(0))
			}
			return style.Of(style.Background(style.RGBA(0, 0, 0, 0.25)), style.BorderWidth(1.5), style.BorderColor(style.Hex("#ffffff")))
		}),
	)
	d.Children(func() {
		ui.Show(on, func() {
			ui.Icon(iconCheck).Style(style.Width(13), style.Height(13))
		})
	})
}

func pageTitle(title, note string) ui.Element {
	return ui.Row().Style(style.Gap(10), style.Align(style.Baseline)).Children(func() {
		ui.Text(title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold))
		if note != "" {
			ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
		}
	})
}

// shelfTileStatus computes the shared reading status text, optional multi-source origin hint,
// and whether the visible status uses the unread-line row layout.
func shelfTileStatus(msgs locales.Messages, m *manga) (text, origin string, useUnreadLine bool) {
	switch {
	case m.read == 0 && m.total > 0:
		text = msgs.LibraryNotStarted(m.total)
	case m.unread == 0 && m.total > 0:
		text = msgs.LibraryCaughtUp(m.total)
	case m.unread > 0:
		text = msgs.LibraryUnreadChapters(m.unread)
		useUnreadLine = true
	default:
		text = msgs.LibraryFinished()
		useUnreadLine = true
	}
	if w := m.work; w.multi() {
		origin = msgs.LibraryUnreadFromSource(w.from.source)
		if w.from.unified {
			origin = msgs.LibraryUnreadUnified(len(w.MangaIDs))
		}
	}
	return text, origin, useUnreadLine
}

// Return the text element so the tooltip and its accessible label can be attached to the same node.
func unreadLine(unread int) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	if unread == 0 {
		return unreadLineText(m.LibraryFinished(), false)
	}
	return unreadLineText(m.LibraryUnreadChapters(unread), true)
}

func unreadLineText(label string, hasUnread bool) ui.Element {
	var text ui.Element
	ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		if !hasUnread {
			text = ui.Text(label).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
			return
		}
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(style.Palette.Text))
		text = ui.Text(label).Style(style.FontSize(fontSmall))
	})
	return text
}

var (
	islandSpring = webSpring(320*time.Millisecond, 0.08)
	islandFade   = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}
	topScrimFade = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}
)

type (
	islandSlideKey struct{}
	islandAlphaKey struct{}
)

func (a *app) pageScrim(section string) {
	listScrim := func(bar *pageBar, list *legacyListState) {
		topEdgeScrimLive("list-scrim", live(func() bool { return bar.stuck(list) }))
	}
	switch section {
	case sectionLib:
		ui.Show(live(a.hasShelfItems), func() {
			scroll := a.shelfList.state()
			topEdgeScrimLive("shelf-scrim", func() bool { return scroll.Y() > 60 })
		})
	case sectionBrowse:
		b := a.browse
		ui.DynamicOn(live(func() *sourcePage { return b.open }), func(p *sourcePage) {
			if p != nil {
				listScrim(&p.bar, &p.list)
			} else {
				listScrim(&b.bar, &b.list)
			}
		})
	case sectionSearch:
		if s := a.search; s != nil {
			listScrim(&s.bar, &s.list)
		}
	case sectionUpdate:
		u := a.updates
		listScrim(&u.bar, &u.list)
	case sectionHistory:
		h := a.history
		listScrim(&h.bar, &h.list)
	case sectionStats:
		if p := a.stats; p != nil {
			ui.DynamicOn(live(func() *statsWorksPage { return p.works }), func(wp *statsWorksPage) {
				if wp != nil {
					listScrim(&wp.bar, &wp.list)
				} else {
					listScrim(&p.bar, &p.list)
				}
			})
		}
	case sectionDownload:
		q := a.downloads
		listScrim(&q.bar, &q.list)
	}
}

func topEdgeScrimLive(key string, show func() bool) {
	reduce := kitPrefs().ReduceMotion
	alpha := ui.NewAnimated(boolF(ui.Untrack(show)), topScrimFade)
	ui.Watch(show, func(v, _ bool) {
		target := boolF(v)
		if reduce {
			alpha.Jump(target)
		} else {
			alpha.Set(target)
		}
	})
	bg := style.Palette.Background
	ui.Box().Key(key).IgnoreInput(true).Style(
		style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(dragH+20),
		style.Opacity(func() float32 { return clamp01(alpha.Get()) }),
		ui.GradientFill(ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: bg.Alpha(0.76), At: 0},
				{Color: bg.Alpha(0.34), At: 0.52},
				{Color: bg.Alpha(0), At: 1},
			},
		}),
	)
}

// Show the glass island when the page toolbar scrolls out of view.
func floatIsland(key string, show bool, body func()) {
	if !show {
		return
	}
	host := ui.Row().Key(key).PassThrough(true).Style(style.Position(style.Absolute), style.Top(edge), style.Left(pageLeft-barPad), style.Right(capsRoom()), style.Height(barH))
	host.Children(func() {
		pill := ui.Row().Key("pill").DragWindow().Style(style.Height(barH), style.MinWidth(0), style.Padding(barPad-1), style.Gap(2), style.Align(style.Center), style.Radius(capsR))
		navGlass(pill).Children(body)
	})
}

func floatIslandLive(key string, show func() bool, body func()) {
	reduce := kitPrefs().ReduceMotion
	p := ui.NewAnimated(boolF(ui.Untrack(show)), islandSpring)
	a := ui.NewAnimated(boolF(ui.Untrack(show)), islandFade)
	ui.Watch(show, func(v, _ bool) {
		target := boolF(v)
		if reduce {
			p.Jump(target)
			a.Jump(target)
		} else {
			p.Set(target)
			a.Set(target)
		}
	})
	ui.Show(func() bool { return show() || p.Get() > 0.002 || a.Get() > 0.002 }, func() {
		host := ui.Row().Key(key).PassThrough(true).Style(style.Position(style.Absolute), style.Top(edge), style.Left(pageLeft-barPad), style.Right(capsRoom()), style.Height(barH))
		host.Children(func() {
			pill := ui.Row().Key("pill").DragWindow().IgnoreInput(func() bool { return !show() }).Style(
				style.Height(barH), style.MinWidth(0), style.Padding(barPad-1), style.Gap(2),
				style.Align(style.Center), style.Radius(capsR), style.Origin(0.5, 0),
				style.Y(func() float32 { return lerp(-16, 0, p.Get()) }),
				style.Scale(func() float32 { return lerp(0.95, 1, p.Get()) }),
				style.Opacity(func() float32 { return clamp01(a.Get()) }),
			)
			navGlass(pill).Children(body)
		})
	})
}

// pageBar tracks the in-flow toolbar position for fading, pinning, and search focus.
type pageBar struct {
	y    *ui.Signal[float32] // toolbar row's vertical position in window coordinates
	want *ui.Signal[bool]    // pending focus request for when the in-flow search field can receive input
}

// Until measured, do not fade or pin the toolbar based on position alone.
const unmeasured = float32(math.MaxFloat32)

func (b *pageBar) pos() *ui.Signal[float32] {
	if b.y == nil {
		b.y = ui.NewSignal(unmeasured)
	}
	return b.y
}

func (b *pageBar) stuck(list *legacyListState) bool {
	first, _ := list.Visible()
	y := b.pos().Get()
	return first > 0 || y <= edge
}

// Derive opacity from the distance to the top edge unless Reduce Motion is enabled.
func (b *pageBar) fade() float32 {
	y := b.pos().Get()
	if kitPrefs().ReduceMotion {
		return 1
	}
	return clamp01((y - edge) / 26)
}

// Bounds is not reactive, so read it in response to scroll position
// or scroll extent changes.
func (b *pageBar) follow(ctrl ui.Element, s *ui.ScrollState) {
	ui.Watch(func() float32 {
		s.Y()
		s.MaxY()
		if r := ctrl.Bounds(); r.H > 0 {
			return r.Y
		}
		return unmeasured
	}, func(y, _ float32) {
		if y != unmeasured {
			b.pos().Set(y)
		}
	})
}

func (b *pageBar) scrollTop(list *legacyListState) {
	list.ScrollTo(0, style.Start)
	b.pos().Set(unmeasured)
}

func (b *pageBar) wanted() *ui.Signal[bool] {
	if b.want == nil {
		b.want = ui.NewSignal(false)
	}
	return b.want
}

// Scroll to the top and defer focus: the pinned toolbar ignores input and the in-flow field may be unmounted.
// claimSearch picks up the request once the in-flow field is available.
func (b *pageBar) toSearch(list *legacyListState) {
	b.scrollTop(list)
	b.wanted().Set(true)
}

func (b *pageBar) claimSearch(list *legacyListState, in *ui.TextInputElement) {
	ui.Watch(func() bool { return b.wanted().Get() && !b.stuck(list) }, func(ready, _ bool) {
		if ready {
			b.wanted().Set(false)
			in.Focus()
		}
	})
}

// Leave room for the left tabs' stretch and raised lens to overflow.
// As the spacer shrinks, tighten the right clip to avoid overlapping search.
func applyInFlowLeftClip(leftRow, spacer ui.Element) {
	spSize := spacer.Size()
	leftRow.Style(style.ClipInset(func() style.Inset {
		rightPad := float32(0)
		if sw := spSize.Get().Width; sw > 1 {
			rightPad = min(sw+stickyGap, tabsLensRoom)
		}
		return style.Inset{Top: -barH, Right: -rightPad, Bottom: -barH, Left: -tabsLensRoom}
	}))
}

// Passing zero for rightMin leaves the right-hand controls at their natural width.
func (b *pageBar) inFlow(list *legacyListState, key string, rightMin float32, left, right func()) (tools ui.Element) {
	stuck := func() bool { return b.stuck(list) }
	ctrl := ui.Row().Key(key).IgnoreInput(stuck).Style(
		style.Height(ctrlH), style.Gap(stickyGap), style.Align(style.Center),
		style.Opacity(func() float32 {
			if stuck() {
				return 0
			}
			return b.fade()
		}),
	)
	b.follow(ctrl, list.state())
	ctrl.Children(func() {
		leftRow := ui.Row().Key("left").Style(style.MinWidth(0), style.Shrink(1), style.Align(style.Center)).Children(left)
		spacer := ui.Box().Style(style.Grow(1))
		applyInFlowLeftClip(leftRow, spacer)
		r := ui.Row().Key("right").Style(
			style.Gap(8), style.Align(style.Center),
			style.ClipInset(style.Inset{Top: -barH, Right: -1, Bottom: -barH, Left: -1}),
		)
		if rightMin > 0 {
			r.Style(style.MinWidth(rightMin), style.Shrink(1000))
		} else {
			r.Style(style.NoShrink(true))
		}
		r.Children(right)
		tools = r
	})
	return tools
}

func (a *app) islandChoiceButton(key, label, current string, items []menuChoice) {
	a.islandChoiceButtonLive(key, label, func() string { return current }, func() []menuChoice { return items })
}

func (a *app) islandChoiceButtonLive(key, label string, current func() string, items func() []menuChoice) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	hov := ui.NewSignal(false)
	var hovBool bool
	menuOpen := live(func() bool {
		cm := a.menus[key]
		return cm != nil && cm.open
	})
	btn := ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
		style.Height(barBtn), style.Padding(0, 10, 0, 14), style.Gap(6), style.Radius(barBtn/2), style.Align(style.Center),
		style.Background(func() style.Color {
			if menuOpen() {
				return navSelected(t)
			}
			if hov.Get() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	btn.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	face := func(animated bool) {
		glassText(current).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
		if animated {
			animIcon(iconChevronDown, 14, iconAnimOpts{Hovered: hov.Get, Active: menuOpen, Color: style.Palette.TextMuted})
			return
		}
		ui.Icon(iconChevronDown).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.TextMuted))
	}
	btn.Children(func() { face(true) })
	glyph := func() {
		ui.Row().Style(style.Width(btn.Bounds().W), style.Height(barBtn), style.Padding(0, 10, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() { face(false) })
	}
	a.choiceMenuLive(key, btn, style.AnchorTopStart, label, popSource{hovered: &hovBool, glyph: glyph}, items)
}

func islandBackToTop(onTop func()) {
	c := ui.Current()
	barDivider()
	barIcon(locales.In(c.Locale()).CommonBackToTop(), iconArrowUp, 15, false).OnClick(act(onTop))
}

func (a *app) libraryBar() {
	show := live(func() bool {
		if !a.hasShelfItems() {
			return false
		}
		return a.shelfStuck()
	})
	floatIslandLive("shelf-island", show, func() { a.libraryIsland() })
}

func (a *app) libraryIsland() {
	c := ui.Current()
	m := locales.In(c.Locale())
	hasTabs := live(func() bool { return len(a.cache.tabs) > 1 })
	ui.Show(hasTabs, func() {
		a.islandChoiceButtonLive("shelf-cat", m.LibraryCategories(), live(func() string {
			tabs := a.cache.tabs
			if len(tabs) == 0 {
				return m.LibraryTitle()
			}
			i := max(0, slices.IndexFunc(tabs, func(tb tab) bool { return tb.id == a.shelf.category }))
			return tabs[i].label(m)
		}), func() []menuChoice {
			tabs := a.cache.tabs
			items := make([]menuChoice, len(tabs))
			for k, tb := range tabs {
				tb := tb
				items[k] = menuChoice{
					label: tb.label(m),
					on:    tb.id == a.shelf.category,
					do: func() {
						a.selectShelfCategory(tb.id)
					},
				}
			}
			return items
		})
	})
	ui.Show(func() bool { return !hasTabs() }, func() {
		count := live(func() string {
			if a.shelf.query != "" {
				return m.LibrarySearchResultsCount(len(a.visible))
			}
			return m.LibraryResultCount(len(a.visible))
		})
		row := ui.Row().Style(style.Height(barBtn), style.Padding(0, 10, 0, 14), style.Gap(6), style.Align(style.Center))
		applyGlassInk(row)
		row.Children(func() {
			ui.Text(m.LibraryTitle()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Text(count).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
	})
	barIcon(m.LibrarySearch(), iconSearch, 15, a.shelf.query != "").OnClick(act(func() {
		a.shelfBar.toSearch(&a.shelfList)
	}))
	a.islandFilterButton()
	islandBackToTop(a.shelfScrollTop)
}

const stickyGap = 8

// In narrow windows, shrink search to searchMinW before the category tabs give way to horizontal scrolling.
const (
	searchW    = 180
	searchMinW = 98
	// Minimum width excluding the sort button: search, three icon buttons, and four gaps.
	shelfToolsFixedW = searchMinW + 3*ctrlH + 4*8
)

func (a *app) selectShelfCategory(id int) {
	a.shelf.category = id
	a.shelfScrollTop()
	switch a.shelf.category {
	case laterCategory:
		a.loadMarks(marks.Later)
	case favoriteCategory:
		a.loadMarks(marks.Favorite)
	}
}

func (a *app) libraryTabs() {
	c := ui.Current()
	m := locales.In(c.Locale())
	// The rebuild key uses the displayed labels, including their counts.
	tabsKey := live(func() string {
		a.refreshShelf()
		var names strings.Builder
		for _, tb := range a.cache.tabs {
			names.WriteString(tb.label(m))
			names.WriteByte(0)
		}
		return names.String()
	})
	ui.DynamicOn(tabsKey, func(string) {
		tabs := a.cache.tabs
		if len(tabs) == 0 {
			return
		}
		names := make([]string, len(tabs))
		for k, tb := range tabs {
			names[k] = tb.label(m)
		}
		sel := max(0, slices.IndexFunc(tabs, func(tb tab) bool { return tb.id == a.shelf.category }))
		ui.ScrollView().Key("category-scroll").Scrollbars(false).Style(
			style.Direction(style.Horizontal), style.Overflow(style.ScrollX),
			style.MinWidth(0), style.Shrink(1), style.Padding(tabsLensRoom), style.Margin(-tabsLensRoom),
		).Children(func() {
			capsuleTabsWith(&sel, capsuleTabsOpts{TrailingCount: true}, names...).Label(m.LibraryCategories()).Style(style.NoShrink(true)).OnChange(func() {
				if sel < 0 || sel >= len(tabs) || tabs[sel].id == a.shelf.category {
					return
				}
				a.selectShelfCategory(tabs[sel].id)
				touch()
			})
		})
		ui.Watch(live(func() int { return a.shelf.category }), func(cat, _ int) {
			if idx := slices.IndexFunc(tabs, func(tb tab) bool { return tb.id == cat }); idx >= 0 && idx != sel {
				sel = idx
				touch()
			}
		})
	})
}

func (a *app) libraryTools() (sortW func() float32) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	row, in := kitTextInput(&a.shelf.query, kitInputOpts{Search: true, Label: m.LibrarySearch(), Placeholder: m.LibrarySearchPlaceholder(), Width: searchW})
	row.Style(style.MinWidth(searchMinW), style.NoShrink(false), style.Shrink(100)) // Override the fixed-width input's default no-shrink behavior.
	in.Ref(&a.shelfSearch)
	a.shelfBar.claimSearch(&a.shelfList, in)

	sortLabel := live(func() string { return librarySortLabel(m, librarySorts[sortIndex(a.shelf.sort)].key) })
	var sortHov bool
	sortHovSig := ui.NewSignal(false)
	sort := ui.ButtonBase().Label(m.LibrarySort()).Tooltip(live(func() string { return m.LibrarySortTooltip(sortLabel()) })).Style(
		style.Height(ctrlH), style.NoShrink(true), style.Padding(0, 12), style.Gap(6), style.Radius(ctrlR), style.Align(style.Center),
	)
	sort.OnHover(func(in bool) {
		sortHov = in
		sortHovSig.Set(in)
	})
	face := func(animated bool) {
		ui.Show(live(func() bool { return a.shelf.desc }), func() {
			if animated {
				glassGlyph(iconSortDesc, 15, iconAnimOpts{Hovered: sortHovSig.Get, PlayOnMount: true})
				return
			}
			ui.Icon(iconSortDesc).Style(style.Width(15), style.Height(15), style.NoShrink(true))
		})
		ui.Show(live(func() bool { return !a.shelf.desc }), func() {
			if animated {
				glassGlyph(iconSortAsc, 15, iconAnimOpts{Hovered: sortHovSig.Get, PlayOnMount: true})
				return
			}
			ui.Icon(iconSortAsc).Style(style.Width(15), style.Height(15), style.NoShrink(true))
		})
		glassText(sortLabel).Style(style.FontSize(fontBody), style.SingleLine(true))
	}
	glassButton(sort, t, false).Children(func() { face(true) })
	sortSize := sort.Size()
	sortW = func() float32 { return sortSize.Get().Width }
	glyph := func() {
		ui.Row().Style(style.Width(sort.Bounds().W), style.Padding(0, 12), style.Gap(6), style.Align(style.Center)).Children(func() { face(false) })
	}
	a.choiceMenuLive("sort", sort, style.AnchorTopEnd, m.LibrarySortMenu(), popSource{glass: true, hovered: &sortHov, glyph: glyph}, func() []menuChoice {
		return a.librarySortChoices(m)
	})
	a.filterButton()
	multi := iconPill(m.LibraryMultiSelect(), iconMulti).Checked(live(func() bool { return a.picking })).Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true))
	glassToggle(multi, t, live(func() bool { return a.picking }))
	multi.OnClick(act(func() { a.togglePicking() }))

	running := live(func() bool { return a.job != nil && a.job.running })
	check := iconPill(m.LibraryCheckUpdates(), iconRefresh).Disabled(running).Tooltip(live(func() string {
		if a.job != nil && a.job.running {
			return m.LibraryCheckingUpdates()
		}
		return m.LibraryCheckUpdates()
	})).Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true))
	check.OnClick(act(func() {
		a.checkUpdates()
		a.say(m.LibraryCheckUpdatesStarted())
	}))
	return sortW
}

func (a *app) librarySortChoices(m locales.Messages) []menuChoice {
	ls := librarySorts[sortIndex(a.shelf.sort)]
	var items []menuChoice
	for _, sr := range librarySorts {
		sr := sr
		items = append(items, menuChoice{label: librarySortLabel(m, sr.key), on: sr.key == ls.key, do: func() {
			a.shelf.sort, a.shelf.desc = sr.key, sr.desc
			a.saveSort()
		}})
	}
	for _, dir := range []struct {
		label string
		desc  bool
	}{{m.LibrarySortAscending(), false}, {m.LibrarySortDescending(), true}} {
		dir := dir
		items = append(items, menuChoice{label: dir.label, on: a.shelf.desc == dir.desc, gap: !dir.desc, do: func() {
			a.shelf.desc = dir.desc
			a.saveSort()
		}})
	}
	if a.marksReady(marks.Favorite) {
		on := a.cfg.favoriteFirst()
		items = append(items, menuChoice{label: m.LibraryFavoriteFirst(), on: on, gap: true, do: func() {
			a.cfg.FavoriteFirst = onOff(!on)
			a.saveConfig()
			a.libraryRev++
		}})
	}
	return items
}

// Persist sorting only; category selection and filters remain transient.
func (a *app) saveSort() {
	a.cfg.LibrarySort = formatSort(a.shelf.sort, a.shelf.desc)
	a.saveConfig()
}

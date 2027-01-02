package app

import (
	"context"
	"image"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// chapter timestamps are in seconds.
type chapter struct {
	id, order       int
	name, scanlator string
	number          float64 // source chapter number, or -1 when unknown (including offline copies); use only as a position hint. See backend.Chapter.Number.
	uploaded        int64
	pages           int // zero if the server has not counted the pages
	lastPage        int // zero-based page index
	read            bool
	downloaded      bool
	bookmarked      bool
	pageMarks       []int // the current account's page bookmarks, in ascending order
	lastReadAt      int64
	missing         bool // the source no longer lists this chapter
}

func (c chapter) inProgress() bool { return !c.read && c.lastPage > 0 }

func (c chapter) started() bool { return c.read || c.lastPage > 0 || c.lastReadAt > 0 }

type detail struct {
	work       *workDetail
	m          *manga
	bgmSheet   string            // pending Bangumi sheet from a widget deep link; open when the score arrives, then clear
	readerMeta map[string]string // per-manga reader preferences: last fetched metadata plus edits made here
	loading    bool              // neither snapshot nor live content has been installed yet
	refreshing bool
	loadCancel context.CancelFunc
	// If the server reports a change during this fetch, discard its result and retry when the detail is still open or active in the reader.
	again   bool
	refetch bool // A live response updated the retained list without replacing it. On reader exit, refetch the open detail or refresh its stored snapshot.
	// A refresh while reading found chapters absent from the retained list. The flag is sticky until fill.
	// Use it to avoid declaring that the reader reached the final chapter.
	newer bool
	// listed advances when fill replaces the chapter list or mergeFreshChapters updates the retained list from the server.
	// confirmEnd uses it to determine whether a server check has completed.
	listed uint64
	// Live data has supplied bookmark and download state, through a full fill or a merge into the reader's retained list. Page-bookmark edits also require known state and no unresolved write.
	fresh bool
	// The server reported a change after the current chapter list was fetched. Only installing a live list with fill clears stale.
	// A queued, failed, or discarded request leaves stale set, so its list cannot supply the grouped library unread count.
	stale bool
	// The detail response did not include page bookmarks. Keep the existing bookmarks for matching chapters,
	// but do not edit them: a whole-list write based on old data could overwrite changes made elsewhere.
	pageMarksUnknown bool
	// An unsuccessful or unconfirmed write can leave the server state unknown. Refresh before editing page bookmarks again.
	pageMarksStale bool
	err            catalogError
	title          string
	author         string
	status         backend.MangaStatus
	source         string
	desc           string
	genres         []string
	lastRead       int       // the server may return this even for unread manga; check the chapter's lastReadAt
	chapters       []chapter // source order, oldest first
	replaced       replacedUploads
	base           chapterBase // cached chapter headings, refreshed when the underlying list changes
	bmCache        detailBookmarksCache
	list           legacyListState
	view           *chapterView // chapter rows cached for the current UI update; see chapterView
	viewAt         int
	opened         time.Time
	heroEl         ui.Element
	dockCover      ui.Element
	focusOrder     int      // order of the triggering control in its section for nearest-sibling fallback
	focusPos       ui.Point // visual center of the triggering control at open time
	focusHasPos    bool
	sheet          bool
	forecastSheet  bool
	catchUpSheet   bool
	timelineSheet  bool
	bookmarksSheet bool
	strip          stripMemory
	score          scoreRoll
	shelve         shelveState
	readRoll       digitRoll // chapters read, in the Bangumi header
	pickRoll       digitRoll
	tags           tagEditor
	filter         int
	asc            bool
	resume         bool
	from           string // empty when opened from the library
	slot           string // empty when not opened from a cover-grid slot
	slotR          float32
	sourceID       string
	managed        bool
	realURL        string
	coverNotice    actionMessage
	zoom           bool
	coverZoom      latestView
	coverAway      bool // The enlarged cover is up or on its way, so the page's own is hidden.
	full           *ui.Bitmap
	picking        bool
	picked         map[int]bool // keyed by chapterLine.key.id; in a single-source list this is the chapter ID
	anchor         int          // row ID anchoring Shift selection; zero when unset
	// In the combined view, marking a chapter unread can affect other read versions. The first click explains this; a second click within the window applies it.
	unreadArm   []int
	unreadUntil time.Time
	flowTime    float64   // accumulated backdrop animation time in seconds; frozen while paused
	flowAt      time.Time // previous frame time; clear on pause so elapsed time does not jump on resume
	flowImg     *image.RGBA
	flowBmp     *ui.Bitmap
	flowKey     flowCacheKey
}

type flowCacheKey struct {
	pal  flowPalette
	t    float32
	asp  float32
	look flowLook
}

type detailReadAction uint8

const (
	detailReadActionNone detailReadAction = iota
	detailReadActionStart
	detailReadActionContinue
	detailReadActionRestart
)

// As on the web, resume the last-read chapter if unfinished, then look for the next unread chapter after it, then the first unread anywhere. Restart from the first chapter if all are read.
func nextToReadAction(chapters []chapter, lastReadID int) (int, detailReadAction) {
	return nextToReadPast(chapters, lastReadID, nil, chapterFiles{})
}

// nextToRead applies nextToReadAction to one source's list, passing over uploads the source has replaced. After such an upload, reading
// goes on from its replacement, unless the upload is unfinished and has a stored copy.
func (d *detail) nextToRead(files chapterFiles) (int, detailReadAction) {
	return nextToReadPast(d.chapters, d.lastRead, d.replacements(), files)
}

func nextToReadPast(chapters []chapter, lastReadID int, replaced map[int]int, files chapterFiles) (int, detailReadAction) {
	if len(chapters) == 0 {
		return -1, detailReadActionNone
	}
	last := -1
	for i, c := range chapters {
		if c.id == lastReadID && c.lastReadAt > 0 {
			last = i
			break
		}
		if last < 0 && c.inProgress() && replaced[c.id] == 0 {
			last = i
		}
	}
	if last >= 0 {
		c := chapters[last]
		done := c.read
		if to, ok := replaced[c.id]; ok && (c.read || !files.saved(&c)) {
			last = slices.IndexFunc(chapters, func(c chapter) bool { return c.id == to })
			done = done || chapters[last].read
		}
		if !done {
			return last, detailReadActionContinue
		}
	}
	unread := func(c chapter) bool { return !c.read && replaced[c.id] == 0 }
	first := max(slices.IndexFunc(chapters, func(c chapter) bool { return replaced[c.id] == 0 }), 0)
	if last >= 0 {
		for i := last + 1; i < len(chapters); i++ {
			if unread(chapters[i]) {
				return i, detailReadActionContinue
			}
		}
	}
	anyRead := false
	for _, c := range chapters {
		anyRead = anyRead || c.read
	}
	if last < 0 && !anyRead {
		return first, detailReadActionStart
	}
	if i := slices.IndexFunc(chapters, unread); i >= 0 {
		return i, detailReadActionContinue
	}
	return first, detailReadActionRestart
}

// replacements maps each upload the source no longer lists to the chapter that replaced it, by the same rule that merges them in the combined list.
// Neither the names nor missing change within an installed list, so its identity is enough to reuse the result.
func (d *detail) replacements() map[int]int {
	if len(d.chapters) == 0 {
		return nil
	}
	if c := &d.replaced; c.first == &d.chapters[0] && c.n == len(d.chapters) {
		return c.by
	}
	d.replaced = replacedUploads{first: &d.chapters[0], n: len(d.chapters)}
	gone := map[int]bool{}
	src := workch.Source{Title: d.name(), Chapters: make([]workch.Chapter, len(d.chapters))}
	for i, c := range d.chapters {
		src.Chapters[i] = workch.Chapter{ID: c.id, Name: c.name, Scanlator: c.scanlator, Missing: c.missing}
		if c.missing {
			gone[c.id] = true
		}
	}
	if len(gone) == 0 {
		return nil
	}
	by := map[int]int{}
	for _, q := range workch.Unify(0, []workch.Source{src}, nil).Sequences {
		for _, e := range q.Entries {
			i := slices.IndexFunc(e.Versions, func(r workch.Ref) bool { return !gone[r.Chapter] })
			if i < 0 {
				continue
			}
			for _, r := range e.Versions {
				if gone[r.Chapter] {
					by[r.Chapter] = e.Versions[i].Chapter
				}
			}
		}
	}
	d.replaced.by = by
	return by
}

// replacedUploads caches replacements for the list identified by its first element and length, as in listStamp.
type replacedUploads struct {
	first *chapter
	n     int
	by    map[int]int
}

type detailReadBtnKey struct {
	messages   locales.Messages
	kind       uint8 // 0=none, 1=workRead, 2=workRetry, 3=chapter
	chapterIdx int
	chapterID  int
	verb       string
	chapter    string
	accent     style.Color
	on         style.Color
}

func (a *app) detailReadBtnKey(d *detail, m locales.Messages, t *ui.Theme) detailReadBtnKey {
	k := detailReadBtnKey{messages: m}
	if w := d.work; w != nil {
		if w.work.ID != 0 {
			k.kind, k.verb = 1, m.CommonContinueReading()
		} else if !w.checked {
			if w.loadErr != nil {
				k.kind, k.verb, k.chapter = 2, m.CommonRetry(), m.WorkSources()
			} else {
				return k
			}
		}
	}
	if k.kind == 0 {
		if i, action := d.nextToRead(a.chapterFiles()); i >= 0 {
			k.kind = 3
			k.chapterIdx = i
			k.chapterID = d.chapters[i].id
			k.verb = detailReadLabel(m, action)
			k.chapter = d.chapters[i].name
		}
	}
	if k.kind != 0 && t != nil {
		k.accent, k.on = coverAccent(d.m, t)
	}
	return k
}

func (a *app) detailReadClick(d *detail, k detailReadBtnKey, entry string) func() {
	switch k.kind {
	case 1:
		return func() { a.startWorkRead(d, 0, 0, entry) }
	case 2:
		return func() { a.openWorkSources(d) }
	case 3:
		idx := k.chapterIdx
		return func() { a.openChapter(d, idx, entry) }
	}
	return nil
}

func (a *app) detailReadTarget(d *detail, m locales.Messages, entry string) (verb, chapter string, click func()) {
	k := a.detailReadBtnKey(d, m, nil)
	return k.verb, k.chapter, a.detailReadClick(d, k, entry)
}

func detailReadButtonLabel(m locales.Messages, verb, chapter string) string {
	if chapter != "" {
		return m.DetailReadWithChapter(verb, chapter)
	}
	return verb
}

func detailReadLabel(m locales.Messages, action detailReadAction) string {
	switch action {
	case detailReadActionStart:
		return m.DetailReadStart()
	case detailReadActionContinue:
		return m.CommonContinueReading()
	case detailReadActionRestart:
		return m.DetailReadRestart()
	}
	return ""
}

func detailStatusLabel(m locales.Messages, status backend.MangaStatus) string {
	switch status {
	case backend.StatusOngoing:
		return m.DetailStatusOngoing()
	case backend.StatusCompleted:
		return m.DetailStatusCompleted()
	case backend.StatusPublishingFinished:
		return m.DetailStatusPublishingFinished()
	case backend.StatusOnHiatus:
		return m.DetailStatusOnHiatus()
	case backend.StatusCancelled:
		return m.DetailStatusCancelled()
	case backend.StatusLicensed:
		return m.DetailStatusLicensed()
	}
	return ""
}

func (a *app) openDetail(m *manga) *detail {
	d := a.showDetail(m)
	if d != nil {
		a.recordDetailFocus(d)
		a.showDetailSnap(d)
		a.refreshDetail(d)
	}
	return d
}

func (d *detail) cancelLoad() {
	if d != nil && d.loadCancel != nil {
		d.loadCancel()
		d.loadCancel = nil
	}
}

func (a *app) showDetail(m *manga) *detail {
	if a.libraryWriting {
		a.say(a.messages().DetailLibraryUpdating())
		return nil
	}
	// A detail page shows a source. Library reloads write to it, which would strip a card of its work.
	if m.work != nil {
		m = a.shelfWorkSource(m)
	}
	a.cancelDetailSnapRefresh(m.id)
	d := &detail{m: m, loading: true}
	a.loadTrackPanel(m.id)
	if old := a.detail; old != nil {
		if a.readerReqDetail == old && a.screen != screenReader {
			a.cancelReaderRequest()
		}
		if a.readerDetail() != old {
			old.cancelLoad()
		}
		old.cancelWorkDetail()
		if old.m != nil && old.m.id != m.id {
			a.cancelMangaTracking(old.m.id)
		}
	}
	a.detail = d
	a.barChapterID = 0
	a.initWorkDetail(d)
	a.loadDetailInfoData(d)
	return d
}

func (d *detail) anyInfoSheet() bool {
	return d != nil && (d.forecastSheet || d.catchUpSheet || d.timelineSheet || d.bookmarksSheet)
}

func (d *detail) closeInfoSheets() {
	if d == nil {
		return
	}
	d.forecastSheet = false
	d.catchUpSheet = false
	d.timelineSheet = false
	d.bookmarksSheet = false
}

func (d *detail) openInfoSheet(target *bool) {
	if d == nil || target == nil {
		return
	}
	was := *target
	d.closeInfoSheets()
	*target = !was
}

func (a *app) loadDetailInfoData(d *detail) {
	if d == nil || d.m == nil || a.conn == nil || a.sessionCtx == nil {
		return
	}
	a.ensureReadTime(a.detailMemberIDs(d)...)
	if !a.cfg.detailInfoStrip() {
		return
	}
	a.clearFailedBookmarkThumbsForManga(d.m.id)
	key := a.detailForecastKey(d)
	if !key.IsZero() {
		a.loadWorkForecast(key)
	}
	scope, fallback := a.detailTimelineScope(d)
	if scope.valid() {
		a.loadTimeline(scope, timelineRange{}, fallback)
	}
}

func (a *app) reloadDetailInfoForWork(d *detail, workID int64) {
	if d == nil || d.m == nil || a.conn == nil || a.sessionCtx == nil || workID <= 0 {
		return
	}
	a.ensureReadTime(a.detailMemberIDs(d)...)
	if !a.cfg.detailInfoStrip() {
		return
	}
	a.clearFailedBookmarkThumbsForManga(d.m.id)
	a.loadWorkForecast(forecasts.WorkKeyOf(workID, d.m.id))
	a.loadTimeline(timelineScopeWork(workID), timelineRange{}, d.m.id)
}

func (d *detail) fill(r backend.MangaDetail) {
	var kept map[int][]int
	if r.PageBookmarksUnknown {
		kept = map[int][]int{}
		for _, c := range d.chapters {
			kept[c.id] = c.pageMarks
		}
	}
	d.fresh, d.stale, d.refetch, d.newer, d.pageMarksUnknown, d.pageMarksStale = true, false, false, false, r.PageBookmarksUnknown, false
	d.listed++
	d.title = r.Title
	d.realURL = r.WebURL
	var names []string
	for _, v := range []string{r.Author, r.Artist} {
		if v != "" && !strings.Contains(strings.Join(names, ""), v) {
			names = append(names, v)
		}
	}
	d.author = strings.Join(names, " / ")
	d.status = r.Status
	d.source, d.sourceID, d.managed = r.SourceName, r.SourceID, r.Local
	d.desc = strings.TrimSpace(r.Description)
	d.genres = r.Genre
	d.lastRead = r.LastReadChapter
	d.chapters = make([]chapter, len(r.Chapters))
	for i, n := range r.Chapters {
		d.chapters[i] = chapter{
			id: n.ID, order: n.Order, name: n.Name, number: n.Number, scanlator: n.Scanlator,
			uploaded: n.UploadedAt, pages: n.Pages,
			lastPage: n.LastPage, read: n.Read, downloaded: n.Downloaded,
			lastReadAt: n.LastReadAt, bookmarked: n.Bookmarked, pageMarks: slices.Clone(n.PageBookmarks),
			missing: n.Missing,
		}
		if kept != nil {
			d.chapters[i].pageMarks = kept[n.ID]
		}
	}
}

// Page-bookmark edits require live, known data and no unresolved write.
func (d *detail) pageMarksTrusted() bool { return d.fresh && !d.pageMarksUnknown && !d.pageMarksStale }

func (d *detail) name() string {
	if d.title != "" {
		return d.title
	}
	return d.m.title
}

// A detail stays attached to the section that opened it (the library if from is empty), and that section remains highlighted.
// Switching sections leaves the detail in place; it is neither drawn nor given shortcuts while its section is hidden.
func (d *detail) host() string {
	if d.from != "" {
		return d.from
	}
	return sectionLib
}

// shownDetail returns nil if the detail belongs to a different section.
func (a *app) shownDetail() *detail {
	if d := a.detail; d != nil && a.section == d.host() {
		return d
	}
	return nil
}

func (a *app) openDetailFrom(m *manga, from string) {
	if d := a.openDetail(m); d != nil {
		d.from = from
		a.recordDetailFocus(d)
		a.section = d.host()
	}
}

func (a *app) openDetailFromCover(m *manga, from string, ff feedFlight) {
	if d := a.openDetail(m); d != nil {
		d.from, d.slot, d.slotR = from, ff.slot, ff.r
		a.recordDetailFocus(d)
		a.section = d.host()
		a.flight = &flight{m: m, from: ff.from, toDetail: true, section: from, slot: ff.slot, cellR: ff.r, cellShadow: ff.sh}
	}
}

func (a *app) dropDetail() *detail {
	a.menu = nil
	d := a.detail
	if d != nil {
		a.detail = nil
		if a.readerReqDetail == d && a.screen != screenReader {
			a.cancelReaderRequest()
		}
		d.closeInfoSheets()
		if a.readerDetail() != d {
			d.cancelLoad()
		}
		d.cancelWorkDetail()
		if d.m != nil {
			a.cancelMangaTracking(d.m.id)
		}
		a.persistDetail(d)
		if a.similar != nil && a.similar.origin == d && !a.similarKept(a.section) {
			a.clearSimilar()
		}
		a.sweepLater()
	}
	return d
}

// goTo opens the section itself rather than its detail; close any detail attached there.
// Direct sidebar navigation changes section without closing its detail.
func (a *app) goTo(section string) {
	if d := a.detail; d != nil && d.host() == section {
		a.dropDetail()
	}
	a.section = section
}

func (a *app) closeDetail() {
	d := a.dropDetail()
	if d == nil {
		return
	}
	a.requestDetailFocusRestore(d)
	// Re-read now rather than after the coalescing window: the page being returned to may no longer hold this work,
	// and the cover should learn that before it lands.
	defer a.applyChanges()
	hero := d.returnCover()
	if d.from != "" {
		a.section = d.from
		// Do not fly the cover from a menu: the original section has no matching cover to animate from.
		if d.slot != "" && hero.W > 0 {
			a.flight = &flight{m: d.m, from: hero, section: d.from, slot: d.slot, cellR: d.slotR}
		}
		return
	}
	if hero.W > 0 {
		a.flight = &flight{m: d.m, from: hero}
	}
}

func (d *detail) backLabel(m locales.Messages) string {
	if d.from == sectionSimilar {
		return m.DetailBackTo(m.SimilarTitle())
	}
	for _, n := range navItems {
		if n.section == d.from {
			return m.DetailBackTo(n.label(m))
		}
	}
	return m.DetailBackToLibrary()
}

func (d *detail) indexOf(id int) int {
	return slices.IndexFunc(d.chapters, func(c chapter) bool { return c.id == id })
}

const riseStep = 80 * time.Millisecond

// Fix the three-column header to the cover height so the title or description cannot move the chapter list.
const (
	coverW = 220
	coverH = coverW * 4 / 3
	asideW = 272
	// Use these sizes when all three columns fit. As space narrows, shrink the gaps, aside, and information column toward these minima.
	infoMinW       = 400
	heroGap        = 32
	asideMinW      = 220
	infoTight      = 316 // Fits "continue reading" beside the default shelf buttons with their names in Chinese.
	gapTight       = 20
	gapStack       = 24 // gap between cover and information when the three-column layout does not fit
	trackRowH      = 32
	heroChapterMin = 48
	heroWideW      = coverW + asideW + 2*heroGap + infoMinW
	heroMinW       = coverW + asideMinW + 2*gapTight + infoTight
)

// heroColumns computes the gap and aside width from available space; an aside width of zero means the three-column layout does not fit.
func heroColumns(w float32) (gap, aside float32) {
	if w < heroMinW {
		return gapStack, 0
	}
	k := min((w-heroMinW)/(heroWideW-heroMinW), 1)
	return gapTight + k*(heroGap-gapTight), asideMinW + k*(asideW-asideMinW)
}

// detailListRow tags the hero (0), chapter heading (1), chapter row (2), and footer (3).
type detailListRow struct {
	kind uint8
	line lineKey
}

func (a *app) detailView() {
	c := ui.Current()
	d := a.detail
	if d == nil {
		return
	}
	a.refreshVisibleTimeline()
	if d.opened.IsZero() {
		d.opened = c.Now()
	}
	box := ui.Box().Style(style.Grow(1))
	boxSize := box.Size()
	box.Children(func() {
		a.detailList(d)
		ui.Show(live(func() bool { return d.picking }), func() {
			ui.DynamicOn(live(func() chapterPickBarKey {
				return a.chapterPickBarKey(d, boxSize.Get().Width, c.Locale())
			}), func(k chapterPickBarKey) {
				a.chapterPickBar(d, float32(k.width))
			})
		})
	})
	a.descSheet(d)
	a.workDetailSheet(d)
	a.tagSheet(d)
	a.forecastBasisSheet(d)
	a.catchUpSheet(d)
	a.readingTimelineSheet(d)
	a.detailBookmarksSheet(d)
	a.coverZoom(d, boxSize)
}

func (a *app) detailList(d *detail) {
	c := ui.Current()
	winSize := c.Size()
	compact := ui.NewMemo(func() bool { return winSize.Get().Width < chCompactAt })
	scroll := d.list.state()
	rowsMemo := ui.NewMemoFunc(func() []detailListRow {
		contentEpoch.Get()
		if mode, _ := d.listMode(); d.loading && mode == listSingle {
			return []detailListRow{{kind: 0}}
		}
		// chapterView also reads epoch for its other callers. Only content changes the row keys.
		v := ui.Untrack(func() *chapterView { return a.chapterView(d) })
		out := make([]detailListRow, 0, len(v.lines)+3)
		out = append(out, detailListRow{kind: 0})
		out = append(out, detailListRow{kind: 1})
		for _, l := range v.lines {
			out = append(out, detailListRow{kind: 2, line: l.key})
		}
		if len(v.lines) > 0 {
			out = append(out, detailListRow{kind: 3})
		}
		return out
	}, slices.Equal)

	list := ui.List(rowsMemo.Get, func(r detailListRow) detailListRow { return r }, func(r detailListRow, _ ui.ListRow) {
		switch r.kind {
		case 0:
			ui.Column().Children(func() {
				a.detailHero(d)
				a.detailOverviewStrip(d)
			})
		case 1:
			head := ui.Column().Style(style.Padding(a.pagePad(24, 32, 0, 0))).Children(func() { a.chapterHead(d) })
			rise(head, d.opened, 2*riseStep, 10)
		case 2:
			ui.Row().Style(style.Padding(a.pagePad(0, 32, 0, 0))).Children(func() { a.chapterLineRow(d, r.line, c.Now, compact.Get) })
		default:
			a.detailFooter(d, c.Now())
		}
	}).Style(style.Width(style.Fill), style.Height(style.Fill))
	list.Key("detailList")
	list.TrackScroll(scroll)
	d.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
}

// Put the clickable control above the drag strip and mark its row DragWindow. The outer row passes clicks through and leaves room for window controls.
// The back button starts at barH to align with the window-button bounds, then shrinks to barBtn when housed in the pinned pill.
func (a *app) detailBar() {
	c := ui.Current()
	d := a.detail
	if d == nil {
		return
	}
	t := ui.Untrack(c.Theme)

	room := ui.Row().PassThrough(true).Style(style.Position(style.Absolute), style.Top(edge), style.Left(func() float32 { return a.pageLeft() - 10 }), style.Right(live(a.capsRoom)), style.Height(barH))
	room.Children(func() {
		a.detailBarPill(d, t)
	})
}

const detailBarTitleW = 360

func (a *app) detailBarPill(d *detail, t *ui.Theme) {
	c := ui.Current()
	m := locales.In(c.Locale())
	stuck := func() bool { return d.dockProgress() == 1 }
	bar := ui.Row().PassThrough(true).Style(style.Height(barH), style.MinWidth(0), style.Padding(0, barPad), style.Gap(10), style.Align(style.Center))
	size := bar.Size()
	bar.Children(func() {
		// Only the absolute background changes its extent. Keep the glass
		// corners circular and the controls at their final positions.
		navGlass(ui.Box().DragWindow().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Radius(capsR),
			style.Width(func() float32 {
				if !stuck() {
					return barH
				}
				return lerp(barH, max(barH, size.Get().Width), d.dockGlassProgress())
			})))
		backLabel := d.backLabel(m)
		backHov := ui.NewSignal(false)
		back := ui.ButtonBase().Label(backLabel).Tooltip(m.DetailBackTooltip(backLabel)).Style(
			style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
			style.When(func() bool { return !stuck() }, style.Width(barH), style.Height(barH), style.Margin(0, -barPad), style.Radius(capsR)),
			style.Align(style.Center), style.Justify(style.Center),
			style.Hover(style.Background(rowHover)),
		)

		back.OnHover(backHov.Set)
		back.Children(func() {
			animIcon(iconBack, 18, iconAnimOpts{Hovered: backHov.Get})
		}).OnClick(act(a.closeDetail))
		a.registerFocusTarget(detailBackFocusKey, "", back)
		ui.Show(stuck, func() {
			d.dockCover = ui.Box().PassThrough(true).Style(style.Width(dockCoverW), style.Height(dockCoverH), style.Radius(miniR), style.Overflow(style.Clip), style.Background(t.Surface)).Children(func() {
				ui.Show(live(func() bool { return a.cover(d.m) != nil }), func() {
					img := ui.Image(live(func() ui.ImageSource { return d.m.image })).Fit(ui.Cover)
					a.nsfwImage(img.Element, d.m, true).Style(style.Width(style.Fill), style.Height(style.Fill))
				})
			})
			ui.Text(live(func() string { return d.name() })).PassThrough(true).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0), style.MaxWidth(detailBarTitleW), style.Margin(0, 6, 0, 0))
			ui.DynamicOn(live(func() detailReadBtnKey { return a.detailReadBtnKey(d, locales.In(c.Locale()), t) }), func(k detailReadBtnKey) {
				if click := a.detailReadClick(d, k, entryBar); click != nil {
					msg := k.messages
					readHov := ui.NewSignal(false)
					read := ui.ButtonBase().Label(detailReadButtonLabel(msg, k.verb, k.chapter)).Style(style.Height(barBtn), style.Padding(0, 16), style.Gap(6), style.Radius(barBtn/2), style.Align(style.Center))
					hidden := func() bool { return d.dockReadProgress() == 0 }
					read.IgnoreInput(hidden).AccessHidden(hidden).Style(ui.LiveOpacity(d.dockReadProgress))
					read.OnHover(readHov.Set)
					read.Children(func() {
						animIcon(iconPlay, 11, iconAnimOpts{Hovered: readHov.Get, Color: k.on})
						ui.Text(k.verb).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(k.on))
					}).OnClick(act(click))
					readFace(read, k.accent, barBtn/2)
					a.entryAt(entryBar, read, barBtn/2)
				}
			})
		})
	})
}

// Avoid a spring overshoot that would make the aside width negative.
var heroStackMotion = ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond}}

// Let three-column dimensions follow the available width directly. Animate only the switch between two and three columns.
type heroShape struct {
	stack func() float32 // 0 for three columns, 1 when the aside is folded into the information column
	infoW func() float32 // information column width in the two-column layout
}

func (a *app) detailHero(d *detail) {
	winSize := ui.Current().Size()
	ui.Column().Style(style.Padding(a.pagePad(dragH+16, 32, 0, 0))).Children(func() {
		row := ui.Row().Style(style.Height(coverH), style.Align(style.Stretch))
		rowSize := row.Size()
		// Estimate from window width until the row is measured, so the first frame does not animate in from the wrong layout.
		avail := func() float32 {
			if w := rowSize.Get().Width; w > 0 {
				return w
			}
			return winSize.Get().Width - a.pageLeft() - 32
		}
		// Keep the aside at least as wide as in the narrowest three-column layout while it collapses.
		columns := func() (gap, aside float32) { return heroColumns(max(avail(), heroMinW)) }
		moving := ui.AnimateTo(func() float32 {
			if _, aside := heroColumns(avail()); aside == 0 {
				return 1
			}
			return 0
		}, heroStackMotion)
		shape := heroShape{
			stack: func() float32 { return min(max(moving.Get(), 0), 1) },
			infoW: func() float32 { return avail() - coverW - gapStack },
		}
		row.Children(func() {
			cover := a.heroCover(d)
			d.heroEl = cover
			a.dockHero(d, cover, false)
			a.flyingTo(d.m, true, "", cover, nil)
			info := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4), style.MarginLeft(func() float32 {
				gap, _ := columns()
				return gap + (gapStack-gap)*shape.stack()
			})).Children(func() { a.detailInfo(d, shape) })
			rise(info, d.opened, 0, 10)
			// Keep the aside mounted at zero width and hidden so reopening does not reload it or replay its content animations.
			slot := ui.Column().Style(
				style.NoShrink(true),
				style.Width(func() float32 { _, w := columns(); return w * (1 - shape.stack()) }),
				style.MarginLeft(func() float32 { gap, _ := columns(); return gap * (1 - shape.stack()) }),
				style.Opacity(func() float32 { return max(1-1.6*shape.stack(), 0) }),
				style.Invisible(func() bool { return shape.stack() >= 1 }),
				style.Overflow(func() style.OverflowMode {
					if shape.stack() > 0 {
						return style.Clip
					}
					return style.Visible
				}),
			)
			slot.Children(func() {
				// Keep the inner width fixed during collapse so the content slides out rather than reflowing.
				aside := ui.Column().Style(style.Width(func() float32 { _, w := columns(); return w }), style.NoShrink(true), style.Grow(1)).
					Children(func() { a.trackAside(d) })
				rise(aside, d.opened, riseStep, 10)
			})
		})
	})
}

// The backdrop lights the hero only: it has dissolved before the chapter list, which stays on the plain page color.
const flowH = dragH + 16 + coverH + 56

func detailFlowLook(dark bool) flowLook {
	return flowLook{alpha: pickAlpha(dark, 0.72, 0.8), dark: dark}
}

// Attach the backdrop directly to the page transition so MyGO can finish its exit animation after the content unmounts.
func (a *app) detailBackdrop() {
	d := a.detail
	if d == nil {
		return
	}
	scroll := d.list.state()
	ui.Show(live(func() bool { return a.cover(d.m) != nil }), func() {
		box := ui.Box().IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Overflow(style.Clip),
			style.Y(func() float32 { return -scroll.Y() }),
			style.Height(flowH),
		)
		reduce := kitPrefs().ReduceMotion
		if !reduce {
			box.Style(
				style.Enter(style.Opacity(0)), style.Exit(style.Opacity(0)),
				ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: riseDuration, Ease: flightEase}}),
			)
		}
		// Flowing has the display refresh 30 times a second, also between two moves of a touchpad, which makes a slow scroll stutter.
		moved, moving := trackBusy(ui.NewSignal(false))
		ui.Watch(scroll.Y, func(float32, float32) { moved() })
		box.Children(func() { a.detailBackdropArt(d, scroll.Y, func() bool { return !moving() }) })
	})
}

// detailBackdropArt fills its parent with the colors of the cover, moving while the setting is on and still reports true. Build it once the cover is there.
func (a *app) detailBackdropArt(d *detail, scrollY func() float32, still func() bool) {
	c := ui.Current()
	t, reduce := ui.Untrack(c.Theme), kitPrefs().ReduceMotion
	fill := style.Of(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
	ui.Show(live(func() bool { return d.m.palette.ok }), func() {
		active, hidden := c.WindowActive(), c.WindowHidden()
		flow := ui.Box().Style(fill)
		flow.Draw(func(p *ui.Painter, rect ui.Rect) {
			if rect.H <= scrollY() {
				d.flowAt = time.Time{}
				return
			}
			now := p.Now()
			// Freeze animation when the window is not active or the backdrop is out of view; resume from the same point.
			if a.cfg.flowBackdrop() && ui.Untrack(still) && !reduce && active.Peek() && !hidden.Peek() {
				if !d.flowAt.IsZero() && now.After(d.flowAt) {
					d.flowTime += min(now.Sub(d.flowAt).Seconds(), 0.1) * flowSpeed
				}
				d.flowAt = now
				p.AnimationFrameRate(30)
			} else {
				d.flowAt = time.Time{}
			}
			paintFlow(p, rect, d, d.m.palette, float32(d.flowTime), detailFlowLook(ui.Untrack(c.Theme).Dark))
		})
		// A paused draw does not request frames, so repaint only when visible state changes.
		type flowEffectKey struct {
			visible bool
			flowOn  bool
			still   bool
			active  bool
			hidden  bool
			dark    bool
			pal     flowPalette
		}
		flowState := ui.NewMemo(func() flowEffectKey {
			epoch.Get()
			return flowEffectKey{
				visible: scrollY() < flowH,
				flowOn:  a.cfg.flowBackdrop(),
				still:   still(),
				active:  active.Get(),
				hidden:  hidden.Get(),
				dark:    c.Theme().Dark,
				pal:     d.m.palette,
			}
		})
		ui.Effect(func() {
			if !flowState.Get().visible {
				d.flowAt = time.Time{}
				return
			}
			flow.Repaint()
		})
	})
	ui.Show(live(func() bool { return !d.m.palette.ok }), func() {
		ui.Box().Style(fill).Mask(ui.Mask{Image: ui.LinearGradient{
			Angle: 180, Start: 0.05, End: 0.95, From: style.RGBA(0, 0, 0, 1), To: style.Transparent,
		}}).Children(func() {
			ui.Image(live(func() ui.ImageSource { return d.m.image })).Fit(ui.Cover).Style(
				style.Position(style.Absolute), style.Top(-160), style.Left(-120), style.Right(-120), style.Bottom(-160),
				style.Opacity(pickAlpha(t.Dark, 0.6, 0.5)), style.Blur(90),
			)
		})
	})
}

const (
	flowCPUW = 64
	flowCPUH = 40
)

func paintFlow(p *ui.Painter, box ui.Rect, d *detail, pal flowPalette, flowTime float32, look flowLook) {
	if box.W <= 0 || box.H <= 0 || look.alpha <= 0 {
		return
	}
	if p.Accelerated() || flowShaderOnCPU {
		paintFlowShader(p, box, pal, flowTime, look)
		return
	}
	asp := box.W / box.H
	key := flowCacheKey{pal: pal, t: flowTime, asp: asp, look: look}
	if d.flowBmp == nil || d.flowKey != key {
		if d.flowImg == nil {
			d.flowImg = image.NewRGBA(image.Rect(0, 0, flowCPUW, flowCPUH))
		}
		paintFlowCPU(d.flowImg, pal, flowTime, asp, look)
		if d.flowBmp == nil {
			d.flowBmp = ui.NewBitmap(d.flowImg)
		} else {
			d.flowBmp.Update(d.flowImg)
		}
		d.flowKey = key
	}
	p.ImageRegion(d.flowBmp, ui.Rect{}, box, ui.ImageOptions{})
}

func (a *app) detailInfo(d *detail, shape heroShape) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ui.Text(live(func() string {
		kind := m.DetailManga()
		if status := detailStatusLabel(m, d.status); status != "" {
			kind = m.DetailCategoryWithStatus(status)
		}
		return joinNonEmpty(" · ", kind, a.displayReason(m, d.m))
	})).TooltipTruncated().Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	name := live(func() string { return d.name() })
	title := ui.Text(name).TooltipTruncated().Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
	a.dockHero(d, title, true)
	ui.Show(live(func() bool { return d.author != "" }), func() {
		accent, _ := coverAccent(d.m, t)
		ui.Text(live(func() string { return d.author })).Style(style.FontSize(fontTitle), style.FontWeight(500), style.TextColor(accent), style.SingleLine(true))
	})
	a.tagRow(d)
	// Give up one description line in the two-column layout to make room for the rating without changing the header height.
	descH := func() float32 { return 90 - 22*shape.stack() }
	descN := func() int {
		if shape.stack() >= 0.5 {
			return 2
		}
		return 3
	}
	ui.Column().Style(style.Height(descH), style.Margin(10, 0, 0, 0), style.NoShrink(true)).Children(func() {
		// Rebuild only when the description, loading state, or error changes. More depends on text layout; unconditional rebuilds can make it flicker.
		type descState struct {
			problem string
			loading bool
			desc    string
		}
		ui.DynamicOn(live(func() descState {
			st := descState{loading: d.loading, desc: d.desc}
			if d.err != nil {
				st.problem = d.err(m)
			}
			return st
		}), func(st descState) {
			switch {
			case st.problem != "":
				problemLine(st.problem, act(func() { a.refreshDetail(d) }))
			case st.loading:
				spinner().Label(m.CommonLoading())
			default:
				text := ui.Text(d.desc).Style(style.FontSize(fontBody), style.LineHeight(22.0/fontBody), style.MaxLines(descN), style.Height(func() float32 { return 66 - 22*shape.stack() }), style.Overflow(style.Clip), style.Opacity(0.88))
				textSize := text.Size()
				ui.Show(func() bool {
					w := textSize.Get().Width
					return w > 0 && descLines(d.desc, w) > descN()
				}, func() {
					more := ui.ButtonBase().Label(m.DetailDescriptionMoreAccessible()).Style(style.Height(24), style.AlignSelf(style.Start))
					more.Children(func() {
						ui.Text(m.DetailDescriptionMore()).Style(style.FontSize(fontSmall), style.FontWeight(600))
					})
					more.OnClick(act(func() { d.sheet = true }))
				})
			}
		})
	})
	ui.Show(func() bool { return shape.stack() > 0 }, func() { a.trackRow(d, shape) })
	ui.Spacer()
	a.addFailLine(d.m)
	actions := ui.Row().Style(style.Gap(8), style.Align(style.Center))
	actionsSize := actions.Size()
	// The chapter title goes before the other buttons fold, so whether a quick
	// shelf button has its name does not vary with the title beside it.
	layout := live(func() heroActionLayout {
		w := actionsSize.Get().Width
		if w <= 0 {
			return heroUnfolded
		}
		read := float32(-8) // Without a read button there is no gap after it either.
		if verb, _, click := a.detailReadTarget(d, m, entryHero); click != nil {
			read = heroReadWidth(verb)
		}
		return a.heroLayout(d, m, w-read)
	})
	actions.Children(func() {
		ui.DynamicOn(live(func() detailReadBtnKey { return a.detailReadBtnKey(d, locales.In(c.Locale()), t) }), func(k detailReadBtnKey) {
			if click := a.detailReadClick(d, k, entryHero); click != nil {
				msg := k.messages
				readHov := ui.NewSignal(false)
				minW := heroReadWidth(k.verb)
				read := ui.ButtonBase().Key("detail-read").Label(detailReadButtonLabel(msg, k.verb, k.chapter)).Style(
					style.Height(36), style.Padding(0, 18, 0, 16), style.Gap(8), style.Radius(18), style.Align(style.Center),
					style.Overflow(style.Clip), style.Shrink(1),
					style.MinWidth(func() float32 {
						w := actionsSize.Get().Width
						if w <= 0 {
							return minW
						}
						// Past the last fold, clip the verb rather than push "more" out of the row.
						lay := layout()
						return min(minW, max(w-a.heroSideWidth(d, msg, lay)-a.heroSideGrowth(d, msg, lay), 0))
					}),
				)
				read.OnHover(readHov.Set)
				read.Children(func() {
					animIcon(iconPlay, 13, iconAnimOpts{Hovered: readHov.Get, Color: k.on})
					ui.Text(k.verb).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(k.on), style.SingleLine(true), style.NoShrink(true))
					if k.chapter != "" {
						// Hide the visual chapter title when there is too little room to show useful text. Keep it in the button's accessible name.
						baseNeed := heroReadWidth(k.verb) + 8 + min(shapeText(k.chapter, style.FontSize(fontBody), 0).Width, heroChapterMin)
						fits := live(func() bool {
							w := actionsSize.Get().Width
							return w <= 0 || w >= baseNeed+a.heroSideWidth(d, msg, heroUnfolded)
						})
						// The sidebar making or taking that room, the button grows and shrinks with the title.
						open := ui.NewAnimated(boolF(ui.Untrack(fits)), contSwapAnim)
						ui.Watch(fits, func(on, _ bool) {
							if a.sideMoving() {
								open.Set(boolF(on))
							} else {
								open.Jump(boolF(on))
							}
						})
						chapterW := min(float32(math.Ceil(float64(shapeText(k.chapter, style.FontSize(fontBody), 0).Width*kitPrefs().TextScale))), 220)
						ui.Show(live(func() bool { return fits() || open.Get() > 0 }), func() {
							ui.Row().Style(
								style.MinWidth(0), style.Shrink(1), style.Overflow(style.Clip),
								style.Width(func() float32 { return chapterW * open.Get() }),
								// Closed, it takes its gap back too.
								style.Dynamic(func() style.Attr { return style.Margin(0, 0, 0, -8*(1-open.Get())) }),
								style.Opacity(func() float32 { return 0.7 * open.Get() }),
							).Children(func() {
								ui.Text(k.chapter).Style(style.FontSize(fontBody), style.TextColor(k.on), style.SingleLine(true), style.MinWidth(func() float32 {
									if open.Get() < 1 {
										return chapterW // Cut it off rather than have its ellipsis run along.
									}
									return 0
								}))
							})
						})
					}
				}).OnClick(act(click))
				readFace(read, k.accent, 18)
				a.entryAt(entryHero, read, 18)
			}
		})
		a.heroActions(d, layout)
	})
}

// heroReadWidth is the width of the read button without its chapter title.
func heroReadWidth(verb string) float32 {
	return 16 + 13 + 8 + shapeText(verb, style.Of(style.FontSize(fontBody), style.FontWeight(600)), 0).Width + 18
}

func (a *app) descSheet(d *detail) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	openDialog(&d.sheet, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		panelGlass(panel.Style(style.Width(560), style.MaxHeight(480), style.Padding(20, 20, 24, 24), style.Gap(8), style.Radius(sheetR))).Label(m.DetailDescriptionAccessible())
		ui.Row().Style(style.Gap(12), style.Align(style.Start)).Children(func() {
			ui.Text(live(func() string { return d.name() })).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
			sheetCloseButton("description-close", m.DetailCloseDescription(), act(func() { d.sheet = false }))
		})
		meta := joinNonEmpty(" · ", d.author, strings.Join(a.shownTags(d.m.id, d.genres), " · "))
		if meta != "" {
			ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()))
		}
		ui.ScrollView().Style(style.Grow(1), style.Shrink(1), barLane(6, 20)).Children(func() {
			ui.Text(d.desc).Style(style.FontSize(fontBody), style.LineHeight(24.0/fontBody))
		})
	})
}

func descLines(desc string, w float32) int {
	attr := style.FontSize(fontBody)
	h := shapeText(desc, attr, w).Height
	line := shapeText("字", attr, w).Height
	if line <= 0 {
		return 0
	}
	return int(h/line + 0.5)
}

func pickAlpha(dark bool, inDark, inLight float32) float32 {
	if dark {
		return inDark
	}
	return inLight
}

func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

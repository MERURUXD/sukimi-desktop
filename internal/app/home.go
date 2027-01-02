package app

import (
	"context"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type homePage struct {
	reads        []homeRead
	anyRead      bool // Distinguish no reading history from no current resume targets.
	loaded       bool
	loading      bool
	recentCancel context.CancelFunc
	// Bump recentRev whenever Recent Reads is replaced by a response or snapshot, so widgets can distinguish data changes from gen invalidation.
	recentRev int
	err       catalogError
	gen       int
	stale     bool // Progress or history changed; reload on the next Home access.
	cur       int
	// Previous position of the Continue Reading progress indicator.
	contFrac    float32
	contFracSet bool
	contShades  map[contShadeSlot]*contShade
	recent      []backend.Read // Retain raw results for refiltering after NSFW settings or marks change. Nil means no result yet.
	hideKey     homeHideKey
	opening     int
	seed        string
	batch       int
	editing     bool     // Edit mode lasts only until leaving Home.
	adding      bool     // Whether the Add Widget panel is open.
	sheet       string   // Widget being edited; empty means its panel is closed.
	peek        bool     // Held from the widget editor: fade the editor out to check the live Home layout.
	full        float32  // Full-width card width, used to lay out the edit preview.
	shown       []string // Cards rendered this frame; use them to choose neighbors when moving a widget.
	week        homeWeek
	stats       homeStats
	drag        homeDrag
	scroll      *ui.ScrollState
	viewport    ui.Element // Home scroll viewport, whose visible bounds determine the calendar popup placement.
	// folding has the cards the moving sidebar takes to another form. They are laid out once, for the room they end up with,
	// and it says whether their covers glide there. In a card that moves itself they do not, but crossfade with the rest.
	folding    map[string]bool
	tileGlides glides[string]
	statsEnds  [2]float32 // As the sidebar moves, the room the statistics go to and the one on the other side. Else none.
	contCovers *contCovers
	contGlow   contGlow
	rebuilds   int // Tests bump it to rebuild every card and compare it with what the signatures kept.

	// library groups the library by work, at most once, while homeCards builds a frame. It is nil otherwise.
	library func() workGroups

	// groupCache reuses groupLibrary across frames while library/marks/shelf/hide revisions are unchanged.
	groupCacheKey   workGroupsKey
	groupCacheValid bool
	groupCache      workGroups
	groupBuilds     int

	// cardW holds each mounted card's live inner width closure so non-gliding cards track outer width without rebuilding.
	cardW map[string]*homeCardW

	// locale reads the active window locale when mounted, avoiding ui.Current panics in off-frame callers.
	locale func() string
}

type homeCardW struct {
	live   func() float32
	target func() float32
	form   func() homeForm
}

// Store no manga pointer: Recent Reads can arrive before the library, so resolve the ID through mangaRef each frame.
type homeRead struct {
	home.Reading
	title, cover, source string
	author, sourceName   string
	status               backend.MangaStatus
	unread               int
	at                   int64
}

func (a *app) openHome() *homePage {
	if p := a.homePage; p != nil {
		w := &p.week
		if w.asOf != 0 && w.asOf != home.WeekStart(a.now) {
			p.stale = true
		}
		w.monthSeen = w.monthSeen || a.homeShows("month")
		switch {
		case p.stale && !p.loading && !w.loading:
			a.loadHome(p)
		case !p.stale && w.want != home.Since(a.now, w.monthSeen):
			// When the month view first needs a wider range, extend the fetch to the earlier calendar start. Request it once so failure does not create a retry loop.
			a.loadWeek(p)
		}
		a.homeLazy(p)
		return p
	}
	p := a.newHomePage(a.homeShows("month")) // When the calendar is visible initially, include its first cell in the fetch instead of fetching one week and then fetching again.
	a.homeLazy(p)
	return p
}

// newHomePage initializes and fetches Home data without building modules or layout, so widgets work even before Home is visited.
func (a *app) newHomePage(monthSeen bool) *homePage {
	// Keep the seed for this Home state instead of changing it on each visit, unlike the web app.
	p := &homePage{seed: strconv.FormatInt(a.now.UnixNano(), 36), scroll: ui.NewScrollState()}
	a.homePage = p
	p.week.monthSeen = monthSeen || a.widgets != nil // The large system widget needs the current month's calendar.
	a.loadHome(p)
	a.showHomeSnap(p)
	return p
}

// cancelInFlight cancels all active Home requests and clears their handles.
func (p *homePage) cancelInFlight() {
	if p == nil {
		return
	}
	if p.recentCancel != nil {
		p.recentCancel()
		p.recentCancel = nil
	}
	if p.week.cancel != nil {
		p.week.cancel()
		p.week.cancel = nil
	}
	if p.stats.cancel != nil {
		p.stats.cancel()
		p.stats.cancel = nil
	}
	if p.stats.worksCancel != nil {
		p.stats.worksCancel()
		p.stats.worksCancel = nil
	}
}

func (a *app) homeReqCtx() (context.Context, context.CancelFunc) {
	base := a.sessionCtx
	if base == nil {
		base = context.Background()
	}
	return context.WithCancel(base)
}

func (a *app) loadHome(p *homePage) {
	if p.recentCancel != nil {
		p.recentCancel()
		p.recentCancel = nil
	}
	p.gen++
	gen := p.gen
	p.loading, p.stale = true, false
	a.loadWeek(p)
	reqCtx, reqCancel := a.homeReqCtx()
	p.recentCancel = reqCancel
	s := a.conn
	a.later(func() func() {
		defer reqCancel()
		r, err := s.RecentReads(reqCtx)
		return func() {
			defer a.settleQuit() // Quit can wait for this fetch because widgets use its result.
			if gen != p.gen {
				return
			}
			p.recentCancel = nil
			p.loading = false
			if err != nil {
				p.err = detailOf(err)
				return
			}
			p.err, p.loaded, p.recent = nil, true, r
			p.recentRev++
			a.fillHome(p)
			a.saveHomeRecent(r)
		}
	})
}

// syncHomeHide refilters Home after NSFW settings or marks change and reports whether it did.
func (a *app) syncHomeHide() bool {
	p := a.homePage
	if p == nil || p.recent == nil || p.hideKey == a.homeHideKey() {
		return false
	}
	a.fillHome(p)
	return true
}

// fillHome reapplies the NSFW visibility filter before choosing resume and weekly reads, so later eligible entries fill any gaps.
func (a *app) fillHome(p *homePage) {
	p.hideKey = a.homeHideKey()
	var nodes []backend.Read
	for _, n := range p.recent {
		if !a.homeHidden(a.strayFrom(a.mangaRef(n.Manga.ID, n.Manga.Title, n.Manga.Cover), n.Manga.SourceID)) {
			nodes = append(nodes, n)
		}
	}
	p.fill(nodes, len(p.recent) >= backend.RecentReadsLimit, a.now.Unix(), a.personalRepresentative)
	a.writeContinueWidget(p)
}

// full means the result hit the server limit, so earlier days in the range may be incomplete.
func (p *homePage) fill(nodes []backend.Read, full bool, now int64, representative func(int) int) {
	reads := make([]home.Read, len(nodes))
	p.anyRead = false
	for i, n := range nodes {
		c := n.Chapter
		reads[i] = home.Read{
			Manga: n.Manga.ID,
			Chapter: home.Chapter{ID: c.ID, Name: c.Name, Number: c.Number, Pages: c.Pages, LastPage: c.LastPage,
				Read: c.Read, LastReadAt: c.LastReadAt},
			Visible: home.Visible(c.LastReadAt, c.HiddenAt),
		}
		if u := n.FirstUnread; u != nil {
			reads[i].FirstUnread = &home.Chapter{ID: u.ID, Name: u.Name, Number: u.Number, Pages: u.Pages, LastPage: u.LastPage,
				LastReadAt: u.LastReadAt}
		}
		p.anyRead = p.anyRead || reads[i].Visible
	}
	p.fillWeekReads(nodes, full, reads)
	was, _ := p.current()
	p.reads = nil
	byChapter := make(map[int]backend.Manga, len(nodes))
	for _, node := range nodes {
		byChapter[node.Chapter.ID] = node.Manga
	}
	seen := make(map[int]bool)
	for _, x := range home.Continue(reads, now, len(reads)) {
		id := representative(x.Manga)
		if seen[id] {
			continue
		}
		seen[id] = true
		mg := byChapter[x.Chapter.ID]
		p.reads = append(p.reads, homeRead{
			Reading: x, title: mg.Title, cover: mg.Cover, source: mg.SourceID, at: x.Chapter.LastReadAt,
			author: mg.Author, sourceName: mg.SourceName, status: mg.Status, unread: mg.Unread,
		})
		if len(p.reads) == homeReads {
			break
		}
	}
	// After refresh keep the selected title in view, even when its sorted position has moved.
	p.cur = max(0, slices.IndexFunc(p.reads, func(r homeRead) bool { return representative(r.Manga) == representative(was.Manga) }))
}

func (a *app) homeManga(r homeRead) *manga {
	return a.strayFrom(a.mangaRef(r.Manga, r.title, r.cover), r.source)
}

func (p *homePage) current() (homeRead, bool) {
	if p == nil || len(p.reads) == 0 {
		return homeRead{}, false
	}
	return p.reads[p.cur%len(p.reads)], true
}

func (a *app) homeView() {
	c := ui.Current()
	p := a.openHome()
	p.locale = c.Locale
	if p.scroll == nil {
		p.scroll = ui.NewScrollState()
	}
	a.syncHomeHide()
	ui.Watch(epoch.Get, func(_, _ int) {
		a.openHome()
		if a.syncHomeHide() {
			// The cards may have been laid out from the old filter before this watcher ran.
			touch()
		}
	})
	box := ui.Box().Style(style.Grow(1))
	boxSize := box.Size()
	winSize := c.Size()
	box.Children(func() {
		p.viewport = ui.ScrollView().TrackScroll(p.scroll).Style(style.Width(style.Fill), style.Height(style.Fill))
		// The viewport dimensions update after layout. Remeasure an open calendar popup then so its height and direction follow window shrinkage.
		ui.Watch(p.viewport.Size().Get, func(_, _ ui.Size) {
			if p.week.remeasurePop(p.viewport) {
				touch()
			}
		})
		p.viewport.Children(func() {
			ui.Column().Style(style.Padding(a.pagePad(shelfTop, shelfRight, homeBottom, 0))).Children(func() {
				a.homeTitle()
				ui.Dynamic(func() {
					epoch.Get()
					a.homeNotice(p)
				})
				a.homeGrid(p, func() float32 {
					bw := boxSize.Get().Width
					if bw <= 0 {
						bw = winSize.Get().Width
					}
					return max(bw-a.pageLeft()-shelfRight, 0)
				})
				p.homeEditButton()
			})
		})
	})
}

const homeBottom = 72

// homeNotice shows page-wide status independently of any removable card.
func (a *app) homeNotice(p *homePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	msg, retry := "", func() {}
	switch {
	case a.homeHidePending() && p.loaded && !a.busy && !a.marksLoading(marks.NSFW):
		what := m.HomeNsfwMarksFailed()
		if !a.libraryLoaded {
			what = m.HomeLibraryFailed()
		}
		msg = m.HomeHiddenNsfwNotice(what)
		retry = func() {
			if a.libraryLoaded {
				a.loadMarks(marks.NSFW)
			} else {
				a.loadLibrary()
			}
		}
	case p.err != nil:
		// A failed refresh preserves old data in the cards, but stale has been cleared and will not retry on its own. Offer manual retry.
		msg, retry = m.HomeContinueLoadFailed(p.err(m)), func() { a.loadHome(p) }
	default:
		return
	}
	pageProblem(msg, act(retry)).Style(style.Margin(0, 0, homeTitleGap, 0))
}

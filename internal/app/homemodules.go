package app

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Use a solid background except for bare cards such as Continue Reading, which draw their own blurred covers.
func homeCardColor(t *ui.Theme) s.Color {
	if t.Dark {
		return s.Hex("#212121")
	}
	return s.Hex("#fafafa")
}

const (
	homeCardPad  = 20
	homeHeadGap  = 18
	homeTitleGap = 24
)

type homeModule struct {
	id     string
	title  string    // The name of the shelf it shows, if any.
	span   home.Span // Default span, which the user can change while editing Home.
	off    bool
	bare   bool        // Draw a custom background without the shared solid fill or title row.
	styles []homeStyle // The first style is the default; extra styles enable the widget editor.
	block  func(a *app, p *homePage, w float32) (b homeBlock, ok bool)
	// form tells apart the layouts a card has at different widths. Nil means it has one.
	form func(a *app, p *homePage, w float32) homeForm
}

// homeForm is one of the layouts of a card. Going from one to another, covers glide to their places; with fades the
// whole card crossfades instead.
type homeForm struct {
	id     string
	fades  bool
	halved bool // Half of the page wide.
}

func formOf(fades bool, parts ...any) homeForm {
	return homeForm{id: fmt.Sprint(parts...), fades: fades}
}

func tileForm(_ *app, _ *homePage, w float32) homeForm { return formOf(false, homeTileCount(w)) }

func (m homeModule) formAt(a *app, p *homePage, w float32) homeForm {
	if m.form == nil {
		return homeForm{}
	}
	return m.form(a, p, w)
}

// folds reports whether the moving sidebar takes a card to another form.
func (p *homePage) folds(id string) bool { _, ok := p.folding[id]; return ok }

// homeGliding reports whether a card made now takes over from one in another form, as the sidebar moves.
func (a *app) homeGliding(p *homePage, id string) bool { return p.folding[id] && a.sideMoving() }

// cardInnerW returns a reactive inner width for id. While the card is gliding to another form, it subscribes
// to a.sidePose so it switches back to the live width once the fold settles, while tracking mid-fold resizes
// for the active layer and keeping w for an exiting layer (or lab specimens outside homeCardView).
func (a *app) cardInnerW(p *homePage, id string, w float32) func() float32 {
	ref := p.cardW[id]
	if ref == nil {
		return func() float32 { return w }
	}
	buildForm := ui.Untrack(ref.form)
	return func() float32 {
		if a.sidePose != nil && a.sidePose.Get() != boolF(a.sideOpen()) && p.folding[id] {
			if ref.form() == buildForm {
				return ref.target()
			}
			return w
		}
		return ref.live()
	}
}

// homeStyle's ID is stored in the layout; the empty default ID is omitted.
type homeStyle struct{ id string }

var contStyles = []homeStyle{
	{""},
	{"ticket"},
}

// Module layouts choose their width tier from the measured content width.
type homeBlock struct {
	meta   string
	action func()
	body   func()
	// sig is required: outside a resize the card is rebuilt only when it changes. Cover everything body and action capture while building
	// that no binding tracks, starting with the width; homeCardKey adds the title, meta, locale and edit state.
	// It runs after every touch, covers landing included, so keep it cheap.
	sig func() string
}

// homeSig collects the data a card captured.
type homeSig struct{ strings.Builder }

func (g *homeSig) add(parts ...any) { fmt.Fprintf(g, "%#v", parts) }

// manga adds the pointer besides the title: handlers and cover bindings hold it, and a library change can put another object in its place.
func (g *homeSig) manga(m *manga) { g.add(m, m.title) }

// homeTilesSig covers homeTileRow.
func homeTilesSig(tiles []homeTile, parts ...any) func() string {
	return func() string {
		var g homeSig
		g.add(parts...)
		for _, x := range tiles {
			g.manga(x.m)
			g.add(x.sub)
		}
		return g.String()
	}
}

// homeCardKey decides when homeCardView rebuilds the header and body.
func homeCardKey(p *homePage, k homeCard, locale string) string {
	var g homeSig
	g.add(locale, k.mod.name(locales.In(locale)), k.mod.bare, k.block.meta, p.editing, p.rebuilds)
	return g.String() + k.block.sig()
}

var homeModules = []homeModule{
	{id: "continue", span: home.Full, bare: true, block: (*app).continueBlock, form: (*app).contForm, styles: contStyles},
	{id: "week", span: home.Full, block: (*app).weekBlock, form: func(_ *app, _ *homePage, w float32) homeForm {
		return formOf(true, w < weekCompactAt)
	}},
	// Month shares Week's update data and is hidden by default to avoid two full-width update modules.
	{id: "month", span: home.Full, off: true, block: (*app).monthBlock},
	{id: "stats", span: home.Half, block: (*app).statsBlock},
	{id: "stale", span: home.Half, block: (*app).staleBlock, form: tileForm},
	{id: "later", span: home.Full, block: (*app).laterBlock, form: tileForm},
	{id: "random", span: home.Half, block: (*app).randomBlock, form: tileForm},
	{id: "downloads", span: home.Half, block: (*app).downloadsBlock, form: func(_ *app, _ *homePage, w float32) homeForm {
		return formOf(true, homeDLFit(w))
	}},
}

func homeDefaults() home.Default {
	d := home.Default{Span: map[string]home.Span{}}
	for _, m := range homeModules {
		d.Order = append(d.Order, m.id)
		d.Span[m.id] = m.span
		if m.off {
			d.Hidden = append(d.Hidden, m.id)
		}
	}
	return d
}

func homeModuleByID(id string) homeModule {
	return homeModules[slices.IndexFunc(homeModules, func(m homeModule) bool { return m.id == id })]
}

type homeCard struct {
	mod    homeModule
	cell   home.Cell
	block  homeBlock
	form   homeForm
	innerW float32
	empty  bool // Whether this empty module is only present for editing.
}

// homeCards also reports whether half-width cards go to sit side by side, or below each other, as the sidebar moves. The
// cards then have the places they end up with, and the height is that of the sidebar's place on the way.
func (a *app) homeCards(p *homePage, full float32) (_ []homeCard, h float32, dealt bool) {
	moving := a.sideMoving() && !p.editing
	to, other := full, full
	if moving {
		to, other = a.foldEnds(full)
		dealt = (home.HalfW(to) < to) != (home.HalfW(other) < other)
	}
	p.folding = map[string]bool{}
	p.statsEnds = [2]float32{}
	// Several cards pick from the whole library; reuse the cached grouping across frames when revisions are unchanged.
	p.library = sync.OnceValue(func() workGroups { return a.homeWorkGroups(p) })
	defer func() { p.library = nil }()
	l := a.homeLayout()
	def := a.homeDefaults()
	span := func(id string) home.Span { return l.SpanOf(def, id) }
	vis := l.Visible()
	var ids []string
	blocks := map[string]homeCard{}
	for _, id := range vis {
		m, ok := a.homeModule(id)
		if !ok {
			continue
		}
		half := span(id) == home.Half
		inner := func(full float32) float32 {
			if half {
				full = home.HalfW(full)
			}
			if !m.bare {
				full -= 2 * homeCardPad
			}
			return max(full, 0)
		}
		w := inner(full)
		form := m.formAt(a, p, w)
		form.halved = half && home.HalfW(full) < full
		if moving {
			end := m.formAt(a, p, inner(to))
			if dealt && half || end != m.formAt(a, p, inner(other)) {
				w, form = inner(to), end
				form.halved = half && home.HalfW(to) < to
				p.folding[id] = !(dealt && half)
			} else if id == "stats" {
				p.statsEnds = [2]float32{inner(to), inner(other)}
			}
		}
		b, ok := m.block(a, p, w)
		card := homeCard{mod: m, block: b, form: form, innerW: w}
		if !ok {
			if !p.editing {
				continue
			}
			// Reserve empty modules in edit mode so users can still move or remove them.
			card.block, card.empty = homeEmptyBlock(m), true
		}
		blocks[id] = card
		ids = append(ids, id)
	}
	if dealt {
		full = to
	}
	cells, h := home.Place(ids, span, full)
	if dealt {
		_, was := home.Place(ids, span, other)
		h = lerp(h, was, min(absFloat32(a.sideWidth()-lerp(railW, sideW, boolF(a.sideOpen())))/(sideW-railW), 1))
	}
	out := make([]homeCard, len(cells))
	for i, cell := range cells {
		k := blocks[cell.ID]
		k.cell = cell
		if k.mod.bare && k.empty {
			k.mod.bare = false
			k.innerW = max(k.innerW-2*homeCardPad, 0)
		}
		out[i] = k
	}
	return out, h, dealt
}

func homeAllButton(key, label string, onClick func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	b := glassButton(ui.ButtonBase().Key(key).Label(label).Style(s.Height(ctrlH), s.Padding(0, 10, 0, 14), s.Gap(6), s.Radius(ctrlR)), ui.Untrack(c.Theme), false)
	b.OnHover(hov.Set)
	b.Children(func() {
		ui.Text(m.CommonAll()).Style(s.FontSize(fontBody), s.SingleLine(true))
		animIcon(iconChevron, 14, iconAnimOpts{Hovered: hov.Get})
	}).OnClick(act(onClick))
}

type homeTile struct {
	m     *manga
	sub   string
	muted s.Color
	week  bool
	done  bool
	badge string
	bar   bool
	pct   int
}

// The single cover row has 204 of 250 body units left after its two text lines; covers are at most 153 by 204.
const (
	homeTileMaxW = 153
	homeTileGap  = 16
)

// Use the fewest covers that stay within homeTileMaxW; w is the card's content width.
func homeTileCount(w float32) int {
	return max(1, int(math.Ceil(float64((w+homeTileGap)/(homeTileMaxW+homeTileGap)))))
}

func homeTileWidth(w float32, n int) float32 {
	return (w - homeTileGap*float32(n-1)) / float32(n)
}

var homeSwapAnim = ui.Animation{Duration: 260 * time.Millisecond, Ease: flightEase}

// Only random picks change the batch key. Old tiles drop and fade before new tiles rise in sequence.
func (a *app) homeTileRow(p *homePage, module string, tiles []homeTile, n int, w float32, batch int) {
	c := ui.Current()
	gliding := a.homeGliding(p, module)
	swap := module == "random" && !gliding && !ui.Untrack(c.Preferences).ReduceMotion
	if p.tileGlides == nil {
		p.tileGlides = glides[string]{}
	}
	liveW := a.cardInnerW(p, module, w)
	ui.Row().Role(ui.RoleList).Style(
		s.Gap(homeTileGap), s.Align(s.Start),
		s.Dynamic(func() s.Attr {
			if a.sidePose != nil && a.sidePose.Get() != boolF(a.sideOpen()) && p.folding[module] {
				return s.Of(s.Width(liveW()), s.NoShrink(true))
			}
			return s.Width(s.Fill)
		}),
	).Children(func() {
		for i, x := range tiles {
			slot := module + ":" + strconv.Itoa(x.m.id)
			if module == "random" {
				slot = module + "#" + strconv.Itoa(batch) + ":" + strconv.Itoa(x.m.id)
			}
			tile := a.homeCoverTile(slot, x)
			mark, fresh := p.tileGlides.mark(gliding, slot)
			if !swap {
				tile.Style(ui.Animate(&ui.Transition{Match: mark, ClipInset: true, Animation: sideFold}))
				if gliding && fresh {
					fadeIn(tile, sideFold)
				}
			} else {
				an := homeSwapAnim
				an.Delay = time.Duration(i) * 30 * time.Millisecond
				tile.Style(
					s.Enter(s.Y(8), s.Opacity(0)),
					s.Exit(s.Y(8), s.Opacity(0)),
					ui.Animate(&ui.Transition{Match: mark, Animation: an, Colors: true, Opacity: true, Pose: true, AfterExits: true}),
				)
			}
		}
		for range max(0, n-len(tiles)) {
			ui.Box().IgnoreInput(true).Style(s.Grow(1), s.Basis(0), s.MinWidth(0))
		}
	})
}

func (a *app) homeCoverTile(slot string, x homeTile) ui.Element {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	m := x.m
	hov := ui.NewSignal(false)
	// Label the focusable wrapper so a screen reader can announce it before its cover loads.
	tile := accessibleWorkCard(m.title).Key(slot).Style(s.Gap(8), s.Grow(1), s.Basis(0), s.MinWidth(0))
	tile.OnHover(hov.Set)
	var cover ui.Element
	var sh func() coverShadow
	open := act(func() {
		var cur coverShadow
		if sh != nil {
			cur = sh()
		}
		a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: cover.Bounds(), r: coverR, sh: cur})
	})
	a.rowMenu(tile, slot, msgs.HomeModuleActions(m.title), func() []menuItem { return a.homeTileMenu(m, open) })
	menuOpen := a.rowMenuOpen(slot)
	active := func() bool { return hov.Get() || menuOpen() || tile.FocusWithin() }
	lifted := func() bool { return hov.Get() || menuOpen() }
	tile.Children(func() {
		cover = ui.Box().Style(s.Width(s.Fill), s.AspectRatio(3.0/4), s.Radius(coverR), s.Overflow(s.Clip), s.Background(s.Palette.Surface))
		cover.Children(func() {
			a.coverArtLive(cover, m, active, "")
		})
		sh = liftCover(cover, lifted)
		a.flyingTo(m, false, slot, cover, sh)
		a.registerFocusTarget(detailFocusKey(sectionHome, slot), detailFocusGroup(sectionHome), tile)
		ui.Column().Style(s.Gap(2), s.MinWidth(0)).Children(func() {
			ui.Text(m.title).Style(s.FontSize(fontBody), s.FontWeight(600), s.SingleLine(true))
			ui.Text(x.sub).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
	})
	tile.OnClick(open)
	return tile
}

func (a *app) homeTileView(slot string, x homeTile) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	m := x.m
	// Label the focusable wrapper so a screen reader can announce it before its cover loads.
	label := m.title
	if x.week {
		label = homeWeekTileLabel(msgs, m.title, x.sub, x.done)
	}
	hov := ui.NewSignal(false)
	tile := accessibleWorkCard(label).Key(slot).Style(s.Gap(8), s.Grow(1), s.Basis(0), s.MinWidth(0))
	tile.OnHover(hov.Set)
	var cover ui.Element
	var sh func() coverShadow
	open := act(func() {
		var cur coverShadow
		if sh != nil {
			cur = sh()
		}
		a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: cover.Bounds(), r: coverR, sh: cur})
	})
	a.rowMenu(tile, slot, msgs.HomeModuleActions(m.title), func() []menuItem { return a.homeTileMenu(m, open) })
	menuOpen := a.rowMenuOpen(slot)
	active := func() bool { return hov.Get() || menuOpen() || tile.FocusWithin() }
	lifted := func() bool { return hov.Get() || menuOpen() }
	tile.Children(func() {
		cover = ui.Box().Style(s.AspectRatio(3.0/4), s.Radius(coverR), s.Overflow(s.Clip), s.Background(s.Palette.Surface))
		cover.Children(func() {
			a.coverArtLive(cover, m, active, "")
			homeTileMarks(x)
		})
		sh = liftCover(cover, lifted)
		a.flyingTo(m, false, slot, cover, sh)
		a.registerFocusTarget(detailFocusKey(sectionHome, slot), detailFocusGroup(sectionHome), tile)
		ui.Column().Style(s.Gap(2), s.MinWidth(0)).Children(func() {
			ui.Text(m.title).Style(s.FontSize(fontBody), s.FontWeight(600), s.SingleLine(true))
			subColor := s.Palette.TextMuted
			if x.muted.A > 0 {
				subColor = x.muted
			}
			ui.Text(x.sub).Style(s.FontSize(fontSmall), s.TextColor(subColor), s.SingleLine(true))
		})
	})
	tile.OnClick(open)
}

func homeTileMarks(x homeTile) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	if x.done {
		ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Background(readVeil(t)))
	}
	if x.badge != "" {
		ui.Row().Style(s.Position(s.Absolute), s.Top(7), s.Left(7), s.Height(20), s.Padding(0, 7), s.Radius(10), s.Align(s.Center), s.Background(s.Palette.Text)).Children(func() {
			ui.Text(x.badge).Style(s.FontSize(fontSmall), s.FontWeight(s.Bold), s.FontFeatures("tnum"), s.TextColor(s.Palette.Background), s.SingleLine(true))
		})
	}
	if x.bar {
		ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(4), s.Background(s.RGBA(0, 0, 0, 0.3))).Children(func() {
			ui.Box().Style(s.Grow(float32(x.pct)), s.Basis(0), s.Background(s.RGB(255, 255, 255)))
			ui.Box().Style(s.Grow(float32(100-x.pct)), s.Basis(0))
		})
	}
}

func (a *app) homeGroups(p *homePage) workGroups {
	if a.homeHidePending() {
		return workGroups{}
	}
	if p.library != nil {
		return p.library()
	}
	return a.groupLibrary(a.homeHidden)
}

// workGroups holds one eligible entry per work and the progress of that work, in library order.
type workGroups struct {
	mangas     []*manga
	works      []home.Work
	notStarted func() []*manga
}

type workGroupsKey struct {
	libraryRev int
	hide       homeHideKey
	marksRev   int
	shelf      shelfRev
}

// homeWorkGroups caches groupLibrary by data revisions. Un-versioned fixtures (libraryRev == 0)
// bypass cross-frame caching so direct mutations remain visible.
func (a *app) homeWorkGroups(p *homePage) workGroups {
	key := workGroupsKey{
		libraryRev: a.libraryRev,
		hide:       a.homeHideKey(),
		marksRev:   a.marks.rev,
		shelf:      a.shelfRev(),
	}
	if key.libraryRev != 0 && p.groupCacheValid && p.groupCacheKey == key {
		return p.groupCache
	}
	p.groupBuilds++
	g := a.groupLibrary(a.homeHidden)
	// Only the random card needs this list. Reuse it for the lifetime of
	// the grouped snapshot, even when the batch or card width changes.
	grouped := g
	g.notStarted = sync.OnceValue(func() []*manga { return grouped.pick(homeNotStarted) })
	if key.libraryRev != 0 {
		p.groupCacheKey, p.groupCacheValid, p.groupCache = key, true, g
	}
	return g
}

func (g workGroups) pick(keep func(*manga, home.Work) bool) []*manga {
	var out []*manga
	for i, m := range g.mangas {
		if keep(m, g.works[i]) {
			out = append(out, m)
		}
	}
	return out
}

// libraryWorks returns the entries of groupLibrary that pick accepts.
func (a *app) libraryWorks(hide func(*manga) bool, pick func(*manga, home.Work) bool) []*manga {
	return a.groupLibrary(hide).pick(pick)
}

// groupLibrary returns one entry per work, excluding shelved members and those hide reports.
// Work-level recency follows the most recent reading among the library members.
// Combine unread and started states across eligible library members instead of selecting individual unread or dormant sources.
// A finished or empty representative does not hide unread chapters on another member.
// Return the most recently read eligible member, breaking ties by whether it was read and then by whether it has unread chapters.
func (a *app) groupLibrary(hide func(*manga) bool) workGroups {
	var out []*manga
	var works []home.Work
	at := make(map[workMarkRef]int, len(a.mangas))
	// Shelved sources cannot appear or contribute unread chapters, but their reading activity still counts toward whether and when the work was started or read.
	type shelvedProgress struct {
		ever bool
		last int64
	}
	shelved := make(map[workMarkRef]shelvedProgress)
	for _, m := range a.mangas {
		if m.shelved {
			ref := a.homeWorkRef(m.id)
			p := shelved[ref]
			p.ever = p.ever || m.everRead || m.read > 0
			p.last = max(p.last, m.read)
			shelved[ref] = p
			continue
		}
		if hide(m) {
			continue
		}
		ref := a.homeWorkRef(m.id)
		i, ok := at[ref]
		if !ok {
			at[ref] = len(out)
			out = append(out, m)
			works = append(works, homeWork(m))
			continue
		}
		w := works[i]
		if workRepBetter(m, out[i]) {
			out[i], works[i] = m, homeWork(m)
		}
		works[i].Unread = max(works[i].Unread, w.Unread, m.unread)
		works[i].EverRead = works[i].EverRead || w.EverRead || m.everRead
	}
	for ref, i := range at {
		p := shelved[ref]
		works[i].EverRead = works[i].EverRead || p.ever
		works[i].LastReadAt = max(works[i].LastReadAt, p.last)
	}
	return workGroups{mangas: out, works: works}
}

// homeWorkRef prefers a personal group, falling back to the library work card when personal groups are unavailable.
// This matches statsWorkGroup, including Shiki API levels 6–7, which have work cards but no work marks.
func (a *app) homeWorkRef(id int) workMarkRef {
	if ref := a.personalRef(id); ref.workID != 0 {
		return ref
	}
	if card := a.shelfWorks[id]; card != nil && card.work != nil && card.work.ID != 0 {
		return workMarkRef{workID: card.work.ID}
	}
	return workMarkRef{mangaID: id}
}

// workRepBetter prefers a more recently read member, then a member that has been read,
// then a member with unread chapters.
func workRepBetter(m, r *manga) bool {
	if m.read != r.read {
		return m.read > r.read
	}
	if m.everRead != r.everRead {
		return m.everRead
	}
	return m.unread > 0 && r.unread <= 0
}

func homeWork(m *manga) home.Work {
	return home.Work{Unread: m.unread, LastReadAt: m.read, EverRead: m.everRead,
		Visible: home.Visible(m.read, m.readHiddenAt)}
}

// Exclude works already shown in Continue Reading or its other-works list.
func (a *app) staleBlock(p *homePage, w float32) (homeBlock, bool) {
	n := homeTileCount(w)
	tiles := a.staleTiles(p, n)
	if len(tiles) == 0 {
		return homeBlock{}, false
	}
	msgs := a.messages()
	return homeBlock{
		meta: msgs.HomeHalfwayStale(home.StaleDays),
		body: func() { a.homeTileRow(p, "stale", tiles, n, w, 0) },
		sig:  homeTilesSig(tiles, n),
	}, true
}

func (a *app) staleTiles(p *homePage, n int) []homeTile {
	now := a.now.Unix()
	msgs := a.messages()
	shown := map[workMarkRef]bool{}
	for _, r := range p.reads {
		shown[a.homeWorkRef(r.Manga)] = true
	}
	// The latest reading may have been on a shelved source. Still open the eligible representative.
	g := a.homeGroups(p)
	picks := home.FirstByScore(len(g.works), n, func(i int) (int64, bool) {
		w := g.works[i]
		return -w.LastReadAt, home.Stale(w, now) && !shown[a.homeWorkRef(g.mangas[i].id)]
	})
	tiles := make([]homeTile, 0, len(picks))
	for _, i := range picks {
		m, last := g.mangas[i], g.works[i].LastReadAt
		tiles = append(tiles, homeTile{m: m, sub: joinDot(m.readName, msgs.HomeNotOpenedFor(homeElapsed(msgs, now-last)))})
	}
	return tiles
}

func (a *app) laterTiles(n int) ([]homeTile, int) {
	if a.homeHidePending() {
		return nil, 0
	}
	// laterItems builds its own slice. Count all visible works, but rank only the ones that fit.
	items := slices.DeleteFunc(a.laterItems(), a.homeHidden)
	if len(items) == 0 {
		return nil, 0
	}
	times := a.markTimes(marks.Later)
	picks := home.FirstByScore(len(items), n, func(i int) (int64, bool) {
		return ^times[items[i].id], true // Descending, including ties at the cutoff.
	})
	msgs, now := a.messages(), a.now.Unix()
	tiles := make([]homeTile, 0, len(picks))
	for _, i := range picks {
		m := items[i]
		tiles = append(tiles, homeTile{m: m, sub: msgs.HomeAddedAt(homeAgo(msgs, times[m.id], now))})
	}
	return tiles, len(items)
}

func (a *app) laterBlock(p *homePage, w float32) (homeBlock, bool) {
	n := homeTileCount(w)
	tiles, count := a.laterTiles(n)
	if count == 0 {
		return homeBlock{}, false
	}
	msgs := a.messages()
	key, label := shelfKey{kind: shelfLater}, msgs.HomeLaterAll()
	if b, ok := a.bookshelf(key); ok && b.name != "" {
		label = msgs.HomeShelfAll(b.name)
	}
	return homeBlock{
		meta:   msgs.HomeWorks(count),
		action: func() { homeAllButton("laterAll", label, func() { a.openShelf(key) }) },
		body:   func() { a.homeTileRow(p, "later", tiles, n, w, 0) },
		sig:    homeTilesSig(tiles, n, label),
	}, true
}

func homeNotStarted(_ *manga, w home.Work) bool { return home.NotStarted(w) }

func (a *app) randomWorks(p *homePage) []*manga {
	g := a.homeGroups(p)
	if g.notStarted != nil {
		return g.notStarted()
	}
	return g.pick(homeNotStarted)
}

func (a *app) randomBlock(p *homePage, w float32) (homeBlock, bool) {
	msgs := a.messages()
	works := a.randomWorks(p)
	if len(works) == 0 {
		return homeBlock{}, false
	}
	n := homeTileCount(w)
	batch := p.batch
	picked := home.PickBatch(works, n, p.seed+":random", batch, func(m *manga) int { return m.id })
	tiles := make([]homeTile, len(picked))
	for i, m := range picked {
		sub := m.sourceName
		if sub == "" {
			sub = msgs.HomeTotalChapters(m.total)
		}
		tiles[i] = homeTile{m: m, sub: sub}
	}
	b := homeBlock{
		meta: msgs.HomeEmptyRandom(),
		body: func() { a.homeTileRow(p, "random", tiles, n, w, batch) },
		sig:  homeTilesSig(tiles, n, batch, len(works) > n),
	}
	if len(works) > n {
		b.action = func() {
			c := ui.Current()
			hov := ui.NewSignal(false)
			btn := glassButton(ui.ButtonBase().Key("shuffle").Label(msgs.HomeRandomNewBatch()).Style(s.Height(ctrlH), s.Padding(0, 14, 0, 12), s.Gap(6), s.Radius(ctrlR)), ui.Untrack(c.Theme), false)
			btn.OnHover(hov.Set)
			btn.Children(func() {
				animIcon(iconShuffle, 15, iconAnimOpts{Hovered: hov.Get})
				ui.Text(msgs.HomeRandomNewBatchShort()).Style(s.FontSize(fontBody), s.SingleLine(true))
			}).OnClick(act(func() { p.batch++ }))
		}
	}
	return b, true
}

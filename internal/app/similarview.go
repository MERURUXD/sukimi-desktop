package app

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	similarPaneFrom  = 1000 // The narrowest window that has room for the pane beside the covers.
	similarPaneW     = 300
	similarPaneTop   = 72
	similarPaneRight = 20
	similarPaneEnd   = 12
	similarDockH     = 184 // The preview at the bottom of narrower windows.
	similarDockHuntH = 252 // The same with source results.
	similarGapX      = 20
	similarMaxCols   = 8
)

// similarRoom is what the page leaves free at the right.
func similarRoom(w float32) float32 {
	if w >= similarPaneFrom {
		return similarPaneRight + similarPaneW + 24
	}
	return shelfRight
}

// similarCols is how many covers fit in a row of a window win wide.
func similarCols(win, row float32) int {
	n := int((row + similarGapX) / (150 + similarGapX))
	least := 3
	if win < similarPaneFrom {
		least = 4 // Smaller covers, of which the preview leaves more in view.
	}
	return min(max(n, least), similarMaxCols)
}

// similarRow is one row of the page. The list draws a row again when its value changes.
type similarRow struct {
	key   string
	kind  uint8
	cols  int
	items [similarMaxCols]similarItem
}

func (r similarRow) ids() (out []string) {
	for _, it := range r.items[:r.cols] {
		if it.media != nil {
			out = append(out, strconv.FormatInt(it.media.ID, 10))
		}
	}
	return out
}

const (
	similarRowHead = iota
	similarRowTiles
	similarRowSeries
	similarRowFoot
)

func (p *similarPage) rows(shown []similarItem, cols int) []similarRow {
	out := []similarRow{{key: "head", kind: similarRowHead}}
	split := slices.IndexFunc(shown, func(it similarItem) bool { return it.series })
	if split < 0 {
		split = len(shown)
	}
	tiles := func(key string, items []similarItem) {
		for i := 0; i < len(items); i += cols {
			r := similarRow{kind: similarRowTiles, cols: cols}
			for k, it := range items[i:min(i+cols, len(items))] {
				it.lib = nil // Tiles follow it themselves: a mark must not make the row anew.
				r.items[k] = it
			}
			r.key = key + p.place.key(r.ids())
			out = append(out, r)
		}
	}
	tiles("rec", shown[:split])
	if split < len(shown) {
		out = append(out, similarRow{key: "series", kind: similarRowSeries})
		tiles("ser", shown[split:])
	}
	return append(out, similarRow{key: "foot", kind: similarRowFoot})
}

type similarListSnap struct {
	step   *similarStep
	items  []similarItem
	shown  []similarItem
	counts [3]int
}

func equalSimilarListSnap(a, b similarListSnap) bool {
	return a.step == b.step && a.counts == b.counts && slices.Equal(a.items, b.items) && slices.Equal(a.shown, b.shown)
}

// similarSnap caches the filtered list snapshot on p for the current contentEpoch so similarView and similarBar share one pass.
func (a *app) similarSnap(p *similarPage) similarListSnap {
	gen := contentEpoch.Get()
	if a.similar != p || a.similarInfo == nil {
		return similarListSnap{}
	}
	step := p.step()
	if p.snapValid && p.snapEpoch == gen && p.snap.step == step {
		return p.snap
	}
	items := a.similarItems(step)
	shown, counts := similarFiltered(items, step)
	p.snap = similarListSnap{step: step, items: items, shown: shown, counts: counts}
	p.snapEpoch = gen
	p.snapValid = true
	return p.snap
}

func (a *app) similarView() {
	p := a.similar
	if p == nil {
		a.section = sectionLib
		return
	}
	c := ui.Current()
	size := c.Size()
	room, rowW, colCount := a.similarGrid(size)
	cells, deal := glides[int64]{}, a.newSimilarDeal(c)
	// Rows and selection use the same filtered works. A selection can
	// change without the rows changing, including on return to a step.
	snap := ui.NewMemoFunc(func() similarListSnap {
		return a.similarSnap(p)
	}, equalSimilarListSnap)
	selection := ui.NewMemo(func() int64 {
		contentEpoch.Get()
		if a.similar != p {
			return 0
		}
		s := snap.Get()
		if s.step == nil {
			return 0
		}
		if sel, ok := similarSelected(s.shown, s.step); ok {
			return sel.media.ID
		}
		return 0
	})
	selected := ui.NewSelector[int64](selection)
	var last []similarRow
	rows := ui.NewMemoFunc(func() []similarRow {
		s := snap.Get()
		if s.step == nil {
			return nil
		}
		cols := colCount(room())
		deal.deal(cols)
		deal.show(s.shown)
		var top []string
		if i := p.list.top(); i >= 0 && i < len(last) {
			top = last[i].ids()
		}
		p.place.hold(cols, top)
		last = p.rows(s.shown, cols)
		return last
	}, slices.Equal)
	ui.Box().Style(style.Grow(1)).Children(func() {
		list := ui.List(rows.Get, func(r similarRow) string { return r.key }, func(r similarRow, _ ui.ListRow) {
			pad := func(top, bottom float32) style.Attr {
				return style.Padding(func() style.Edges {
					return style.Pad(top, similarRoom(size.Get().Width), bottom, a.pageLeft())
				})
			}
			switch r.kind {
			case similarRowHead:
				ui.Column().Style(pad(shelfTop, 16), style.Gap(14)).Children(func() { a.similarHead(p, snap.Get) })
			case similarRowTiles:
				a.pageRow(rowW, similarGapX, 16, func() {
					for _, it := range r.items[:r.cols] {
						if it.media == nil {
							ui.Box().Style(style.Grow(1), style.Basis(0))
						} else {
							cells.glide(deal.moving(), a.dealMotion(), it.media.ID, a.similarTile(p, it, selected))
						}
					}
				})
			case similarRowSeries:
				ui.Column().Style(pad(8, 14)).Children(func() {
					sectionHead(locales.In(c.Locale()).SimilarSeries(), "", nil)
				})
			case similarRowFoot:
				ui.Column().Style(style.Padding(func() style.Edges {
					w, bottom := size.Get().Width, float32(40)
					if w < similarPaneFrom {
						bottom += similarDockHuntH + similarPaneEnd
					}
					return style.Pad(4, similarRoom(w), bottom, a.pageLeft())
				})).Children(func() { a.similarFoot(p, snap.Get) })
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(p.list.state())
		p.list.bind(func(i int, al style.Alignment) { list.ScrollTo(i, al) }, func() (int, int) { return list.Visible() })
	})
}

// similarGrid is the room of the covers with the sidebar at rest, the width of their rows on the way there, and the number
// of columns for a room.
func (a *app) similarGrid(size ui.Reader[ui.Size]) (room, row func() float32, cols func(float32) int) {
	room = ui.NewMemo(func() float32 {
		contentEpoch.Get()
		w := size.Get().Width
		return max(a.pageRoom(w)+shelfRight-similarRoom(w), 0)
	}).Get
	cols = func(w float32) int { return similarCols(size.Get().Width, w) }
	return room, a.rowRoom(room, cols), cols
}

// similarDeal also notes when other works show, so that the covers which stay glide to their new places and the rest fade in.
type similarDeal struct {
	*gridDeal
	seen  bool
	shown []int64
	since time.Time
}

func (a *app) newSimilarDeal(c *ui.Context) *similarDeal {
	return &similarDeal{gridDeal: a.newGridDeal(c)}
}

func (d *similarDeal) show(items []similarItem) {
	ids := make([]int64, len(items))
	for i, it := range items {
		ids[i] = it.media.ID
	}
	if d.seen && !slices.Equal(ids, d.shown) {
		d.since = d.now()
	}
	d.seen, d.shown = true, ids
}

func (d *similarDeal) moving() bool {
	return d.a.sideMoving() || d.gridDeal.moving() || !d.a.reduceMotion && !d.since.IsZero() && d.now().Sub(d.since) < dealGlide.Duration
}

func (a *app) similarHead(p *similarPage, snap func() similarListSnap) {
	c := ui.Current()
	m := locales.In(c.Locale())
	titleRow := ui.Row().Key("similar-title").Style(style.Height(ctrlH+4), style.Align(style.Center), style.Margin(0, 0, 0, ctrlH+12))
	p.bar.run = shelfTop - edge
	p.bar.dock(&p.list, titleRow)
	titleRow.Children(func() {
		ui.Text(m.SimilarTitle()).Role(ui.RoleHeading).Level(1).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
	})
	type trailKey struct {
		step *similarStep
		n    int
	}
	ui.DynamicOn(func() trailKey {
		contentEpoch.Get()
		return trailKey{p.step(), len(p.trail)}
	}, func(trailKey) {
		ui.Row().Role(ui.RoleNavigation).Label(m.SimilarBasis()).Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Text(m.SimilarBasis()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			for i, s := range p.trail {
				if i > 0 {
					ui.Icon(iconChevronRight).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				}
				a.similarSeedChip(p, i, s)
			}
		})
	})
	ui.DynamicOn(func() *similarStep {
		contentEpoch.Get()
		return p.step()
	}, func(step *similarStep) {
		a.similarBasisNote(p, step)
		a.similarFilters(step, snap)
	})
}

func (a *app) similarSeedTitle(locale string, s *similarStep) string {
	if s.m != nil {
		return s.m.title
	}
	return a.similarTitle(locale, &s.seed)
}

func (a *app) similarSeedChip(p *similarPage, i int, s *similarStep) {
	c := ui.Current()
	tk := kitTokens()
	title := ui.NewMemo(func() string {
		contentEpoch.Get()
		if a.similar != p || a.similarInfo == nil {
			return ""
		}
		return a.similarSeedTitle(c.Locale(), s)
	}).Get
	current := i == len(p.trail)-1
	var chip ui.Element
	if current {
		chip = ui.Row()
		chip.Style(style.Background(tk.SurfaceSelected))
	} else {
		chip = ui.ButtonBase().Label(func() string { return locales.In(c.Locale()).SimilarBasisBack(title()) }).OnClick(act(func() { a.similarBackTo(p, i) }))
		chip.Style(style.Background(tk.SurfaceSubtle), style.Hover(style.Background(tk.SurfaceHover)))
	}
	chip.Key("seed-"+strconv.Itoa(i)).Style(style.Height(ctrlH), style.Padding(0, 12, 0, 5), style.Gap(8), style.Align(style.Center), style.Radius(10), style.MaxWidth(240))
	if tk.HighContrast {
		chip.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	chip.Children(func() {
		if s.m != nil {
			a.workMiniCover(s.m, 20, 26)
		} else {
			// The full response can replace the cover on the same trail step.
			ui.DynamicOn(func() string {
				contentEpoch.Get()
				return s.seed.Cover
			}, func(string) {
				if a.similar == p && a.similarInfo != nil {
					a.similarCover(&s.seed, 20, 26, miniR)
				}
			})
		}
		ui.Text(title).ContentTransition(similarRename).TooltipTruncated().Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
	})
}

// similarBasisNote names the AniList work behind the recommendations and lets the user pick another one.
func (a *app) similarBasisNote(p *similarPage, step *similarStep) {
	if step.m == nil {
		return
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	type note struct {
		loaded, sure, fixing bool
	}
	ui.DynamicOn(func() note {
		contentEpoch.Get()
		return note{loaded: step.state.loaded, sure: step.sure, fixing: step.fix != nil}
	}, func(n note) {
		if n.loaded {
			text := func() string {
				contentEpoch.Get()
				if a.similar != p || a.similarInfo == nil {
					return ""
				}
				title := a.similarTitle(c.Locale(), &step.seed)
				if !n.sure {
					return m.SimilarBasisUnsure(title)
				}
				return m.SimilarBasisMatched(title)
			}
			ui.Row().Style(style.Gap(4), style.Align(style.Center), fadeEnter(similarSwap)).Children(func() {
				ui.Text(text).ContentTransition(similarRename).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Wrap(true), style.MinWidth(0), style.Shrink(1))
				if !n.fixing {
					textButton(m.SimilarWrongWork(), kitButtonOpts{}).Key("similar-wrong").OnClick(act(func() {
						step.fix = &similarFix{q: step.m.title}
					}))
				}
			})
		}
		if n.fixing {
			a.similarFixView(p, step, n.loaded)
		}
	})
}

func (a *app) similarFixView(p *similarPage, step *similarStep, cancelable bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	fix := step.fix
	search := act(func() { a.searchSimilarFix(p, fix) })
	ui.Column().Key("similar-fix").Ref(&fix.form).Style(style.Gap(8), style.MaxWidth(520), fadeEnter(similarSwap)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			edited := func() { fix.automatic = false }
			row, input := kitTextInput(&fix.q, kitInputOpts{Search: true, Placeholder: m.SimilarFixSearch(), Label: m.SimilarFixSearch(), OnClear: edited})
			input.OnChange(edited)
			row.Style(style.Grow(1), style.MinWidth(0))
			input.OnSubmit(search)
			quietButton(m.SimilarFixFind(), sizeMD).OnClick(search)
			if cancelable {
				cancel := act(func() {
					p.cancelFix()
					step.fix = nil
				})
				input.OnKey(func(e ui.KeyEvent) bool {
					if e.Mods != 0 || e.Key != ui.KeyEscape {
						return false
					}
					if input.Composing() {
						return true
					}
					if fix.form.Shown().Empty() {
						act(a.similarBack)()
						return true
					}
					cancel()
					return true
				})
				textButton(m.CommonCancel(), kitButtonOpts{}).OnClick(cancel)
			}
		})
		type status struct {
			inactive, loading, loaded bool
			failure                   string
			version, hidden           int
		}
		type found struct {
			status
			shown []*anilist.Media
		}
		ui.DynamicOnFunc(func() found {
			contentEpoch.Get()
			if a.similar != p || a.similarInfo == nil {
				return found{status: status{inactive: true}}
			}
			f := found{status: status{loading: fix.state.loading, loaded: fix.state.loaded, version: fix.version}}
			if fix.state.err != nil {
				f.failure = fix.state.err(m)
			}
			f.shown = make([]*anilist.Media, 0, len(fix.hits))
			for i := range fix.hits {
				media := &fix.hits[i]
				if a.similarConcealed(media, a.similarEntry(media)) {
					f.hidden++
				} else {
					f.shown = append(f.shown, media)
				}
			}
			return f
		}, func(f found) {
			switch {
			case f.inactive:
				return
			case f.loading:
				spinner().Label(m.CommonLoading()).Style(style.Width(16), style.Height(16))
			case f.failure != "":
				problemLine(f.failure, search)
			case f.loaded && len(f.shown) == 0 && f.hidden == 0:
				ui.Text(m.SimilarFixEmpty()).Role(ui.RoleStatus).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
			}
			for _, media := range f.shown {
				title := a.similarLiveTitle(p, media)
				b := ui.ButtonBase().Key("fix-"+strconv.FormatInt(media.ID, 10)).Label(func() string { return m.SimilarFixUse(title()) }).Style(
					style.Gap(12), style.Align(style.Center), style.Padding(6, rowPadX), style.Radius(rowR), style.Hover(style.Background(rowHover)))
				b.OnClick(act(func() { a.fixSimilar(p, step, *media) }))
				b.Children(func() {
					a.similarCover(media, 33, 44, miniR)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(title).TooltipTruncated().Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
						ui.Text(similarByline(media)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
				})
			}
			if f.hidden > 0 {
				ui.Text(m.SimilarFixHidden(f.hidden)).Role(ui.RoleStatus).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
			}
		}, func(a, b found) bool { return a.status == b.status && slices.Equal(a.shown, b.shown) })
	})
}

func similarByline(m *anilist.Media) string {
	year := ""
	if m.Year > 0 {
		year = strconv.Itoa(m.Year)
	}
	return joinNonEmpty(" · ", m.Native, strings.Join(m.Authors, " / "), year)
}

func (a *app) similarFilters(step *similarStep, snap func() similarListSnap) {
	c := ui.Current()
	m := locales.In(c.Locale())
	type filters struct {
		chips  string
		counts [3]int
		any    bool
	}
	face := ui.NewMemo(func() filters {
		s := snap()
		if s.step != step {
			return filters{}
		}
		return filters{strings.Join(similarChips(s.items, step, m), "\n"), s.counts, len(s.items) > 0}
	}).Get
	ui.Show(func() bool { return face().any }, func() {
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Wrap(true), fadeEnter(similarSwap)).Children(func() {
			ui.DynamicOn(func() [3]int { return face().counts }, func(n [3]int) {
				capsuleTabsWith(&step.shelf, capsuleTabsOpts{Size: sizeSM, TrailingCount: true},
					m.SimilarAll(n[similarAll]), m.SimilarInLibrary(n[similarInLibrary]), m.SimilarNotInLibrary(n[similarNotInLibrary]))
			})
			ui.DynamicOn(func() string { return face().chips }, func(chips string) {
				if chips == "" {
					return
				}
				for _, t := range strings.Split(chips, "\n") {
					filterChip(similarTagLabel(m, t), func() chipState {
						contentEpoch.Get()
						if step.tags[t] {
							return chipOn
						}
						return chipOff
					}, chipOpts{}).OnClick(act(func() {
						if step.tags == nil {
							step.tags = map[string]bool{}
						}
						if step.tags[t] {
							delete(step.tags, t)
						} else {
							step.tags[t] = true
						}
					}))
				}
			})
		})
	})
}

// similarFoot stands in for the covers while there are none, and offers the hidden ones back.
func (a *app) similarFoot(p *similarPage, snap func() similarListSnap) {
	c := ui.Current()
	m := locales.In(c.Locale())
	type foot struct {
		step                       *similarStep
		loading, missing, filtered bool
		failure                    string
		items, shown, hidden       int
	}
	ui.DynamicOn(func() foot {
		contentEpoch.Get()
		s := snap()
		step := s.step
		if step == nil {
			return foot{}
		}
		f := foot{step: step, loading: step.state.loading, missing: step.missing, filtered: step.filtered(),
			items: len(s.items), shown: len(s.shown), hidden: len(a.similarHiddenHere(step))}
		if step.state.err != nil {
			f.failure = step.state.err(m)
		}
		return f
	}, func(f foot) {
		if f.step == nil {
			return
		}
		ui.Column().Style(style.Gap(12), style.Align(style.Start)).Children(func() {
			switch {
			case f.loading:
				a.similarSkeleton(m)
			case f.failure != "":
				failBlock(f.failure, act(func() { a.loadSimilar(p, f.step) }))
			case f.missing:
				emptyBlock(m.SimilarMissing(), m.SimilarMissingHint())
			case f.items == 0 && f.step.state.loaded:
				emptyBlock(m.SimilarNone(), "")
			case f.shown == 0 && f.filtered:
				emptyBlock(m.SimilarNoMatch(), "")
				softButton(m.SimilarClearFilters()).OnClick(act(func() { f.step.tags, f.step.shelf = nil, similarAll }))
			}
			if f.hidden > 0 {
				ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
					ui.Text(m.SimilarHiddenCount(f.hidden)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
					textButton(m.SimilarShowHidden(), kitButtonOpts{}).OnClick(act(func() { a.showSimilarAgain(a.similarHiddenHere(f.step)) }))
				})
			}
		})
	})
}

func (a *app) similarSkeleton(m locales.Messages) {
	size := ui.Current().Size()
	ui.Row().Role(ui.RoleStatus).Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		spinner().Style(style.Width(14), style.Height(14))
		ui.Text(m.SimilarLoading()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
	})
	room, rowW, colCount := a.similarGrid(size)
	cells, deal := glides[int]{}, a.newGridDeal(ui.Current())
	ui.DynamicOn(func() int { return colCount(room()) }, func(cols int) {
		deal.deal(cols)
		for row := range 2 {
			ui.Row().AccessHidden(true).Style(style.Width(rowW), style.NoShrink(true), style.Gap(similarGapX)).Children(func() {
				for i := range cols {
					cell := ui.Column().Style(style.Grow(1), style.Basis(0), style.Gap(8))
					cell.Children(func() {
						ui.Box().Style(style.AspectRatio(3.0/4), style.Radius(coverR), style.Background(style.Palette.Surface))
						ui.Box().Style(style.Height(14), style.Width(style.Percent(70)), style.Radius(miniR), style.Background(style.Palette.Surface))
					})
					cells.addDealt(a, deal, row*cols+i, cell)
				}
			})
		}
	})
}

// similarCover draws AniList's cover. It asks for the image only once it is near the view, and fades it in if it arrives
// after the box.
func (a *app) similarCover(media *anilist.Media, w, h, radius float32) ui.Element {
	return a.similarCoverIn(&a.similarStore().covers, media, w, h, radius)
}

func (a *app) similarCoverIn(covers *similarCovers, media *anilist.Media, w, h, radius float32) ui.Element {
	box := ui.Box().Style(style.Radius(radius), style.Overflow(style.Clip), style.Background(style.Palette.Surface), style.NoShrink(true))
	if w > 0 {
		box.Style(style.Width(w), style.Height(h))
	} else {
		box.Style(style.AspectRatio(3.0 / 4))
	}
	address := media.Cover
	if address == "" {
		return box
	}
	data := a.similarStore()
	near := box.InView(ui.InViewOptions{Margin: style.Pad(miniCoverNear)})
	generation := covers.generation
	covers.trackNear(address, near.Get)
	image := func() *ui.Bitmap {
		if a.similarInfo != data || generation != covers.generation {
			return nil
		}
		if cover := covers.byURL[address]; cover != nil {
			return cover.image
		}
		return nil
	}
	// Rebuilding the detail strip must not replay the arrival of a cached image.
	animate := covers == &data.covers || image() == nil
	box.Children(func() {
		ui.Show(live(func() bool {
			if near.Get() && a.similarInfo == data && generation == covers.generation {
				a.wantPublicCoverThen(&covers.trackCovers, address, similarCoverPx, covers.trim)
			}
			return image() != nil
		}), func() {
			img := ui.Image(live(func() ui.ImageSource { return image() })).Fit(ui.Cover).Element
			nsfwBlurred(img, a.similarBlur(media)).Style(style.Width(style.Fill), style.Height(style.Fill))
			if animate {
				img.Style(fadeEnter(similarArrive))
			}
		})
	})
	return box
}

// similarBlur follows the settings for adult works. A library entry can also be marked as one by the user.
func (a *app) similarBlur(media *anilist.Media) *ui.Animated {
	data := a.similarInfo
	want := func() bool {
		contentEpoch.Get()
		if data == nil || a.similarInfo != data {
			return true
		}
		lib := a.similarEntry(media)
		return !a.nsfwRevealed && (media.Adult && a.nsfwBlurs() || lib != nil && a.nsfwBlurred(lib))
	}
	k := ui.NewAnimated(boolF(ui.Untrack(want)), nsfwBlurAnim)
	ui.Watch(want, func(on, _ bool) {
		if on {
			k.Jump(1)
			return
		}
		k.Set(0)
	})
	return k
}

func (a *app) similarLiveTitle(p *similarPage, media *anilist.Media) func() string {
	c := ui.Current()
	return ui.NewMemo(func() string {
		contentEpoch.Get()
		if a.similar != p || a.similarInfo == nil {
			return ""
		}
		return a.similarTitle(c.Locale(), media)
	}).Get
}

func (a *app) similarTile(p *similarPage, it similarItem, selection *ui.Selector[int64]) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	title := a.similarLiveTitle(p, it.media)
	selected := func() bool { return selection.Is(it.media.ID) }
	lib := a.similarLib(it.media)
	hov := ui.NewSignal(false)
	card := accessibleWorkCard(func() string {
		if lib() != nil {
			return m.SimilarTileInLibrary(title())
		}
		return title()
	}, selected).Key(strconv.FormatInt(it.media.ID, 10)).Style(style.Gap(8), style.Grow(1), style.Basis(0), style.MinWidth(0))
	card.OnHover(hov.Set)
	card.OnClick(act(func() { p.step().sel = it.media.ID }))
	card.OnPointer(func(e ui.PointerEvent) {
		if m := ui.Untrack(lib); m != nil && e.Kind == ui.PointerPress && e.Button == 0 && e.Clicks == 2 {
			act(func() { a.openDetailFrom(m, sectionSimilar) })()
		}
	})
	accent := kitTokens().Accent
	card.Children(func() {
		ui.DynamicOn(lib, func(m *manga) {
			if m != nil {
				a.registerFocusTarget(detailFocusKey(sectionSimilar, strconv.Itoa(m.id)), detailFocusGroup(sectionSimilar), card)
			}
		})
		ring := ui.Box().Style(style.Radius(coverR+4), style.Padding(2), style.Margin(-4), style.BorderWidth(2), style.BorderColor(func() style.Color {
			if selected() {
				return accent
			}
			return style.Transparent
		}))
		ring.Children(func() {
			cover := a.similarCover(it.media, 0, 0, coverR)
			liftCover(cover, func() bool { return hov.Get() })
			bc := badgeCover{cover, func() *ui.Bitmap { contentEpoch.Get(); return nil }} // Solid: these covers have no frosted copy.
			cover.Children(func() {
				ui.Show(func() bool { return lib() != nil }, func() {
					bc.mark(m.BrowseInLibrary(), "", iconCheck).Style(similarBadgeEnter())
				})
				ui.Show(func() bool {
					contentEpoch.Get()
					h := p.hunts[it.media.ID]
					return lib() == nil && h != nil && h.lang == "" && h.custom == "" && h.absent()
				}, func() { bc.mark(m.SimilarNoSource(), "", iconMinus).Style(similarBadgeEnter()) })
			})
		})
		ui.Column().Style(style.Gap(2), style.Margin(2, 0, 0, 0)).Children(func() {
			ui.Text(title).ContentTransition(similarRename).TooltipTruncated().Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
			if shared, _ := similarTags(m, &p.step().seed, it.media); len(shared) > 0 {
				ui.Text(strings.Join(shared[:min(len(shared), 3)], " · ")).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			}
		})
	})
	return card
}

// similarBar draws what floats over the page: the way back, the island, and the preview of the selected work.
func (a *app) similarBar() {
	p := a.similar
	if p == nil {
		return
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	stuck := live(func() bool { return p.bar.stuck(&p.list) })
	tip := func() string {
		contentEpoch.Get()
		if len(p.trail) > 1 {
			return m.SimilarBackStep(backKeyName)
		}
		return m.SimilarBackDetail(backKeyName)
	}
	ui.Show(func() bool { return !stuck() }, func() {
		hov := ui.NewSignal(false)
		back := glassButton(ui.ButtonBase().Key("similar-back").Label(m.ReaderBack()).Tooltip(tip).Style(
			style.Position(style.Absolute), style.Left(a.pageLeft),
			style.Top(func() float32 { return shelfTop + 2 - p.list.state().Y() }),
			style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center),
			style.Opacity(p.bar.fade),
		), ui.Untrack(c.Theme), false)
		back.OnHover(hov.Set)
		back.Children(func() { animIcon(iconBack, 16, iconAnimOpts{Hovered: hov.Get}) })
		back.OnClick(act(a.similarBack))
	})
	a.floatIslandLive("similar-island", stuck, func() {
		barIcon(m.ReaderBack(), iconBack, 16, false).Tooltip(tip).OnClick(act(a.similarBack))
		ui.Text(m.SimilarTitle()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Margin(0, 6, 0, 4))
		islandBackToTop(func() { p.bar.scrollTop(&p.list) })
	})
	size := c.Size()
	// The preview itself fades in when it takes over an empty place or the other form. Between works only its content does.
	const (
		previewUnknown = iota
		previewNone
		previewPane
		previewDock
	)
	was := previewUnknown
	type preview struct {
		step *similarStep
		it   similarItem
		wide bool
		hunt bool // Only for the bottom preview, which grows with the results.
	}
	ui.DynamicOn(func() preview {
		s := a.similarSnap(p)
		if s.step == nil {
			return preview{}
		}
		it, _ := similarSelected(s.shown, s.step)
		wide := size.Get().Width >= similarPaneFrom
		hunt := !wide && it.media != nil && it.lib == nil && p.hunts[it.media.ID] != nil
		it.lib = nil // The preview follows it itself.
		return preview{s.step, it, wide, hunt}
	}, func(v preview) {
		now := previewNone
		var pane ui.Element
		switch {
		case v.it.media == nil:
		case v.wide:
			now, pane = previewPane, a.similarPane(p, v.step, v.it)
		default:
			now, pane = previewDock, a.similarDock(p, v.step, v.it, v.hunt)
		}
		if now != previewNone && was != previewUnknown && was != now {
			pane.Style(fadeEnter(similarSwap))
		}
		was = now
	})
}

var similarSwap = ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut}

// What the page learns of a work bit by bit comes in on the same terms: its cover, its Chinese title, and its mark. None of
// it plays for what is already known as an element is made.
var (
	similarArrive = ui.Animation{Duration: coverFadeIn, Ease: ui.EaseOut}
	similarRename = ui.ContentTransition{Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut}}
)

func similarBadgeEnter() style.Attr {
	if kitPrefs().ReduceMotion {
		return fadeEnter(similarSwap)
	}
	return style.Of(style.Enter(style.Opacity(0), style.Scale(0.8)), ui.Animate(&ui.Transition{Animation: similarRename.Animation, Opacity: true, Pose: true}))
}

// similarLib follows the library entry of a recommended work, which can turn up after the work shows.
func (a *app) similarLib(media *anilist.Media) func() *manga {
	return ui.NewMemo(func() *manga {
		contentEpoch.Get()
		if a.similarInfo == nil {
			return nil
		}
		return a.similarEntry(media)
	}).Get
}

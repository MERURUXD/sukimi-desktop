package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// pinRow 是置顶图源在浏览页上的一行作品：只取第一页、不翻页，看更多进图源。
// 每行一次请求，服务端要去外站抓，所以等这一行建出来（滚到附近）才取；取过的过了 pinRowStale
// 再建出来时（回到浏览页、滚回来）才重取，重取时照旧显示上次的，失败也不报。
type pinRow struct {
	items   []*manga
	inLib   map[int]bool
	loading bool
	err     catalogError
	gen     int
	at      time.Time // 上次取到的时间
	stripState
}

const pinRowStale = 15 * time.Minute

// pinListing 取「最新」；不支持的图源取热门，免得置顶了却是空行。
func (s source) pinListing() backend.Listing {
	if s.latest {
		return backend.Latest
	}
	return backend.Popular
}

// pinRowOf 取出这一行，没有或过时了就开始取。在行的构建里调用：重复调用不会重复请求。
func (a *app) pinRowOf(b *browse, s source) *pinRow {
	if r := b.pins[s.id]; r != nil {
		if !r.loading && !r.at.IsZero() && time.Since(r.at) > pinRowStale {
			a.loadPinRow(b, s, r)
		}
		return r
	}
	if b.pins == nil {
		b.pins = map[string]*pinRow{}
	}
	r := &pinRow{}
	b.pins[s.id] = r
	a.loadPinRow(b, s, r)
	return r
}

func (a *app) loadPinRow(b *browse, s source, r *pinRow) {
	if a.conn == nil || a.sessionCtx == nil {
		r.loading, r.err = false, locales.Messages.BrowseConnectBeforeBrowse
		return
	}
	r.gen++
	gen := r.gen
	r.loading, r.err = true, nil
	q := backend.BrowseQuery{Source: s.id, Listing: s.pinListing(), Cursor: "1"}
	conn, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
		defer cancel()
		res, err := conn.Browse(ctx, q)
		if errors.Is(err, backend.ErrIncomplete) {
			err = catalogError(locales.Messages.BrowseSourceResponseIncomplete)
		}
		return func() {
			if gen != r.gen || a.browse != b {
				return
			}
			r.loading = false
			if err != nil {
				if len(r.items) == 0 {
					r.err = func(m locales.Messages) string { return m.BrowseSourceNoResponse(errorDetail(m, err)) }
				}
				return
			}
			r.at = time.Now()
			r.items, r.inLib = nil, map[int]bool{}
			seen := map[int]bool{}
			for _, n := range res.Items {
				if seen[n.ID] {
					continue
				}
				seen[n.ID] = true
				r.items = append(r.items, a.strayFrom(a.mangaRef(n.ID, n.Title, n.Cover), s.id))
				r.inLib[n.ID] = n.InLibrary
			}
		}
	})
}

// pinRowView 画一行：标题行留在内容区，下面是横向滚动的作品。
func (a *app) pinRowView(m locales.Messages, b *browse, s *source) {
	src := *s
	r := a.pinRowOf(b, src)
	listing := m.BrowseActionLatest()
	if src.pinListing() == backend.Popular {
		listing = m.BrowseActionPopular()
	}
	ui.Column().Key("pin" + src.id).Style(style.Padding(0, 0, 18, 0)).Children(func() {
		ui.Row().Style(style.Height(32), style.Gap(10), style.Align(style.Center), style.Padding(0, shelfRight, 0, pageLeft+10)).Children(func() {
			a.iconTile(src.icon, src.name, 24, 6)
			ui.Text(src.name).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
			ui.Text(joinDot(languageName(m, langGroup(src.lang)), listing)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			ui.Box().Style(style.Grow(1))
			a.pinToggle(m, src.id, src.name, func() bool { return true })
			all := ui.ButtonBase().Key("all").Label(m.BrowseViewAllIn(src.name)).Style(
				style.Height(28), style.Padding(0, 4), style.Gap(2), style.Align(style.Center), style.NoShrink(true),
				style.TextColor(style.Palette.TextMuted),
			).Children(func() {
				ui.Text(m.BrowseViewAll()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
			})
			allHov := ui.NewSignal(false)
			all.OnHover(allHov.Set)
			all.Children(func() {
				animIcon(iconChevronRight, 14, iconAnimOpts{Hovered: allHov.Get, Color: style.Palette.TextMuted})
			})
			all.OnClick(act(func() { a.openSource(src, src.pinListing()) }))
		})

		a.coverStrip(&r.stripState, joinDot(src.name, listing), src.name, func() {
			type shape struct {
				n               int
				loading, failed bool
			}
			ui.DynamicOn(live(func() shape { return shape{len(r.items), r.loading, r.err != nil} }), func(sh shape) {
				switch {
				case sh.loading && sh.n == 0:
					for range 8 {
						sk := ui.Box().Style(style.Width(stripTileW), style.Height(stripCoverH), style.NoShrink(true), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
						sk.Children(func() { a.coverShimmer(sk) })
					}
				case sh.failed:
					ui.Box().Style(style.Height(stripCoverH), style.Align(style.Center)).Children(func() {
						problemLine(r.err(m), func() { a.loadPinRow(b, src, r) })
					})
				case sh.n == 0:
					ui.Box().Style(style.Height(stripCoverH), style.Align(style.Center)).Children(func() {
						emptyBlock(m.BrowseSourceEmpty(), "")
					})
				default:
					type card struct {
						item *manga
						mark cardMark
					}
					for i := range sh.n {
						stripTile(func() {
							ui.DynamicOn(live(func() card {
								if i >= len(r.items) {
									return card{}
								}
								item := r.items[i]
								return card{item, a.cardMarkOf(item, r.inLib[item.id])}
							}), func(cd card) {
								if cd.item != nil {
									a.coverCard(cd.item, "pin:"+src.id, cd.mark, "", 1)
								}
							})
						})
					}
				}
			})
		})
	})
}

// pinToggle 是置顶开关：列表行里悬停才露出（已置顶的常显），置顶行的标题里常显。
func (a *app) pinToggle(m locales.Messages, id, name string, show func() bool) {
	pinned := live(func() bool { return slices.Contains(a.cfg.PinnedSources, id) })
	pinHov := ui.NewSignal(false)
	pinLabel := live(func() string {
		if pinned() {
			return m.BrowseUnpinSource(name)
		}
		return m.BrowsePinSource(name)
	})
	pin := ui.ButtonBase().Key("pin").Label(pinLabel).Tooltip(pinLabel).Style(
		style.Width(32), style.Height(32), style.Radius(16), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		style.Background(func() style.Color {
			if pinHov.Get() {
				return style.RGBA(128, 128, 128, 0.2)
			}
			return style.Transparent
		}),
	)
	pin.OnHover(pinHov.Set)
	pin.Children(func() {
		ui.Show(func() bool { return pinned() || show() }, func() {
			ui.Dynamic(func() {
				epoch.Get()
				icon, op := iconPin, float32(0.6)
				if pinned() {
					icon, op = iconPinned, 1
				}
				animIcon(icon, 15, iconAnimOpts{Hovered: pinHov.Get, Opacity: op})
			})
		})
	})
	pin.OnClick(act(func() { a.togglePin(id) }))
}

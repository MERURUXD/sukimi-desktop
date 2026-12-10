package main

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
	at      time.Time       // 上次取到的时间
	scroll  *ui.ScrollState // 横向位置：进详情、进图源再回来仍停在原处
}

const (
	pinTileW    = 132
	pinTileGap  = 16
	pinRowStale = 15 * time.Minute
)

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
	r := &pinRow{scroll: ui.NewScrollState()}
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

// pinRowView 画一行：标题行留在内容区，作品横向滚动，往左滚时从玻璃侧栏下面穿过。
// 竖向滚轮照旧滚整页（mygo 只把横向滚动交给 ScrollX 容器），Shift 加滚轮、触控板横扫与两端箭头横滚。
func (a *app) pinRowView(m locales.Messages, b *browse, s *source) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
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
				ui.Icon(iconChevronRight).Style(style.Width(14), style.Height(14))
			})
			all.OnClick(act(func() { a.openSource(src, src.pinListing()) }))
		})

		hov := ui.NewSignal(false)
		wrap := ui.Box().Style(style.Width(style.Fill))
		wrap.OnHover(hov.Set)
		wrapSize := wrap.Size()
		coverH := float32(pinTileW) * 4 / 3
		wrap.Children(func() {
			track := ui.Row().Label(joinDot(src.name, listing)).Style(
				style.Overflow(style.ScrollX), style.Gap(pinTileGap), style.Align(style.Start),
				// 上下留出悬停抬起和阴影的位置，免得被滚动容器裁掉
				style.Padding(10, shelfRight, 12, pageLeft),
			)
			// 不画横向滚动条：它会从侧栏下面一直画过来；鼠标用两端箭头或 Shift 加滚轮
			track.TrackScroll(r.scroll).Scrollbars(false)
			track.Children(func() {
				type shape struct {
					n               int
					loading, failed bool
				}
				ui.DynamicOn(live(func() shape { return shape{len(r.items), r.loading, r.err != nil} }), func(sh shape) {
					switch {
					case sh.loading && sh.n == 0:
						for range 8 {
							sk := ui.Box().Style(style.Width(pinTileW), style.Height(coverH), style.NoShrink(true), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
							sk.Children(func() { a.coverShimmer(sk) })
						}
					case sh.failed:
						ui.Box().Style(style.Height(coverH), style.Align(style.Center)).Children(func() {
							problemLine(r.err(m), func() { a.loadPinRow(b, src, r) })
						})
					case sh.n == 0:
						ui.Box().Style(style.Height(coverH), style.Align(style.Center)).Children(func() {
							emptyBlock(m.BrowseSourceEmpty(), "")
						})
					default:
						type card struct {
							item  *manga
							inLib bool
						}
						for i := range sh.n {
							ui.Row().Style(style.Width(pinTileW), style.NoShrink(true)).Children(func() {
								ui.DynamicOn(live(func() card {
									if i >= len(r.items) {
										return card{}
									}
									item := r.items[i]
									return card{item, r.inLib[item.id] || a.mangaByID(item.id) != nil}
								}), func(cd card) {
									if cd.item != nil {
										a.coverCard(cd.item, "pin:"+src.id, cd.inLib, "", 1)
									}
								})
							})
						}
					}
				})
			})
			step := func(dir float32) {
				w := wrapSize.Get().Width - pageLeft - shelfRight
				x := max(0, min(r.scroll.X()+dir*max(w*0.8, pinTileW), r.scroll.MaxX()))
				if a.reduceMotion {
					r.scroll.ScrollTo(x, 0)
					return
				}
				r.scroll.ScrollTo(x, 0, ui.Animation{Duration: 320 * time.Millisecond, Ease: ui.EaseOut})
			}
			arrow := func(key string, icon *ui.SVG, label string, place style.Attr, show func() bool, dir float32) {
				ui.Show(func() bool { return hov.Get() && show() }, func() {
					btn := glassButton(ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
						style.Position(style.Absolute), place, style.Top(10+coverH/2-ctrlH/2),
						style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center),
					), t, false)
					btn.Children(func() { ui.Icon(icon).Style(style.Width(16), style.Height(16)) })
					btn.OnClick(act(func() { step(dir) }))
				})
			}
			arrow("prev", iconBack, m.BrowsePinRowBack(src.name), style.Left(pageLeft-ctrlH/2), func() bool { return r.scroll.X() > 1 }, -1)
			arrow("next", iconChevronRight, m.BrowsePinRowMore(src.name), style.Right(20), func() bool { return r.scroll.X() < r.scroll.MaxX()-1 }, 1)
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

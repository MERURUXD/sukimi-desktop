package app

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	stripTileW   = 132
	stripTileGap = 16
	stripCoverH  = float32(stripTileW) * 4 / 3
)

// stripState 记一条横滚作品的位置：离开页面、整行重建后仍停在原处。
type stripState struct{ scroll *ui.ScrollState }

func (s *stripState) state() *ui.ScrollState {
	if s.scroll == nil {
		s.scroll = ui.NewScrollState()
	}
	return s.scroll
}

// coverStrip 是一条横向滚动的作品（浏览页置顶行、搜索结果行）：占满页面宽度，往左滚时从玻璃侧栏下面穿过。
// 竖向滚轮照旧滚整页（mygo 只把横向滚动交给 ScrollX 容器），Shift 加滚轮、触控板横扫与两端箭头横滚。
// label 给整条作品读屏用，name 用在两端箭头的名字里。
func (a *app) coverStrip(st *stripState, label, name string, tiles func()) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	scroll := st.state()
	hov := ui.NewSignal(false)
	wrap := ui.Box().Style(style.Width(style.Fill))
	wrap.OnHover(hov.Set)
	wrapSize := wrap.Size()
	wrap.Children(func() {
		track := ui.Row().Label(label).Style(
			style.Overflow(style.ScrollX), style.Gap(stripTileGap), style.Align(style.Start),
			// 上下留出悬停抬起和阴影的位置，免得被滚动容器裁掉
			style.Padding(10, shelfRight, 12, pageLeft),
		)
		// 不画横向滚动条：它会从侧栏下面一直画过来；鼠标用两端箭头或 Shift 加滚轮
		track.TrackScroll(scroll).Scrollbars(false)
		track.Children(tiles)
		step := func(dir float32) {
			w := wrapSize.Get().Width - pageLeft - shelfRight
			x := max(0, min(scroll.X()+dir*max(w*0.8, stripTileW), scroll.MaxX()))
			if a.reduceMotion {
				scroll.ScrollTo(x, 0)
				return
			}
			scroll.ScrollTo(x, 0, ui.Animation{Duration: 320 * time.Millisecond, Ease: ui.EaseOut})
		}
		arrow := func(key string, icon *ui.SVG, label string, place style.Attr, show func() bool, dir float32) {
			ui.Show(func() bool { return hov.Get() && show() }, func() {
				btn := glassButton(ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
					style.Position(style.Absolute), place, style.Top(10+stripCoverH/2-ctrlH/2),
					style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center),
				), t, false)
				arrowHov := ui.NewSignal(false)
				btn.OnHover(arrowHov.Set)
				btn.Children(func() { glassGlyph(icon, 16, iconAnimOpts{Hovered: arrowHov.Get}) })
				btn.OnClick(act(func() { step(dir) }))
			})
		}
		arrow("prev", iconBack, m.BrowsePinRowBack(name), style.Left(pageLeft-ctrlH/2), func() bool { return scroll.X() > 1 }, -1)
		arrow("next", iconChevronRight, m.BrowsePinRowMore(name), style.Right(20), func() bool { return scroll.X() < scroll.MaxX()-1 }, 1)
	})
}

// stripTile 是横滚里一张作品的位置。
func stripTile(card func()) {
	ui.Row().Style(style.Width(stripTileW), style.NoShrink(true)).Children(card)
}

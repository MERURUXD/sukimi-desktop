package app

import (
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	feedCoverW  = 80
	feedQueueW  = 84 // 行尾下载那一格：放得下「下载中 100%」
	feedCoverH  = 120
	feedPad     = 12
	feedRowH    = feedCoverH + 2*feedPad
	feedCoverR  = 8
	feedItemR   = feedCoverR + feedPad
	feedGapX    = 24
	feedGapY    = 4
	feedGutter  = 18  // 封面与文字之间的空隙，未读圆点悬在正中
	feedCellMin = 396 // 保证默认窗口排两列
	feedColsMax = 3   // 上限三列，避免大屏过碎
)

// from == -1 表示第 day 天的日期标题；否则为该天 [from, to) 项组成的一排。
type feedLine struct{ day, from, to int }

func feedLayout(sizes []int, cols int) []feedLine {
	var out []feedLine
	for d, n := range sizes {
		out = append(out, feedLine{day: d, from: -1})
		for i := 0; i < n; i += cols {
			out = append(out, feedLine{day: d, from: i, to: min(i+cols, n)})
		}
	}
	return out
}

func feedColsFor(w float32) int {
	return min(feedColsMax, max(1, int((w+feedGapX)/(feedCellMin+feedGapX))))
}

// feedColsIn 按列表容器的宽度定列数；首帧还没排版时按窗口宽估计，免得先按别的列数排一帧再重建。
func feedColsIn(box, win ui.Reader[ui.Size]) int {
	w := box.Get().Width
	if w <= 0 {
		w = win.Get().Width
	}
	return feedColsFor(w - pageLeft - shelfRight)
}

// 顶端对齐，避免同排展开多话时牵连邻格拉高；末排不足补齐占位以保持等宽。
func feedRow(line feedLine, cols int, cell func(i int)) {
	ui.Row().Style(style.Gap(feedGapX), style.Padding(0, shelfRight, feedGapY, pageLeft), style.Align(style.Start)).Children(func() {
		for k := 0; k < cols; k++ {
			if i := line.from + k; i < line.to {
				cell(i)
			} else {
				ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
			}
		}
	})
}

// 外框不设内边距而放到 feedHead 上，确保空占位格与内容格等宽。
func feedCell(key any) ui.Element {
	return ui.Column().Key(key).Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
}

func feedHead(e ui.Element) ui.Element {
	return e.Style(style.Height(feedRowH), style.Padding(0, 14, 0, feedPad), style.Gap(feedGutter), style.Radius(feedItemR), style.Align(style.Center))
}

// slot 区分同一作品出现在不同天时的具体格子，用于封面飞行动画定位。
func (a *app) feedCover(m *manga, section, slot string) {
	c := ui.Current()
	hov := ui.NewSignal(false)
	cover := ui.ButtonBase().Key("cover").Label(locales.In(c.Locale()).FeedDetailsFor(m.title)).Tooltip(locales.In(c.Locale()).CommonViewDetails()).Style(
		style.Width(feedCoverW), style.Height(feedCoverH), style.NoShrink(true), style.Radius(feedCoverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
	)
	cover.OnHover(hov.Set)
	show := func() bool { return hov.Get() || cover.Focused() }
	cover.Children(func() { a.coverArtLive(cover, m, show, "") })
	a.flyingTo(m, false, slot, cover, nil)
	cover.OnClick(act(func() {
		a.openDetailFromCover(m, section, feedFlight{slot: slot, from: cover.Bounds(), r: feedCoverR})
	}))
}

// feedStack 画多话作品的封面：身后两张压暗的同一封面以底边为轴向左展开成扇形。
// 只往左转：右沿留在封面以内，不碰空隙里的未读圆点；左角伸出不到 feedPad，落在行的悬停底色里。
func (a *app) feedStack(m *manga, section, slot string) {
	t := ui.Untrack(ui.Current().Theme)
	// The layers have no clip: a rotated clip is a mask the renderer cannot
	// shift as the list scrolls, so it rasterized every layer's mask again
	// each frame, and scrolling the updates page dropped to about 30 fps.
	// The cover rounds its own corners and crops itself to fit; the shimmer
	// and the NSFW blur would spill out, so until the plain cover can show
	// the layers are bare cards.
	plain := live(func() bool { return a.cover(m) != nil && a.nsfwCoverState(m) == nsfwCoverClear })
	layer := func(key string, deg, veil float32) {
		box := ui.Box().Key(key).IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(feedCoverW), style.Height(feedCoverH),
			style.Radius(feedCoverR), style.Background(style.Palette.Surface),
			style.Rotate(deg), style.Origin(0.5, 1),
		)
		box.Children(func() {
			ui.DynamicOn(plain, func(plain bool) {
				if plain {
					if art := a.coverArtLive(box, m, func() bool { return false }, ""); art != (ui.Element{}) {
						art.Style(style.Radius(feedCoverR))
					}
				}
			})
			// 往页面底色里退，深色下压暗、浅色下变淡
			ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Radius(feedCoverR), style.Background(t.Background.Alpha(veil)))
		})
	}
	ui.Box().Style(style.Width(feedCoverW), style.Height(feedCoverH), style.NoShrink(true)).Children(func() {
		layer("far", -5, 0.6)
		layer("near", -2.5, 0.4)
		// 绝对定位的叠层默认画在封面上面，封面要抬上来
		ui.Box().Style(style.ZIndex(1)).Children(func() { a.feedCover(m, section, slot) })
	})
}

// feedTitleRow 画条目的标题行。未读圆点悬在封面与文字之间的空隙正中，不挤动书名：已读、未读的书名左缘对齐。
func feedTitleRow(unread, fav bool, title string, muted bool) {
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		if unread {
			feedGutterDot()
		}
		if fav {
			favoriteMark()
		}
		feedTitle(title, muted)
	})
}

func feedGutterDot() {
	ui.Box().IgnoreInput(true).Style(
		style.Position(style.Absolute), style.Left(-(feedGutter+8)/2), style.Top(0), style.Bottom(0), style.Width(8),
		style.Align(style.Center), style.Justify(style.Center),
	).Children(func() { unreadDot(true, 8) })
}

// 未读项不加粗（与网页版不同），靠圆点和字色区分。
func feedTitle(title string, muted bool) {
	name := ui.Text(title).Style(style.FontSize(fontTitle), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
	if muted {
		name.Style(style.TextColor(style.Palette.TextMuted))
	}
}

func feedLine2(s string, strong bool) {
	line := ui.Text(s).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
	if strong {
		line.Style(style.TextColor(style.Palette.Text))
	}
}

func feedMeta(s string) {
	c := ui.Current()
	ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(func() style.Color {
		return faintText(c.Theme())
	}), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
}

func joinDot(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

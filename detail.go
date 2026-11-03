package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// chapter 是详情页里的一话。时间换算成秒。
type chapter struct {
	id, order       int
	name, scanlator string
	uploaded        int64
	pages           int // 服务端没数过时是 0
	lastPage        int // 从 0 起
	read            bool
	downloaded      bool
	lastReadAt      int64
}

// inProgress：读了一部分还没读完。
func (c chapter) inProgress() bool { return !c.read && c.lastPage > 0 }

// detail 是打开的作品详情页。
type detail struct {
	m        *manga // 书库里的那一部，封面直接用它的
	loading  bool
	err      string
	author   string
	status   string
	source   string
	desc     string
	genres   []string
	lastRead int       // 服务端给的最近阅读的那一话；没读过的作品也可能给，要看阅读时间
	chapters []chapter // 按来源顺序从旧到新
	expanded bool      // 简介展开
	list     ui.ListState
	opened   time.Time // 第一次显示的时间，内容从这时起依次上移淡入
	hero     ui.Rect   // 上一帧大封面在窗口里的位置，返回书库时封面从这里飞回去
	heroH    float32   // 上一帧头部的高度，取色背景按它铺
}

// 连载状态的中文名，和网页版一样；UNKNOWN 不显示。
var mangaStatus = map[api.MangaStatus]string{
	api.MangaStatusOngoing:            "连载中",
	api.MangaStatusCompleted:          "已完结",
	api.MangaStatusPublishingFinished: "连载结束",
	api.MangaStatusOnHiatus:           "休刊",
	api.MangaStatusCancelled:          "已腰斩",
	api.MangaStatusLicensed:           "已授权",
}

// nextToRead 是「继续阅读」指向的那一话和按钮上的字，规则照网页版：
// 读到一半的那话 → 上次读完的下一话 → 第一话未读；从没读过是「开始阅读」，全读完是「重新阅读」。
func nextToRead(chapters []chapter, lastReadID int) (int, string) {
	if len(chapters) == 0 {
		return -1, ""
	}
	last := -1
	for i, c := range chapters {
		if c.id == lastReadID && c.lastReadAt > 0 {
			last = i
		}
	}
	if last >= 0 && !chapters[last].read {
		return last, "继续阅读"
	}
	if last >= 0 {
		for i := last + 1; i < len(chapters); i++ {
			if !chapters[i].read {
				return i, "继续阅读"
			}
		}
	}
	anyRead := false
	for _, c := range chapters {
		anyRead = anyRead || c.read
	}
	if last < 0 && !anyRead {
		return 0, "开始阅读"
	}
	for i, c := range chapters {
		if !c.read {
			return i, "继续阅读"
		}
	}
	return 0, "重新阅读"
}

func (a *app) openDetail(m *manga) {
	d := &detail{m: m, loading: true}
	// 第 0 行是头部（封面、简介、按钮），之后新章节在上面，第 i 行是倒数第 i 话
	d.list.Key = func(i int) any {
		if i == 0 {
			return "hero"
		}
		return d.chapters[len(d.chapters)-i].id
	}
	a.detail = d
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.MangaDetail(ctx, s, m.id)
		return func() {
			if a.detail != d {
				return
			}
			d.loading = false
			if err != nil {
				d.err = "详情载入失败：" + err.Error()
				return
			}
			d.fill(r)
		}
	})
}

func (d *detail) fill(r *api.MangaDetailResponse) {
	mg := r.Manga
	var names []string
	for _, s := range []*string{mg.Author, mg.Artist} {
		if v := deref(s); v != "" && !strings.Contains(strings.Join(names, ""), v) {
			names = append(names, v)
		}
	}
	d.author = strings.Join(names, " / ")
	d.status = mangaStatus[mg.Status]
	if mg.Source != nil {
		d.source = mg.Source.DisplayName
	}
	d.desc = strings.TrimSpace(deref(mg.Description))
	d.genres = mg.Genre
	if c := mg.User.LastReadChapter; c != nil {
		d.lastRead = c.Id
	}
	d.chapters = make([]chapter, len(r.Chapters.Nodes))
	for i, n := range r.Chapters.Nodes {
		d.chapters[i] = chapter{
			id: n.Id, order: n.SourceOrder, name: n.Name, scanlator: deref(n.Scanlator),
			uploaded: seconds(n.UploadDate, true), pages: n.PageCount,
			lastPage: n.User.LastPageRead, read: n.User.IsRead, downloaded: n.User.IsDownloaded,
			lastReadAt: seconds(n.User.LastReadAt, false),
		}
	}
}

func (a *app) closeDetail() {
	if d := a.detail; d != nil && d.hero.W > 0 {
		a.flight = &flight{m: d.m, from: d.hero}
	}
	a.detail = nil
}

// upTo 是第 0 到第 i 话的下标。
func (d *detail) upTo(i int) []int {
	out := make([]int, i+1)
	for k := range out {
		out[k] = k
	}
	return out
}

// shortDate 显示章节日期：今年的只写月日。
func shortDate(sec int64, now time.Time) string {
	if sec <= 0 {
		return ""
	}
	t := time.Unix(sec, 0)
	if t.Year() == now.Year() {
		return t.Format("01-02")
	}
	return t.Format("2006-01-02")
}

var (
	iconBack = lucide(`<path d="m15 18-6-6 6-6"/>`)
	iconPlay = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M7 4.5v15a1 1 0 0 0 1.5.86l12.5-7.5a1 1 0 0 0 0-1.72L8.5 3.64A1 1 0 0 0 7 4.5Z"/></svg>`))
)

// 详情页内容依次出现的间隔
const riseStep = 80 * time.Millisecond

// detailView 整页是一个列表：第 0 行是头部，后面每行一话，头部和章节一起滚。
func (a *app) detailView(c *ui.Context) {
	d := a.detail
	c.OnShortcut(0, ui.KeyEscape, a.closeDetail)
	if d.opened.IsZero() {
		d.opened = c.Now()
	}
	n := 1
	if !d.loading && d.err == "" {
		n += len(d.chapters)
	}
	now := c.Now()
	ui.List(c, &d.list, n, func(row int) {
		if row == 0 {
			a.detailHero(c, d)
			return
		}
		a.chapterRow(c, d, len(d.chapters)-row, row, now)
	}).Grow(1)
}

// detailBack 是左上角的返回，属于导航层：不跟头部滚走，和窗口按钮一样是玻璃胶囊、同一高度。
func (a *app) detailBack(c *ui.Context) {
	t := c.Theme()
	back := ui.ButtonBase(c).Label("返回书库").Absolute().Top(edge).Left(pageLeft-6).Height(34).Padding(0, 14, 0, 10).Gap(6).
		Radius(17).Material(glass.Glass{}).Children(func() {
		ui.Icon(c, iconBack).Size(16, 16)
		ui.Text(c, "返回书库").FontSize(13)
	}).OnClick(a.closeDetail)
	floatShadow(back, t)
	rise(c, back, a.detail.opened, 0, 0)
}

func (a *app) detailHero(c *ui.Context, d *detail) {
	t := c.Theme()
	hero := ui.Column(c).Children(func() {
		a.detailBackdrop(c, d)
		ui.Column(c).Padding(dragH+20, 40, 0, pageLeft).MaxWidth(pageLeft + 1100).Children(func() {
			ui.Row(c).Gap(36).AlignItems(ui.Start).Children(func() {
				cover := ui.Box(c).Width(240).AspectRatio(3.0/4).Radius(10).Clip().Background(t.Surface).
					Shadow(0, 18, 40, 0, ui.RGBA(0, 0, 0, pickAlpha(t.Dark, 0.45, 0.16))).Children(func() {
					if d.m.image != nil {
						ui.Image(c, d.m.image).Fill().Fit(ui.Cover).Label(d.m.title + " 的封面")
					}
				})
				d.hero = cover.Bounds()
				a.flyingTo(d.m, true, cover)
				ui.Column(c).Grow(1).Gap(14).Padding(6, 0, 0, 0).Children(func() { a.detailInfo(c, d) })
			})
			if d.loading || d.err != "" {
				return
			}
			head := ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(52, 10, 10, 10).Children(func() {
				unread := 0
				for _, ch := range d.chapters {
					if !ch.read {
						unread++
					}
				}
				ui.Text(c, "章节").FontSize(18).FontWeight(600)
				ui.Text(c, "共 "+strconv.Itoa(len(d.chapters))+" 话 · 未读 "+strconv.Itoa(unread)).FontSize(13).TextColor(t.TextMuted).Grow(1)
				if unread > 0 {
					ui.Button(c, "全部标为已读").OnClick(func() { a.markChapters(d, d.upTo(len(d.chapters)-1), true) })
				}
			})
			rise(c, head, d.opened, 3*riseStep, 10)
			if len(d.chapters) == 0 {
				ui.Text(c, "这部作品还没有章节").TextColor(t.TextMuted).Padding(0, 10)
			}
		})
	})
	d.heroH = hero.LayoutBounds().H
}

// detailBackdrop 照网页版从封面取色：把封面放大、模糊铺在头部后面，往下淡进底色。
// 绝对定位的元素画在兄弟元素上面，所以套在一个零高度的盒子里：盒子在内容前面画，背景就在内容底下。
// 高度用上一帧头部的高度，只盖头部这一行：列表的行可能裁掉伸出去的部分，留下一条硬边。
func (a *app) detailBackdrop(c *ui.Context, d *detail) {
	if d.m.image == nil || d.heroH <= 0 {
		return
	}
	t := c.Theme()
	clear := t.Background
	clear.A = 0
	ui.Box(c).Height(0).IgnoreInput(true).Children(func() {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(d.heroH).Clip().IgnoreInput(true).Children(func() {
			// 只淡入图，底下的渐变一直不透明，淡入途中也不会露出一条硬边
			ui.Image(c, d.m.image).Absolute().Top(-120).Left(-80).Right(-80).Bottom(-120).Fit(ui.Cover).
				Blur(70).Opacity(pickAlpha(t.Dark, 0.55, 0.45) * riseProgress(c, d.opened, 0))
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).
				LinearGradient(ui.LinearGradient{From: clear, To: t.Background, Angle: 180, Start: 0.3, End: 1})
		})
	})
}

func (a *app) detailInfo(c *ui.Context, d *detail) {
	t := c.Theme()
	top := ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, d.m.title).FontSize(40).Bold().Wrap().MaxLines(3)
		if meta := joinNonEmpty(" · ", d.author, d.status, d.source); meta != "" {
			ui.Text(c, meta).FontSize(13).TextColor(t.TextMuted)
		}
	})
	rise(c, top, d.opened, 0, 10)
	if len(d.genres) > 0 {
		tags := ui.Row(c).Wrap().Gap(6).Children(func() {
			for _, g := range d.genres {
				ui.Box(c).Padding(4, 10).Radius(999).Material(glass.Glass{Style: glass.Clear}).Children(func() {
					ui.Text(c, g).FontSize(12)
				})
			}
		})
		rise(c, tags, d.opened, riseStep, 10)
	}
	if d.loading {
		ui.Spinner(c)
		return
	}
	if d.err != "" {
		ui.Text(c, d.err).TextColor(t.Danger).Wrap()
		ui.Button(c, "重试").OnClick(func() { a.openDetail(d.m) })
		return
	}
	if d.desc != "" {
		desc := ui.Column(c).Gap(4).MaxWidth(640).Children(func() {
			text := ui.Text(c, d.desc).Wrap().FontSize(14).LineHeight(1.7).Opacity(0.86)
			if !d.expanded {
				text.MaxLines(3)
			}
			// 只有三行放不下时才给「展开简介」；宽度要等排过一次版才知道
			if w := text.LayoutBounds().W; d.expanded || w > 0 && descLines(c, d.desc, w) > 3 {
				label := "展开简介"
				if d.expanded {
					label = "收起简介"
				}
				ui.ButtonBase(c).MinHeight(32).AlignSelf(ui.Start).Children(func() {
					ui.Text(c, label).FontSize(13).TextColor(t.TextMuted)
				}).OnClick(func() { d.expanded = !d.expanded })
			}
		})
		rise(c, desc, d.opened, riseStep, 10)
	}
	i, verb := nextToRead(d.chapters, d.lastRead)
	if i < 0 {
		return
	}
	ch := d.chapters[i]
	actions := ui.Row(c).Gap(12).AlignItems(ui.Center).Margin(6, 0, 0, 0).Children(func() {
		ui.PrimaryButton(c, "").Label(verb+" · "+ch.name).Height(44).Padding(0, 20, 0, 16).Radius(22).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconPlay).Size(16, 16)
				ui.Text(c, verb).FontWeight(600)
				ui.Text(c, ch.name).Opacity(0.7).SingleLine().MaxWidth(320)
			})
		}).OnClick(func() { a.openChapter(d, i) })
		if ch.inProgress() {
			ui.Text(c, "上次读到第 "+strconv.Itoa(ch.lastPage+1)+" 页").FontSize(12).TextColor(t.TextMuted)
		}
	})
	rise(c, actions, d.opened, 2*riseStep, 10)
}

// descLines 是简介排在宽 w 里有几行。
func descLines(c *ui.Context, desc string, w float32) int {
	_, h := c.MeasureText(w, ui.Span{Text: desc, Size: 14})
	_, line := c.MeasureText(w, ui.Span{Text: "字", Size: 14})
	if line <= 0 {
		return 0
	}
	return int(h/line + 0.5)
}

func (a *app) chapterRow(c *ui.Context, d *detail, i, row int, now time.Time) {
	t := c.Theme()
	ch := d.chapters[i]
	var sub string
	switch {
	case ch.inProgress() && ch.pages > 0:
		sub = "读到第 " + strconv.Itoa(ch.lastPage+1) + " / " + strconv.Itoa(ch.pages) + " 页"
	case ch.inProgress():
		sub = "读到第 " + strconv.Itoa(ch.lastPage+1) + " 页"
	case ch.read:
		sub = "已读"
	}
	label := ch.name + " · 未读"
	if sub != "" {
		label = ch.name + " · " + sub
	}
	line := ui.Row(c).Padding(0, 30, 0, pageLeft-10).Children(func() {
		r := ui.Row(c).Grow(1).MinHeight(52).Padding(7, 10).Gap(12).Radius(10).AlignItems(ui.Center).Label(label).Children(func() {
			unreadDot(c, !ch.read, 7)
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				name := ui.Text(c, ch.name).SingleLine()
				if ch.read {
					name.TextColor(t.TextMuted)
				} else {
					name.FontWeight(600)
				}
				if sub != "" {
					ui.Text(c, sub).FontSize(12).TextColor(t.TextMuted)
				}
			})
			if ch.scanlator != "" {
				ui.Text(c, ch.scanlator).FontSize(12).TextColor(t.TextMuted).SingleLine()
			}
			ui.Text(c, shortDate(ch.uploaded, now)).FontSize(12).TextColor(t.TextMuted)
		})
		if r.Hovered() {
			r.Background(rowHover)
		}
		r.OnClick(func() { a.openChapter(d, i) }).ContextMenu(func(m *ui.Menu) {
			if ch.read {
				if m.Item("标为未读").Chosen() {
					a.markChapters(d, []int{i}, false)
				}
			} else if m.Item("标为已读").Chosen() {
				a.markChapters(d, []int{i}, true)
			}
			if i > 0 && m.Item("这一话及之前都标为已读").Chosen() {
				a.markChapters(d, d.upTo(i), true)
			}
		})
	})
	// 打开时看得到的前几行跟着头部依次出现；往下滚出来的早过了时间，不再动
	rise(c, line, d.opened, 3*riseStep+time.Duration(min(row, 10))*20*time.Millisecond, 10)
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

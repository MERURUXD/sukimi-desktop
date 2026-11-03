package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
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
	// 新章节在上面，第 i 行是倒数第 i+1 话
	d.list.Key = func(i int) any { return d.chapters[len(d.chapters)-1-i].id }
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

func (a *app) closeDetail() { a.detail = nil }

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

func (a *app) detailView(c *ui.Context) {
	d, t := a.detail, c.Theme()
	c.OnShortcut(0, ui.KeyEscape, a.closeDetail)
	ui.Row(c).Grow(1).Gap(24).Children(func() {
		ui.Column(c).Width(180).Gap(12).Children(func() {
			ui.Button(c, "返回书库").OnClick(a.closeDetail)
			ui.Box(c).AspectRatio(3.0 / 4).Radius(6).Background(t.Surface).Children(func() {
				if d.m.image != nil {
					ui.Image(c, d.m.image).Fill().Fit(ui.Cover).Radius(6).Label(d.m.title + " 的封面")
				}
			})
			if i, verb := nextToRead(d.chapters, d.lastRead); i >= 0 {
				ch := d.chapters[i]
				ui.PrimaryButton(c, verb+" · "+ch.name).OnClick(func() { a.openChapter(d, i) })
			}
		})
		ui.Column(c).Grow(1).FillHeight().Gap(8).Children(func() {
			ui.Text(c, d.m.title).FontSize(20).Bold().Wrap()
			if meta := joinNonEmpty(" · ", d.author, d.status, d.source); meta != "" {
				ui.Text(c, meta).TextColor(t.TextMuted)
			}
			if len(d.genres) > 0 {
				ui.Text(c, strings.Join(d.genres, "  ")).FontSize(12).TextColor(t.TextMuted)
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
				desc := ui.Text(c, d.desc).Wrap().TextColor(t.TextMuted)
				if !d.expanded {
					desc.MaxLines(3)
				}
				label := "展开简介"
				if d.expanded {
					label = "收起简介"
				}
				ui.Button(c, label).OnClick(func() { d.expanded = !d.expanded })
			}
			unread := 0
			for _, ch := range d.chapters {
				if !ch.read {
					unread++
				}
			}
			ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(8, 0, 0, 0).Children(func() {
				ui.Text(c, "共 "+strconv.Itoa(len(d.chapters))+" 话 · 未读 "+strconv.Itoa(unread)).FontSize(13).TextColor(t.TextMuted).Grow(1)
				if unread > 0 {
					ui.Button(c, "全部标为已读").OnClick(func() { a.markChapters(d, d.upTo(len(d.chapters)-1), true) })
				}
			})
			if len(d.chapters) == 0 {
				ui.Text(c, "这部作品还没有章节").TextColor(t.TextMuted)
				return
			}
			now := c.Now()
			ui.List(c, &d.list, len(d.chapters), func(row int) {
				i := len(d.chapters) - 1 - row
				ch := d.chapters[i]
				name := ch.name
				switch {
				case ch.inProgress() && ch.pages > 0:
					name += " · 读到第 " + strconv.Itoa(ch.lastPage+1) + " / " + strconv.Itoa(ch.pages) + " 页"
				case ch.inProgress():
					name += " · 读到第 " + strconv.Itoa(ch.lastPage+1) + " 页"
				case ch.read:
					name += " · 已读"
				}
				color := t.Text
				if ch.read {
					color = t.TextMuted
				}
				ui.Row(c).Padding(8, 4).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, name).TextColor(color).SingleLine().Grow(1)
					if ch.scanlator != "" {
						ui.Text(c, ch.scanlator).FontSize(12).TextColor(t.TextMuted).SingleLine()
					}
					ui.Text(c, shortDate(ch.uploaded, now)).FontSize(12).TextColor(t.TextMuted)
				}).OnClick(func() { a.openChapter(d, i) }).ContextMenu(func(m *ui.Menu) {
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
			}).Grow(1)
		})
	})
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

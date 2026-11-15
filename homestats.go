package main

import (
	"errors"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

// 首页「阅读统计」：本周读完几话、读过几部、连续几天，和近 20 周每天读完几话的深浅方格。
// 服务端只记每话最后一次读的时间，规则在 internal/home/stats.go。
const (
	heatCell   = 14
	heatGap    = 3
	heatR      = 3
	heatLegend = 12
)

// heatAlpha 是热力图五档的墨色透明度（同设计稿 HEAT_A）。
var heatAlpha = [5]float32{0.07, 0.22, 0.4, 0.62, 0.9}

// statsPage 是阅读统计一页取几话；20 周的要取齐，测试里调小测翻页。
var statsPage = 1000

// homeStats 是阅读统计的数据。只在模块没藏起来时取（homeLazy），取的途中、取坏了都留着上一份。
type homeStats struct {
	reads   []statRead
	gen     int // 为哪一轮首页取的（homePage.gen）：首页重取了它也跟着重取
	seq     int // 每取一次加一，之前在路上的作废
	loaded  bool
	loading bool
	err     string
	rev     int
	sum     home.Stats
	sumKey  statsKey
}

// statRead 是取回来的一话，带着历史里删掉它的标记：当前账号要等继续阅读那边查到，所以算的时候再认。
type statRead struct {
	home.StatRead
	hides []hideMark
}

type statsKey struct {
	rev  int
	day  int // 年 × 1000 + 一年里第几天
	user int
}

// homeShows：这个模块没被藏起来。藏起来的不取数据。
func (a *app) homeShows(id string) bool { return !slices.Contains(a.homeLayout().Hidden, id) }

// homeLazy 取只在模块露出来时才要的数据：首页每一轮重取（homeStale、过了零点）阅读统计跟着取一次，
// 之后才把模块加回来的，加回来那一帧取；下载队列和下载页同一份，露着就接着轮询（scheduleDownloads）。
func (a *app) homeLazy(p *homePage) {
	if a.homeShows("stats") && p.stats.gen != p.gen {
		a.loadStats(p)
	}
	if a.homeWantsQueue() {
		a.homeQueue()
	}
}

// loadStats 从热力图第一格零点起按阅读时间倒序一页页取齐。
func (a *app) loadStats(p *homePage) {
	st := &p.stats
	st.seq++
	st.gen, st.loading = p.gen, true
	seq, since := st.seq, home.StatsSince(a.now)
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		var reads []statRead
		var err error
		for offset := 0; ; {
			var r *api.ReadStatsResponse
			r, err = api.ReadStats(ctx, s, statsPage, offset, strconv.FormatInt(since-1, 10))
			if err != nil {
				break
			}
			nodes := r.Chapters.Nodes
			for _, n := range nodes {
				x := statRead{StatRead: home.StatRead{Manga: n.MangaId, At: seconds(n.User.LastReadAt, false), Read: n.User.IsRead}}
				for _, m := range n.Meta {
					x.hides = appendHide(x.hides, m.Key, m.Value)
				}
				reads = append(reads, x)
			}
			if !r.Chapters.PageInfo.HasNextPage {
				break
			}
			if len(nodes) == 0 {
				err = errStatsIncomplete
				break
			}
			offset += len(nodes)
		}
		return func() {
			if seq != st.seq {
				return
			}
			st.loading = false
			if err != nil {
				st.err = "阅读统计载入失败：" + err.Error()
				return
			}
			st.reads, st.loaded, st.err = reads, true, ""
			st.rev++
		}
	})
}

var errStatsIncomplete = errors.New("阅读统计没取全，请重试")

// homeStatsSum 是这一帧的统计；数据、日子、当前账号都没变时用上次算好的。历史里删掉的不算（同网页版档案）。
func (a *app) homeStatsSum(p *homePage) home.Stats {
	st := &p.stats
	key := statsKey{st.rev, a.now.Year()*1000 + a.now.YearDay(), -1}
	if p.user != nil {
		key.user = *p.user
	}
	if key != st.sumKey {
		reads := make([]home.StatRead, 0, len(st.reads))
		for _, r := range st.reads {
			if home.Visible(r.At, hiddenAt(r.hides, p.user)) {
				reads = append(reads, r.StatRead)
			}
		}
		st.sum, st.sumKey = home.Summarize(reads, a.now), key
	}
	return st.sum
}

// statsBlock：近 20 周一话都没读过就不出现。
func (a *app) statsBlock(p *homePage, w float32) (homeBlock, bool) {
	st := &p.stats
	const meta = "按读完的章节算"
	// 取坏了总要留着重试：空结果重取失败时 gen 已更新，回到首页也不会自己再取
	var sum home.Stats
	if st.loaded {
		sum = a.homeStatsSum(p)
	}
	if !sum.Any {
		if st.err == "" {
			return homeBlock{}, false
		}
		return homeBlock{meta: meta, body: func(c *ui.Context) { a.statsError(c, p) }}, true
	}
	return homeBlock{meta: meta, body: func(c *ui.Context) {
		if st.err != "" {
			a.statsError(c, p)
		}
		statsView(c, sum, w)
	}}, true
}

func (a *app) statsError(c *ui.Context, p *homePage) {
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, p.stats.err).FontSize(fontSmall).TextColor(c.Theme().Danger).SingleLine().MinWidth(0).Shrink(1)
		if softButton(c, "重试阅读统计").Clicked() {
			a.loadStats(p)
		}
	})
}

func statsView(c *ui.Context, s home.Stats, w float32) {
	t := c.Theme()
	ui.Column(c).Children(func() {
		ui.Row(c).Gap(32).Children(func() {
			statFigure(c, s.WeekDone, "话", "本周读完")
			statFigure(c, s.WeekWorks, "部", "本周读过")
			statFigure(c, s.Streak, "天", "连续在读")
		})
		// 窗口很窄、一列也放不下 20 周时方格跟着缩，不出横向滚动
		cell := float32(heatCell)
		if full := float32(home.HeatWeeks*heatCell + (home.HeatWeeks-1)*heatGap); w > 0 && w < full {
			cell = max(6, (w-(home.HeatWeeks-1)*heatGap)/home.HeatWeeks)
		}
		heatMap(c, s, cell).Margin(22, 0, 0, 0)
		ui.Row(c).Gap(4).Margin(10, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			ui.Text(c, s.Footer()).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, "少").FontSize(fontSmall).TextColor(t.TextMuted).Margin(0, 2, 0, 0)
			for _, k := range heatAlpha {
				ui.Box(c).Size(heatLegend, heatLegend).Radius(heatR).Shrink(0).Background(weekInk(t, k, k))
			}
			ui.Text(c, "多").FontSize(fontSmall).TextColor(t.TextMuted).Margin(0, 0, 0, 2)
		})
	})
}

// statFigure 是一个数：大号数字、旁边的单位，下面一行说明。读屏念成「本周读完 23 话」。
func statFigure(c *ui.Context, n int, unit, label string) {
	t := c.Theme()
	ui.Column(c).Gap(2).Label(label + " " + strconv.Itoa(n) + " " + unit).Children(func() {
		ui.Row(c).Gap(3).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, strconv.Itoa(n)).FontSize(fontHead).Bold().FontFeatures("tnum").SingleLine()
			ui.Text(c, unit).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		ui.Text(c, label).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
	})
}

// heatMap 是近 20 周的方格，一列一周、周一在上，整块画成一张图：140 个盒子每帧排版太浪费，读屏也只要一句话。
func heatMap(c *ui.Context, s home.Stats, cell float32) ui.Element {
	t := c.Theme()
	var ink [5]ui.Color
	for i, k := range heatAlpha {
		ink[i] = weekInk(t, k, k)
	}
	step := cell + heatGap
	r := min(heatR, cell/4)
	return ui.Box(c).Size(home.HeatWeeks*step-heatGap, 7*step-heatGap).Shrink(0).
		Role(ui.RoleImage).Label("近 20 周每天读完的章节，越深读得越多").
		Draw(func(pt *ui.Painter, box ui.Rect) {
			for i, n := range s.Heat {
				lv := home.HeatLevel(n)
				if lv < 0 {
					continue
				}
				x, y := box.X+float32(i/7)*step, box.Y+float32(i%7)*step
				pt.Fill(ui.Rect{X: x, Y: y, W: cell, H: cell}, ink[lv], r)
			}
		})
}

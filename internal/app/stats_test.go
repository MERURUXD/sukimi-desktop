package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/style"
)

func (h *harness) readStatsLoaded() bool {
	p := h.a.stats
	if p == nil || p.loading || p.book == nil {
		return false
	}
	sl := p.slice()
	return sl != nil && sl.loaded && !sl.loading
}

// Shiki 记了阅读会话：统计页按时长排，排行按作品，点进去是作品详情。
func TestShikiStatsPage(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	start := time.Now().Add(-30 * time.Minute)
	end := start.Add(25 * time.Minute)
	if _, err := admin.RecordReading(context.Background(), api.ReadingSession{
		ChapterID: int64(chapters[0]), StartedAt: start, DurationMs: (20 * time.Minute).Milliseconds(), SessionID: "s1",
		EndedAt: &end, CompletedAt: &end, PageCount: new(4), Pages: &[]api.PageRange{{Start: 0, End: 4}},
	}); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("书库", func() bool { return h.tt.HasText("星海") })
	h.click(zh.NavStats())
	h.until("统计页", func() bool { return h.readStatsLoaded() && h.tt.HasText(zh.StatsTitle()) })
	p := h.a.stats
	if p.err != nil || !p.timed {
		t.Fatalf("统计 err=%v timed=%v", p.err, p.timed)
	}
	for _, want := range []string{zh.StatsThisWeek(), zh.StatsTop(), zh.StatsTopByWork(), zh.StatsMetricTime(), zh.StatsDurationM(20)} {
		if !h.tt.HasText(want) {
			t.Errorf("统计页没有 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	if top := p.slice().top; len(top) != 1 || top[0].m.title != "星海" || top[0].duration != 20*time.Minute {
		t.Fatalf("排行 %+v", top)
	}
	if h.tt.HasText(zh.StatsUntimedServer()) {
		t.Error("记了时长的服务端不该说没有时长")
	}
	act(func() { p.list.jump(1, style.End) })()
	h.tt.Frame()
	h.click("星海 " + zh.StatsDurationM(20))
	h.until("作品详情", func() bool { return h.a.detail != nil && h.a.detail.m.title == "星海" })
}

// 没有阅读会话的服务端：按历史数读完的话数，时长写不出来，排行按话数。
func TestStatsPageFromHistory(t *testing.T) {
	h, now := statsHarness(t)
	h.connect()
	h.until("首页", h.homeLoaded)
	act(func() { h.a.goTo(sectionStats) })()
	h.until("统计页", h.readStatsLoaded)
	p := h.a.stats
	if p.err != nil || p.timed {
		t.Fatalf("统计 err=%v timed=%v", p.err, p.timed)
	}
	for _, want := range []string{zh.StatsUntimedServer(), zh.StatsTopByChapters(), zh.StatsTrendDays()} {
		if !h.tt.HasText(want) {
			t.Errorf("统计页没有 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	if slices.Contains(h.tt.Texts(), zh.StatsMetricTime()) {
		t.Errorf("没有时长时不该能按时长画；界面文字 %q", h.tt.Texts())
	}
	// 固定在周三：本周读了作品 1 的两话、作品 2 的一话，周日那话算上周
	top := p.slice().top
	if len(top) != 2 || top[0].chapters != 2 || top[1].chapters != 1 {
		t.Fatalf("本周排行 %+v", top)
	}
	if s := p.book.Summarize(p.period.Start, p.period.End); s.Chapters != 3 || s.ReadDays != 3 {
		t.Fatalf("本周 %+v（今天 %v）", s, now)
	}
	act(func() { h.a.stepStats(p, -1) })()
	h.until("上周", h.readStatsLoaded)
	if top := p.slice().top; len(top) != 1 || top[0].chapters != 1 {
		t.Fatalf("上周排行 %+v", top)
	}
	act(func() { h.a.setStatsRange(p, 3) })() // 全部
	h.until("全部", h.readStatsLoaded)
	if !h.tt.HasText(zh.StatsMonthCells()) {
		t.Errorf("全部没有月格说明；界面文字 %q", h.tt.Texts())
	}
}

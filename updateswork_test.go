package main

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// workUpdates 打开更新页，换上虚构的更新：同一天里 B 出了第 11、12 话，A 出了第 11 话，另有一部单来源的作品。
func workUpdates(t *testing.T) (*unifiedHarness, []update) {
	t.Helper()
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 11)...), paper(numbered("第 %d 话", 1, 12)...))
	u.until("书库知道这部有几个来源", func() bool { c := u.a.shelfWorks[u.ids[0]]; return c != nil && c.work.multi() })
	act(func() { u.a.closeDetail() })()
	u.click(zh.NavUpdates())
	u.until("更新页", func() bool { return u.a.updates != nil && !u.a.updates.loading })
	id := func(k int, name string) int {
		md, err := u.s.Admin().Manga(t.Context(), int64(u.ids[k]))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range md.Chapters {
			if c.Name == name {
				return int(c.ID)
			}
		}
		t.Fatalf("来源 %d 没有 %s", k, name)
		return 0
	}
	at := testerNow(u.tt).Unix() - 600
	rows := []update{
		{id: id(1, "第 12 话"), manga: u.ids[1], name: "第 12 话", title: "潮汐 重制", source: "纸上书店", fetched: at},
		{id: id(0, "第11话"), manga: u.ids[0], name: "第11话", title: "潮汐", source: "竹林书屋", fetched: at - 60},
		{id: 990001, manga: 990001, name: "第 3 话", title: "雾港来信", source: "竹林书屋", fetched: at - 120},
		{id: id(1, "第 11 话"), manga: u.ids[1], name: "第 11 话", title: "潮汐 重制", source: "纸上书店", fetched: at - 180, read: true},
	}
	u.setUpdates(rows...)
	return u, rows
}

// 同一天里多来源作品各来源的更新合成一组：书名用首选来源的，来源都写出来，展开后每一话写明来源；
// 单来源的作品照旧单列。
func TestUpdatesMergeWorkSources(t *testing.T) {
	u, _ := workUpdates(t)
	days := u.a.updates.build(testerNow(u.tt), u.a.updateFavorites(), u.a.updateWorks())
	if len(days) != 1 || len(days[0].groups) != 2 {
		t.Fatalf("应合成两组（作品一组、单来源一组）：%+v", days)
	}
	work := days[0].groups[0]
	if len(work) != 3 || !slices.ContainsFunc(work, func(k int) bool { return u.a.updates.rows[k].manga == u.ids[0] }) {
		t.Fatalf("作品这组应有两个来源的三话：%v", work)
	}
	if u.tt.HasText("潮汐 重制") {
		t.Error("作品的组不该用另一个来源的书名")
	}
	if !u.tt.HasText(joinDot("纸上书店、竹林书屋", time.Unix(u.a.updates.rows[0].fetched, 0).Format("15:04"))) {
		t.Errorf("组里应写出两个来源；界面文字 %q", u.tt.Texts())
	}
	u.expandGroup("潮汐")
	for _, want := range []string{"纸上书店", "竹林书屋"} {
		if !slices.ContainsFunc(u.tt.Texts(), func(s string) bool { return len(s) > len(want) && s[:len(want)] == want }) {
			t.Errorf("展开后每一话应写明来源 %s；界面文字 %q", want, u.tt.Texts())
		}
	}
	u.click(zh.UpdatesNestedLabel("潮汐", "第11话", zh.UpdatesUnread()))
	u.until("打开的是 A 的第 11 话", func() bool { return u.reading(0, "第11话", 1) })
}

// 多来源作品这组的特别关心同书库的作品卡，只看首选来源：只关心了另一个来源时不算，不排到前面（菜单里的标记也改首选来源）。
func TestUpdatesWorkFavoriteFollowsPrimary(t *testing.T) {
	u, _ := workUpdates(t)
	first := func(favs map[int]bool) int {
		days := u.a.updates.build(testerNow(u.tt), favs, u.a.updateWorks())
		return u.a.updates.rows[days[0].groups[0][0]].manga
	}
	if got := first(map[int]bool{990001: true, u.ids[1]: true}); got != 990001 {
		t.Errorf("只关心了非首选来源，作品这组不该排在前面；排第一的是 %d", got)
	}
	if got := first(map[int]bool{990001: true, u.ids[0]: true}); got == 990001 {
		t.Error("关心了首选来源，作品这组应排在前面")
	}
}

// 合成一组的更新页按真实窗口出图。设了 SUKIMI_UPDATES_SHOTS（输出目录）才跑；数据全是虚构的。
func TestUpdatesWorkShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_UPDATES_SHOTS")
	if dir == "" {
		t.Skip("只在导出更新页截图时运行")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	u, _ := workUpdates(t)
	u.tt.Resize(1280, 820)
	save := func(name string) {
		t.Helper()
		setForTest(t, &glassShaderOnCPU, true)
		u.tt.MoveTo(ui.Point{X: 40, Y: 660})
		for range 3 {
			u.tt.Advance(300 * time.Millisecond)
			u.tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, u.tt.Image()); err != nil {
			t.Fatal(err)
		}
		setForTest(t, &glassShaderOnCPU, false)
	}
	save("updates-work-collapsed")
	u.expandGroup("潮汐")
	save("updates-work-expanded")
	u.tt.SetDark(true)
	save("updates-work-expanded-dark")
}

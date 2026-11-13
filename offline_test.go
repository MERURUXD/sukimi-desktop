package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/egoist/mygo/ui"
)

// offlineHarness 连上假服务端、打开「虚构作品 2」的详情：共 3 话，前两话读完了，第 3 话没读。
func offlineHarness(t *testing.T) (*harness, int) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 4
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 2") })
	h.click("虚构作品 2")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText("第 3 话 · 未读") })
	h.settle()
	return h, apitest.ChapterID(2, 3)
}

func (h *harness) rowMenu(row, action string) {
	h.t.Helper()
	if err := h.tt.RightClick(row); err != nil {
		h.t.Fatal(err)
	}
	h.tt.Frame()
	h.click(action)
}

func (h *harness) saveToThisComputer(row string, chapter int) {
	h.t.Helper()
	h.rowMenu(row, "存到本机")
	h.until("存到本机", func() bool { return h.a.offlineHas(chapter) && !h.a.offlineQueued(chapter) })
}

func TestSavedChapterIsReadFromThisComputer(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer("第 3 话 · 未读", id)
	if _, ok := h.tt.Find("已存本机"); !ok {
		t.Errorf("章节行上没有本机副本的标记：%q", h.tt.Texts())
	}

	lists, images := h.fake.Requests("ChapterPages"), h.fake.ImageRequests()
	h.click("第 3 话 · 未读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 4") })
	r := h.a.reader
	h.until("图载入", func() bool { return r.pages[0].image != nil && r.pages[3].image != nil })
	if got := h.fake.Requests("ChapterPages"); got != lists {
		t.Errorf("本机有整话还去服务端取了页面列表：%d → %d", lists, got)
	}
	if got := h.fake.ImageRequests(); got != images {
		t.Errorf("本机有整话还去服务端取了图：%d → %d", images, got)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	h.rowMenu("第 3 话 · 未读", "删除本机副本")
	h.until("删掉本机副本", func() bool { return !h.a.offlineHas(id) })
	if n := len(h.a.offStore().Mangas()); n != 0 {
		t.Errorf("副本删光了，清单里还留着 %d 部", n)
	}
}

func TestSaveFailureLeavesNoCopy(t *testing.T) {
	h, id := offlineHarness(t)
	h.down.Store(true) // 存的时候服务端断了
	h.rowMenu("第 3 话 · 未读", "存到本机")
	h.until("报错", func() bool { return !h.a.offlineQueued(id) && strings.Contains(h.a.message, "没存到本机") })
	if h.a.offlineHas(id) {
		t.Fatal("没存完整的不该算本机有")
	}
}

func TestOfflineShelfReadsAndSendsProgressBackOnReconnect(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer("第 3 话 · 未读", id)

	h.down.Store(true)
	h.a.connect() // 像重开程序时连不上
	h.until("离线书架", func() bool { return h.a.screen == screenOffline && h.tt.HasText("离线书架") })
	if !h.tt.HasText("虚构作品 2") || !h.tt.HasText("本机 1 话") || h.tt.HasText("虚构作品 1") {
		t.Fatalf("书架上只该有存过的那一部：%q", h.tt.Texts())
	}
	h.click("虚构作品 2")
	h.until("本机章节", func() bool { return h.tt.HasText("本机章节分组") })
	if h.tt.HasText("第 1 话") {
		t.Errorf("没存的话不该列出来：%q", h.tt.Texts())
	}
	h.click("第 3 话 · 未读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 4") })
	r := h.a.reader
	h.until("图载入", func() bool { return r.pages[0].image != nil })
	for range 3 {
		h.tt.Key(0, ui.KeyRight)
	}
	h.until("读完记在本机", func() bool {
		p := h.a.offStore().Pending()
		return len(p) == 1 && p[0].Chapter == id && p[0].Read
	})
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到书架里的这一部", func() bool { return h.a.screen == screenOffline && h.tt.HasText("第 3 话 · 已读") })
	if w := h.fake.Writes(); len(w) != 0 {
		t.Fatalf("断着网不该有写入：%+v", w)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("书架", func() bool { return h.tt.HasText("重新连接") })
	// 还断着就点重新连接：等的时候和失败之后书架都在
	h.click("重新连接")
	if h.tt.Frame(); !h.a.busy || !h.tt.HasText("本机 1 话") {
		t.Fatalf("重连途中书架不该空：%q", h.tt.Texts())
	}
	h.until("重连失败", func() bool { return !h.a.busy })
	if h.a.screen != screenOffline || h.a.session != nil || !h.tt.HasText("虚构作品 2") || !h.tt.HasText("本机 1 话") {
		t.Fatalf("重连失败后还该在书架上：%q", h.tt.Texts())
	}

	h.down.Store(false)
	h.click("重新连接")
	h.until("连上后回传", func() bool {
		return h.a.screen == screenMain && h.fake.ChapterState(id).Read && len(h.a.offStore().Pending()) == 0
	})
}

func TestUnreachableServerWithNothingSavedStaysOnConnect(t *testing.T) {
	h := newHarness(t, "NONE", nil, "self")
	h.down.Store(true)
	h.a.start()
	h.until("连接失败", func() bool { return !h.a.busy && strings.Contains(h.a.message, "连不上服务端") })
	if h.a.screen != screenConnect {
		t.Fatalf("本机什么都没存，不该进离线书架")
	}
}

func TestSignedOutDoesNotOpenOfflineShelf(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer("第 3 话 · 未读", id)
	h.a.signOut()
	h.down.Store(true)
	h.a.connect()
	h.until("连接失败", func() bool { return !h.a.busy && h.a.message != "" })
	if h.a.screen == screenOffline {
		t.Fatal("退出登录后连不上也不该给看本机存的")
	}
}

func TestSavingStopsAtLimitAndDropsEarliestFinished(t *testing.T) {
	h, id := offlineHarness(t)
	st, ctx, s := h.a.offStore(), h.a.sessionCtx, h.a.session
	step := func(int, int) {}
	snap := offlineManga(h.a.detail)
	third := offlineJob{manga: 2, chapter: id, snapshot: &snap}
	if err := storeChapter(ctx, s, st, third, 10, step); err != errOfflineFull || st.Has(id) {
		t.Fatalf("超了上限又没有读完的可删，要停下并不留副本：err=%v has=%v", err, st.Has(id))
	}
	first := offlineJob{manga: 2, chapter: apitest.ChapterID(2, 1)}
	second := offlineJob{manga: 2, chapter: apitest.ChapterID(2, 2)}
	for _, job := range []offlineJob{third, first} {
		if err := storeChapter(ctx, s, st, job, 1<<30, step); err != nil {
			t.Fatal(err)
		}
	}
	// 上限只比现在多一点：再存一话就超，先删读完的第 1 话，刚存的和没读的留着
	if err := storeChapter(ctx, s, st, second, st.Usage()+1, step); err != nil {
		t.Fatal(err)
	}
	if st.Has(first.chapter) || !st.Has(second.chapter) || !st.Has(id) {
		t.Fatalf("该删读完的第 1 话：1=%v 2=%v 3=%v", st.Has(first.chapter), st.Has(second.chapter), st.Has(id))
	}
}

func TestReplayTakesTheFurtherProgress(t *testing.T) {
	for _, tc := range []struct {
		name       string
		p          offline.Progress
		serverRead bool
		serverPage int
		want, read bool
	}{
		{"服务端已读就不动", offline.Progress{Page: 2}, true, 0, false, false},
		{"本机读完了", offline.Progress{Page: 7, Read: true}, false, 3, true, true},
		{"本机读得更远", offline.Progress{Page: 5}, false, 3, true, false},
		{"服务端读得更远", offline.Progress{Page: 2}, false, 3, false, false},
	} {
		w, ok := replay(tc.p, tc.serverRead, tc.serverPage)
		if ok != tc.want || w.Read != tc.read || ok && w.Page != tc.p.Page {
			t.Errorf("%s：得到 %+v, %v", tc.name, w, ok)
		}
	}
}

func TestOfflineSettingsShowLocationAndSaveAutoDelete(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer("第 3 话 · 未读", id)
	h.openSettings("下载")
	h.until("离线阅读", func() bool { return h.tt.HasText("离线阅读分组") })
	if !h.tt.HasText(h.a.offlineRoot) || !h.tt.HasText("本机存了 1 话 · 不到 1 MB") {
		t.Errorf("没显示保存位置或占用：%q", h.tt.Texts())
	}
	h.clickSettingControl("读完后自动删除")
	if saved := loadConfig(filepath.Dir(h.a.cfg.path)); h.a.cfg.OfflineExpireDays != 7 || saved.OfflineExpireDays != 7 {
		t.Errorf("自动删除没存进配置：内存 %d，文件 %d", h.a.cfg.OfflineExpireDays, saved.OfflineExpireDays)
	}
	if h.tt.Frame(); !h.tt.HasText("读完几天后删") {
		t.Errorf("打开后该出天数那一行：%q", h.tt.Texts())
	}
}

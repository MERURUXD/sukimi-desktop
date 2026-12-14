package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func TestParseDeepLink(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want deepLink
		ok   bool
	}{
		{"sukimi://home", deepLink{kind: deepHome, back: sectionHome}, true},
		{"sukimi://connect", deepLink{kind: deepHome, back: sectionHome}, true},
		{"sukimi://home/month?day=2026-12-03&acct=ab", deepLink{kind: deepHome, back: sectionHome, acct: "ab"}, true},
		{"sukimi://library", deepLink{kind: deepLibrary, back: sectionHome}, true},
		{"sukimi://updates", deepLink{kind: deepUpdates, back: sectionHome}, true},
		{"sukimi://manga?id=7&acct=ab", deepLink{kind: deepWork, manga: 7, back: sectionHome, acct: "ab"}, true},
		{"sukimi://manga?id=7&sheet=bangumi&acct=ab", deepLink{kind: deepWork, manga: 7, back: sectionHome, acct: "ab", sheet: sheetBangumi}, true},
		{"sukimi://manga?id=7&sheet=bangumi-match", deepLink{kind: deepWork, manga: 7, back: sectionHome, sheet: sheetBangumiMatch}, true},
		{"sukimi://manga?id=7&sheet=other", deepLink{kind: deepWork, manga: 7, back: sectionHome}, true},
		{"sukimi://read?manga=7&chapter=7002&acct=ab", deepLink{kind: deepRead, manga: 7, chapter: 7002, back: sectionHome, acct: "ab"}, true},
		{"sukimi://read?manga=7&chapter=7002&back=updates", deepLink{kind: deepRead, manga: 7, chapter: 7002, back: sectionUpdate}, true},
		// back 只认更新页，其余回首页
		{"sukimi://read?manga=7&chapter=7002&back=settings", deepLink{kind: deepRead, manga: 7, chapter: 7002, back: sectionHome}, true},
		{"sukimi://read?manga=7", deepLink{}, false},
		{"sukimi://manga?id=-1", deepLink{}, false},
		{"sukimi://manga?id=x", deepLink{}, false},
		{"sukimi://downloads", deepLink{kind: deepDownloads, back: sectionHome}, true},
		{"sukimi://settings", deepLink{kind: deepSettings, back: sectionHome}, true},
		{"sukimi://history", deepLink{}, false},
		{"https://home", deepLink{}, false},
		{"::", deepLink{}, false},
	} {
		got, ok := parseDeepLink(c.raw)
		if ok != c.ok || got != c.want {
			t.Errorf("%s：得到 %+v %v，应为 %+v %v", c.raw, got, ok, c.want, c.ok)
		}
	}
}

func TestDeepLinkBeforeConnectWaitsForMain(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.openURL("sukimi://updates")
	if h.a.screen == screenMain {
		t.Fatal("还没连上就进了主界面")
	}
	h.connect()
	h.until("连上后到更新页", func() bool { return h.a.screen == screenMain && h.a.section == sectionUpdate })
}

func TestDeepLinkReadsChapterAndBacksOut(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.a.goTo(sectionLib)
	h.a.openURL(fmt.Sprintf("sukimi://read?manga=1&chapter=%d&acct=%s", apitest.ChapterID(1, 2), linkAccount(h.a.account)))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 2 话") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("返回回首页", func() bool { return h.a.screen == screenMain && h.a.section == sectionHome })

	h.a.openURL(fmt.Sprintf("sukimi://read?manga=1&chapter=%d&acct=%s&back=updates", apitest.ChapterID(1, 1), linkAccount(h.a.account)))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 1 话") })
	// 阅读中再点小组件：离开这一话，换成链接指的那一页
	h.a.openURL("sukimi://library")
	h.until("书库", func() bool { return h.a.screen == screenMain && h.a.section == sectionLib })
}

func TestDeepLinkFromAnotherServerOpensNothing(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.a.goTo(sectionLib)
	h.a.openURL(fmt.Sprintf("sukimi://read?manga=1&chapter=%d&acct=0000000000000000", apitest.ChapterID(1, 2)))
	h.until("提示来自另一个服务器", func() bool { return h.tt.HasText(zh.LinkOtherServer()) })
	h.tt.Advance(time.Second)
	if h.a.screen != screenMain || h.a.section != sectionHome || h.a.shownDetail() != nil {
		t.Errorf("应停在首页：screen=%v section=%s detail=%v", h.a.screen, h.a.section, h.a.shownDetail() != nil)
	}
}

func TestDeepLinkToMissingChapterOpensDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.a.openURL(fmt.Sprintf("sukimi://read?manga=1&chapter=%d&acct=%s", apitest.ChapterID(1, 99), linkAccount(h.a.account)))
	h.until("落到详情页", func() bool { d := h.a.shownDetail(); return d != nil && d.m.id == 1 && h.a.section == sectionHome })
	if h.a.screen != screenMain {
		t.Errorf("不该进阅读器：screen=%v", h.a.screen)
	}

	h.a.openURL("sukimi://manga?id=2&acct=" + linkAccount(h.a.account))
	h.until("详情页", func() bool { d := h.a.shownDetail(); return d != nil && d.m.id == 2 })
}

func TestNewerLinkCancelsPendingRead(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	read := func(m, k int) string {
		return fmt.Sprintf("sukimi://read?manga=%d&chapter=%d&acct=%s", m, apitest.ChapterID(m, k), linkAccount(h.a.account))
	}
	// 同一帧里连点两下：前一条还在取章节列表
	act(func() {
		h.a.openURL(read(1, 2))
		h.a.openURL("sukimi://library")
	})()
	h.tt.Advance(time.Second)
	h.until("停在书库", func() bool { return h.a.screen == screenMain && h.a.section == sectionLib })
	h.tt.Advance(time.Second)
	if h.a.screen != screenMain || h.a.shownDetail() != nil {
		t.Fatalf("作废的链接不该再开阅读器或详情：screen=%v detail=%v", h.a.screen, h.a.shownDetail() != nil)
	}

	act(func() {
		h.a.openURL(read(1, 2))
		h.a.openURL(read(2, 1))
	})()
	h.until("开后一条", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 2 · 第 1 话") })
	h.tt.Advance(time.Second)
	if h.a.screen != screenReader || !h.tt.HasText("虚构作品 2 · 第 1 话") {
		t.Fatalf("前一条作废后不该落到它的详情页：screen=%v", h.a.screen)
	}
}

func TestLinkInOfflineReaderWaitsForReconnect(t *testing.T) {
	heavyTest(t)
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	link := fmt.Sprintf("sukimi://read?manga=2&chapter=%d&acct=%s", id, linkAccount(h.a.account))

	h.down.Store(true)
	act(func() { h.a.connect() })()
	h.until("离线书架", func() bool { return h.a.screen == screenOffline })
	h.click("虚构作品 2")
	h.click(zh.OfflineChapterUnread("第 3 话"))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 4") })
	act(func() { h.a.openURL(link) })()
	h.tt.Advance(time.Second)
	if h.a.screen != screenReader || h.a.pendingLink == nil {
		t.Fatalf("离线阅读时链接应留到连上后：screen=%v pending=%v", h.a.screen, h.a.pendingLink != nil)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Key(0, ui.KeyEscape)
	h.until("书架", func() bool { return h.tt.HasText(zh.OfflineReconnect()) })
	h.down.Store(false)
	h.click(zh.OfflineReconnect())
	h.until("连上后开链接那一话", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 2 · 第 3 话") })
}

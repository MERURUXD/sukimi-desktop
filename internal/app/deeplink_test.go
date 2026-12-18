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
		// The back parameter recognizes only Updates; all other values return to Home.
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
			t.Errorf("%s: got %+v %v, want %+v %v", c.raw, got, ok, c.want, c.ok)
		}
	}
}

func TestDeepLinkBeforeConnectWaitsForMain(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.openURL("sukimi://updates")
	if h.a.screen == screenMain {
		t.Fatal("The main screen opened before connecting")
	}
	h.connect()
	h.until("Updates page after connecting", func() bool { return h.a.screen == screenMain && h.a.section == sectionUpdate })
}

func TestDeepLinkReadsChapterAndBacksOut(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.a.goTo(sectionLib)
	h.a.openURL(fmt.Sprintf("sukimi://read?manga=1&chapter=%d&acct=%s", apitest.ChapterID(1, 2), linkAccount(h.a.account)))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 2 话") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to Home", func() bool { return h.a.screen == screenMain && h.a.section == sectionHome })

	h.a.openURL(fmt.Sprintf("sukimi://read?manga=1&chapter=%d&acct=%s&back=updates", apitest.ChapterID(1, 1), linkAccount(h.a.account)))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 1 话") })
	// Opening another widget link while reading leaves the chapter and goes to the linked page.
	h.a.openURL("sukimi://library")
	h.until("library", func() bool { return h.a.screen == screenMain && h.a.section == sectionLib })
}

func TestDeepLinkFromAnotherServerOpensNothing(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.a.goTo(sectionLib)
	h.a.openURL(fmt.Sprintf("sukimi://read?manga=1&chapter=%d&acct=0000000000000000", apitest.ChapterID(1, 2)))
	h.until("notice that the link belongs to another server", func() bool { return h.tt.HasText(zh.LinkOtherServer()) })
	h.tt.Advance(time.Second)
	if h.a.screen != screenMain || h.a.section != sectionHome || h.a.shownDetail() != nil {
		t.Errorf("Expected to remain on Home: screen=%v section=%s detail=%v", h.a.screen, h.a.section, h.a.shownDetail() != nil)
	}
}

func TestDeepLinkToMissingChapterOpensDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.a.openURL(fmt.Sprintf("sukimi://read?manga=1&chapter=%d&acct=%s", apitest.ChapterID(1, 99), linkAccount(h.a.account)))
	h.until("open the detail page", func() bool { d := h.a.shownDetail(); return d != nil && d.m.id == 1 && h.a.section == sectionHome })
	if h.a.screen != screenMain {
		t.Errorf("The reader should not open: screen=%v", h.a.screen)
	}

	h.a.openURL("sukimi://manga?id=2&acct=" + linkAccount(h.a.account))
	h.until("detail page", func() bool { d := h.a.shownDetail(); return d != nil && d.m.id == 2 })
}

func TestNewerLinkCancelsPendingRead(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	read := func(m, k int) string {
		return fmt.Sprintf("sukimi://read?manga=%d&chapter=%d&acct=%s", m, apitest.ChapterID(m, k), linkAccount(h.a.account))
	}
	// Open two links in the same frame while the first chapter list is still loading.
	act(func() {
		h.a.openURL(read(1, 2))
		h.a.openURL("sukimi://library")
	})()
	h.tt.Advance(time.Second)
	h.until("library remains open", func() bool { return h.a.screen == screenMain && h.a.section == sectionLib })
	h.tt.Advance(time.Second)
	if h.a.screen != screenMain || h.a.shownDetail() != nil {
		t.Fatalf("A superseded link should not open the reader or details: screen=%v detail=%v", h.a.screen, h.a.shownDetail() != nil)
	}

	act(func() {
		h.a.openURL(read(1, 2))
		h.a.openURL(read(2, 1))
	})()
	h.until("open the following item", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 2 · 第 1 话") })
	h.tt.Advance(time.Second)
	if h.a.screen != screenReader || !h.tt.HasText("虚构作品 2 · 第 1 话") {
		t.Fatalf("The earlier link should not open its details after being superseded: screen=%v", h.a.screen)
	}
}

func TestLinkInOfflineReaderWaitsForReconnect(t *testing.T) {
	heavyTest(t)
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	link := fmt.Sprintf("sukimi://read?manga=2&chapter=%d&acct=%s", id, linkAccount(h.a.account))

	h.down.Store(true)
	act(func() { h.a.connect() })()
	h.until("offline shelf", func() bool { return h.a.screen == screenOffline })
	h.click("虚构作品 2")
	h.click(zh.OfflineChapterUnread("第 3 话"))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 4") })
	act(func() { h.a.openURL(link) })()
	h.tt.Advance(time.Second)
	if h.a.screen != screenReader || h.a.pendingLink == nil {
		t.Fatalf("A link received while reading offline should wait for reconnection: screen=%v pending=%v", h.a.screen, h.a.pendingLink != nil)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Key(0, ui.KeyEscape)
	h.until("shelf", func() bool { return h.tt.HasText(zh.OfflineReconnect()) })
	h.down.Store(false)
	h.click(zh.OfflineReconnect())
	h.until("linked chapter open after reconnection", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 2 · 第 3 话") })
}

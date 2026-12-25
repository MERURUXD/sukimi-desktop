package app

import (
	"bytes"
	"image"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type sentNotice struct{ id, title, body string }

// The first n%3 chapters of fixture title n are already read.
func noticeHarness(t *testing.T, mangas int) (*harness, *[]sentNotice) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = mangas, 5
	h.fake.Now = testerNow(h.tt)
	sent := &[]sentNotice{}
	h.a.shell.notify = func(id, title, body string, _ []byte) { *sent = append(*sent, sentNotice{id, title, body}) }
	h.connect()
	h.until("baseline", func() bool { return h.a.cfg.NoticeSince > 0 && len(h.a.mangas) == mangas })
	return h, sent
}

func TestChapterNoticeFirstConnectOnlyRecordsBaseline(t *testing.T) {
	h, sent := noticeHarness(t, 3)
	if len(*sent) != 0 {
		t.Errorf("First connection sent notifications for existing updates: %v", *sent)
	}
	if got := loadConfig(filepath.Dir(h.a.cfg.path)).NoticeSince; got != h.a.cfg.NoticeSince {
		t.Errorf("The baseline was not persisted: on disk %d, in memory %d", got, h.a.cfg.NoticeSince)
	}
}

func TestChapterNoticeCatchesUpOnStart(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Now = testerNow(h.tt)
	var sent []string
	h.a.shell.notify = func(id, _, _ string, _ []byte) { sent = append(sent, id) }
	h.a.cfg.Server, h.a.cfg.NoticeSince = h.url, 1
	h.connect()
	h.until("reminder", func() bool { return len(sent) > 0 })
	want := []string{noticeChapters + "-3", noticeChapters + "-2", noticeChapters + "-1"}
	slices.Sort(sent)
	slices.Sort(want)
	if !slices.Equal(sent, want) {
		t.Errorf("Notifications = %v, want %v", sent, want)
	}
}

func TestChapterNoticeWaitsForRoundEnd(t *testing.T) {
	a := newApp(loadConfig(t.TempDir()), &backend.MemoryTokens{}, func(func()) {})
	var sent []string
	a.shell.notify = func(id, _, _ string, _ []byte) { sent = append(sent, id) }
	a.cfg.NoticeSince = 100
	rows := []update{{id: 1, manga: 7, name: "第 2 话", title: "作品 7", fetched: 200}}
	a.job = &updateJob{running: true, total: 3}
	a.noticeFeed(rows, 200)
	if len(sent) != 0 || a.cfg.NoticeSince != 100 {
		t.Fatalf("Unexpected state mid-check: notifications %v, baseline %d", sent, a.cfg.NoticeSince)
	}
	a.job = &updateJob{total: 3, done: 3}
	a.noticeFeed(rows, 200)
	if len(sent) != 1 || a.cfg.NoticeSince != 200 {
		t.Errorf("Unexpected state after the check: notifications %v, baseline %d", sent, a.cfg.NoticeSince)
	}
}

func TestChapterNoticeAfterCheckRound(t *testing.T) {
	heavyTest(t)
	h, sent := noticeHarness(t, 3)
	release := h.fake.Hold("UpdateStatus")
	defer release()
	base := h.a.cfg.NoticeSince
	h.fake.NewChapter(apitest.ChapterID(3, 1))
	h.click(zh.NavUpdates())
	h.click(zh.UpdatesCheck())
	h.until("check started", func() bool { return h.a.job != nil && h.a.job.running })
	u := h.a.updates
	feeds := h.fake.Requests("UpdatesFeed")
	// Block per-title update progress to establish a deterministic in-progress state, independent of CheckTime or wall-clock timing.
	// Do not skip by a time window here; the no-notice-while-checking guarantee must hold on slow and fast machines.
	h.a.loadUpdates(u, false, updatesPage)
	h.until("refetch while checking", func() bool { return h.fake.Requests("UpdatesFeed") > feeds && !u.loading })
	if !h.a.job.running {
		t.Fatalf("The check ended before the in-progress state could be tested: refetch was too slow or UpdateStatus was not held")
	}
	if len(*sent) != 0 || h.a.cfg.NoticeSince != base {
		t.Fatalf("The check notified or advanced its baseline before finishing: %v, baseline %d -> %d", *sent, base, h.a.cfg.NoticeSince)
	}
	release()
	h.until("reminder", func() bool { return len(*sent) > 0 })
	want := []sentNotice{{noticeChapters + "-3", "虚构作品 3", "新章节：第 1 话"}}
	if !slices.Equal(*sent, want) {
		t.Errorf("Notifications = %v, want %v", *sent, want)
	}
	h.a.loadUpdates(u, false, updatesPage)
	h.until("repeat fetch", func() bool { return !u.loading })
	if len(*sent) != 1 {
		t.Errorf("Another notification was sent for the same chapter: %v", *sent)
	}
}

func TestChapterNoticeCatchesUpAfterReconnect(t *testing.T) {
	h, sent := noticeHarness(t, 4)
	libs := h.fake.Requests("Library")
	feeds := h.fake.Requests("UpdatesFeed")
	status := h.fake.Requests("LastUpdate")
	h.until("check time", func() bool { return h.a.updates.lastCheck > 0 })
	h.a.catchUp()
	h.until("check completed", func() bool { return h.fake.Requests("LastUpdate") > status })
	time.Sleep(50 * time.Millisecond)
	h.drain("view", func() bool { return true })
	if h.fake.Requests("UpdatesFeed") != feeds {
		t.Error("The update list was refetched even though the check timestamp did not change")
	}

	// Expect two chapters from title 3 and one from title 1. Chapter 1 of title 2 was read elsewhere and must not trigger a notice.
	for _, id := range []int{apitest.ChapterID(1, 2), apitest.ChapterID(2, 1), apitest.ChapterID(3, 1), apitest.ChapterID(3, 2)} {
		h.fake.NewChapter(id)
	}
	h.a.catchUp()
	h.until("reminder", func() bool { return len(*sent) > 0 })
	want := []sentNotice{
		{noticeChapters + "-3", "虚构作品 3", "新章节：第 2 话 等 2 话"},
		{noticeChapters + "-1", "虚构作品 1", "新章节：第 2 话"},
	}
	if !slices.Equal(*sent, want) {
		t.Errorf("Notifications = %v, want %v", *sent, want)
	}
	h.until("library refetched too", func() bool { return h.fake.Requests("Library") > libs })
}

func TestChapterNoticeQuietWhenFocusedOrOff(t *testing.T) {
	h, sent := noticeHarness(t, 3)
	focused := true
	h.a.shell.focused = func() bool { return focused }
	base := h.a.cfg.NoticeSince
	h.fake.NewChapter(apitest.ChapterID(3, 1))
	h.a.catchUp()
	h.until("baseline advanced", func() bool { return h.a.cfg.NoticeSince > base })
	if len(*sent) != 0 {
		t.Errorf("A notification was sent while the window was focused: %v", *sent)
	}

	focused = false
	h.click(zh.NavSettings())
	h.clickSettingControl(zh.SettingsNewChapterNotice())
	if h.a.cfg.chapterNotice() || loadConfig(filepath.Dir(h.a.cfg.path)).chapterNotice() {
		t.Fatal("The toggle did not turn off or its setting did not persist")
	}
	base = h.a.cfg.NoticeSince
	h.fake.NewChapter(apitest.ChapterID(3, 2))
	h.a.catchUp()
	h.until("baseline advanced", func() bool { return h.a.cfg.NoticeSince > base })
	h.clickSettingControl(zh.SettingsNewChapterNotice())
	if !h.a.cfg.chapterNotice() {
		t.Fatal("The toggle did not turn on")
	}
	h.a.loadUpdates(h.a.updates, false, updatesPage)
	h.until("refetch", func() bool { return !h.a.updates.loading })
	if len(*sent) != 0 {
		t.Errorf("Chapters released while notifications were off were announced after re-enabling them: %v", *sent)
	}
	h.fake.NewChapter(apitest.ChapterID(3, 3))
	h.a.catchUp()
	h.until("reminder", func() bool { return len(*sent) == 1 })
}

// A check that finishes while the first list and check time are loading must not count as shown unless the list includes its chapters.
func TestChapterNoticeCheckTimeNeverOutrunsList(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Now = testerNow(h.tt)
	release := h.fake.Hold("LastUpdate")
	defer release()
	h.connect()
	h.until("check time requested", func() bool {
		waiting, _ := h.fake.Held("LastUpdate")
		return waiting == 1 && len(h.a.mangas) == 3
	})
	// Give a list requested alongside the check time the chance to arrive without the new chapter.
	for range 25 {
		time.Sleep(2 * time.Millisecond)
		h.drain("view", func() bool { return true })
	}
	h.fake.NewChapter(apitest.ChapterID(3, 1))
	release()
	h.until("check time", func() bool { return h.a.updates.lastCheck > 0 })
	h.a.catchUp()
	h.until("new chapter listed", func() bool {
		return slices.ContainsFunc(h.a.updates.rows, func(r update) bool { return r.id == apitest.ChapterID(3, 1) })
	})
}

func TestChapterNoticeBaselineResetsOnNewServer(t *testing.T) {
	h, sent := noticeHarness(t, 3)
	old := h.a.cfg.NoticeSince
	other := apitest.New("NONE")
	other.Mangas, other.Chapters = 3, 5
	// Set B's timestamp after A's baseline deliberately.
	other.Now = testerNow(h.tt).AddDate(0, 0, 3)
	srv := httptest.NewServer(other)
	defer srv.Close()
	h.a.server = srv.URL
	h.a.connect()
	h.until("baseline for B", func() bool { return h.a.cfg.Server == srv.URL && h.a.cfg.NoticeSince > old })
	if len(*sent) != 0 {
		t.Errorf("Switching servers announced existing updates on server B: %v", *sent)
	}
}

func TestChapterNotices(t *testing.T) {
	a := new(app)
	row := func(manga, k int, fetched int64, read bool) update {
		return update{id: manga*1000 + k, manga: manga, name: "第 " + itoa(k) + " 话", title: "作品 " + itoa(manga), fetched: fetched, read: read}
	}
	rows := []update{row(1, 3, 130, false), row(2, 9, 130, false), row(1, 2, 120, false), row(3, 1, 110, true), row(4, 1, 105, false), row(5, 7, 100, false), row(6, 1, 90, false)}
	type displayedNotice struct{ id, title, body string }
	render := func(notices []chapterNotice, tag string) []displayedNotice {
		var out []displayedNotice
		for _, n := range notices {
			title, body := n.text(locales.In(tag))
			out = append(out, displayedNotice{n.id, title, body})
		}
		return out
	}
	notices := a.chapterNotices(rows, 100)
	got := render(notices, "zh-Hans")
	want := []displayedNotice{
		{noticeChapters + "-1", "作品 1", "新章节：第 3 话 等 2 话"},
		{noticeChapters + "-2", "作品 2", "新章节：第 9 话"},
		{noticeChapters + "-4", "作品 4", "新章节：第 1 话"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Three titles: got %v, want %v", got, want)
	}
	if english := render(notices, "en"); len(english) != 3 ||
		english[0].body != "New chapters: 第 3 话 and 1 other chapter" || english[1].body != "New chapter: 第 9 话" {
		t.Errorf("Unexpected English notification: %v", english)
	}
	got = render(a.chapterNotices(append([]update{row(7, 1, 140, false)}, rows...), 100), "zh-Hans")
	want = []displayedNotice{{noticeChapters, "4 部漫画有新章节", "作品 7、作品 1、作品 2 等"}}
	if !slices.Equal(got, want) {
		t.Errorf("Four titles: got %v, want %v", got, want)
	}
	if got := a.chapterNotices(rows, 130); got != nil {
		t.Errorf("A notification was sent despite nothing being newer than the baseline: %v", got)
	}
}

func TestChapterNoticeFromEmptyLibrary(t *testing.T) {
	a := newApp(loadConfig(t.TempDir()), &backend.MemoryTokens{}, func(func()) {})
	var sent []string
	a.shell.notify = func(id, _, _ string, _ []byte) { sent = append(sent, id) }
	a.noticeFeed(nil, 0)
	if a.cfg.NoticeSince == 0 || len(sent) != 0 {
		t.Fatalf("The empty list did not record the baseline: %d, notifications %v", a.cfg.NoticeSince, sent)
	}
	// Chapters fetched when joining the library are excluded from the updates feed and only advance the baseline.
	a.noticeFeed(nil, 500)
	if a.cfg.NoticeSince != 500 || len(sent) != 0 {
		t.Fatalf("Unexpected state for a title just added to the library: baseline %d, notifications %v", a.cfg.NoticeSince, sent)
	}
	a.noticeFeed([]update{{id: 1, manga: 7, name: "第 2 话", title: "作品 7", fetched: 600}}, 600)
	if !slices.Equal(sent, []string{noticeChapters + "-7"}) {
		t.Errorf("The first batch of new chapters did not trigger a notification: %v", sent)
	}
}

func TestNoticeClickOpensUpdates(t *testing.T) {
	h, _ := noticeHarness(t, 3)
	h.click(zh.NavSettings())
	h.until("Settings page", func() bool { return h.a.section == sectionSettings })
	h.a.noticeClicked(noticeExpired)
	if h.a.section != sectionSettings {
		t.Error("A different notification also opened the Updates page")
	}
	act(func() { h.a.noticeClicked(noticeChapters + "-3") })()
	h.until("Updates page", func() bool { return h.a.section == sectionUpdate && h.tt.HasText(zh.UpdatesCheck()) })
}

// Click a notification on cold start. The notification arrives before the UI, but opening Updates still works after connection.
func TestNoticeClickBeforeConnectWaitsForMain(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	act(func() { h.a.noticeClicked(noticeChapters + "-3") })()
	if h.a.screen == screenMain || h.a.pendingLink == nil {
		t.Fatalf("Not connected yet: screen=%v pending=%v", h.a.screen, h.a.pendingLink != nil)
	}
	h.connect()
	h.until("Updates page after connecting", func() bool { return h.a.screen == screenMain && h.a.section == sectionUpdate })
}

func TestChapterNoticeCarriesCoverExceptNSFW(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Now = testerNow(h.tt)
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(2)), "1")
	images := map[string][]byte{}
	var order []string
	h.a.shell.notify = func(id, _, _ string, image []byte) {
		images[id] = image
		order = append(order, id)
	}
	h.a.cfg.Server, h.a.cfg.NoticeSince = h.url, 1
	h.connect()
	h.until("reminder", func() bool { return len(order) == 3 })
	for _, k := range []int{1, 3} {
		id := noticeChapters + "-" + itoa(k)
		img, _, err := image.Decode(bytes.NewReader(images[id]))
		if err != nil {
			t.Fatalf("%s did not include a decodable cover: %v", id, err)
		}
		if b := img.Bounds(); max(b.Dx(), b.Dy()) > noticeImageMax {
			t.Errorf("%s cover was not resized: %v", id, b)
		}
	}
	if images[noticeChapters+"-2"] != nil {
		t.Error("A notification for an NSFW title included its cover")
	}
	h.a.cfg.setNSFWBlur(false)
	h.a.sendNotices([]chapterNotice{{id: "x", manga: 2}})
	h.until("Notification sent with blur disabled", func() bool { return len(order) == 4 })
	if images["x"] == nil {
		t.Error("A notification for an NSFW title should include its cover when blur is off")
	}
}

func TestChapterNoticeSentWhenLibraryFails(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Now = testerNow(h.tt)
	h.fake.FailDownload("Library", 1)
	var sent []string
	h.a.shell.notify = func(id, _, _ string, _ []byte) { sent = append(sent, id) }
	h.a.cfg.Server, h.a.cfg.NoticeSince = h.url, 1
	h.connect()
	h.until("Notification sent despite library load failure", func() bool { return len(sent) == 3 })
}

func TestChapterNoticeDroppedWhenUserReturnsBeforeSend(t *testing.T) {
	h, sent := noticeHarness(t, 3)
	h.until("mark", func() bool { return h.a.marksReady(marks.NSFW) })
	focused := false
	h.a.shell.focused = func() bool { return focused }
	// Title 1 has a cover. The notice fetches it in the background, and the user returns to the foreground mid-fetch.
	h.a.sendNotices([]chapterNotice{{id: "x", title: "作品 1", manga: 1}})
	focused = true
	h.runFor(60 * time.Millisecond)
	if len(*sent) != 0 {
		t.Fatalf("A notification was sent after the user refocused the window: %v", *sent)
	}
	focused = false
	h.a.sendNotices([]chapterNotice{{id: "y", title: "作品 1", manga: 1}})
	h.until("Notification still sent with the window unfocused", func() bool { return len(*sent) == 1 })
}

func TestChapterNoticeFavoritesOnly(t *testing.T) {
	heavyTest(t)
	for _, c := range []struct {
		name      string
		mangas    int
		favorites []int
		want      []sentNotice
	}{
		{"只发特别关心的", 3, []int{3}, []sentNotice{{noticeChapters + "-3", "虚构作品 3", "新章节：第 5 话 等 4 话"}}},
		// Five titles have new chapters, but the summary counts only the four favorites. Do not assert which ones are named since fetch order can vary.
		{"汇总只算特别关心", 5, []int{1, 2, 3, 4}, []sentNotice{{noticeChapters, "4 部漫画有新章节", ""}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Mangas, h.fake.Chapters = c.mangas, 5
			h.fake.Now = testerNow(h.tt)
			for _, id := range c.favorites {
				h.fake.SetGlobalMeta(favoriteKey(id), "1800000000")
			}
			var sent []sentNotice
			h.a.shell.notify = func(id, title, body string, _ []byte) { sent = append(sent, sentNotice{id, title, body}) }
			h.a.cfg.Server, h.a.cfg.NoticeSince, h.a.cfg.NoticeFavorites = h.url, 1, true
			// Wait for favorite marks if they have not loaded when updates arrive; do not treat the missing data as no favorites and suppress the notices.
			h.connect()
			h.until("reminder", func() bool { return len(sent) > 0 })
			h.until("updated reading progress", func() bool { return h.a.marksReady(marks.Favorite) && !h.a.busy })
			h.runFor(60 * time.Millisecond)
			if c.want[0].body == "" {
				for i := range sent {
					sent[i].body = ""
				}
			}
			if !slices.Equal(sent, c.want) {
				t.Errorf("Notifications = %v, want %v", sent, c.want)
			}
		})
	}
}

func TestChapterNoticeFavoritesOnlyWithoutAccount(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Now = testerNow(h.tt)
	h.fake.NoUser = true
	h.fake.SetGlobalMeta(favoriteKey(1), "1800000000")
	var sent []string
	h.a.shell.notify = func(id, _, _ string, _ []byte) { sent = append(sent, id) }
	h.a.cfg.Server, h.a.cfg.NoticeSince, h.a.cfg.NoticeFavorites = h.url, 1, true
	h.connect()
	h.until("marks remain unavailable", func() bool {
		return h.a.cfg.NoticeSince > 1 && h.a.marks.noUser && !h.a.busy && len(h.a.heldFeeds) == 0
	})
	h.runFor(60 * time.Millisecond)
	if len(sent) != 0 {
		t.Errorf("A favorites-only notification was sent without an account to identify favorites: %v", sent)
	}
}

func TestChapterNoticeFavoritesSetting(t *testing.T) {
	h, _ := noticeHarness(t, 3)
	h.click(zh.NavSettings())
	h.clickSettingControl(zh.SettingsNoticeFavorites())
	if !h.a.cfg.NoticeFavorites || !loadConfig(filepath.Dir(h.a.cfg.path)).NoticeFavorites {
		t.Fatal("Favorites-only notifications did not turn on or persist")
	}
	h.clickSettingControl(zh.SettingsNewChapterNotice())
	h.clickSettingControl(zh.SettingsNoticeFavorites())
	if !h.a.cfg.NoticeFavorites {
		t.Error("Favorites-only setting could still be changed with new-chapter notifications off")
	}
	h.clickSettingControl(zh.SettingsNewChapterNotice())
	h.clickSettingControl(zh.SettingsNoticeFavorites())
	if h.a.cfg.NoticeFavorites || loadConfig(filepath.Dir(h.a.cfg.path)).NoticeFavorites {
		t.Error("Favorites-only notifications did not turn off or persist")
	}
}

package main

import (
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

type sentNotice struct{ id, title, body string }

// noticeHarness 连上 mangas 部、每部 5 话的假书库，等提醒的基线记下。发出的通知记在返回的切片里。
// 假书库里第 n 部的前 n%3 话读过。
func noticeHarness(t *testing.T, mangas int) (*harness, *[]sentNotice) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = mangas, 5
	h.fake.Now = h.tt.Now()
	sent := &[]sentNotice{}
	h.a.shell.notify = func(id, title, body string) { *sent = append(*sent, sentNotice{id, title, body}) }
	h.connect()
	h.until("基线", func() bool { return h.a.cfg.NoticeSince > 0 && len(h.a.mangas) == mangas })
	return h, sent
}

func TestChapterNoticeFirstConnectOnlyRecordsBaseline(t *testing.T) {
	h, sent := noticeHarness(t, 3)
	if len(*sent) != 0 {
		t.Errorf("头一次连上就把已有的更新提醒了一遍：%v", *sent)
	}
	if got := loadConfig(filepath.Dir(h.a.cfg.path)).NoticeSince; got != h.a.cfg.NoticeSince {
		t.Errorf("基线没存下来：文件里 %d，内存里 %d", got, h.a.cfg.NoticeSince)
	}
}

// 开机补查：上次关掉之后服务端抓到的章节，连上后第一次取列表就提醒
func TestChapterNoticeCatchesUpOnStart(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Now = h.tt.Now()
	var sent []string
	h.a.shell.notify = func(id, _, _ string) { sent = append(sent, id) }
	// 上次记的基线比假书库里的章节都早
	h.a.cfg.Server, h.a.cfg.NoticeSince = h.url, 1
	h.connect()
	h.until("提醒", func() bool { return len(sent) > 0 })
	want := []string{noticeChapters + "-3", noticeChapters + "-2", noticeChapters + "-1"}
	slices.Sort(sent)
	slices.Sort(want)
	if !slices.Equal(sent, want) {
		t.Errorf("通知 %v，应为 %v", sent, want)
	}
}

// 检查到一半时不提醒、不挪基线，留给这一轮结束
func TestChapterNoticeWaitsForRoundEnd(t *testing.T) {
	a := newApp(loadConfig(t.TempDir()), &api.MemoryTokens{}, func(func()) {})
	var sent []string
	a.shell.notify = func(id, _, _ string) { sent = append(sent, id) }
	a.cfg.NoticeSince = 100
	rows := []update{{id: 1, manga: 7, name: "第 2 话", title: "作品 7", fetched: 200}}
	a.job = &updateJob{running: true, total: 3}
	a.noticeFeed(rows, 200)
	if len(sent) != 0 || a.cfg.NoticeSince != 100 {
		t.Fatalf("检查途中：通知 %v，基线 %d", sent, a.cfg.NoticeSince)
	}
	a.job = &updateJob{total: 3, done: 3}
	a.noticeFeed(rows, 200)
	if len(sent) != 1 || a.cfg.NoticeSince != 200 {
		t.Errorf("结束后：通知 %v，基线 %d", sent, a.cfg.NoticeSince)
	}
}

func TestChapterNoticeAfterCheckRound(t *testing.T) {
	h, sent := noticeHarness(t, 3)
	h.fake.CheckTime = time.Second
	base := h.a.cfg.NoticeSince
	h.fake.NewChapter(apitest.ChapterID(3, 1))
	h.click("更新")
	h.click("检查更新")
	h.until("开始检查", func() bool { return h.a.job != nil && h.a.job.running })
	// 检查到一半时列表重取了：这一轮还没完，不提醒，基线也不动，留给结束时一起算
	u := h.a.updates
	feeds := h.fake.Requests("UpdatesFeed")
	h.a.loadUpdates(u, 0, updatesPage)
	h.until("途中重取", func() bool { return h.fake.Requests("UpdatesFeed") > feeds && !u.loading })
	if !h.a.job.running {
		t.Skip("检查在重取回来前就结束了，途中这一段没测到")
	}
	if len(*sent) != 0 || h.a.cfg.NoticeSince != base {
		t.Fatalf("检查途中就提醒或挪了基线：%v，基线 %d → %d", *sent, base, h.a.cfg.NoticeSince)
	}
	h.until("提醒", func() bool { return len(*sent) > 0 })
	want := []sentNotice{{noticeChapters + "-3", "虚构作品 3", "新章节：第 1 话"}}
	if !slices.Equal(*sent, want) {
		t.Errorf("通知 %v，应为 %v", *sent, want)
	}
	// 同一批不再提醒第二遍
	h.a.loadUpdates(u, 0, updatesPage)
	h.until("再取一次", func() bool { return !u.loading })
	if len(*sent) != 1 {
		t.Errorf("同一话又提醒了：%v", *sent)
	}
}

// 推送断过又连上时补查：服务端自己查完了一轮，客户端没收到结束的推送
func TestChapterNoticeCatchesUpAfterReconnect(t *testing.T) {
	h, sent := noticeHarness(t, 4)
	libs := h.fake.Requests("Library")
	// 没有新的一轮时重连不折腾
	feeds := h.fake.Requests("UpdatesFeed")
	status := h.fake.Requests("LastUpdate")
	h.until("检查时间", func() bool { return h.a.updates.lastCheck > 0 })
	h.a.catchUp()
	h.until("查过了", func() bool { return h.fake.Requests("LastUpdate") > status })
	time.Sleep(50 * time.Millisecond)
	h.until("界面", func() bool { return true })
	if h.fake.Requests("UpdatesFeed") != feeds {
		t.Error("检查时间没变也重取了更新列表")
	}

	// 第 3 部两话、第 1 部一话；第 2 部的第 1 话在别处读过了，不提醒
	for _, id := range []int{apitest.ChapterID(1, 2), apitest.ChapterID(2, 1), apitest.ChapterID(3, 1), apitest.ChapterID(3, 2)} {
		h.fake.NewChapter(id)
	}
	h.a.catchUp()
	h.until("提醒", func() bool { return len(*sent) > 0 })
	want := []sentNotice{
		{noticeChapters + "-3", "虚构作品 3", "新章节：第 2 话 等 2 话"},
		{noticeChapters + "-1", "虚构作品 1", "新章节：第 2 话"},
	}
	if !slices.Equal(*sent, want) {
		t.Errorf("通知 %v，应为 %v", *sent, want)
	}
	h.until("书库也重取", func() bool { return h.fake.Requests("Library") > libs })
}

func TestChapterNoticeQuietWhenFocusedOrOff(t *testing.T) {
	h, sent := noticeHarness(t, 3)
	focused := true
	h.a.shell.focused = func() bool { return focused }
	base := h.a.cfg.NoticeSince
	h.fake.NewChapter(apitest.ChapterID(3, 1))
	h.a.catchUp()
	h.until("基线前进", func() bool { return h.a.cfg.NoticeSince > base })
	if len(*sent) != 0 {
		t.Errorf("人就在窗口前也发了通知：%v", *sent)
	}

	// 在设置里关掉：新章节不提醒，基线照样前进，再打开时不把攒下的倒出来
	focused = false
	h.click("设置")
	h.clickSettingControl("新章节提醒")
	if h.a.cfg.chapterNotice() || loadConfig(filepath.Dir(h.a.cfg.path)).chapterNotice() {
		t.Fatal("开关没关上或没存下")
	}
	base = h.a.cfg.NoticeSince
	h.fake.NewChapter(apitest.ChapterID(3, 2))
	h.a.catchUp()
	h.until("基线前进", func() bool { return h.a.cfg.NoticeSince > base })
	h.clickSettingControl("新章节提醒")
	if !h.a.cfg.chapterNotice() {
		t.Fatal("开关没打开")
	}
	h.a.loadUpdates(h.a.updates, 0, updatesPage)
	h.until("重取", func() bool { return !h.a.updates.loading })
	if len(*sent) != 0 {
		t.Errorf("关着时出的章节在打开后又提醒了：%v", *sent)
	}
	h.fake.NewChapter(apitest.ChapterID(3, 3))
	h.a.catchUp()
	h.until("提醒", func() bool { return len(*sent) == 1 })
}

// 换了服务端，基线是上一台的钟，要重新只记不提醒
func TestChapterNoticeBaselineResetsOnNewServer(t *testing.T) {
	h, sent := noticeHarness(t, 3)
	old := h.a.cfg.NoticeSince
	other := apitest.New("NONE")
	other.Mangas, other.Chapters = 3, 5
	// B 的章节都比 A 的基线新
	other.Now = h.tt.Now().AddDate(0, 0, 3)
	srv := httptest.NewServer(other)
	defer srv.Close()
	h.a.server = srv.URL
	h.a.connect()
	h.until("B 的基线", func() bool { return h.a.cfg.Server == srv.URL && h.a.cfg.NoticeSince > old })
	if len(*sent) != 0 {
		t.Errorf("换服务端后把 B 已有的更新都提醒了：%v", *sent)
	}
}

func TestChapterNotices(t *testing.T) {
	row := func(manga, k int, fetched int64, read bool) update {
		return update{id: manga*1000 + k, manga: manga, name: "第 " + itoa(k) + " 话", title: "作品 " + itoa(manga), fetched: fetched, read: read}
	}
	// 新的在前；100 是基线
	rows := []update{row(1, 3, 130, false), row(2, 9, 130, false), row(1, 2, 120, false), row(3, 1, 110, true), row(4, 1, 105, false), row(5, 7, 100, false), row(6, 1, 90, false)}
	got := chapterNotices(rows, 100)
	want := []chapterNotice{
		{noticeChapters + "-1", "作品 1", "新章节：第 3 话 等 2 话"},
		{noticeChapters + "-2", "作品 2", "新章节：第 9 话"},
		{noticeChapters + "-4", "作品 4", "新章节：第 1 话"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("3 部：%v，应为 %v", got, want)
	}
	// 多一部就合成一条，点了一样进「更新」
	got = chapterNotices(append([]update{row(7, 1, 140, false)}, rows...), 100)
	want = []chapterNotice{{noticeChapters, "4 部漫画有新章节", "作品 7、作品 1、作品 2 等"}}
	if !slices.Equal(got, want) {
		t.Errorf("4 部：%v，应为 %v", got, want)
	}
	if got := chapterNotices(rows, 130); got != nil {
		t.Errorf("没有比基线新的也出了通知：%v", got)
	}
}

// 书库还是空的时候也记基线，之后的第一批新章节才提醒得到；刚入库时一并抓到的不算
func TestChapterNoticeFromEmptyLibrary(t *testing.T) {
	a := newApp(loadConfig(t.TempDir()), &api.MemoryTokens{}, func(func()) {})
	var sent []string
	a.shell.notify = func(id, _, _ string) { sent = append(sent, id) }
	a.noticeFeed(nil, 0)
	if a.cfg.NoticeSince == 0 || len(sent) != 0 {
		t.Fatalf("空列表没记基线：%d，通知 %v", a.cfg.NoticeSince, sent)
	}
	// 入库时抓到的章节被更新列表滤掉了，只把基线带到那一刻
	a.noticeFeed(nil, 500)
	if a.cfg.NoticeSince != 500 || len(sent) != 0 {
		t.Fatalf("刚入库的作品：基线 %d，通知 %v", a.cfg.NoticeSince, sent)
	}
	a.noticeFeed([]update{{id: 1, manga: 7, name: "第 2 话", title: "作品 7", fetched: 600}}, 600)
	if !slices.Equal(sent, []string{noticeChapters + "-7"}) {
		t.Errorf("第一批新章节没提醒：%v", sent)
	}
}

func TestNoticeClickOpensUpdates(t *testing.T) {
	h, _ := noticeHarness(t, 3)
	h.click("设置")
	h.until("设置页", func() bool { return h.a.section == sectionSettings })
	h.a.noticeClicked(noticeExpired)
	if h.a.section != sectionSettings {
		t.Error("别的通知也跳到了更新页")
	}
	h.a.noticeClicked(noticeChapters + "-3")
	h.until("更新页", func() bool { return h.a.section == sectionUpdate && h.tt.HasText("检查更新") })
	// 正在读的时候不打断
	h.a.screen = screenReader
	h.a.section = sectionLib
	h.a.noticeClicked(noticeChapters)
	if h.a.section != sectionLib {
		t.Error("在阅读器里点通知改了栏")
	}
	h.a.screen = screenMain
}

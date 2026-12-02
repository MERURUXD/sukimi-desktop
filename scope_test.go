package main

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

func (h *harness) openStore(owner backend.Account) *offline.Store {
	h.t.Helper()
	st, err := offline.Open(h.a.offlineRoot, owner)
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

// pendingOn 在离线副本 st 里记一条第 chapter 话（属于 manga）的待回传读完进度，返回待回传文件的原样内容。
func (h *harness) pendingOn(st *offline.Store, manga, chapter int) []byte {
	h.t.Helper()
	if err := st.PutManga(offline.Manga{ID: manga, Title: "虚构作品", Chapters: []offline.Chapter{{ID: chapter, Order: 3, Name: "第 3 话"}}}, 1); err != nil {
		h.t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: chapter, Page: 3, Read: true, At: 1_700_000_000}, true); err != nil {
		h.t.Fatal(err)
	}
	return h.pendingFile(st.Owner())
}

func (h *harness) pendingFile(owner backend.Account) []byte {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(offline.Dir(h.a.offlineRoot, owner), "pending.json"))
	if err != nil {
		h.t.Fatal(err)
	}
	return b
}

// onlyOursSent 等 ours 回传到 c 这个账号上，再查 theirs 没有写到服务端、它所在的待回传文件原样没动。
func (h *harness) onlyOursSent(c *client.Client, manga, ours, theirs int, owner backend.Account, before []byte) {
	h.t.Helper()
	h.until("该发的进度回传到服务端", func() bool { return shikiRead(h.t, c, manga, ours) })
	if shikiRead(h.t, c, manga, theirs) {
		h.t.Fatal("别人的待回传进度把服务端上的这一话标成了已读")
	}
	if after := h.pendingFile(owner); string(after) != string(before) {
		h.t.Fatalf("别人的待回传进度被改了：\n前 %s\n后 %s", before, after)
	}
}

// 原先连的 Suwayomi 换成了同一地址上的 Shiki：Suwayomi 留在本机的待回传进度按章节号对的是另一台的书
// （这里故意用 Shiki 上也有的章节号），不能发给 Shiki，也不能被清掉（换回 Suwayomi 时还要发）。
func TestShikiAtTheSameAddressLeavesSuwayomiPendingAlone(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	manga, chapters := shikiChapters(t, admin)
	theirs, ours := chapters[1], chapters[2]
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.a.cfg.Server = h.url
	suwayomi := h.owner()
	before := h.pendingOn(h.openStore(suwayomi), manga, theirs)
	me, err := admin.Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := h.shikiAccount(s, me.ID)
	h.pendingOn(h.openStore(want), manga, ours)

	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.onlyOursSent(admin, manga, ours, theirs, suwayomi, before)
	if st := h.a.offStore(); st == nil || st.Owner() != want {
		t.Fatalf("连着 Shiki 时该用它这个账号自己的离线副本：%+v", st)
	}
	if h.a.cfg.Account == nil || *h.a.cfg.Account != want {
		t.Fatalf("配置里该记下连上的账号，连不上时按它找离线副本：%+v", h.a.cfg.Account)
	}
}

// Shiki 上 A 的登录失效，B 在这台电脑上登录：A 留在本机的待回传进度不能发到 B 的账号上。
func TestNextShikiUserDoesNotGetLastUsersPending(t *testing.T) {
	s := shikitest.Start(t)
	aliceID, bobID := s.AddUser("alice", "alice-pass"), s.AddUser("bob", "bob-pass")
	bob := s.Login("bob", "bob-pass")
	s.Import(s.Login("alice", "alice-pass"), shikiBook())
	s.Import(bob, shikiBook())
	manga, chapters := shikiChapters(t, bob)
	theirs, ours := chapters[1], chapters[2]

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin("alice", "alice-pass")
	alice := h.shikiAccount(s, aliceID)
	st := h.a.offStore()
	if st == nil || st.Owner() != alice {
		t.Fatalf("A 登上后该开 A 的离线副本：%+v", st)
	}
	// 记在界面手里的这份上：登录失效后它还留着，B 登上时不能接着用
	before := h.pendingOn(st, manga, theirs)
	h.pendingOn(h.openStore(h.shikiAccount(s, bobID)), manga, ours)

	if err := s.Admin().DeleteUser(context.Background(), aliceID); err != nil {
		t.Fatal(err)
	}
	h.a.loadLibrary()
	h.until("回到登录页", func() bool { return h.a.screen == screenLogin })
	h.a.username = "" // 上一个人的用户名还留在框里
	h.shikiLogin("bob", "bob-pass")
	h.onlyOursSent(bob, manga, ours, theirs, alice, before)
	if st := h.a.offStore(); st == nil || st.Owner() != h.shikiAccount(s, bobID) {
		t.Fatalf("B 登上后该换成 B 的离线副本：%+v", st)
	}
}

// 升级前的配置只记着地址（那时只有 Suwayomi）：连不上时照样打开这个地址的离线副本。
func TestOldConfigStillOpensTheAddressShelf(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.a.cfg.Account = nil

	h.down.Store(true)
	h.a.connect()
	h.until("离线书架", func() bool { return h.a.screen == screenOffline && h.tt.HasText("虚构作品 2") })
	if st := h.a.offStore(); st.Owner() != h.owner() {
		t.Fatalf("旧配置该打开按地址的离线副本：%+v", st.Owner())
	}
}

// 连着 Shiki 时：账号记进配置文件，重开程序后连不上也按它打开这个账号的离线副本。
func TestShikiShelfFollowsTheSavedAccount(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	manga, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	want := h.a.account
	if got := loadConfig(filepath.Dir(h.a.cfg.path)).lastAccount(); got != want || want.Kind != backend.Shiki {
		t.Fatalf("配置文件里记的账号是 %+v，应是 %+v", got, want)
	}
	// 存一话到本机（Shiki 没装图源插件取不到页图，直接写进离线副本）
	st := h.a.offStore()
	if err := st.PutManga(offline.Manga{ID: manga, Title: "星海", Chapters: []offline.Chapter{{ID: chapters[0], Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(manga, chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add(marginPNG(t, 60, 90, image.Rect(5, 5, 55, 85))); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(1); err != nil {
		t.Fatal(err)
	}

	h.down.Store(true)
	h.a.cfg = loadConfig(filepath.Dir(h.a.cfg.path))
	h.a.connect()
	h.until("离线书架", func() bool { return h.a.screen == screenOffline && h.tt.HasText("星海") })
	if st := h.a.offStore(); st.Owner() != want {
		t.Fatalf("连不上时该打开上次那个账号的离线副本：%+v", st.Owner())
	}
}

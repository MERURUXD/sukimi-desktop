package app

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
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func (h *harness) openStore(owner backend.Account) *offline.Store {
	h.t.Helper()
	st, err := offline.Open(h.a.offlineRoot, owner, h.url)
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
	heavyTest(t)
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
	act(func() { h.a.username = "" })() // 上一个人的用户名还留在框里
	h.shikiLogin("bob", "bob-pass")
	h.onlyOursSent(bob, manga, ours, theirs, alice, before)
	if st := h.a.offStore(); st == nil || st.Owner() != h.shikiAccount(s, bobID) {
		t.Fatalf("B 登上后该换成 B 的离线副本：%+v", st)
	}
}

// 升级前的配置只记着地址、没有账号：查不到是谁，连不上时不开离线书架，连上一次查到账号后才开。
func TestUnresolvedAccountOpensNoShelf(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.a.cfg.Account = &backend.Account{Instance: backend.SuwayomiAt(h.url)}

	h.down.Store(true)
	h.a.connect()
	h.until("连接失败", func() bool { return !h.a.busy })
	if h.a.screen == screenOffline || h.a.offStore() != nil {
		t.Fatal("没查到账号时不该开离线书架")
	}
}

// 升级前 Suwayomi 的离线副本按地址存、不分账号：头一次查到账号时整个归它，待回传的进度照常发给它。
func TestUpgradeClaimsTheAddressCopyForTheFirstAccount(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.Server = h.url
	h.fake.Chapters, h.fake.Pages = 3, 4
	h.a.cfg.Account = &backend.Account{Instance: backend.SuwayomiAt(h.url)}
	legacy := backend.SuwayomiAt(h.url).Unclaimed()
	id := apitest.ChapterID(2, 3)
	h.pendingOn(h.openStore(legacy), 2, id)

	h.connect()
	h.until("认领后回传", func() bool {
		st := h.a.offStore()
		return st != nil && st.Owner() == h.owner() && h.fake.ChapterState(id).Read && len(st.Pending()) == 0
	})
	if _, err := os.Stat(offline.Dir(h.a.offlineRoot, legacy)); !os.IsNotExist(err) {
		t.Fatalf("按地址存的目录该整个归到账号名下：%v", err)
	}
	if got := h.a.cfg.lastAccount(); got != h.owner() {
		t.Fatalf("配置里该记下查到的账号：%+v", got)
	}
}

// 查不到账号时这次不开离线副本，按地址存的也不动，留给之后查到的账号。
func TestAccountLookupFailureLeavesTheAddressCopyAlone(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.Server = h.url
	h.fake.UserError = "服务端出错"
	legacy := backend.SuwayomiAt(h.url).Unclaimed()
	before := h.pendingOn(h.openStore(legacy), 2, apitest.ChapterID(2, 3))

	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 2") })
	h.settle()
	if h.a.offStore() != nil || h.a.account.Resolved() {
		t.Fatalf("查不到账号时不该开离线副本：%+v", h.a.account)
	}
	if after := h.pendingFile(legacy); string(after) != string(before) || h.fake.ChapterState(apitest.ChapterID(2, 3)).Read {
		t.Fatal("查不到账号时按地址存的不该动，也不该回传")
	}
}

// 旧版 Suwayomi 没有账号查询，当作单用户 0：按地址存的接着用，不搬。
func TestLegacySuwayomiKeepsTheAddressCopy(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.Server = h.url
	h.fake.Chapters, h.fake.Pages = 3, 4
	h.fake.UserError = "Cannot query field 'user' on type 'Query'"
	legacy := backend.SuwayomiAt(h.url).Unclaimed()
	id := apitest.ChapterID(2, 3)
	h.pendingOn(h.openStore(legacy), 2, id)

	h.connect()
	h.until("回传", func() bool {
		st := h.a.offStore()
		// 待回传清掉才算写完盘
		return st != nil && st.Owner() == legacy && h.fake.ChapterState(id).Read && len(st.Pending()) == 0
	})
}

// 同一台 Suwayomi 换了个账号：上一个账号留在本机的待回传进度不能发到这个账号上。
func TestNextSuwayomiUserDoesNotGetLastUsersPending(t *testing.T) {
	h, id := offlineHarness(t)
	first := h.a.offStore()
	if first == nil || first.Owner() != h.owner() {
		t.Fatalf("该开账号 %d 的离线副本：%+v", apitest.UserID, first)
	}
	before := h.pendingOn(first, 2, id)

	h.fake.SetUser(apitest.UserID + 1)
	h.down.Store(true) // 先让回传发不出去，换账号后再通
	h.a.connect()
	h.until("连接失败", func() bool { return !h.a.busy })
	h.down.Store(false)
	h.a.connect()
	next := backend.AccountOf(backend.SuwayomiAt(h.url), apitest.UserID+1)
	h.until("换成新账号的离线副本", func() bool {
		st := h.a.offStore()
		return h.a.screen == screenMain && st != nil && st.Owner() == next
	})
	h.settle()
	if h.fake.ChapterState(id).Read {
		t.Fatal("上一个账号的待回传进度发到了这个账号上")
	}
	if after := h.pendingFile(h.owner()); string(after) != string(before) {
		t.Fatalf("上一个账号的待回传进度被改了：\n前 %s\n后 %s", before, after)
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

// 同一地址换成了 Shiki：Suwayomi 留下的离线目录再也打不开，设置里列出来，确认后删掉；Shiki 自己的不动。
func TestSettingsListsAndDeletesCopiesLeftByTheOldBackend(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	manga, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.a.cfg.Server = h.url
	suwayomi := h.owner()
	h.pendingOn(h.openStore(suwayomi), manga, chapters[1])
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.pendingOn(h.a.offStore(), manga, chapters[2])

	h.openSettings(zh.SettingsTabStorage())
	h.click(zh.SettingsOfflineReading())
	title := zh.SettingsOfflineOrphan("Suwayomi")
	h.until("列出 Suwayomi 留下的", func() bool { return h.tt.HasText(title) })
	h.click(zh.SettingsDelete())
	h.until("确认", func() bool { return h.tt.HasText(zh.SettingsOfflineOrphanPrompt()) })
	h.click(zh.SettingsDelete())
	h.until("删掉后不再列出", func() bool { return !h.tt.HasText(title) && !h.a.offlineOrphans.busy })
	if _, err := os.Stat(offline.Dir(h.a.offlineRoot, suwayomi)); !os.IsNotExist(err) {
		t.Fatalf("Suwayomi 留下的目录该删掉：%v", err)
	}
	if st := h.a.offStore(); st == nil || len(st.Pending()) == 0 && !shikiRead(t, admin, manga, chapters[2]) {
		t.Fatal("Shiki 账号自己的离线副本不该被动")
	}
}

// 正数着别的服务端留下的目录时换了会话：数完照样放开，「更改…」不会一直点不了；旧服务端的列表不留着。
func TestOfflineOrphanCountSurvivesSessionReset(t *testing.T) {
	h, _ := offlineHarness(t)
	h.a.offlineOrphans.items = []offline.Orphan{{Owner: h.owner(), Chapters: 1}}
	h.a.loadOfflineOrphans()
	if !h.a.offlineOrphans.busy {
		t.Fatal("测试前提：正在数")
	}
	h.a.resetSession()
	if h.a.offlineOrphans.items != nil {
		t.Fatal("换会话后不该还列着旧服务端地址上的目录")
	}
	h.until("数完放开", func() bool { return !h.a.offlineOrphans.busy })
}

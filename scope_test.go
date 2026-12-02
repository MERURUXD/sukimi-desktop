package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// asShiki 让假服务端自称实例 id 的 Shiki：协议还是 Suwayomi 的，本机数据按 Shiki 的账号分。
func (h *harness) asShiki(id string) backend.Instance {
	inst := backend.Instance{Kind: backend.Shiki, ID: id}
	h.a.probe = func(ctx context.Context, addr string) (backend.ServerInfo, error) {
		info, err := connect.Probe(ctx, addr)
		info.Instance = inst
		return info, err
	}
	h.a.open = func(addr string, info backend.ServerInfo, store backend.TokenStore, onSignedOut func()) backend.Conn {
		info.Instance = backend.SuwayomiAt(addr)
		return connect.Open(addr, info, store, onSignedOut)
	}
	return inst
}

func (h *harness) openStore(owner backend.Account) *offline.Store {
	h.t.Helper()
	st, err := offline.Open(h.a.offlineRoot, owner)
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

// 假服务端上都还没读的两话：theirs 记在别人的离线副本里，ours 记在该发的那份里，它发到了就说明回传跑完了。
var (
	theirs = apitest.ChapterID(2, 3)
	ours   = apitest.ChapterID(1, 3)
)

// pendingOn 在离线副本 st 里记一条第 chapter 话的待回传读完进度，返回待回传文件的原样内容。
func (h *harness) pendingOn(st *offline.Store, chapter int) []byte {
	h.t.Helper()
	manga := chapter / 1000
	if err := st.PutManga(offline.Manga{ID: manga, Title: "虚构作品", Chapters: []offline.Chapter{{ID: chapter, Order: chapter % 1000, Name: "第 3 话"}}}, 1); err != nil {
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

// onlyOursSent 等 ours 回传到服务端，再查 theirs 没有发出去、它所在的待回传文件原样没动。
func (h *harness) onlyOursSent(owner backend.Account, before []byte) {
	h.t.Helper()
	h.until("该发的进度回传到服务端", func() bool { return h.fake.ChapterState(ours).Read })
	for _, w := range h.fake.Writes() {
		if slices.Contains(w.IDs, theirs) {
			h.t.Fatalf("别人的待回传进度写到了服务端：%+v", h.fake.Writes())
		}
	}
	if h.fake.ChapterState(theirs).Read {
		h.t.Fatal("别人的待回传进度把服务端上的这一话标成了已读")
	}
	if after := h.pendingFile(owner); string(after) != string(before) {
		h.t.Fatalf("别人的待回传进度被改了：\n前 %s\n后 %s", before, after)
	}
}

// 原先连的 Suwayomi 换成了同一地址上的 Shiki：Suwayomi 留在本机的待回传进度按章节号对的是另一台的书，
// 不能发给 Shiki，也不能被清掉（换回 Suwayomi 时还要发）。
func TestShikiAtTheSameAddressLeavesSuwayomiPendingAlone(t *testing.T) {
	h := newHarness(t, "NONE", nil, "self")
	h.fake.Chapters = 3
	before := h.pendingOn(h.openStore(h.owner()), theirs)
	inst := h.asShiki("instance-a")
	want := backend.Account{Instance: inst, User: apitest.UserID}
	h.pendingOn(h.openStore(want), ours)

	h.a.connect()
	h.onlyOursSent(h.owner(), before)
	if st := h.a.offStore(); st == nil || st.Owner() != want {
		t.Fatalf("连着 Shiki 时该用它这个账号自己的离线副本：%+v", st)
	}
	if h.a.cfg.Account == nil || *h.a.cfg.Account != want {
		t.Fatalf("配置里该记下连上的账号，连不上时按它找离线副本：%+v", h.a.cfg.Account)
	}
}

// Shiki 上 A 的登录过期，B 在这台电脑上登录：A 留在本机的待回传进度不能发到 B 的账号上。
func TestNextShikiUserDoesNotGetLastUsersPending(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.fake.Chapters = 3
	inst := h.asShiki("instance-a")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	alice := backend.Account{Instance: inst, User: apitest.UserID}
	st := h.a.offStore()
	if st == nil || st.Owner() != alice {
		t.Fatalf("A 登上后该开 A 的离线副本：%+v", st)
	}
	// 记在界面手里的这份上：登录过期后它还留着，B 登上时不能接着用
	before := h.pendingOn(st, theirs)
	bob := backend.Account{Instance: inst, User: apitest.UserID + 1}
	h.pendingOn(h.openStore(bob), ours)

	h.fake.SetUser(apitest.UserID + 1)
	h.fake.RevokeRefresh()
	h.fake.ExpireAll()
	h.a.loadLibrary()
	h.until("回到登录页", func() bool { return h.a.screen == screenLogin })
	h.a.username = "" // 上一个人的用户名还留在框里
	h.login(apitest.Password)
	h.onlyOursSent(alice, before)
	if st := h.a.offStore(); st == nil || st.Owner() != bob {
		t.Fatalf("B 登上后该换成 B 的离线副本：%+v", st)
	}
}

// 查不到当前账号的 Shiki：这次连接不开按账号存的本机数据，不拿哪个账号的顶上。
func TestShikiWithoutAccountKeepsPrivateDataClosed(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.UserError = "账号查询失败（测试）"
	h.asShiki("instance-a")
	snapRoot := t.TempDir()
	h.a.snaps = openSnaps(snapRoot)
	h.connect()
	h.until("书库", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
	h.settle()
	if h.a.offStore() != nil || h.a.account.Resolved() {
		t.Fatalf("查不到账号也开了本机副本：%+v", h.a.account)
	}
	// 排在已存的快照后面读一次，前面的都落盘了
	h.a.snaps.Load("", backend.Account{}, "", new(any))
	var saved []string
	filepath.WalkDir(snapRoot, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			saved = append(saved, path)
		}
		return nil
	})
	if len(saved) != 0 {
		t.Fatalf("查不到账号也存了快照：%v", saved)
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

// 连着 Shiki 时存到本机的：账号记进配置文件，重开程序后连不上也按它打开这个账号的离线副本。
func TestShikiShelfFollowsTheSavedAccount(t *testing.T) {
	var inst backend.Instance
	h, id := offlineHarness(t, func(h *harness) { inst = h.asShiki("instance-a") })
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	want := backend.Account{Instance: inst, User: apitest.UserID}
	if got := loadConfig(filepath.Dir(h.a.cfg.path)).lastAccount(); got != want {
		t.Fatalf("配置文件里记的账号是 %+v，应是 %+v", got, want)
	}

	h.down.Store(true)
	h.a.cfg = loadConfig(filepath.Dir(h.a.cfg.path))
	h.a.connect()
	h.until("离线书架", func() bool { return h.a.screen == screenOffline && h.tt.HasText("虚构作品 2") })
	if st := h.a.offStore(); st.Owner() != want {
		t.Fatalf("连不上时该打开上次那个账号的离线副本：%+v", st.Owner())
	}
}

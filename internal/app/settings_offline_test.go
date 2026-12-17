package app

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo"
)

// 移动本身成功、只是新位置的清单打不开时：位置照样换成新目录，并提示「已移过去、打不开」，
// 不能报成「移动失败」，也不能继续悄悄用已经搬空的旧位置。
func TestOfflineMoveReportsOpenFailure(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	dir := filepath.Join(from, "offline")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "marker"), []byte(from), 0o644); err != nil {
		t.Fatal(err)
	}
	openOffline = func(string, backend.Account, string) (*offline.Store, error) { return nil, offline.ErrNoLocation }
	t.Cleanup(func() { openOffline = offline.Open })

	post := make(chan func(), 1)
	// 连着服务端、本机副本属于这次会话的账号（还没发过请求，假地址不会连）
	a := &app{
		offlineRoot: from,
		cfg:         &config{Server: "https://offline.example", OfflineDir: from},
		conn:        suwayomi.NewSession("https://offline.example", backend.AuthNone, &backend.MemoryTokens{}, nil),
		account:     suwayomiAccount("https://offline.example"),
		off:         &offlineState{},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	if a.off != nil || a.activeOfflineRoot() != "" {
		t.Error("the local copy should be detached during migration; connecting must not reopen it at the old location")
	}
	runPosts(t, post, "离线目录迁移结果", func() bool { return len(a.toasts) > 0 })

	if a.offlineRoot != to || a.cfg.OfflineDir != to || a.offlineMoving {
		t.Errorf("the location should change to the new directory after moving: %q, %q, %v", a.offlineRoot, a.cfg.OfflineDir, a.offlineMoving)
	}
	if len(a.toasts) != 1 || a.toasts[0].Type != toastError {
		t.Fatalf("want one failure notice; got %+v", a.toasts)
	}
	got := a.toasts[0].Title
	if !strings.HasPrefix(got, "离线副本已移到新位置，但无法打开：") || strings.Contains(got, "移动失败") {
		t.Errorf("notice should say the copy could not be opened at the new location: %q", got)
	}
	if a.off != nil {
		t.Error("if the new location cannot be opened, treat it as having no local copy so Save Locally does not use a nil store")
	}

	// 照提示改回原位置、这次打得开：本机副本要接回来，不等重连
	openOffline = offline.Open
	a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) { return []string{from}, nil }
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "改回原位置后接回本机副本", func() bool { return a.off != nil && a.off.store != nil })
}

// 跨卷搬完、配置却没存上时：下次启动还按旧位置找离线副本，旧目录不能删，
// 否则离线副本和没回传的进度在下次启动时都找不到了。
func TestOfflineMoveKeepsOldDirWhenConfigNotSaved(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	cleaned := make(chan struct{}, 1)
	moveOfflineRoot = func(string, string) (func() error, error) {
		return func() error { cleaned <- struct{}{}; return nil }, nil
	}
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRoot })
	// 配置所在的「目录」是个文件：存配置必然失败
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 1)
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), OfflineDir: from},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "离线目录迁移结果", func() bool { return !a.offlineMoving })
	if len(a.toasts) == 0 {
		t.Error("failure to save config should be reported")
	}
	select {
	case <-cleaned:
		t.Fatal("old offline directory was removed even though config was not saved")
	case <-time.After(300 * time.Millisecond):
	}
}

// runPosts 依次执行后台投递回界面线程的回调，直到 done。
func runPosts(t *testing.T, post chan func(), what string, done func() bool) {
	t.Helper()
	for !done() {
		select {
		case apply := <-post:
			apply()
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

type countDetails struct {
	backend.Conn
	n *atomic.Int32
}

func (c countDetails) MangaDetail(context.Context, int, bool) (backend.MangaDetail, error) {
	c.n.Add(1)
	return backend.MangaDetail{}, errors.New("测试里不取详情")
}

// 迁移途中开始的登录拿的是空位置，打不开本机副本；它晚于迁移结束回来时要按新位置重开，
// 不能把迁完接回的副本冲掉后就不管了；重开后补发待回传的进度。
func TestLoginOverlappingOfflineMoveReopensStore(t *testing.T) {
	root := t.TempDir()
	acct := suwayomiAccount("https://offline.example")
	st, err := offline.Open(root, acct, "https://offline.example")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "虚构作品", Chapters: []offline.Chapter{{ID: 71, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: 71, Page: 3, At: 100}, true); err != nil {
		t.Fatal(err)
	}
	details := &atomic.Int32{}
	post := make(chan func(), 1)
	a := &app{
		offlineRoot: root,
		cfg:         &config{Server: "https://offline.example", OfflineDir: root},
		conn:        countDetails{suwayomi.NewSession("https://offline.example", backend.AuthNone, &backend.MemoryTokens{}, nil), details},
		post:        func(apply func()) { post <- apply },
	}
	a.offlineMoving = true
	stale := a.activeOfflineRoot()
	a.offlineMoving = false // 迁移先结束，登录后回来
	a.useAccount(acct, nil, stale, nil)
	runPosts(t, post, "登录后按新位置重开本机副本", func() bool { return a.off != nil && a.off.store != nil && details.Load() > 0 })
	if got := a.off.store.Owner(); got != acct {
		t.Errorf("the reopened copy belongs to %+v; want the account that just signed in", got)
	}
}

// 离线副本打不开时不能只记日志：要提示一次、把原因留给设置页，重试打开后清掉。
func TestOfflineOpenFailureIsReported(t *testing.T) {
	root := t.TempDir()
	openOffline = func(string, backend.Account, string) (*offline.Store, error) { return nil, offline.ErrNoLocation }
	t.Cleanup(func() { openOffline = offline.Open })

	post := make(chan func(), 1)
	srv := httptest.NewServer(apitest.New("NONE"))
	t.Cleanup(srv.Close)
	acct := suwayomiAccount(srv.URL)
	a := &app{
		offlineRoot: root,
		cfg:         &config{Server: srv.URL, OfflineDir: root, Account: &acct},
		conn:        suwayomi.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil),
		post:        func(apply func()) { post <- apply },
	}
	_, st, err := openAccount(context.Background(), a.conn, acct.Instance, srv.URL, root, nil)
	a.useAccount(acct, st, root, err)
	if a.off != nil || !errors.Is(a.offlineOpenErr, offline.ErrNoLocation) {
		t.Fatalf("open failure should record its cause: off=%v err=%v", a.off, a.offlineOpenErr)
	}
	if len(a.toasts) != 1 || a.toasts[0].Type != toastError {
		t.Fatalf("want one failure notice; got %+v", a.toasts)
	}

	openOffline = offline.Open
	a.reopenOffline(a.cfg.lastAccount(), false)
	runPosts(t, post, "重试打开离线副本", func() bool { return a.off != nil })
	if a.offlineOpenErr != nil {
		t.Errorf("a successful open should clear the failure cause: %v", a.offlineOpenErr)
	}
}

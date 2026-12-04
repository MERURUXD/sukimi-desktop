package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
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
	openOffline = func(string, backend.Account) (*offline.Store, error) { return nil, offline.ErrNoLocation }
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
		t.Error("迁移期间本机副本要卸下，连接也不能在旧位置打开它")
	}
	runPosts(t, post, "离线目录迁移结果", func() bool { return len(a.toasts) > 0 })

	if a.offlineRoot != to || a.cfg.OfflineDir != to || a.offlineMoving {
		t.Errorf("搬完以后位置应改成新目录：%q、%q、%v", a.offlineRoot, a.cfg.OfflineDir, a.offlineMoving)
	}
	if len(a.toasts) != 1 || a.toasts[0].Type != toastError {
		t.Fatalf("应有一条失败提示，得到 %+v", a.toasts)
	}
	got := a.toasts[0].Title
	if !strings.HasPrefix(got, "离线副本已移到新位置，但无法打开：") || strings.Contains(got, "移动失败") {
		t.Errorf("提示要说清是搬到新位置后打不开：%q", got)
	}
	if a.off != nil {
		t.Error("新位置打不开时要当作没有本机副本，否则「存到本机」还会用到空的 store")
	}

	// 照提示改回原位置、这次打得开：本机副本要接回来，不等重连
	openOffline = offline.Open
	a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) { return []string{from}, nil }
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "改回原位置后接回本机副本", func() bool { return a.off != nil && a.off.store != nil })
}

// runPosts 依次执行后台投递回界面线程的回调，直到 done。
func runPosts(t *testing.T, post chan func(), what string, done func() bool) {
	t.Helper()
	for !done() {
		select {
		case apply := <-post:
			apply()
		case <-time.After(5 * time.Second):
			t.Fatalf("等不到%s", what)
		}
	}
}

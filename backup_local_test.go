package main

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// 内置 Shiki 从备份恢复旧书库：备份分栏只有备份与恢复，确认框没有 Suwayomi 的恢复选项；
// 恢复后作品在书库里，再恢复一次不添东西；之后从 Suwayomi 带来的标记对得上这些作品。
func TestBuiltInShikiRestoresBackup(t *testing.T) {
	heavyTest(t)
	old := shikitest.Start(t)
	old.Import(old.Admin(), shikiBook())
	var file bytes.Buffer
	if left, err := old.Admin().ExportBackup(t.Context(), &file); err != nil || left != 0 {
		t.Fatalf("导出备份漏下 %d，%v", left, err)
	}
	path := filepath.Join(t.TempDir(), "old.tachibk")
	if err := os.WriteFile(path, file.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "NONE", nil, "")
	h.a.dial = connect.NewDialer(t.TempDir())
	t.Cleanup(func() { stopLocal(h.a.dial) })
	h.a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) { return []string{path}, nil }
	act(func() {})() // 换了拨号器，让连接页重读
	h.tt.Frame()
	h.click(zh.AuthRunLocal())
	h.until("进主界面", func() bool { return h.a.screen == screenMain && !h.a.busy })
	act(func() { h.a.settingsTab = "backup" })()
	h.click(zh.NavSettings())
	h.until("备份分栏", func() bool { return h.tt.HasText(zh.SettingsRestoreFromFile()) })
	if h.tt.HasText(zh.SettingsAutomaticBackup()) {
		t.Fatal("内置 Shiki 上列出了 Suwayomi 的自动备份设置")
	}

	restore := func(when string) {
		t.Helper()
		act(func() { h.a.backupView.notice = nil })()
		h.click(zh.SettingsChooseBackup())
		h.until(when+"确认框", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
		if !h.tt.HasText("虚构图源") {
			t.Fatalf("%s确认框没列出没装的图源：%q", when, h.tt.Texts())
		}
		for _, gone := range []string{zh.SettingsRestoreServerSettings(), zh.SettingsRestorePersonalSettings()} {
			if h.tt.HasText(gone) {
				t.Fatalf("%s确认框列着 Shiki 没有的选项「%s」", when, gone)
			}
		}
		h.click(zh.SettingsRestoreStart())
		h.until(when+"恢复完", func() bool { return h.tt.HasText(zh.SettingsRestoreComplete()) })
		origins, err := h.a.conn.Origins(t.Context())
		if err != nil || len(origins.Manga) != 1 {
			t.Fatalf("%s书库 %+v，%v", when, origins, err)
		}
	}
	restore("第一次")
	restore("再一次")

	suwa := apitest.New("NONE")
	star := apitest.FakeManga(1)
	star.Source, star.URL = 4242, "/m/star"
	suwa.SetManga(1, star)
	suwa.SetGlobalMeta(suwayomi.WireMarkKey(1, "sukimi.later.1"), "1700000000")
	srv := httptest.NewServer(suwa)
	t.Cleanup(srv.Close)
	_, carry, err := fetchSuwayomi(t.Context(), h.a.dial, srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := moveMarks(t.Context(), carry, h.a.conn)
	if err != nil || plan.Moved != 1 || plan.Unmatched != 0 {
		t.Fatalf("带标记 %+v，%v", plan, err)
	}
	if h.a.conn.Kind() != backend.Shiki {
		t.Fatal("带标记换掉了连接")
	}
}

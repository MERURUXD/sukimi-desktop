package app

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

// For embedded Shiki, the Backup pane offers only backup and restore, and confirmation has no Suwayomi restore options.
// Restored works appear in the library. Repeating the restore adds nothing, and later marks imported from Suwayomi match those works.
func TestBuiltInShikiRestoresBackup(t *testing.T) {
	heavyTest(t)
	old := shikitest.Start(t)
	old.Import(old.Admin(), shikiBook())
	var file bytes.Buffer
	if left, err := old.Admin().ExportBackup(t.Context(), &file); err != nil || left != 0 {
		t.Fatalf("Backup export omitted %d: %v", left, err)
	}
	path := filepath.Join(t.TempDir(), "old.tachibk")
	if err := os.WriteFile(path, file.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "NONE", nil, "")
	h.a.dial = connect.NewDialer(t.TempDir())
	t.Cleanup(func() { stopLocal(h.a.dial) })
	h.a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) { return []string{path}, nil }
	act(func() {})() // Reload the connection page after swapping its dialer.
	h.tt.Frame()
	h.click(zh.AuthRunLocal())
	h.until("main window", func() bool { return h.a.screen == screenMain && !h.a.busy })
	act(func() { h.a.settingsTab = "backup" })()
	h.click(zh.NavSettings())
	h.until("Backup tab", func() bool { return h.tt.HasText(zh.SettingsRestoreFromFile()) })
	if h.tt.HasText(zh.SettingsAutomaticBackup()) {
		t.Fatal("Built-in Shiki displayed Suwayomi's automatic backup settings")
	}

	restore := func(when string) {
		t.Helper()
		act(func() { h.a.backupView.notice = nil })()
		h.click(zh.SettingsChooseBackup())
		h.until(when+"confirmation dialog", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
		if !h.tt.HasText("虚构图源") {
			t.Fatalf("The %s confirmation did not list missing sources: %q", when, h.tt.Texts())
		}
		for _, gone := range []string{zh.SettingsRestoreServerSettings(), zh.SettingsRestorePersonalSettings()} {
			if h.tt.HasText(gone) {
				t.Fatalf("The %s confirmation listed an option Shiki does not support: %s", when, gone)
			}
		}
		if !h.tt.HasText(zh.SettingsRestorePreferBackup()) {
			t.Fatalf("The %s confirmation did not offer to prefer the backup", when)
		}
		h.click(zh.SettingsRestoreStart())
		h.until(when+"restore completion", func() bool { return h.tt.HasText(zh.SettingsRestoreComplete()) })
		origins, err := h.a.conn.Origins(t.Context())
		if err != nil || len(origins.Manga) != 1 {
			t.Fatalf("%s library: %+v, %v", when, origins, err)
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
		t.Fatalf("Restore with marks: %+v, %v", plan, err)
	}
	if h.a.conn.Kind() != backend.Shiki {
		t.Fatal("Restoring with marks replaced the connection")
	}
}

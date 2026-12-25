package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const installedModule = "\x00asm fictional module"

// backupServer is a Shiki server whose plugin files can be damaged: "nebula" comes from a repository and "local" from a file.
type backupServer struct {
	mu       sync.Mutex
	failure  *api.ServerBackupFailure
	unlisted bool // The repository no longer has nebula's installed version.
	level    int  // Reported API level, or zero for the real one.
	asked    int
	updated  []string
	uploads  int
}

func (s *backupServer) set(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

func (s *backupServer) front(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(v)
		}
		s.mu.Lock()
		level := s.level
		s.mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/server-backups/status":
			s.mu.Lock()
			defer s.mu.Unlock()
			s.asked++
			reply(200, api.ServerBackupStatus{LastFailure: s.failure})
		case "GET /api/v1/plugins":
			reply(200, []api.Plugin{
				{ID: "nebula", Version: "1.0.0", RepoID: 1, Sources: []api.PluginSource{{Name: "星云漫画", Lang: "zh"}}},
				{ID: "local", Version: "0.1.0", Sources: []api.PluginSource{{Name: "星海书屋", Lang: "zh"}}},
			})
		case "POST /api/v1/plugins/nebula/update":
			s.mu.Lock()
			defer s.mu.Unlock()
			s.updated = append(s.updated, "nebula")
			if s.unlisted {
				reply(409, api.Error{Code: api.CodeConflict, Message: "not newer than installed"})
				return
			}
			reply(200, api.InstallResult{Plugin: api.Plugin{ID: "nebula", Version: "1.0.0"}})
		case "POST /api/v1/plugins/upload":
			module, _ := io.ReadAll(r.Body)
			s.mu.Lock()
			defer s.mu.Unlock()
			s.uploads++
			if string(module) != installedModule {
				reply(409, api.Error{Code: api.CodeConflict, Message: "not newer than installed"})
				return
			}
			reply(201, api.InstallResult{Plugin: api.Plugin{ID: "local", Version: "0.1.0"}})
		default:
			if r.URL.Path == "/api/v1/info" && level != 0 {
				rec := httptest.NewRecorder()
				next.ServeHTTP(rec, r)
				var info api.ServerInfo
				json.NewDecoder(rec.Body).Decode(&info)
				info.APILevel = level
				reply(200, info)
				return
			}
			next.ServeHTTP(w, r)
		}
	})
}

func damaged(at time.Time, ids ...string) *api.ServerBackupFailure {
	return &api.ServerBackupFailure{At: at, Auto: true, DamagedPlugins: ids}
}

// backupHarness signs name in to a server in front of a real Shiki.
func backupHarness(t *testing.T, s *backupServer, admin bool) *harness {
	t.Helper()
	sk := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(s.front(sk.Shiki.Handler())))
	t.Cleanup(func() {
		sk.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	if admin {
		h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	} else {
		sk.AddUser("reader", "reader-pass-1")
		h.shikiLogin("reader", "reader-pass-1")
	}
	h.until("event stream", func() bool { return h.a.live })
	return h
}

func checkedBackups(h *harness) func() bool {
	return func() bool { b := h.a.serverBackups; return b != nil && b.rev > 0 && !b.loading }
}

// A failed backup is announced once, and its button leads to the damaged plugins. Each is repaired the way it was installed.
func TestDamagedPluginsRepairedFromSettings(t *testing.T) {
	s := &backupServer{failure: damaged(time.Now(), "nebula", "local")}
	h := backupHarness(t, s, true)
	h.until("notice", func() bool { return h.tt.HasText(zh.ServerBackupDamagedNotice(2)) })
	h.click(zh.ServerBackupShow())
	h.until("damaged plugins", func() bool { return h.tt.HasText(zh.ServerBackupExtensionDamaged()) })
	if h.a.section != sectionSettings || h.a.settingsTab != tabServer {
		t.Fatalf("the notice led to %v, %q", h.a.section, h.a.settingsTab)
	}
	for _, name := range []string{"星云漫画", "星海书屋", zh.ServerBackupExtensionDamagedFile()} {
		if !h.tt.HasText(name) {
			t.Fatalf("missing %q in %q", name, h.tt.Texts())
		}
	}

	b := h.a.serverBackups
	scrollInto(h, zh.ServerBackupRepair())
	h.click(zh.ServerBackupRepair())
	h.until("repaired from the repository", func() bool { return b.repairing == "" && b.repaired["nebula"] })
	s.set(func() {
		if !slices.Equal(s.updated, []string{"nebula"}) || s.uploads != 0 {
			t.Errorf("updated %q, uploaded %d files", s.updated, s.uploads)
		}
	})

	dir := t.TempDir()
	var pick []string
	h.a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) { return pick, nil }
	choose := func() {
		h.settle()
		scrollInto(h, zh.ServerBackupRepairChoose())
		h.click(zh.ServerBackupRepairChoose())
		h.until("file handled", func() bool { return b.repairing == "" })
		h.settle()
	}
	choose() // Cancelled.
	if s.set(func() {
		if s.uploads != 0 {
			t.Error("a cancelled choice uploaded something")
		}
	}); b.problems["local"] != nil || b.repaired["local"] {
		t.Fatal("a cancelled choice left a result")
	}
	for name, module := range map[string]string{"other.wasm": "\x00asm other build", "local.wasm": installedModule} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(module), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pick = []string{filepath.Join(dir, "other.wasm")}
	choose()
	if !h.tt.HasText(zh.ServerBackupRepairFileMismatch()) || b.repaired["local"] {
		t.Fatalf("another build: visible text %q", h.tt.Texts())
	}
	pick = []string{filepath.Join(dir, "local.wasm")}
	choose()
	if !b.repaired["local"] || h.tt.HasText(zh.ServerBackupRepairFileMismatch()) {
		t.Fatalf("the installed file did not repair the plugin; visible text %q", h.tt.Texts())
	}

	// The server still reports the old failure until its next backup, which must not undo what the page shows.
	act(h.a.checkServerBackups)()
	h.until("checked again", checkedBackups(h))
	if !b.repaired["nebula"] || !b.repaired["local"] {
		t.Fatal("repairs were forgotten while the server reports the same failure")
	}
	// A later failure is new damage.
	s.set(func() { s.failure = damaged(time.Now().Add(time.Hour), "nebula") })
	act(h.a.checkServerBackups)()
	h.until("new failure", func() bool { return b.failure != nil && len(b.failure.Damaged) == 1 })
	if b.repaired["nebula"] {
		t.Fatal("a later failure still shows as repaired")
	}
	s.set(func() { s.failure = nil })
	act(h.a.checkServerBackups)()
	h.until("good backup", func() bool { return b.failure == nil })
	h.settle()
	if h.tt.HasText("星云漫画") {
		t.Fatal("the failure outlived a good backup")
	}
}

func TestRepairSaysWhenRepositoryLacksTheVersion(t *testing.T) {
	s := &backupServer{failure: damaged(time.Now(), "nebula"), unlisted: true}
	h := backupHarness(t, s, true)
	openSettingsTab(h, tabServer)
	h.until("damaged plugin", func() bool { return h.tt.HasText("星云漫画") })
	scrollInto(h, zh.ServerBackupRepair())
	h.click(zh.ServerBackupRepair())
	h.until("explained", func() bool { return h.tt.HasText(zh.ServerBackupRepairRepoMismatch()) })
	if !h.tt.HasText(zh.ServerBackupRepair()) {
		t.Fatal("the repair cannot be tried again")
	}
}

// A notice that waits for the user goes away by itself once its problem is gone.
func TestServerBackupNoticeClears(t *testing.T) {
	for name, clear := range map[string]func(*harness, *backupServer){
		"good backup": func(h *harness, s *backupServer) {
			s.set(func() { s.failure = nil })
			act(h.a.checkServerBackups)()
		},
		"repaired": func(h *harness, s *backupServer) {
			act(func() { h.a.repairExtension(h.a.serverBackups.failure.Damaged[0]) })()
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := &backupServer{failure: damaged(time.Now(), "nebula")}
			h := backupHarness(t, s, true)
			notice := func() bool { return h.tt.HasText(zh.ServerBackupDamagedNotice(1)) }
			h.until("notice", notice)
			clear(h, s)
			h.until("notice taken back", func() bool { h.tt.Advance(time.Second); return !notice() })
			// The same damage in a later backup is news again.
			s.set(func() { s.failure = damaged(time.Now().Add(time.Hour), "nebula") })
			act(h.a.checkServerBackups)()
			h.until("second notice", notice)
		})
	}
}

// The built-in server can fail its first backup after the session starts, and no event tells.
func TestServerBackupFailureFoundLater(t *testing.T) {
	old := serverBackupsPoll
	serverBackupsPoll = 20 * time.Millisecond
	t.Cleanup(func() { serverBackupsPoll = old })
	s := &backupServer{}
	h := backupHarness(t, s, true)
	h.until("first check", checkedBackups(h))
	if h.tt.HasText(zh.ServerBackupFailedNotice()) {
		t.Fatal("a server without failures was reported")
	}
	s.set(func() { s.failure = &api.ServerBackupFailure{At: time.Now(), Auto: true} })
	h.until("notice", func() bool { return h.tt.HasText(zh.ServerBackupFailedNotice()) })
}

func TestServerBackupStatusIsForAdminsOfNewServers(t *testing.T) {
	for name, c := range map[string]struct {
		admin bool
		level int
	}{"reader": {}, "old server": {admin: true, level: 26}} {
		t.Run(name, func(t *testing.T) {
			s := &backupServer{failure: damaged(time.Now(), "nebula"), level: c.level}
			h := backupHarness(t, s, c.admin)
			openSettingsTab(h, tabServer)
			h.until("settings", func() bool { f := h.a.serverConf; return f != nil && !f.loading })
			if c.admin {
				h.until("checked", checkedBackups(h))
			}
			h.settle()
			s.set(func() {
				if s.asked != 0 {
					t.Errorf("asked %d times", s.asked)
				}
			})
			if h.tt.HasText("星云漫画") {
				t.Error("damage shown")
			}
		})
	}
}

// TestServerBackupShots exports the automatic backup settings with damaged plugins.
func TestServerBackupShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_BACKUP_SHOTS")
	if dir == "" {
		t.Skip("Run only when exporting server backup screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s := &backupServer{failure: damaged(time.Now().Add(-2*time.Hour), "nebula", "local")}
	h := backupHarness(t, s, true)
	h.until("notice", func() bool { return h.tt.HasText(zh.ServerBackupDamagedNotice(2)) })
	shot := func(name string, w float32, dark bool) {
		h.tt.Resize(w, 800)
		h.tt.SetDark(dark)
		if h.a.section == sectionSettings {
			h.settle()
			h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 5000)
		}
		settingsShot(t, h, dir, name)
	}
	shot("notice-1280-light", 1280, false)
	h.click(zh.ServerBackupShow())
	h.until("damaged plugins", func() bool { return h.tt.HasText("星云漫画") })
	shot("damaged-1280-light", 1280, false)
	shot("damaged-860-dark", 860, true)
	act(func() { h.a.repairExtension(h.a.serverBackups.failure.Damaged[0]) })()
	h.until("repaired", func() bool { return h.a.serverBackups.repaired["nebula"] })
	shot("repaired-1280-light", 1280, false)
}

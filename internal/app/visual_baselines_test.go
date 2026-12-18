package app

import (
	"crypto/sha256"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func assertUniqueShot(t *testing.T, dir, name string, seen map[[32]byte]string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if prev, dup := seen[sum]; dup {
		t.Fatalf("%s and %s produced identical images (the page may not have changed or a screenshot may have been overwritten)", name, prev)
	}
	seen[sum] = name
}

// TestBrowseDownloadDarkBaselines captures separate dark-mode baselines for Browse and Downloads.
// Check each page's state and ensure separate cases do not overwrite or duplicate a screenshot.
func TestBrowseDownloadDarkBaselines(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("Exports dark Browse and Downloads baselines only when SUKIMI_UI_ARTIFACTS is set")
	}
	seen := map[[32]byte]string{}

	hb := browseHarness(t)
	hb.tt.Resize(1280, 820)
	hb.tt.SetDark(true)
	hb.until("sources in Browse", func() bool {
		return hb.a.section == sectionBrowse && hb.a.browse != nil && hb.a.browse.srcState.loaded && hb.tt.HasText("竹林书屋")
	})
	saveShot(t, hb, "browse-sources-dark.png")
	assertUniqueShot(t, dir, "browse-sources-dark.png", seen)

	hb.click("竹林书屋")
	hb.until("open the source page", func() bool {
		p := hb.a.browse.open
		return p != nil && !p.loading && p.err == nil && len(p.items) > 0 && p.items[0].id == 1
	})
	saveShot(t, hb, "browse-source-open-dark.png")
	assertUniqueShot(t, dir, "browse-source-open-dark.png", seen)

	hd := newHarness(t, "NONE", nil, "")
	hd.fake.Mangas, hd.fake.Chapters = 4, 6
	hd.fake.SetQueue([]apitest.Download{
		{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "DOWNLOADING", Progress: 0.42},
		{Manga: 1, Chapter: apitest.ChapterID(1, 2), State: "ERROR", Tries: 2},
		{Manga: 2, Chapter: apitest.ChapterID(2, 1), State: "QUEUED"},
	})
	hd.tt.Resize(1280, 820)
	hd.tt.SetDark(true)
	hd.connect()
	hd.until("library", func() bool { return len(hd.a.mangas) == 4 })
	hd.click(zh.NavDownloads())
	hd.until("Downloads page", func() bool {
		return hd.a.section == sectionDownload && hd.a.downloads != nil && hd.a.downloads.loaded && hd.tt.HasText("虚构作品 1")
	})
	saveShot(t, hd, "downloads-queue-dark.png")
	assertUniqueShot(t, dir, "downloads-queue-dark.png", seen)
}

// TestLoginFailureBaselines exports baselines for sign-in failures and session expiry, verifying the sign-in page and its corresponding error.
func TestLoginFailureBaselines(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("Exports sign-in failure baselines only when SUKIMI_UI_ARTIFACTS is set")
	}
	seen := map[[32]byte]string{}

	// 1. Incorrect username or password.
	hBad := newHarness(t, "UI_LOGIN", nil, "")
	hBad.tt.Resize(1280, 820)
	hBad.connect()
	hBad.until("sign-in screen", func() bool { return hBad.a.screen == screenLogin && !hBad.a.busy })
	hBad.typeInto(zh.AuthUsername(), apitest.Username)
	hBad.typeInto(zh.AuthPassword(), "wrong-pass")
	hBad.tt.Key(0, ui.KeyEnter)
	hBad.until("Incorrect password notice", func() bool {
		return hBad.a.screen == screenLogin && !hBad.a.busy && hBad.tt.HasText(backend.ErrBadLogin.Error())
	})
	for _, dark := range []bool{false, true} {
		hBad.tt.SetDark(dark)
		name := "login-bad-credentials-" + pickString(dark, "dark", "light") + ".png"
		saveShot(t, hBad, name)
		assertUniqueShot(t, dir, name, seen)
	}

	// 2. Session expired; return to sign-in.
	hExp := newHarness(t, "UI_LOGIN", nil, "")
	hExp.tt.Resize(1280, 820)
	hExp.connect()
	hExp.until("sign-in screen", func() bool { return hExp.a.screen == screenLogin && !hExp.a.busy })
	hExp.login(apitest.Password)
	hExp.until("library", func() bool { return hExp.tt.HasText("虚构作品 1") })
	hExp.fake.RevokeRefresh()
	hExp.fake.ExpireAll()
	hExp.a.loadLibrary()
	hExp.until("Return to sign-in after session expiry", func() bool {
		return hExp.a.screen == screenLogin && hExp.tt.HasText(zh.AuthExpired())
	})
	for _, dark := range []bool{false, true} {
		hExp.tt.SetDark(dark)
		name := "login-expired-" + pickString(dark, "dark", "light") + ".png"
		saveShot(t, hExp, name)
		assertUniqueShot(t, dir, name, seen)
	}

	// 3. Server authentication error (HTTP 502).
	hSrv := newHarnessWith(t, "UI_LOGIN", nil, "", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				body, _ := io.ReadAll(r.Body)
				if len(body) > 0 && (string(body) == "" || strings.Contains(string(body), `"Login"`)) {
					w.WriteHeader(http.StatusBadGateway)
					_, _ = io.WriteString(w, "bad gateway")
					return
				}
				r.Body = io.NopCloser(strings.NewReader(string(body)))
			}
			next.ServeHTTP(w, r)
		})
	})
	hSrv.tt.Resize(1280, 820)
	hSrv.connect()
	hSrv.until("sign-in screen", func() bool { return hSrv.a.screen == screenLogin && !hSrv.a.busy })
	hSrv.typeInto(zh.AuthUsername(), apitest.Username)
	hSrv.typeInto(zh.AuthPassword(), apitest.Password)
	hSrv.tt.Key(0, ui.KeyEnter)
	hSrv.until("Server error notice", func() bool {
		return hSrv.a.screen == screenLogin && !hSrv.a.busy && hSrv.tt.HasText("502")
	})
	for _, dark := range []bool{false, true} {
		hSrv.tt.SetDark(dark)
		name := "login-server-error-" + pickString(dark, "dark", "light") + ".png"
		saveShot(t, hSrv, name)
		assertUniqueShot(t, dir, name, seen)
	}
}

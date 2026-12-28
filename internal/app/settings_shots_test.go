package app

import (
	"bytes"
	"cmp"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// Capture full Settings tabs at several widths and both themes for comparison with design/settings.md.
// Requires SUKIMI_SETTINGS_SHOTS pointing to an output directory. SUKIMI_SETTINGS_TABS selects comma-separated tab IDs.
// SUKIMI_SETTINGS_WIDTHS sets widths; SUKIMI_SETTINGS_LOCALE sets the UI locale.
func TestSettingsShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_SETTINGS_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting Settings screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	only := map[string]bool{}
	for _, id := range splitNonEmpty(os.Getenv("SUKIMI_SETTINGS_TABS")) {
		only[id] = true
	}
	widths := []int{1100}
	if s := os.Getenv("SUKIMI_SETTINGS_WIDTHS"); s != "" {
		widths = widths[:0]
		for _, w := range splitNonEmpty(s) {
			n, _ := strconv.Atoi(w)
			widths = append(widths, n)
		}
	}
	// Default to no login with a fully privileged fake server so tabs can load everything. Set SUKIMI_SETTINGS_AUTH=UI_LOGIN to show account rows.
	auth := cmp.Or(os.Getenv("SUKIMI_SETTINGS_AUTH"), "NONE")
	h := newHarnessWith(t, auth, nil, "", settingsShotServer)
	sync, _ := syncControllerFixture()
	h.a.syncBackend = sync.server
	h.connect()
	if auth == "UI_LOGIN" {
		h.until("sign-in screen", func() bool { return h.a.screen == screenLogin && !h.a.busy })
		h.login(apitest.Password)
	}
	h.until("main window", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
	locale := cmp.Or(os.Getenv("SUKIMI_SETTINGS_LOCALE"), "zh-Hans") // Use English to check wrapping for longer copy.
	h.tt.SetLocale(locale)
	save := func(name string) { settingsShot(t, h, dir, name) }
	for _, tab := range settingsTabs {
		if len(only) > 0 && !only[tab.id] {
			continue
		}
		openSettingsTab(h, tab.id)
		for _, w := range widths {
			h.tt.Resize(float32(w), float32(2400))
			for _, dark := range []bool{false, true} {
				h.tt.SetDark(dark)
				name := "light"
				if dark {
					name = "dark"
				}
				save(tab.id + "-" + locale + "-" + name + "-" + strconv.Itoa(w))
			}
		}
		h.tt.SetDark(false)
	}
}

// settingsShot waits for background reads and transitions before saving a full-window capture.
func settingsShot(t *testing.T, h *harness, dir, name string) {
	t.Helper()
	// Tabs load asynchronously. Treat unchanged UI text across several checks as settled.
	last, same := "", 0
	h.until("data", func() bool {
		now := strings.Join(h.tt.Texts(), "|")
		if now == last {
			same++
		} else {
			last, same = now, 0
		}
		return same >= 5
	})
	for range 4 {
		h.tt.Advance(time.Second)
		h.tt.Frame()
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, h.tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// Include Shiki-only sections (user management, password change, server settings, restoring from Suwayomi) and secondary pages.
// Also capture drafts, errors, and high contrast using the same opt-in as TestSettingsShots.
func TestSettingsStateShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_SETTINGS_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting Settings screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	s := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(1100), float32(2400))
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("live updates connected", func() bool { return h.a.live })
	for _, id := range []string{tabServer, "backup", "downloads", "library"} {
		openSettingsTab(h, id)
		settingsShot(t, h, dir, "shiki-"+id)
	}

	openSettingsTab(h, tabServer)
	h.click(zh.SettingsChangePasswordAction())
	settingsShot(t, h, dir, "shiki-server-change-password")
	h.tt.Key(0, ui.KeyEscape)

	// At minimum width in English, check whether discard/save controls or the error row overflow after a draft validation failure.
	h.tt.SetLocale("en")
	h.tt.Resize(float32(860), float32(2400))
	h.until("server settings", func() bool { return h.a.settingTexts["server-downloads-cap"] != nil })
	d := h.a.settingTexts["server-downloads-cap"]
	d.text = "99999"
	settingsShot(t, h, dir, "shiki-server-draft-en-860")
	d.err, d.errText = func(m locales.Messages) string { return m.SettingsErrorCount(m.SettingsServerDownloadsCap()) }, d.text
	settingsShot(t, h, dir, "shiki-server-draft-error-en-860")
	d.text, d.err = d.base, nil
	h.tt.SetLocale("zh-Hans")
	h.tt.Resize(float32(1100), float32(2400))

	for _, page := range []string{pageReaderKeys, pageNSFWMarks, pageShelves, pageDownloadScope, pageOfflineStorage, pageBookmarkStorage} {
		openSettingsTab(h, settingsPages[page].tab)
		act(func() { h.a.openSettingsPage(page) })()
		settingsShot(t, h, dir, "page-"+page)
	}
	h.a.settingsPage = ""

	setKitPrefsOverride(kitPrefsOverride{Active: true, HighContrast: true})
	defer setKitPrefsOverride(kitPrefsOverride{})
	for _, dark := range []bool{false, true} {
		h.tt.SetDark(dark)
		openSettingsTab(h, "look")
		settingsShot(t, h, dir, "look-high-contrast-"+map[bool]string{false: "light", true: "dark"}[dark])
	}
}

func splitNonEmpty(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

// settingsShotServer adds library-update and backup-setting reads in front of apitest so those tabs appear fully loaded in captures.
func settingsShotServer(next http.Handler) http.Handler {
	library := newLibrarySourceSettingsControllerFake()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var req struct {
			OperationName string `json:"operationName"`
		}
		_ = json.Unmarshal(body, &req)
		reply := func(s string) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, s)
		}
		switch req.OperationName {
		case "LibrarySourceSettingsAccount", "GlobalLibrarySourceSettingsRead", "PersonalLibraryUpdateSettingsRead", "LegacyLibrarySourceSettingsRead":
			library.ServeHTTP(w, r)
		case "BackupSettingsAccount":
			reply(`{"data":{"user":{"id":11,"roles":["ADMIN"],"permissions":["MANAGE_SETTINGS"]}}}`)
		case "AutoBackupSettings":
			reply(`{"data":{"settings":{"backupInterval":1,"backupTime":"03:00","backupTTL":14,"backupPath":"/demo/backups",` +
				`"autoBackupIncludeManga":true,"autoBackupIncludeCategories":true,"autoBackupIncludeChapters":true,` +
				`"autoBackupIncludeHistory":true,"autoBackupIncludeTracking":true,"autoBackupIncludeClientData":true,` +
				`"autoBackupIncludeServerSettings":false}}}`)
		case "AutoBackupUserSettings":
			reply(`{"data":{"settings":{"autoBackupIncludeUserSettings":true}}}`)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

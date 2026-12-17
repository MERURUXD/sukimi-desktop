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

// 设置各分栏按几种窗口宽度、深浅色出整页图，对照 design/settings.md 自查。
// 设了 SUKIMI_SETTINGS_SHOTS（输出目录）才跑；SUKIMI_SETTINGS_TABS 可只出几栏（逗号分隔的 id），
// SUKIMI_SETTINGS_WIDTHS 指定窗口宽度，SUKIMI_SETTINGS_LOCALE 指定界面语言。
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
	// 默认无登录（假服务端权限齐全，各分栏能载全）；SUKIMI_SETTINGS_AUTH=UI_LOGIN 看账号相关的行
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
	locale := cmp.Or(os.Getenv("SUKIMI_SETTINGS_LOCALE"), "zh-Hans") // en 看长文案换行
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

// settingsShot 等后台数据读回、过渡走完再存一张整窗截图。
func settingsShot(t *testing.T, h *harness, dir, name string) {
	t.Helper()
	// 各分栏的数据是后台读回的：界面文字连续几次不变才算载入完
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

// 只在 Shiki 上有的部分（用户管理、修改密码、服务端设置、从 Suwayomi 恢复）、二级页，
// 以及草稿、报错、高对比度这些平时截不到的状态。与 TestSettingsShots 同一开关。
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

	// 草稿与校验失败：英文、最窄窗口，看「撤销 / 保存」和报错行会不会挤出去
	h.tt.SetLocale("en")
	h.tt.Resize(float32(860), float32(2400))
	h.until("server settings", func() bool { return h.a.settingTexts["server-downloads-cap"] != nil })
	d := h.a.settingTexts["server-downloads-cap"]
	d.text = "99999"
	settingsShot(t, h, dir, "shiki-server-draft-en-860")
	d.err, d.errText = func(m locales.Messages) string { return m.SettingsMaxSourcesError() }, d.text
	settingsShot(t, h, dir, "shiki-server-draft-error-en-860")
	d.text, d.err = d.base, nil
	h.tt.SetLocale("zh-Hans")
	h.tt.Resize(float32(1100), float32(2400))

	for _, page := range []string{pageReaderKeys, pageNSFWMarks} {
		openSettingsTab(h, settingsPages[page].tab)
		h.a.openSettingsPage(page)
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

// settingsShotServer 在 apitest 前补上书库更新、备份设置的读接口，截图里这几栏才是载全的样子。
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

package app

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestPilotAppShell(t *testing.T) {
	m := locales.In("zh-CN")
	fake := apitest.New("UI_LOGIN")
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	var mu sync.Mutex
	var pending []func()
	cfg := loadConfig(t.TempDir())
	a := newApp(cfg, &backend.MemoryTokens{}, func(fn func()) {
		mu.Lock()
		pending = append(pending, act(fn))
		mu.Unlock()
	})
	a.offlineRoot = t.TempDir()
	a.reduceMotion = true
	a.landing = sectionLib // Home modules have not been migrated; start in Library to verify the shell flow.
	var gotTheme mygo.ThemeSource
	a.setAppearance = func(src mygo.ThemeSource) { gotTheme = src }
	t.Cleanup(func() { a.stop() })

	tt := ui.NewTester(a.view, 1100, 720)
	tt.SetLocale("zh-CN")
	until := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			fns := pending
			pending = nil
			mu.Unlock()
			for _, fn := range fns {
				fn()
			}
			tt.Frame()
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("Timed out waiting for %s; screen=%v section=%q texts=%q", what, a.screen, a.section, tt.Texts())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	tt.Frame()
	if !tt.HasText(m.AuthConnectTitle()) {
		t.Fatalf("Connection screen did not appear: %q", tt.Texts())
	}

	// 1. Enter and submit the address to reach sign-in. Click the field first; it is not focused at startup.
	if err := tt.Click(m.AuthServerAddress()); err != nil {
		t.Fatalf("Clicking the server address field: %v", err)
	}
	typeKeys(tt, srv.URL)
	tt.Frame()
	if err := tt.Click(m.AuthConnect()); err != nil {
		t.Fatalf("Clicking Connect: %v", err)
	}
	until("sign-in screen opened", func() bool { return a.screen == screenLogin && tt.HasText(m.AuthLogin()) })

	// 2. Enter and submit credentials to reach the main UI.
	if err := tt.Click(m.AuthUsername()); err != nil {
		t.Fatalf("Clicking the username field: %v", err)
	}
	typeKeys(tt, apitest.Username)
	tt.Frame()
	if err := tt.Click(m.AuthPassword()); err != nil {
		t.Fatalf("Clicking the password field: %v", err)
	}
	typeKeys(tt, apitest.Password)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	until("main window and live updates connected", func() bool { return a.screen == screenMain && a.libraryLoaded && tt.HasText(m.NavLibrary()) })

	// 3. Switch sections from the sidebar.
	if err := tt.Click(m.NavLibrary()); err != nil {
		t.Fatalf("Clicking Library: %v", err)
	}
	tt.Frame()
	if a.section != sectionLib {
		t.Fatalf("Section after clicking Library: %q", a.section)
	}
	if err := tt.Click(m.NavSettings()); err != nil {
		t.Fatalf("Clicking Settings: %v", err)
	}
	tt.Frame()
	if a.section != sectionSettings {
		t.Fatalf("Section after clicking Settings: %q", a.section)
	}
	// Esc returns from Settings to Library.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.section != sectionLib {
		t.Fatalf("Section after leaving Settings with Escape: %q", a.section)
	}

	// 4. Use the theme toggle to switch between light and dark.
	if err := tt.Click(m.ThemeSwitchDark()); err != nil {
		t.Fatalf("Clicking the dark theme toggle: %v", err)
	}
	tt.Frame()
	if gotTheme != mygo.ThemeDark {
		t.Fatalf("Theme after clicking the theme button: %v", gotTheme)
	}
	tt.SetDark(true)
	tt.Frame()

	// 5. Shift+H toggles temporary NSFW reveal and shows a banner.
	tt.Key(ui.Shift, ui.KeyH)
	tt.Advance(250 * time.Millisecond)
	if !a.nsfwRevealed || !tt.HasText(m.LibraryNSFWRevealed()) {
		t.Fatalf("After Shift+H: revealed=%v texts=%q", a.nsfwRevealed, tt.Texts())
	}

	pilotReports(t, tt)
}

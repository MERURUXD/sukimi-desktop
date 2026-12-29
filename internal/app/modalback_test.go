package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

type modalBackTrigger struct {
	name string
	mods ui.Modifiers
	key  ui.Key
}

func modalBackTriggers() []modalBackTrigger {
	return []modalBackTrigger{
		{name: "KeyBack", mods: 0, key: ui.KeyBack},
		{name: "BackShortcut", mods: backMods, key: backKey},
		{name: "Escape", mods: 0, key: ui.KeyEscape},
	}
}

func TestModalBackNavigation(t *testing.T) {
	t.Run("settingsPage_Licenses", func(t *testing.T) {
		h := libraryUIHarness(t)
		h.click(zh.NavSettings())
		h.until("settings", func() bool { return h.a.section == sectionSettings })
		h.click(zh.SettingsTabAbout())
		h.until("about tab", func() bool { return h.a.settingsTab == "about" && h.tt.HasText(zh.SettingsAboutLicensesTitle()) })

		for _, tr := range []modalBackTrigger{{name: "KeyBack", key: ui.KeyBack}, {name: "BackShortcut", mods: backMods, key: backKey}} {
			h.click(zh.SettingsAboutLicensesTitle())
			h.until("licenses open", func() bool { return h.a.settingsPage == pageLicenses })

			h.tt.Key(tr.mods, tr.key)
			h.tt.Frame()
			h.tt.Frame()

			if h.a.settingsPage != "" || h.a.section != sectionSettings || h.a.settingsTab != "about" {
				t.Fatalf("%s did not return to the about tab: page=%q section=%v tab=%q", tr.name, h.a.settingsPage, h.a.section, h.a.settingsTab)
			}
		}
	})

	t.Run("openDialog_ClosePromptCleanup", func(t *testing.T) {
		h := libraryUIHarness(t)
		f := &fakeShell{}
		f.install(h.a)
		h.a.cfg.OnClose = ""

		for _, tr := range modalBackTriggers() {
			if h.a.allowClose() {
				t.Fatalf("%s: allowClose closed window before prompting", tr.name)
			}
			h.until("close prompt open", func() bool { return h.a.closeAsk != nil && h.tt.HasText(zh.CloseWindowPrompt()) })

			h.tt.Key(tr.mods, tr.key)
			h.tt.Frame()
			h.tt.Frame()

			if h.a.closeAsk != nil || h.tt.HasText(zh.CloseWindowPrompt()) {
				t.Fatalf("%s did not dismiss closePrompt and run ui.Watch cleanup: closeAsk=%+v", tr.name, h.a.closeAsk)
			}
			if f.hidden != 0 || f.quits != 0 {
				t.Fatalf("%s triggered shell close side effect: hidden=%d quits=%d", tr.name, f.hidden, f.quits)
			}
		}
	})

	t.Run("openSheet_HomeAddWidget", func(t *testing.T) {
		h := homeHarness(t)
		h.connect()
		h.until("home loaded", h.homeLoaded)
		act(h.a.homePage.toggleHomeEdit)()
		h.tt.Frame()
		if !h.a.homePage.editing {
			t.Fatal("failed to enter home edit mode")
		}

		for _, tr := range modalBackTriggers() {
			act(func() { h.a.homePage.adding = true })()
			h.until("home add sheet open", func() bool { return h.a.homePage.adding && h.tt.HasText(zh.HomeAddWidget()) })

			h.tt.Key(tr.mods, tr.key)
			h.tt.Frame()
			h.tt.Frame()

			if h.a.homePage.adding {
				t.Fatalf("%s did not close openSheet homeAddPanel", tr.name)
			}
			if !h.a.homePage.editing {
				t.Fatalf("%s exited home edit mode instead of only closing sheet", tr.name)
			}
		}
	})

	t.Run("openSheet_TrackUnbindCleanup", func(t *testing.T) {
		h := trackPanelHarness(t, fakeTrackers)
		h.fake.SetTrackSearch(1, "中文星海", []apitest.TrackSearch{{ID: 7, RemoteID: "7", Title: "中文星海"}})
		h.until("suggested match", func() bool { return h.tt.HasText(zh.TrackingConfirmAndBind()) })
		h.click(zh.TrackingConfirmAndBind())
		h.until("bound", func() bool { return len(h.a.mangaTracking(1).records) == 1 })
		recordID := h.a.mangaTracking(1).records[0].ID

		for _, tr := range modalBackTriggers() {
			act(func() { h.a.askUnbindTrack(1, recordID) })()
			h.until("unbind confirm open", func() bool {
				mt := h.a.mangaTracking(1)
				return mt.confirmation != nil && h.tt.HasText(zh.TrackingUnbindService("Bangumi"))
			})

			h.tt.Key(tr.mods, tr.key)
			h.tt.Frame()
			h.tt.Frame()

			if mt := h.a.mangaTracking(1); mt.confirmation != nil {
				t.Fatalf("%s did not close track unbind openSheet and run cancelUnbindTrack: confirmation=%+v", tr.name, mt.confirmation)
			}
			if h.a.detail == nil {
				t.Fatalf("%s exited detail page instead of only closing unbind sheet", tr.name)
			}
		}
	})

	t.Run("homeSheet_WidgetStyleAndArrows", func(t *testing.T) {
		h := homeHarness(t)
		h.connect()
		h.until("home loaded", h.homeLoaded)
		act(h.a.homePage.toggleHomeEdit)()
		h.tt.Frame()

		m := homeModuleByID("continue")
		if len(m.styles) < 2 {
			t.Fatal("continue module needs at least 2 styles for homeSheet test")
		}

		// Verify unmodified Left/Right arrow keys still cycle widget styles without conflict.
		act(func() { h.a.homePage.openSheet("continue") })()
		h.until("homeSheet open", func() bool { return h.a.homePage.sheet == "continue" && h.tt.HasText(zh.CommonDone()) })
		firstStyle := h.a.homeStyleOf(m.id, m.styles)
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		secondStyle := h.a.homeStyleOf(m.id, m.styles)
		if secondStyle == firstStyle {
			t.Fatalf("unmodified KeyRight did not switch style (remained %q)", firstStyle)
		}
		h.tt.Key(0, ui.KeyLeft)
		h.tt.Frame()
		if got := h.a.homeStyleOf(m.id, m.styles); got != firstStyle {
			t.Fatalf("unmodified KeyLeft did not switch back to %q (got %q)", firstStyle, got)
		}
		if h.a.homePage.sheet != "continue" {
			t.Fatalf("unmodified arrow keys unexpectedly closed homeSheet: sheet=%q", h.a.homePage.sheet)
		}

		// Verify KeyBack, BackShortcut, and Escape close homeSheet while staying in home edit mode.
		for _, tr := range modalBackTriggers() {
			if h.a.homePage.sheet != "continue" {
				act(func() { h.a.homePage.openSheet("continue") })()
				h.until("homeSheet reopen", func() bool { return h.a.homePage.sheet == "continue" && h.tt.HasText(zh.CommonDone()) })
			}
			h.tt.Key(tr.mods, tr.key)
			h.tt.Frame()
			h.tt.Frame()

			if h.a.homePage.sheet != "" {
				t.Fatalf("%s did not close homeSheet: sheet=%q", tr.name, h.a.homePage.sheet)
			}
			if !h.a.homePage.editing {
				t.Fatalf("%s exited home edit mode instead of only closing homeSheet", tr.name)
			}
		}
	})

	t.Run("detailInfoSheets_StillCloseOnBack", func(t *testing.T) {
		h := detailHarness(t, 2)
		d := h.a.detail
		sheets := []struct {
			name string
			flag *bool
		}{
			{"forecastSheet", &d.forecastSheet},
			{"catchUpSheet", &d.catchUpSheet},
			{"timelineSheet", &d.timelineSheet},
			{"bookmarksSheet", &d.bookmarksSheet},
		}
		for _, sh := range sheets {
			for _, tr := range modalBackTriggers() {
				act(func() { *sh.flag = true })()
				h.tt.Frame()
				h.tt.Frame()
				if !*sh.flag {
					t.Fatalf("%s did not open", sh.name)
				}

				h.tt.Key(tr.mods, tr.key)
				h.tt.Frame()
				h.tt.Frame()

				if *sh.flag {
					t.Fatalf("%s did not close %s", tr.name, sh.name)
				}
				if h.a.detail == nil {
					t.Fatalf("%s exited detail page while closing %s", tr.name, sh.name)
				}
			}
		}
	})
}

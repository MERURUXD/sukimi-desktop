package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func savedConfig(h *harness) *config {
	return loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json"))
}

// panelTab selects a Reading Settings tab.
func panelTab(h *harness, label string) {
	h.t.Helper()
	h.click(label)
	h.tt.Frame()
}

// panelClick scrolls an item into view before clicking, which is needed when the panel is shorter than the window.
// Click already hits a switch whose name matches the row. A second click on the right would flip it back.
func panelClick(h *harness, label string) {
	h.t.Helper()
	for range 20 {
		if r, ok := h.tt.Find(label); ok && r.Y > 60 && r.Y+r.H < 600 {
			h.click(label)
			return
		}
		h.tt.Wheel(ui.Point{X: 700, Y: 300}, 0, 120, false, 0)
		h.tt.Frame()
	}
	h.t.Fatalf("Could not scroll the panel to %q", label)
}

func TestReaderPrefsDefaults(t *testing.T) {
	var c config
	if c.readerFit() != "screen" || c.readerBg() != "auto" || c.readerTap() != "auto" || c.readerPreload() != 3 ||
		!c.autoNext() || !c.keepAwake() {
		t.Errorf("Unexpected defaults: %q %q %q %d %v %v", c.readerFit(), c.readerBg(), c.readerTap(), c.readerPreload(), c.autoNext(), c.keepAwake())
	}
	c = config{ReaderFit: "坏值", ReaderPreload: 99}
	if c.readerFit() != "screen" || c.readerPreload() != preloadMax {
		t.Errorf("Invalid values were not reset to defaults or clamped: %q %d", c.readerFit(), c.readerPreload())
	}
	if c.tapZones(false) != "lr" || c.tapZones(true) != "tb" {
		t.Error("Automatic tap zones should be left/right in paged mode and top/bottom in strip mode")
	}
}

func TestFitWidthScrollsBeforeTurning(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first page loaded", func() bool { return h.a.reader.pages[0].image != nil })
	h.tt.Key(0, ui.KeyZ)
	h.tt.Frame()
	r := h.a.reader
	if r.fit != "width" {
		t.Fatalf("Z did not switch to Fit Width: %q", r.fit)
	}
	h.until("Layout saved for this title", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" })
	_, height := r.shownSize()
	top := (height - r.viewH) / 2
	if r.panY != top {
		t.Fatalf("Tall page did not begin at the top: got %v, want %v", r.panY, top)
	}
	h.tt.Wheel(ui.Point{X: 500, Y: 400}, 0, 1, false, 0)
	h.tt.Frame()
	if r.index != 0 || r.panY >= top {
		t.Fatalf("Scrolling did not move the image down before turning: page %d, offset %v", r.index, r.panY)
	}
	r.panY = -top
	h.tt.Wheel(ui.Point{X: 500, Y: 400}, 0, 1, false, 0)
	h.until("Page turned on another scroll after reaching the bottom", func() bool { return h.at("第 1 话", "2 / 3") && r.pages[1].image != nil })
	if r.panY != top {
		t.Errorf("Turning the page did not reset to its top: %v", r.panY)
	}
}

func TestAutoNextOffStopsAtChapterEnd(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading, h.a.cfg.ReaderAutoNext = "ltr", "off"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
		h.tt.Frame()
	}
	h.until("Stops at the last page and offers Continue Reading", func() bool {
		return h.at("第 1 话", "3 / 3") && h.tt.HasText(zh.ReaderCrossContinue("第 2 话"))
	})
	h.tt.Key(0, ui.KeyBracketRight)
	h.until("Next chapter with ]", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyBracketLeft)
	h.until("Previous chapter with [", func() bool { return h.at("第 1 话", "1 / 3") })
}

func TestAutoNextOffStripDoesNotAppend(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading, h.a.cfg.ReaderAutoNext = "strip", "off"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.settle()
	h.settle()
	if n := len(h.a.reader.pages); n != 3 {
		t.Fatalf("Strip appended the next chapter with auto-advance off: %d pages", n)
	}
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabControls())
	h.until("settings panel", func() bool { return h.tt.HasText(zh.ReaderAutoNext()) })
	panelClick(h, zh.ReaderAutoNext())
	h.until("Next chapter appended after enabling auto-advance", func() bool { return len(h.a.reader.pages) == 6 })
	if !savedConfig(h).autoNext() {
		t.Error("Toggle setting was not persisted")
	}
}

func TestTapZonesTopBottomAndOff(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	fire := holdClicks(h)
	act(func() { h.a.setTapZones("tb") })()
	h.tt.Frame()
	h.tt.ClickAt(ui.Point{X: 500, Y: 560})
	fire()
	h.until("Next page by clicking the bottom", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.ClickAt(ui.Point{X: 500, Y: 120})
	fire()
	h.until("Previous page by clicking the top", func() bool { return h.at("第 1 话", "1 / 3") })
	act(func() { h.a.setTapZones("off") })()
	h.tt.Frame()
	h.tt.ClickAt(ui.Point{X: 500, Y: 560})
	h.tt.ClickAt(ui.Point{X: 100, Y: 400})
	fire()
	if h.a.reader.index != 0 {
		t.Error("Clicking still turned a page with tap zones off")
	}
}

func TestStripTapTurnsPage(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.settle()
	h.tt.ClickAt(ui.Point{X: 500, Y: 560})
	h.until("Next page by clicking the bottom", func() bool { return h.a.reader.index == 1 })
}

func TestReaderShortcutsSwitchModeAndDirection(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Key(0, ui.KeyD)
	h.until("D changes reading direction", func() bool { return h.a.reader.mode == "ltr" })
	h.tt.Key(0, ui.KeyM)
	h.until("M switches to long strip", func() bool { return h.a.reader.mode == "strip" })
	h.tt.Key(0, ui.KeyM)
	h.until("M switches to paged mode", func() bool { return h.a.reader.mode == "ltr" })
	h.tt.Key(0, ui.KeyRight)
	h.until("Page 2 after turning", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.Key(ui.Shift, ui.KeySpace)
	h.until("Previous page with Shift+Space", func() bool { return h.at("第 1 话", "1 / 3") })
}

// Two-page mode changes preload units from pages to screens in the reader panel and app settings.
func TestPreloadWordingFollowsDoublePage(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabControls())
	h.until("single-page preload uses pages", func() bool { return h.tt.HasText(zh.ReaderPreloadPages()) })
	act(func() { h.a.setDouble(true) })()
	h.until("settings panel uses screens", func() bool { return h.tt.HasText(zh.ReaderPreloadScreenCount()) })
	panelClick(h, zh.ReaderIncreasePreloadScreen())
	h.until("four screens preloaded", func() bool { return h.a.reader.preload == 4 })
	act(h.a.leaveReader)()
	h.until("back to the detail page", func() bool { return h.a.screen == screenMain })
	act(func() { h.a.setDouble(true) })() // The reader sets a per-manga override; app settings follow the global default.
	h.openSettings(zh.SettingsReading())
	scrollInto(h, zh.SettingsPreloadScreenCount())
	scrollInto(h, zh.ReaderIncreasePreloadScreen())
}

func TestPreloadStepperSaves(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabControls())
	h.until("settings panel", func() bool { return h.tt.HasText(zh.ReaderPreloadPages()) })
	panelClick(h, zh.ReaderIncreasePreload())
	h.until("Preload count set to 4 pages", func() bool { return h.a.reader.preload == 4 })
	if h.a.reader.preload != 4 || savedConfig(h).ReaderPreload != 4 {
		t.Errorf("The preload count did not change: %d", h.a.reader.preload)
	}
}

func TestBackgroundChoiceColorsReader(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabPicture())
	black := zh.ReaderBackgroundSwatch(zh.ReaderBackgroundBlack())
	h.until("settings panel", func() bool { return h.tt.HasText(black) })
	panelClick(h, black)
	h.tt.ClickAt(ui.Point{X: 500, Y: 400}) // Close the panel.
	h.settle()
	if got := h.tt.Image().RGBAAt(4, 350); !sameColor(got, s.Hex("#000000")) {
		t.Errorf("Reader background did not turn black: %v", got)
	}
	if h.a.readerOverrides()["bg"] != "black" || savedConfig(h).ReaderBg == "black" {
		t.Error("The background should be kept for this work only")
	}
}

func TestKeepAwakeAndFullScreenFollowReader(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	awake, full := 0, false
	h.a.shell.keepAwake = func() func() { awake++; return func() { awake-- } }
	h.a.shell.setFullScreen = func(v bool) { full = v }
	h.a.shell.fullScreen = func() bool { return full }
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	if awake != 1 {
		t.Fatalf("Opening the reader did not keep the display awake: %d", awake)
	}
	act(func() { h.a.setKeepAwake(false) })()
	if awake != 0 {
		t.Fatal("Turning the toggle off did not release keep-awake")
	}
	act(func() { h.a.setKeepAwake(true) })()
	h.a.leaveWindow()
	if awake != 0 {
		t.Fatal("Display stayed awake after the window was hidden in the tray")
	}
	h.a.backToWindow()
	if awake != 1 {
		t.Fatal("Restoring the window did not re-enable keep-awake")
	}
	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if !full {
		t.Fatal("F did not enter full screen")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	if awake != 0 || full {
		t.Errorf("Closing the reader did not restore state: keep-awake %d, full screen %v", awake, full)
	}
}

func TestSavePageWritesOriginalBytes(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	dir := t.TempDir()
	var asked mygo.SaveDialogOptions
	h.a.shell.saveCover = func(o mygo.SaveDialogOptions) (string, error) {
		asked = o
		return filepath.Join(dir, "页面.png"), nil
	}
	h.click(zh.ReaderSettings())
	h.until("settings panel", func() bool { return h.tt.HasText(zh.ReaderSavePage()) })
	h.click(zh.ReaderSavePage())
	h.until("saved status", func() bool { return h.tt.HasText(zh.ReaderPageSaved()) })
	if !strings.HasSuffix(asked.DefaultPath, "第1页.png") || !strings.Contains(asked.DefaultPath, "虚构作品 2") {
		t.Errorf("Unexpected default filename: %q", asked.DefaultPath)
	}
	got, err := os.ReadFile(filepath.Join(dir, "页面.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, []byte("\x89PNG")) {
		t.Error("Saved bytes did not match the original image")
	}
}

func TestReloadChapterKeepsPage(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Key(0, ui.KeyRight)
	h.until("page 2", func() bool { return h.at("第 1 话", "2 / 3") })
	h.until("current page loaded", func() bool { return h.a.reader.pages[1].image != nil })
	old := h.a.reader.pages[1].image
	h.a.reloadChapter()
	h.until("reload completed", func() bool {
		r := h.a.reader
		return r.activeReload == nil && r.pages[1].image != nil && r.pages[1].image != old
	})
	if !h.at("第 1 话", "2 / 3") {
		t.Error("Reloading did not keep the current page")
	}
}

func TestWidePageScrollsSideways(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.PageWidth, h.fake.PageHeight = 180, 90
	act(func() { h.a.cfg.Reading, h.a.cfg.ReaderFit = "rtl", "height" })()
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first page loaded", func() bool { return h.a.screen == screenReader && h.a.reader.pages[0].image != nil })
	h.tt.Frame()
	r := h.a.reader
	w, _ := r.shownSize()
	edge := (w - r.viewW) / 2
	if r.panX != -edge {
		t.Fatalf("The wide right-to-left page did not start at the right: got %v, want %v", r.panX, -edge)
	}
	h.tt.Wheel(ui.Point{X: 500, Y: 400}, 0, 1, false, 0)
	h.tt.Frame()
	if r.index != 0 || r.panX <= -edge {
		t.Fatalf("Vertical scrolling did not pan in the reading direction: page %d, offset %v", r.index, r.panX)
	}
}

func TestReadSettingsPicksSave(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabRead())
	fit := zh.SettingsPickerAria(zh.SettingsReaderFit(), zh.ReaderFitScreen())
	scrollInto(h, fit)
	pickMenu(h, fit, zh.ReaderFitOriginal())
	background := zh.SettingsPickerAria(zh.SettingsReadingBackground(), zh.ReaderBackgroundAuto())
	scrollInto(h, background)
	pickMenu(h, background, zh.ReaderBackgroundWhite())
	tap := zh.SettingsPickerAria(zh.SettingsTapZones(), zh.ReaderTapAutomatic())
	scrollInto(h, tap)
	pickMenu(h, tap, zh.ReaderTapVertical())
	more := zh.ReaderIncreasePreload()
	scrollInto(h, more)
	for range 3 {
		h.click(more)
		h.tt.Frame()
	}
	c := savedConfig(h)
	if c.readerFit() != "original" || c.readerBg() != "white" || c.readerTap() != "tb" || c.readerPreload() != 6 {
		t.Errorf("Reading settings did not persist: %q %q %q %d", c.readerFit(), c.readerBg(), c.readerTap(), c.readerPreload())
	}
}

func TestAutoNextOffTrimsAppendedChapterInStrip(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("Next chapter appended in strip mode", func() bool { return len(h.a.reader.pages) == 6 })
	act(func() { h.a.setAutoNext(false) })()
	h.tt.Frame()
	if n := len(h.a.reader.pages); n != 3 {
		t.Fatalf("Turning off auto-advance did not remove the appended chapter: %d pages", n)
	}
}

func TestExpiredSessionReleasesReaderState(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	awake, full := 0, false
	h.a.shell.keepAwake = func() func() { awake++; return func() { awake-- } }
	h.a.shell.setFullScreen = func(v bool) { full = v }
	h.a.shell.fullScreen = func() bool { return full }
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.a.toggleFullScreen()
	h.a.expired(h.a.gql())
	if awake != 0 || full {
		t.Errorf("Leaving the reader on session expiry did not restore state: keep-awake %d, full screen %v", awake, full)
	}
}

// Settings brightness and warmth use sliders like the reader panel. Pointer edits save on release; keyboard edits save immediately.
func TestReadSettingsFilterSliders(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabRead())
	scrollInto(h, zh.SettingsFilterWarmth())
	for _, label := range []string{zh.SettingsFilterBrightness(), zh.SettingsFilterWarmth()} {
		if _, ok := h.tt.AccessByRole(ui.RoleSlider, label); !ok {
			t.Fatalf("%s should be a slider", label)
		}
	}
	el, _ := h.tt.AccessByRole(ui.RoleSlider, zh.SettingsFilterBrightness())
	at := el.Bounds.Center()
	h.tt.PressButton(at, 0, 1)
	if savedConfig(h).bright() != 100 {
		t.Fatal("Configuration was written while dragging the brightness slider")
	}
	h.tt.ReleaseButton(at, 0)
	committed := savedConfig(h).bright()
	h.tt.Key(0, ui.KeyLeft)
	if savedConfig(h).bright() != committed-5 {
		t.Fatal("Adjusting brightness by keyboard did not commit immediately")
	}
	h.tt.Frame()
	saveShot(t, h, "read-settings-sliders.png")
	if b := savedConfig(h).bright(); b >= 100 || b < 30 || b%5 != 0 {
		t.Fatalf("Unexpected stored brightness after dragging: %d", b)
	}
	if !h.tt.HasText(strconv.Itoa(savedConfig(h).bright()) + "%") {
		t.Fatalf("Missing current percentage beside the slider; UI text: %q", h.tt.Texts())
	}
}

func TestReaderPanelPicksKeepPanelOpen(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	fit := zh.SettingsPickerAria(zh.SettingsReaderFit(), zh.ReaderFitScreen())
	h.until("settings panel", func() bool { return h.tt.HasText(fit) })
	pickMenu(h, fit, zh.ReaderFitWidth())
	h.until("change the fit mode", func() bool { return h.a.reader.fit == "width" })
	if !h.tt.HasText(zh.SettingsPickerAria(zh.SettingsReaderFit(), zh.ReaderFitWidth())) {
		t.Fatal("Picking a zoom fit mode closed the panel")
	}
	panelTab(h, zh.ReaderTabControls())
	tap := zh.SettingsPickerAria(zh.SettingsTapZones(), zh.ReaderTapAutomatic())
	for range 20 {
		r, _ := h.tt.Find(tap)
		if r.Y+r.H < 640 {
			break
		}
		h.tt.Scroll(ui.Point{X: r.X, Y: 400}, 0, 200)
		h.tt.Frame()
	}
	pickMenu(h, tap, zh.ReaderTapOff())
	if got := savedConfig(h).readerTap(); got != "off" {
		t.Fatalf("The tap zones chosen in the panel did not persist: %q", got)
	}
	saveShot(t, h, "reader-panel-picks.png")
}

// The panel stands on the dock, so its height must not change with the tab or the options shown, or controls would slip from under the pointer.
func TestReaderSettingsStayPutAcrossTabs(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Resize(1000, 860)
	h.settle()
	h.click(zh.ReaderSettings())
	h.until("settings open", func() bool { return h.a.reader.setMotion.phase == popOpen })
	h.settle()
	at := func(label string) float32 {
		t.Helper()
		rect, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("Missing %q; visible text: %q", label, h.tt.Texts())
		}
		return rect.Y
	}
	tab, foot := at(zh.ReaderTabPicture()), at(zh.ReaderWorkFollowsGlobal())
	for _, label := range []string{zh.ReaderTabPicture(), zh.ReaderTabControls(), zh.ReaderTabReading()} {
		panelTab(h, label)
		for _, d := range []time.Duration{50 * time.Millisecond, time.Second} {
			h.tt.Advance(d)
			if y := at(zh.ReaderTabPicture()); y != tab {
				t.Fatalf("%s moved the tabs from %v to %v", label, tab, y)
			}
			// Controls are global for every title, so the scope switch and its footer are left out there.
			if label == zh.ReaderTabControls() {
				if h.tt.HasText(zh.ReaderWorkFollowsGlobal()) || h.tt.HasText(zh.ReaderScopeGlobal()) {
					t.Fatalf("The controls tab still offers a scope: %q", h.tt.Texts())
				}
			} else if f := at(zh.ReaderWorkFollowsGlobal()); f != foot {
				t.Fatalf("%s moved the footer from %v to %v", label, foot, f)
			}
		}
	}
	double := at(zh.ReaderDoublePage())
	h.click(zh.ReaderDoublePage())
	h.until("two-page options", func() bool { return h.tt.HasText(zh.ReaderOffsetFirst()) })
	h.settle()
	if y := at(zh.ReaderDoublePage()); y != double {
		t.Fatalf("Turning on two pages moved its own switch from %v to %v", double, y)
	}
}

// Per-work Brightness and Warmth overrides in the reader panel keep single-line labels,
// full-height visible restore buttons, keyboard focus return on restore, and global-scope kept hints.
func TestReaderPanelFilterSlidersPerWorkLayout(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.settle()

	act(func() {
		h.a.readerScope = scopeWork
		h.a.readerTab = 1
		h.a.setFilters(80, 25, false, false)
		h.a.reader.pop = popSettings
	})()
	h.tt.Frame()
	h.settle()

	shotPrefix := os.Getenv("SUKIMI_SLIDER_SHOT_PREFIX")

	type viewCase struct {
		w, h   float32
		locale string
		dark   bool
	}
	cases := []viewCase{
		{860, 720, "zh-Hans", false},
		{860, 720, "zh-Hans", true},
		{860, 720, "en", false},
		{860, 720, "en", true},
		{1100, 720, "zh-Hans", false},
		{1100, 720, "en", true},
	}

	for _, tc := range cases {
		h.tt.Resize(tc.w, tc.h)
		h.tt.SetLocale(tc.locale)
		h.tt.SetDark(tc.dark)
		h.tt.Frame()
		h.settle()

		m := locales.In(tc.locale)
		if shotPrefix != "" && tc.w == 860 {
			theme := "light"
			if tc.dark {
				theme = "dark"
			}
			saveShot(t, h, fmt.Sprintf("%s-%s-%s-860x720.png", shotPrefix, tc.locale, theme))
		}

		tabsRect, ok := h.tt.Find(m.ReaderTabPicture())
		if !ok {
			t.Fatalf("%+v: missing picture tab", tc)
		}
		footerRect, ok := h.tt.Find(m.ReaderWorkOverrides(2))
		if !ok {
			t.Fatalf("%+v: missing per-work overrides footer", tc)
		}

		for _, item := range []struct {
			name  string
			label string
		}{
			{"bright", m.ReaderBrightness()},
			{"warm", m.ReaderWarmth()},
		} {
			labelRect, ok := h.tt.Find(item.label)
			if !ok {
				t.Fatalf("%+v: missing %s label %q", tc, item.name, item.label)
			}
			if labelRect.W < 60 || labelRect.H >= 26 {
				t.Errorf("%+v: %s label %q crushed or wrapped: W=%.1f H=%.1f (want W>=60, H<26)",
					tc, item.name, item.label, labelRect.W, labelRect.H)
			}

			sl, ok := h.tt.AccessByRole(ui.RoleSlider, item.label)
			if !ok {
				t.Fatalf("%+v: missing %s slider %q", tc, item.name, item.label)
			}
			if sl.Bounds.W < 200 {
				t.Errorf("%+v: %s slider too narrow: W=%.1f (want W>=200)", tc, item.name, sl.Bounds.W)
			}

			restoreTip := m.ReaderPrefRestore(prefValueText(m, h.a.cfg, []string{item.name}))
			btn, ok := h.tt.AccessByRole(ui.RoleButton, restoreTip)
			if !ok {
				t.Fatalf("%+v: missing %s restore button %q", tc, item.name, restoreTip)
			}
			if btn.Bounds.W < 29 || btn.Bounds.H < 29 {
				t.Errorf("%+v: %s restore button clipped: W=%.1f H=%.1f (want 30x30)",
					tc, item.name, btn.Bounds.W, btn.Bounds.H)
			}
			if btn.Bounds.Y < tabsRect.Y+tabsRect.H || btn.Bounds.Y+btn.Bounds.H > footerRect.Y {
				t.Errorf("%+v: %s restore button outside scroll viewport: btn=[%.1f, %.1f], viewport=[%.1f, %.1f]",
					tc, item.name, btn.Bounds.Y, btn.Bounds.Y+btn.Bounds.H, tabsRect.Y+tabsRect.H, footerRect.Y)
			}
		}
	}

	// Verify global scope still shows the kept-override hint directly below the slider.
	h.tt.Resize(860, 720)
	h.tt.SetLocale("zh-Hans")
	h.tt.SetDark(false)
	h.tt.Frame()
	h.click(zh.ReaderScopeGlobal())
	h.tt.Frame()
	keptBright := zh.ReaderPrefKept(prefValueText(zh, h.a.rc(), []string{"bright"}))
	if !h.tt.HasText(keptBright) {
		t.Fatalf("Global scope did not show kept-override hint %q", keptBright)
	}

	// Switch back to work scope and verify keyboard Enter on restore returns focus to the slider.
	h.click(zh.ReaderScopeWorkCount(2))
	h.tt.Frame()
	restoreBright := zh.ReaderPrefRestore(prefValueText(zh, h.a.cfg, []string{"bright"}))
	if err := h.tt.Focus(restoreBright); err != nil {
		t.Fatalf("focus bright restore button %q: %v", restoreBright, err)
	}
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if h.a.prefsOverridden("bright") {
		t.Fatal("Restoring brightness did not clear per-work override")
	}
	cur, ok := focusedAccess(h.tt)
	if !ok {
		t.Fatal("Focus was lost after restoring brightness")
	}
	if cur.Role != ui.RoleSlider || cur.Name != zh.ReaderBrightness() {
		t.Fatalf("Focus after restoring brightness moved to %v %q; want slider %q", cur.Role, cur.Name, zh.ReaderBrightness())
	}
}

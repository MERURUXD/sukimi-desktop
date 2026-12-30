package app

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func savePanelGlassShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_PANEL_GLASS_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tt.SetScale(2)
	tt.Frame()
	writePNG(t, filepath.Join(dir, name+".png"), tt.Image())
	tt.SetScale(1)
	tt.Frame()
}

// assertNonGlassFill verifies that in solid-glass mode on a white surface, a button's interior
// uses a subtle non-glass fill (darker than pure white) rather than paintSolid's pure white glass fill.
func assertNonGlassFill(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	box, ok := tt.Find(label)
	if !ok {
		t.Fatalf("button %q not found; visible text: %q", label, tt.Texts())
	}
	img := tt.Image()
	// Sample inside the left padding of the capsule, away from text glyphs and border.
	x := int(box.X + 7)
	y := int(box.Y + box.H/2)
	got := img.RGBAAt(x, y)
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	if rgbaDist(got, white) < 4 {
		t.Errorf("button %q at (%d,%d) has pure-white solid glass fill %v instead of subtle non-glass fill", label, x, y, got)
	}
}

func TestPanelGlassButtons_PickButtonNonGlassAndMorph(t *testing.T) {
	prevGlass := glassStyleNow
	glassStyleNow = glassSolid
	t.Cleanup(func() { glassStyleNow = prevGlass })

	resetEpoch()
	a := &app{}
	picked := "分页"
	tt := newTester(func() {
		themeScope(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff")), s.Padding(40), s.Gap(12), s.Align(s.Start)).Children(func() {
				a.pickButtonAt("mode", "阅读方式", picked, false, s.AnchorTopStart, []menuChoice{
					{label: "分页", checkable: true, on: true},
					{label: "长条", checkable: true},
				})
				a.pickButtonAtLive("mode-live", "缩放方式", func() string { return "适应页面" }, nil, s.AnchorTopStart, func() []menuChoice {
					return []menuChoice{
						{label: "适应页面", checkable: true, on: true},
						{label: "适应宽度", checkable: true},
					}
				})
			})
		})
	})
	defer tt.Close()
	setPrefs(tt, ui.Preferences{TextScale: 1})
	tt.Advance(time.Second)

	btnLabel := zh.SettingsPickerAria("阅读方式", "分页")
	liveLabel := zh.SettingsPickerAria("缩放方式", "适应页面")
	assertNonGlassFill(t, tt, btnLabel)
	assertNonGlassFill(t, tt, liveLabel)

	// Clicking the non-glass picker must still morph open its choice menu over the trigger.
	b, ok := tt.Find(btnLabel)
	if !ok {
		t.Fatalf("missing picker %q", btnLabel)
	}
	if err := tt.Click(btnLabel); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	requireCovers(t, tt, b, "阅读方式")
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
}

func TestPanelGlassButtons_ReaderPanelPickAndBookmarks(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.settle()

	// Add page bookmarks on current page (1) and page 3 using fictional reader data.
	r := h.a.reader
	st := r.stepOf(r.pages[0])
	st.d.chapters[st.d.indexOf(st.id)].pageMarks = []int{0, 2}
	h.a.bookmarks.revision++
	touch()
	h.settle()

	// Open the reader settings panel via keyboard focus.
	if err := h.tt.Focus(zh.ReaderSettings()); err != nil {
		t.Fatalf("focus settings trigger: %v", err)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("reader settings open", func() bool { return h.a.reader.pop == popSettings })
	h.tt.Advance(400 * time.Millisecond)
	h.tt.Frame()

	savePanelGlassShot(t, h.tt, "reader-panel-light")

	prevGlass := glassStyleNow
	glassStyleNow = glassSolid
	t.Cleanup(func() { glassStyleNow = prevGlass })
	touch()
	h.settle()

	modeBtn := zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.ReaderPaged())
	assertNonGlassFill(t, h.tt, modeBtn)

	// Clicking the mode picker must open the reading mode morph menu.
	if err := h.tt.Click(modeBtn); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if _, ok := h.tt.AccessByRole(ui.RoleMenu, zh.SettingsReadingMode()); !ok {
		t.Fatalf("clicking %q did not open reading mode menu", modeBtn)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()

	// Bookmark chips must be non-glass and preserve jump behavior.
	bm1 := zh.ReaderJumpToBookmark(1)
	bm3 := zh.ReaderJumpToBookmark(3)
	assertNonGlassFill(t, h.tt, bm1)
	assertNonGlassFill(t, h.tt, bm3)

	h.click(bm3)
	h.until("jumped to bookmarked page 3", func() bool {
		return h.a.reader != nil && h.a.reader.pages[h.a.reader.index].num == 2
	})
}

func TestPanelGlassButtons_SourcePrefSheet(t *testing.T) {
	h := prefsSheetHarness(t)
	h.settle()
	savePanelGlassShot(t, h.tt, "source-prefs-light")

	prevGlass := glassStyleNow
	glassStyleNow = glassSolid
	t.Cleanup(func() { glassStyleNow = prevGlass })
	touch()
	h.settle()

	picker := zh.SettingsPickerAria("图片质量", "retired")
	assertNonGlassFill(t, h.tt, picker)

	h.click(picker)
	h.until("source pref menu", func() bool { return len(h.a.menus) > 0 })
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
}

func TestPanelGlassButtons_TimelineFailedRetry(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("detail", func() bool { return h.a.detail != nil && h.a.detail.m != nil })
	h.settle()

	d := h.a.detail
	scope, _ := h.a.detailTimelineScope(d)
	h.a.timeline = &readingTimelineState{
		requestedScope: scope,
		activeScope:    scope,
		status:         timelineFailed,
		err:            func(m locales.Messages) string { return "虚构时间线载入失败" },
	}
	d.timelineSheet = true
	touch()
	h.until("timeline error shown", func() bool { return h.tt.HasText("虚构时间线载入失败") })
	h.settle()

	savePanelGlassShot(t, h.tt, "timeline-failed-light")

	prevGlass := glassStyleNow
	glassStyleNow = glassSolid
	t.Cleanup(func() { glassStyleNow = prevGlass })
	touch()
	h.settle()

	if _, ok := h.tt.AccessByRole(ui.RoleAlert, "虚构时间线载入失败"); !ok {
		t.Fatalf("timeline error should expose RoleAlert")
	}
	assertNonGlassFill(t, h.tt, zh.CommonRetry())
}

func TestPanelGlassButtons_TrackSheetRatingPicker(t *testing.T) {
	prevGlass := glassStyleNow
	glassStyleNow = glassSolid
	t.Cleanup(func() { glassStyleNow = prevGlass })

	resetEpoch()
	a := &app{cfg: loadConfig(t.TempDir())}
	tk := backend.Tracker{
		ID:     1,
		Name:   "FictionalTracker",
		Scores: []string{"0", "A", "B", "C"},
	}
	rec := backend.Track{ID: 10, TrackerID: 1, DisplayScore: "A"}
	tt := newTester(func() {
		themeScope(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff")), s.Padding(40)).Children(func() {
				a.trackScoreField(tk, rec, s.Hex("#3366ff"), s.Hex("#ffffff"), func(string) {})
			})
		})
	})
	defer tt.Close()
	setPrefs(tt, ui.Preferences{TextScale: 1})
	tt.Advance(time.Second)

	btnLabel := zh.SettingsPickerAria(zh.TrackingRating(), zh.TrackingScore("A"))
	assertNonGlassFill(t, tt, btnLabel)
}

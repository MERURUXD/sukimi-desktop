package app

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// requireCovers checks that the open panel lies over its trigger, sharing the button's top or bottom edge.
func requireCovers(t *testing.T, tt *ui.Tester, button ui.Rect, panel string) {
	t.Helper()
	box, ok := tt.Find(panel)
	if !ok {
		t.Fatalf("panel %q is not open; visible text: %q", panel, tt.Texts())
	}
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) <= 1 }
	if !near(box.Y, button.Y) && !near(box.Y+box.H, button.Y+button.H) {
		t.Errorf("panel %q at %+v does not cover its button at %+v", panel, box, button)
	}
	if box.X > button.X+1 || box.X+box.W < button.X+button.W-1 {
		t.Errorf("panel %q at %+v leaves part of its button at %+v uncovered", panel, box, button)
	}
}

func saveCoverShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("SUKIMI_MORPH_ARTIFACTS"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		tt.SetScale(2)
		tt.Frame()
		writePNG(t, filepath.Join(dir, name+".png"), tt.Image())
		tt.SetScale(1)
		tt.Frame()
	}
}

func (h *harness) requireOpensOver(button, panel, shot string) {
	h.t.Helper()
	b, ok := h.tt.Find(button)
	if !ok {
		h.t.Fatalf("no button %q; visible text: %q", button, h.tt.Texts())
	}
	h.click(button)
	h.settle()
	saveCoverShot(h.t, h.tt, shot)
	requireCovers(h.t, h.tt, b, panel)
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
}

// rebuiltMenu mounts a menu button that every touch, its own click included, rebuilds.
func rebuiltMenu(t *testing.T, at s.Anchor) (*app, *ui.Tester) {
	t.Helper()
	resetEpoch()
	a := &app{}
	tt := newTester(func() {
		themeScope(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#efefef")), s.Padding(300, 400), s.Align(s.Start)).Children(func() {
				ui.Dynamic(func() {
					epoch.Get()
					a.pickButtonAt("rebuilt", "排序", "最近更新", false, at, []menuChoice{{label: "最近更新", on: true}, {label: "作品名称"}, {label: "未读数量"}})
				})
			})
		})
	})
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{TextScale: 1})
	tt.Advance(time.Second)
	return a, tt
}

func TestRebuiltMenuButtonIsCovered(t *testing.T) {
	button := zh.SettingsPickerAria("排序", "最近更新")
	for name, at := range map[string]s.Anchor{
		"top start": s.AnchorTopStart, "top": s.AnchorTop, "top end": s.AnchorTopEnd,
		"bottom start": s.AnchorBottomStart, "bottom": s.AnchorBottom, "bottom end": s.AnchorBottomEnd,
	} {
		t.Run(name, func(t *testing.T) {
			_, tt := rebuiltMenu(t, at)
			b, _ := tt.Find(button)
			for _, open := range []func(){
				func() { _ = tt.Click(button) },
				func() { _ = tt.Focus(button); tt.Key(0, ui.KeyEnter) },
			} {
				open()
				tt.Advance(time.Second)
				requireCovers(t, tt, b, "排序")
				tt.Key(0, ui.KeyEscape)
				tt.Advance(time.Second)
			}
		})
	}
}

// A menu may open together with a button that has never been laid out, such as the next word of a new shelf rule.
func TestMenuOpenedWithNewButtonCoversIt(t *testing.T) {
	resetEpoch()
	show := false
	a := &app{menus: map[string]*choiceMenu{"new": {open: true, hi: -1}}}
	tt := newTester(func() {
		themeScope(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(300, 400), s.Align(s.Start)).Children(func() {
				ui.Show(live(func() bool { return show }), func() {
					a.pickButtonAt("new", "排序", "最近更新", false, s.AnchorTopStart, []menuChoice{{label: "最近更新", on: true}, {label: "作品名称"}})
				})
			})
		})
	})
	defer tt.Close()
	setPrefs(tt, ui.Preferences{TextScale: 1})
	act(func() { show = true })()
	tt.Advance(time.Second)
	b, ok := tt.Find(zh.SettingsPickerAria("排序", "最近更新"))
	if !ok {
		t.Fatalf("no button; visible text: %q", tt.Texts())
	}
	requireCovers(t, tt, b, "排序")
}

// Rebuilding the button while its menu shows, such as when a save completes, must not blink the menu or the button.
func TestRebuiltMenuButtonKeepsMorph(t *testing.T) {
	button := zh.SettingsPickerAria("排序", "最近更新")
	diff := func(a, b *image.RGBA) (n int) {
		for y := a.Rect.Min.Y; y < a.Rect.Max.Y; y++ {
			for x := a.Rect.Min.X; x < a.Rect.Max.X; x++ {
				if rgbaDist(a.RGBAAt(x, y), b.RGBAAt(x, y)) > 60 {
					n++
				}
			}
		}
		return n
	}
	for _, tc := range []struct {
		name  string
		close bool
		wait  time.Duration
	}{{"opening", false, 80 * time.Millisecond}, {"open", false, time.Second}, {"closing", true, 48 * time.Millisecond}} {
		t.Run(tc.name, func(t *testing.T) {
			frames := func(rebuild bool) (out []*image.RGBA) {
				_, tt := rebuiltMenu(t, s.AnchorTopStart)
				_ = tt.Click(button)
				tt.MoveTo(ui.Point{X: 20, Y: 20})
				if tc.close {
					tt.Advance(time.Second)
					tt.Key(0, ui.KeyEscape)
				}
				tt.Advance(tc.wait)
				out = append(out, tt.Image())
				if rebuild {
					touch()
				}
				for range 4 {
					tt.Frame()
					out = append(out, tt.Image())
				}
				return out
			}
			want, got := frames(false), frames(true)
			for i := range want {
				// The rebuilt panel may trail by a frame, so accept either neighbor.
				n := diff(got[i], want[i])
				if i > 0 {
					n = min(n, diff(got[i], want[i-1]))
				}
				if n > 150 {
					t.Errorf("frame %d after the rebuild differs from the undisturbed morph in %d pixels", i, n)
				}
			}
		})
	}
}

func TestSettingsSourceMarkMenuCoversButton(t *testing.T) {
	h := nsfwHarness(t, nil)
	h.openSettings(zh.SettingsTabLook())
	h.until("marking entry point", func() bool { return h.tt.HasText(zh.SettingsNSFWMarks()) })
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.tt.Frame()
	h.click(zh.SettingsNSFWMarks())
	h.until("source list", func() bool { return h.tt.HasText(zh.LibraryAllSourceNSFW()) })
	h.settle()
	h.requireOpensOver(zh.SettingsPickerAria("MangaHarbor", zh.SettingsSourceFollowDefault()), "MangaHarbor", "settings-source-mark")
}

func TestBrowseMenusCoverButtons(t *testing.T) {
	h := browseHarness(t)
	h.settle()
	all := zh.BrowseLanguageFilter(zh.BrowseAllLanguages())
	h.requireOpensOver(all, zh.BrowseChooseLanguage(), "browse-language")

	// Closing the menu returns focus to its trigger, which would keep the toolbar row mounted off-screen after scrolling.
	if err := h.tt.Focus(zh.NavLibrary()); err != nil {
		t.Fatal(err)
	}
	h.tt.Resize(testerW, 320)
	h.settle()
	h.tt.Wheel(ui.Point{X: 600, Y: 200}, 0, 4000, false, 0)
	browseTab := zh.SettingsPickerAria(zh.BrowseContent(), zh.BrowseSourcesTab())
	h.until("browse island", func() bool { return h.hasNamed(browseTab) })
	h.settle()
	h.requireOpensOver(browseTab, zh.BrowseContent(), "browse-island-tab")
	h.requireOpensOver(all, zh.BrowseChooseLanguage(), "browse-island-language")
}

func TestSourceIslandMenuCoversButton(t *testing.T) {
	h := browseHarness(t)
	openSourceWithCovers(t, h)
	h.tt.Resize(testerW, 420)
	h.settle()
	h.tt.Wheel(ui.Point{X: 600, Y: 300}, 0, 4000, false, 0)
	sourceTab := zh.SettingsPickerAria(zh.BrowseSourceList(), h.a.browse.open.tabs(zh)[0])
	h.until("source island", func() bool { return h.hasNamed(sourceTab) })
	h.settle()
	h.requireOpensOver(sourceTab, zh.BrowseSourceList(), "source-island-tab")
}

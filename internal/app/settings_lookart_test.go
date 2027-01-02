package app

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// pickLook clicks a pictured option on the Appearance tab.
func pickLook(h *harness, label string) {
	h.t.Helper()
	for range 20 {
		n, ok := h.tt.AccessByRole(ui.RoleRadio, label)
		if !ok {
			h.t.Fatalf("missing option %q; visible text: %q", label, h.tt.Texts())
		}
		b := n.Bounds
		if b.Y > 60 && b.Y+b.H < 660 {
			h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
			h.tt.Frame()
			return
		}
		by := float32(120)
		if b.Y <= 60 {
			by = -by
		}
		h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, by)
		h.tt.Frame()
	}
	h.t.Fatalf("could not scroll %q into view", label)
}

// clickSwitch clicks a switch in view, whatever the size of the window.
func clickSwitch(h *harness, label string) {
	h.t.Helper()
	n, ok := h.tt.AccessByRole(ui.RoleSwitch, label)
	if !ok {
		h.t.Fatalf("missing switch %q; visible text: %q", label, h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
	h.tt.Frame()
}

func lookHarness(t *testing.T) *harness {
	t.Helper()
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	h := libraryUIHarness(t)
	h.openSettings(zh.SettingsTabLook())
	h.settle()
	return h
}

func TestLookChoicesAreRadioGroups(t *testing.T) {
	h := lookHarness(t)
	var got []string
	h.a.setAppearance = func(s mygo.ThemeSource) { got = append(got, string(s)) }
	if _, ok := h.tt.AccessByRole(ui.RoleRadioGroup, zh.SettingsAppearance()); !ok {
		t.Errorf("%q is not a radio group", zh.SettingsAppearance())
	}
	checked := func(want string, all ...string) {
		t.Helper()
		for _, label := range all {
			if n, ok := h.tt.AccessByRole(ui.RoleRadio, label); !ok || n.Checked != (label == want) {
				t.Errorf("option %q: found=%v checked=%v, chosen should be %q", label, ok, n.Checked, want)
			}
		}
	}
	themes := []string{zh.SettingsAppearanceSystem(), zh.SettingsAppearanceLight(), zh.SettingsAppearanceDark()}
	checked(themes[0], themes...)

	// The option already chosen does nothing, unless the sidebar's button overrides it for this run.
	pickLook(h, themes[0])
	if len(got) != 0 {
		t.Errorf("choosing the current theme applied %q", got)
	}
	act(func() { h.a.themeOverride = "dark" })()
	pickLook(h, themes[0])
	if h.a.themeOverride != "" || len(got) != 1 {
		t.Errorf("choosing the system theme should drop the override %q: calls %q", h.a.themeOverride, got)
	}

	// The arrows move within the group and Space chooses.
	h.tt.Key(0, ui.KeyRight)
	h.tt.Frame()
	if n, ok := focusedAccess(h.tt); !ok || n.Name != themes[1] {
		t.Fatalf("Right should move to %q, focus is on %q", themes[1], n.Name)
	}
	h.tt.Key(0, ui.KeySpace)
	h.tt.Frame()
	if savedConfig(h).Appearance != "light" {
		t.Errorf("Space did not choose the light theme: %q", savedConfig(h).Appearance)
	}
	checked(themes[1], themes...)
}

// The cards go below the name in the narrowest window, in one row and within it.
func TestLookChoicesFitNarrowWindow(t *testing.T) {
	h := lookHarness(t)
	for _, tag := range []string{"zh-Hans", "en"} {
		m := locales.In(tag)
		h.tt.SetLocale(tag)
		h.tt.Resize(860, 900)
		h.settle()
		var y float32
		for i, label := range []string{m.SettingsAppearanceSystem(), m.SettingsAppearanceLight(), m.SettingsAppearanceDark()} {
			n, ok := h.tt.AccessByRole(ui.RoleRadio, label)
			if !ok {
				t.Fatalf("%s: missing %q", tag, label)
			}
			if i == 0 {
				y = n.Bounds.Y
			}
			if n.Bounds.Y != y || n.Bounds.X < sideRoom || n.Bounds.X+n.Bounds.W > 860-shelfRight {
				t.Errorf("%s: card %q is out of place: %v", tag, label, n.Bounds)
			}
		}
	}
}

func TestGlassChoiceExplainsForcedSolid(t *testing.T) {
	h := lookHarness(t)
	if h.tt.HasText(zh.SettingsGlassStyleForcedSolid()) {
		t.Fatal("the note should only show when the system forces the solid material")
	}
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true, ReduceTransparency: true})
	h.settle()
	if !h.tt.HasText(zh.SettingsGlassStyleForcedSolid()) {
		t.Errorf("no reason for the identical materials; visible text: %q", h.tt.Texts())
	}
}

// The library here has a work hidden from Home and one that Home shows with its cover blurred.
func TestLookWorksRespectPrivacy(t *testing.T) {
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(3)): "1"})
	ids := func(skip func(*manga) bool) (got []int) {
		for _, m := range h.a.lookWorks(9, skip) {
			got = append(got, m.id)
		}
		slices.Sort(got)
		return got
	}
	h.a.mangaByID(3).read = time.Now().UnixMilli() * 2 // The last read, so that it would come first.
	h.a.cfg.NSFWHide = ""
	if got := ids(nil); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("a hidden work reached the previews: %v", got)
	}
	h.a.cfg.NSFWHide = "off"
	h.a.cfg.setNSFWBlur(true)
	if got := ids(nil); !slices.Equal(got, []int{1, 2, 3}) {
		t.Errorf("a shown work is missing: %v", got)
	}
	if got := ids(h.a.nsfwBlurred); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("a blurred cover reached pictures that cannot blur it: %v", got)
	}
	if m := h.a.lookSubject(); m == nil || m.id == 3 {
		t.Errorf("the detail preview should prefer a work with a clear cover: %v", m)
	}
	h.a.marks.noUser = true // The marks are unknown, so any work may be a marked one.
	h.a.cfg.NSFWHide = ""
	if h.a.homeHidePending() {
		if got := ids(nil); len(got) != 0 {
			t.Errorf("works showed before their marks were known: %v", got)
		}
	}
}

func TestLookWorksOrder(t *testing.T) {
	a := &app{cfg: &config{}, nsfwRevealed: true}
	for i, read := range []int64{0, 5, 0, 9, 5, 7} {
		a.mangas = append(a.mangas, &manga{id: i + 1, read: read})
	}
	var got []int
	for _, m := range a.lookWorks(4, nil) {
		got = append(got, m.id)
	}
	if !slices.Equal(got, []int{4, 6, 2, 5}) {
		t.Errorf("the last read should come first: %v", got)
	}
}

func TestDetailPreview(t *testing.T) {
	h := lookHarness(t)
	m := h.a.lookSubject()
	if m == nil || h.a.lookDetail == nil || h.a.lookDetail.m != m || !h.tt.HasText(m.title) {
		t.Fatalf("the preview does not show %v; visible text: %q", m, h.tt.Texts())
	}
	if h.a.detail != nil {
		t.Error("the preview opened a detail page")
	}
	h.a.resetSession()
	if h.a.lookDetail != nil {
		t.Error("the preview kept a work of the last session")
	}
}

// The strip has every cell whatever is known about the work, in either language and at any width.
func TestDetailPreviewStripIsComplete(t *testing.T) {
	h := lookHarness(t)
	for _, tag := range []string{"zh-Hans", "en"} {
		m := locales.In(tag)
		h.tt.SetLocale(tag)
		for _, w := range []float32{860, 1100, 1600} {
			h.tt.Resize(w, 1600)
			h.settle()
			for _, label := range []string{m.DetailForecastNextLabel(), m.DetailCatchUpTitle(), m.DetailTimelineLabel(), m.DetailBookmarksCount(len(lookBookmarks)), m.SimilarTitle()} {
				if !h.tt.HasText(label) {
					t.Errorf("%s at %v: the strip lacks %q", tag, w, label)
				}
			}
		}
	}
	for _, w := range []float32{568, 728} { // The narrowest window and the default one.
		if f := (&stripMemory{}).arrange(lookStripFace(h.a.detailNow(), 1, zh), w, zh); f.narrow {
			t.Errorf("the strip takes two rows at a width of %v", w)
		}
	}
	f := (&stripMemory{}).arrange(lookStripFace(h.a.detailNow(), 1, zh), 1600, zh)
	if f.form != stripWide || f.chart != [stripCellCount]bool{true, true, true} {
		t.Errorf("a wide strip should draw each chart: form %v, charts %v", f.form, f.chart)
	}
}

// The page left open is the one shown, and the preview leaves its data alone.
func TestDetailPreviewUsesOpenDetail(t *testing.T) {
	h := detailHarness(t, 6)
	d, tl := h.a.detail, h.a.readingTimeline()
	scope, flow := tl.activeScope, d.flowTime
	h.openSettings(zh.SettingsTabLook())
	h.settle()
	if h.a.detail != d || h.a.readingTimeline().activeScope != scope || d.flowTime != flow {
		t.Error("the preview changed the open page")
	}
	if m := h.a.lookSubject(); m != d.m {
		t.Errorf("the preview should show the open page, got %v", m)
	}
}

// The wheel scrolls the library in the preview once the pointer was moved there. A preview that a scroll of the page brings under a
// resting pointer leaves the wheel to the page, also after a pause.
func TestGlassPreviewScrolls(t *testing.T) {
	h := lookHarness(t)
	h.tt.Resize(1000, 700)
	h.settle()
	row := func() float32 {
		t.Helper()
		n, ok := h.tt.AccessByRole(ui.RoleSwitch, zh.SettingsGlassReflect())
		if !ok {
			t.Fatal("missing the switch below the preview")
		}
		return n.Bounds.Y
	}
	wheel := func(at ui.Point, dy float32) (page float32) {
		was := row()
		h.tt.Wheel(at, 0, dy, true, 0)
		h.settle()
		return was - row()
	}
	center := func() float32 { return row() - settingsRowMinH - lookGlassH/2 }

	// The pointer rests below the preview as the page scrolls back up, and the preview comes to it.
	at := ui.Point{X: 700, Y: center() - 60}
	h.tt.MoveTo(ui.Point{X: 700, Y: 100})
	h.settle()
	if got := wheel(ui.Point{X: 700, Y: 100}, 120); got != 120 {
		t.Fatalf("the page scrolled by %v", got)
	}
	at.Y = center() + lookGlassH/2 + 40 // On the rows below.
	h.tt.MoveTo(at)
	h.settle()
	for i := range 4 {
		if got := wheel(at, -30); got != -30 {
			t.Fatalf("turn %d of the wheel moved the page by %v", i, got)
		}
		h.tt.Advance(time.Second) // The next turn is a gesture of its own.
	}
	if d := at.Y - center(); d > lookGlassH/2 || d < -lookGlassH/2 {
		t.Fatalf("the pointer is not over the preview: %v off its center", d)
	}
	h.tt.MoveTo(ui.Point{X: at.X + 2, Y: at.Y}) // A nudge is no aim.
	h.tt.MoveTo(ui.Point{X: at.X + 4, Y: at.Y})
	at.X += 4
	if got := wheel(at, 30); got != 30 {
		t.Errorf("the page moved by %v after a nudge", got)
	}

	for _, x := range []float32{at.X, h.a.sideRoom() + 60} { // Over the covers and over the glass.
		at := ui.Point{X: x, Y: center()}
		h.tt.MoveTo(ui.Point{X: x + 1, Y: at.Y - 20})
		h.tt.MoveTo(at)
		h.settle()
		before := slices.Clone(cropDIP(h.tt, 1000, 480, at.Y-10, 200, 20).Pix)
		if got := wheel(at, 40); got != 0 {
			t.Errorf("at %v the page moved by %v, not the covers", x, got)
		}
		if slices.Equal(before, cropDIP(h.tt, 1000, 480, at.Y-10, 200, 20).Pix) {
			t.Errorf("at %v the covers did not move", x)
		}
	}
	// The covers go round either way, so the page never takes over, and a full turn shows the same picture.
	at = ui.Point{X: h.a.sideRoom() + 60, Y: center()}
	picture := func() []uint8 {
		return slices.Clone(cropDIP(h.tt, 1000, 420, center()-lookGlassH/2+20, 380, lookGlassH-40).Pix)
	}
	before := picture()
	for _, dy := range []float32{lookLoopH, lookLoopH, lookLoopH, -5 * lookLoopH} {
		if got := wheel(at, dy); got != 0 {
			t.Errorf("a turn of %v moved the page by %v", dy, got)
		}
		if !slices.Equal(before, picture()) {
			t.Errorf("a turn of %v shows other covers", dy)
		}
	}
	for y := float32(0); y < lookLoopH; y += 50 { // Covers fill the view wherever it stops, the seam included.
		wheel(at, 50)
		if got := lumaRange(h.tt.Image(), 1000, ui.Rect{X: h.a.sideRoom() + 230, Y: center() - 80, W: 60, H: 160}); got < 20 {
			t.Errorf("a gap %v into the turn: contrast %d", y, got)
		}
	}
	wheel(at, (lookLoops/8+2)*lookLoopH)
	before = picture()
	h.tt.MoveTo(ui.Point{X: 20, Y: 20})
	h.settle()
	if !slices.Equal(before, picture()) {
		t.Error("the covers jumped as the pointer left")
	}
}

// The backdrop rests while the page scrolls, so that the preview moves as one picture, and goes on afterwards.
func TestDetailPreviewRestsWhileScrolling(t *testing.T) {
	h := lookShelf(t)
	h.openSettings(zh.SettingsTabLook())
	h.tt.Resize(1000, 700)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	scrollInto(h, zh.SettingsFlowBackdrop())
	h.settle()
	d := h.a.lookDetail
	at := ui.Point{X: 700, Y: 300}
	dy := float32(-2)
	h.tt.Scroll(at, 0, dy)
	h.tt.Frame()
	h.tt.Frame()
	was := d.flowTime
	for range 10 {
		h.tt.Scroll(at, 0, dy)
		h.tt.Frame()
	}
	if d.flowTime != was {
		t.Error("the backdrop moved while the page scrolled")
	}
	h.tt.Advance(time.Second)
	h.tt.Advance(time.Second)
	if d.flowTime <= was {
		t.Error("the backdrop did not go on after the page came to rest")
	}
}

// The flowing backdrop has the display refresh 30 times a second (AnimationFrameRate), also between two moves of a touchpad, which stutters.
// So it rests while the preview of the glass scrolls too.
func TestBackdropRestsWhileGlassPreviewScrolls(t *testing.T) {
	h := lookShelf(t)
	h.openSettings(zh.SettingsTabLook())
	h.tt.Resize(1000, 1100) // Both previews show.
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.settle()
	n, ok := h.tt.AccessByRole(ui.RoleSwitch, zh.SettingsGlassReflect())
	if !ok {
		t.Fatal("missing the switch below the preview")
	}
	at := ui.Point{X: 700, Y: n.Bounds.Y - settingsRowMinH - lookGlassH/2}
	h.tt.MoveTo(ui.Point{X: at.X, Y: at.Y - 20})
	h.tt.MoveTo(at)
	h.tt.Advance(time.Second)
	d := h.a.lookDetail
	step := func() {
		h.tt.Wheel(at, 0, 6, true, 0)
		h.tt.Advance(time.Second / 120)
	}
	for range 6 { // The last frame it asked for is still to come.
		step()
	}
	was := d.flowTime
	for range 30 {
		step()
	}
	if d.flowTime != was {
		t.Error("the backdrop moved while the covers scrolled")
	}
	h.tt.Advance(time.Second)
	h.tt.Advance(time.Second)
	if d.flowTime <= was {
		t.Error("the backdrop did not go on after the scroll")
	}
}

func TestLookPreviewsWithoutWorks(t *testing.T) {
	h := lookHarness(t)
	act(func() { h.a.mangas = nil })()
	h.settle()
	if !h.tt.HasText(zh.SettingsDetailPreviewEmpty()) {
		t.Errorf("nothing explains the missing preview; visible text: %q", h.tt.Texts())
	}
}

// Each setting has to change the preview above it, and turning it back has to restore it.
func TestLookPreviewsFollowSettings(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	h := lookHarness(t)
	const width = 860
	h.tt.Resize(width, 1000)
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true}) // Keep the backdrop still, so that only a setting moves pixels.
	h.settle()
	snap := func() *image.RGBA {
		h.tt.Advance(time.Second)
		h.tt.Frame()
		img := *h.tt.Image()
		img.Pix = slices.Clone(img.Pix)
		return &img
	}
	row := func(label string) ui.Rect {
		t.Helper()
		n, ok := h.tt.AccessByRole(ui.RoleSwitch, label)
		if !ok {
			t.Fatalf("missing switch %q", label)
		}
		return n.Bounds
	}
	diff := func(a, b *image.RGBA, top, bottom float32) (n int) {
		scale := float32(a.Rect.Dy()) / 1000
		for y := int(top * scale); y < int(bottom*scale); y++ {
			for x := range a.Rect.Dx() {
				if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
					n++
				}
			}
		}
		return n
	}
	// The row of the material is between the preview and this one.
	at := row(zh.SettingsGlassReflect()).Y
	top, bottom := at-settingsRowMinH-lookGlassH, at-1.5*settingsRowMinH
	// Shade the full band compared by diff, with a pixel to spare for rounding.
	sampleGlassClips(t, padClip(ui.Rect{Y: top, W: width, H: bottom - top}, 1))
	for _, label := range []string{zh.SettingsGlassReflect(), zh.SettingsTopBlur()} {
		off := snap()
		clickSwitch(h, label)
		if n := diff(off, snap(), top, bottom); n < 20 {
			t.Errorf("%s: only %d pixels of the preview changed", label, n)
		}
		clickSwitch(h, label)
		if n := diff(off, snap(), top, bottom); n != 0 {
			t.Errorf("%s: %d pixels differ after turning it back", label, n)
		}
	}
}

func TestDetailPreviewFlowAndStrip(t *testing.T) {
	h := lookShelf(t)
	h.openSettings(zh.SettingsTabLook())
	h.tt.Resize(1100, 2400)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.until("cover of the preview", func() bool { return h.a.lookDetail != nil && h.a.lookDetail.m.palette.ok })
	d := h.a.lookDetail
	moves := func() bool {
		was := d.flowTime
		h.tt.Advance(time.Second)
		h.tt.Frame()
		return d.flowTime > was
	}
	if !moves() {
		t.Error("the backdrop of the preview does not move")
	}
	clickSwitch(h, zh.SettingsFlowBackdrop())
	h.tt.Frame()
	if moves() {
		t.Error("the backdrop kept moving after it was turned off")
	}
	at := func() float32 {
		n, ok := h.tt.AccessByRole(ui.RoleSwitch, zh.SettingsDetailInfoStrip())
		if !ok {
			t.Fatal("missing the switch of the info strip")
		}
		return n.Bounds.Y
	}
	for _, w := range []float32{1100, 860} { // The strip takes more rows in the narrow window.
		h.tt.Resize(w, 2400)
		h.settle()
		was := at()
		for range 2 {
			clickSwitch(h, zh.SettingsDetailInfoStrip())
			h.settle()
			if got := at(); got != was {
				t.Errorf("width %v: the switch moved from under the pointer: %v to %v", w, was, got)
			}
		}
	}
}

// lookShelf is a library of fictional works with covers and some history.
func lookShelf(t *testing.T) *harness {
	t.Helper()
	b := unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话", 1, 24), read: numbered("第%d话", 1, 9)},
		unifiedSource{source: "星火书社", title: "长夜行", chapters: numbered("第%d话", 1, 20), read: numbered("第%d话", 1, 3)},
		unifiedSource{source: "星火书社", title: "群星之歌", chapters: numbered("第%d话", 1, 6), read: numbered("第%d话", 1, 1)},
		unifiedSource{source: "竹林书屋", title: "雾港来信", chapters: numbered("第%d话", 1, 30)},
		unifiedSource{source: "青空漫画", title: "白昼航线", chapters: numbered("第%d话", 1, 12), read: numbered("第%d话", 1, 12)},
		unifiedSource{source: "青空漫画", title: "山间邮局", chapters: numbered("第%d话", 1, 8)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%d话", 1, 12)},
	)
	day := int64(24 * time.Hour / time.Millisecond)
	for k := range 9 {
		b = withHistory(b, 0, k, 1_780_000_000_000+int64(k)*day)
	}
	b = withHistory(b, 1, 2, 1_779_500_000_000)
	b = withHistory(b, 2, 0, 1_779_000_000_000)
	b = withHistory(b, 4, 11, 1_778_000_000_000)
	w := newWorkShelf(t, b, []int{0, 6})
	w.until("NSFW marks applied", w.a.nsfwKnown)
	covers := map[string][3]color.RGBA{
		"潮汐之间": {{38, 96, 140, 255}, {120, 196, 214, 255}, {250, 214, 150, 255}},
		"长夜行":  {{46, 52, 74, 255}, {14, 16, 24, 255}, {230, 196, 110, 255}},
		"群星之歌": {{84, 60, 150, 255}, {190, 130, 210, 255}, {250, 224, 170, 255}},
		"雾港来信": {{200, 210, 214, 255}, {120, 136, 146, 255}, {70, 84, 96, 255}},
		"白昼航线": {{250, 196, 120, 255}, {220, 96, 70, 255}, {255, 240, 200, 255}},
		"山间邮局": {{70, 130, 96, 255}, {176, 206, 130, 255}, {250, 244, 220, 255}},
	}
	act(func() {
		for _, m := range w.a.mangas {
			if c, ok := covers[m.title]; ok {
				img := shotCoverImage(c[0], c[1], c[2])
				m.image, m.requested, m.coverFailed = ui.NewBitmap(img), true, false
				m.hue, m.sat, m.tinted = coverTint(img)
				m.palette = coverPalette(img)
			}
		}
	})()
	return w.harness
}

// Set SUKIMI_LOOK_VIDEO to a directory to record the Appearance tab at normal speed with internal/tools/record. It needs ffmpeg.
func TestLookSettingsVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_LOOK_VIDEO")
	if dir == "" {
		t.Skip("run only when exporting the preview video")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h := lookShelf(t)
	h.openSettings(zh.SettingsTabLook())
	h.tt.Resize(1100, 1360)
	h.a.setAppearance = func(s mygo.ThemeSource) { h.tt.SetDark(s == mygo.ThemeDark) }
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Advance(time.Second)
	tmp, n := t.TempDir(), 0
	still := func(name string) {
		h.tt.Advance(2 * time.Second)
		h.tt.Frame()
		writePNG(t, filepath.Join(dir, name+".png"), h.tt.Image())
	}
	for _, w := range []float32{860, 1280} {
		h.tt.Resize(w, 1360)
		for _, dark := range []bool{false, true} {
			h.tt.SetDark(dark)
			still(fmt.Sprintf("look-%v-dark-%v", w, dark))
		}
	}
	h.tt.SetDark(false)
	h.tt.SetLocale("en")
	still("look-1280-en")
	h.tt.SetLocale("zh-Hans")
	h.tt.Resize(1100, 1360)
	still("look-1100")
	play := func(frames int) {
		for i := range 2 * frames {
			h.tt.Frame()
			if i%2 == 1 { // Tester.Frame moves 16 ms, and the video keeps every other one.
				writePNG(t, filepath.Join(tmp, fmt.Sprintf("%04d.png", n)), h.tt.Image())
				n++
			}
		}
	}
	click := func(role ui.AccessRole, label string) {
		b, ok := h.tt.AccessByRole(role, label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		h.tt.ClickAt(ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2})
		play(24)
	}
	play(16)
	if n, ok := h.tt.AccessByRole(ui.RoleSwitch, zh.SettingsGlassReflect()); ok {
		at := ui.Point{X: 800, Y: n.Bounds.Y - settingsRowMinH - lookGlassH/2}
		h.tt.MoveTo(ui.Point{X: at.X, Y: at.Y - 20})
		h.tt.MoveTo(at)
		for i := range 60 {
			dy := float32(5)
			if i >= 30 {
				dy = -dy
			}
			h.tt.Scroll(at, 0, dy)
			play(1)
		}
	}
	for _, label := range []string{zh.SettingsGlassReflect(), zh.SettingsTopBlur(), zh.SettingsFlowBackdrop(), zh.SettingsDetailInfoStrip()} {
		click(ui.RoleSwitch, label)
		click(ui.RoleSwitch, label)
	}
	menu := func(from, to string) {
		pickMenu(h, zh.SettingsPickerAria(zh.SettingsGlassStyle(), from), to)
		play(24)
	}
	menu(zh.SettingsGlassStyleLiquid(), zh.SettingsGlassStyleFrost())
	menu(zh.SettingsGlassStyleFrost(), zh.SettingsGlassStyleSolid())
	menu(zh.SettingsGlassStyleSolid(), zh.SettingsGlassStyleLiquid())
	click(ui.RoleRadio, zh.SettingsAppearanceDark())
	click(ui.RoleRadio, zh.SettingsAppearanceLight())
	out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25", "-i", filepath.Join(tmp, "%04d.png"),
		"-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, "look-settings.mp4")).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
}

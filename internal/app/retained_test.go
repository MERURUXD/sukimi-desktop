package app

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Retained views are built once. State assertions miss UI that does not update, so inspect the rendered output here.

var (
	retainedOrig     = color.RGBA{200, 40, 40, 255}
	retainedUpscaled = color.RGBA{40, 60, 200, 255}
)

func solidPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// finishUpscale delivers results the same way the upscaler does on completion.
func finishUpscale(h *harness, page, w, ht int) {
	act(func() {
		r := h.a.reader
		p := &r.pages[page]
		p.upscaled, p.upscaleLook, p.upscaleDone = solidBitmap(w, ht, retainedUpscaled), r.look, true
	})()
	h.tt.Frame()
}

// checkEnhanceFollows checks the on-screen colors when upscaling arrives, O is held, O is released, and enhancement is disabled.
func checkEnhanceFollows(t *testing.T, h *harness, label string, orig color.RGBA) {
	t.Helper()
	want := func(step string, c color.RGBA) {
		t.Helper()
		h.tt.Frame()
		if got := shownColor(t, h, label); !halfColorIs(got, c) {
			t.Errorf("%s: want %v, showing %v", step, c, got)
		}
	}
	want("超分完成", retainedUpscaled)
	h.tt.KeyPress(0, ui.KeyO)
	want("按住 O", orig)
	h.tt.KeyUp(0, ui.KeyO)
	want("松开 O", retainedUpscaled)
	act(func() { h.a.reader.cfg.ReaderEnhance = enhanceOff })() // Bypass syncReaderUpscale: drawing alone must follow.
	want("关掉增强", orig)
	act(func() { h.a.reader.cfg.ReaderEnhance = enhanceAI })()
	want("重新打开", retainedUpscaled)
}

func TestPagedImageFollowsUpscaleAndEnhance(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	img := solidPNG(t, 60, 90, retainedOrig)
	h.fake.PageImage = func(int, int) []byte { return img }
	h.a.cfg.Reading, h.a.cfg.ReaderEnhance = "ltr", enhanceAI
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first page loaded", func() bool { return h.a.screen == screenReader && h.a.reader.pages[0].image != nil })
	h.settle()
	if got := shownColor(t, h, zh.ReaderPage(1)); !halfColorIs(got, retainedOrig) {
		t.Fatalf("Should show the original before upscaling, got %v", got)
	}
	finishUpscale(h, 0, 120, 180)
	checkEnhanceFollows(t, h, zh.ReaderPage(1), retainedOrig)
}

func TestSplitHalfFollowsUpscaleAndEnhance(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	wideAt(t, h, 1)
	h.a.cfg.Reading, h.a.cfg.ReaderSplit, h.a.cfg.ReaderEnhance = "ltr", true, enhanceAI
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("wide page loaded", func() bool { return h.a.screen == screenReader && h.a.reader.pages[1].image != nil })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("First half of page 2", func() bool { return h.tt.HasText("2 / 3") })
	h.settle()
	finishUpscale(h, 1, 320, 200)
	checkEnhanceFollows(t, h, zh.ReaderPageFirstHalf(2), splitLeft)
}

func TestContextMenuStaysInWindowAfterResize(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 3") })
	h.settle()
	if err := h.tt.RightClick("虚构作品 3"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.a.menu == nil || len(h.a.menu.items) == 0 {
		t.Fatal("Context menu did not open")
	}
	label := h.a.menu.items[0].label
	before, ok := h.tt.Find(label)
	if !ok {
		t.Fatalf("Menu item %q not found", label)
	}
	// Shrink until the menu no longer fits in its original position.
	w, ht := before.X+before.W/2, before.Y+before.H*3
	h.tt.Resize(w, ht)
	h.settle()
	after, ok := h.tt.Find(label)
	if !ok {
		t.Fatalf("Menu item %q disappeared after shrinking the window", label)
	}
	if after.X+after.W > w || after.Y+after.H > ht {
		t.Errorf("Menu item %v is outside the %v by %v window", after, w, ht)
	}
}

func TestOfflineSettingsFollowSavedValues(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabStorage())
	h.click(zh.SettingsOfflineReading())
	save := func(label, value string, saved func() bool) {
		t.Helper()
		scrollInto(h, label)
		h.typeInto(label, "")
		h.tt.Key(ui.Cmd, ui.KeyA)
		typeKeys(h.tt, value)
		h.tt.Key(0, ui.KeyEnter)
		h.until("save "+value, saved)
		h.tt.Frame()
		// Compare the full string: Save Location also contains Save.
		if texts := h.tt.Texts(); slices.Contains(texts, zh.SettingsActionSave()) || slices.Contains(texts, zh.SettingsActionUndo()) {
			t.Errorf("%s was saved, but Save and Undo were still visible; UI text: %q", label, h.tt.Texts())
		}
	}
	save(zh.SettingsOfflineLimit(), "20", func() bool { return h.a.cfg.OfflineLimitGB == 20 })
	// After saving once, reverting to the original value must also be savable.
	save(zh.SettingsOfflineLimit(), "5", func() bool { return h.a.cfg.OfflineLimitGB == 5 })
	act(func() { h.a.cfg.OfflineExpireDays = 7 })()
	h.tt.Frame()
	save(zh.SettingsOfflineDeleteAfterDays(), "30", func() bool { return h.a.cfg.OfflineExpireDays == 30 })

	// Submitting invalid input shows an error; editing the input dismisses it.
	scrollInto(h, zh.SettingsOfflineLimit())
	h.typeInto(zh.SettingsOfflineLimit(), "")
	h.tt.Key(ui.Cmd, ui.KeyA)
	typeKeys(h.tt, "0")
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if !h.tt.HasText(zh.SettingsOfflineLimitError()) {
		t.Fatalf("Entering 0 showed no error; UI text: %q", h.tt.Texts())
	}
	typeKeys(h.tt, "9")
	if h.tt.HasText(zh.SettingsOfflineLimitError()) {
		t.Error("The old error remained after changing the input")
	}

	moved := t.TempDir()
	act(func() { h.a.offlineRoot = moved })()
	h.tt.Frame()
	if !h.tt.HasText(moved) {
		t.Errorf("The UI kept the old path after changing the storage location; UI text: %q", h.tt.Texts())
	}
}

func TestDetailFooterFollowsSelection(t *testing.T) {
	h := detailHarness(t, 3)
	hinted := func() bool {
		for _, s := range h.tt.Texts() {
			if strings.Contains(s, zh.DetailFooterSelectHint()) {
				return true
			}
		}
		return false
	}
	act(func() { h.a.detail.picking = true })()
	h.tt.Frame()
	if !hinted() {
		t.Errorf("Missing footer hint for range selection during multiselect; UI text: %q", h.tt.Texts())
	}
	act(func() { h.a.detail.picking = false })()
	h.tt.Frame()
	if hinted() {
		t.Error("The hint remained after exiting multiselect")
	}
}

// Right-clicking a chapter in multi-select yields no menu items. Do not leave an invisible menu that cannot be dismissed and keeps the notice offset.
func TestEmptyContextMenuIsNotOpened(t *testing.T) {
	h := detailHarness(t, 3)
	act(func() { h.a.detail.picking = true })()
	h.tt.Frame()
	if err := h.tt.RightClick(h.a.detail.chapters[0].name); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if h.a.anyMenuOpen() {
		t.Error("The menu was considered open with no menu items")
	}
}

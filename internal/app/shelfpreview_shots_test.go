package app

import (
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/egoist/mygo/ui"
)

// shelfPreviewShots opens the shelf page over a library of fictional works.
func shelfPreviewShots(t *testing.T) (*workShelf, string) {
	dir := os.Getenv("SUKIMI_SHELF_SHOTS")
	if dir == "" {
		t.Skip("Only runs when exporting shelf preview screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	titles := []string{"潮汐之间", "长夜行", "群星之歌", "雾港来信", "白昼航线", "纸鸢与海", "旧城钟声", "夏末电台", "北方列车", "山雀日记", "玻璃温室", "第七码头", "晚风便利店", "云上测量师", "折叠月光", "无人灯塔"}
	srcs := []unifiedSource{{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%d話", 1, 9), read: numbered("第%d話", 1, 2)}}
	for i, title := range titles {
		n := 6 + i*3
		srcs = append(srcs, unifiedSource{source: []string{"竹林书屋", "星火书社"}[i%2], title: title, chapters: numbered("第%d话", 1, n), read: numbered("第%d话", 1, n*(i%4)/4)})
	}
	book := withHistory(unifiedBook(srcs...), 0, 1, 1_780_000_000_000)
	for i := range titles {
		if n := (6 + i*3) * (i % 4) / 4; n > 0 {
			book = withHistory(book, i+1, n-1, 1_780_000_000_000+int64(i)*1000)
		}
	}
	w := newWorkShelf(t, book, []int{1, 0})
	icon := "flame"
	if _, err := w.s.Admin().CreateShelf(t.Context(), api.SaveShelf{Name: "攒着看", Icon: &icon, Match: "all", Position: 1, Rules: []api.ShelfRule{{Field: "unread", Op: "gte", Number: 5}, {Field: "started", Op: "is"}}}); err != nil {
		t.Fatal(err)
	}
	act(w.a.loadLibrary)()
	setPrefs(w.tt, ui.Preferences{TextScale: 1})
	w.tt.Resize(1100, 900)
	w.until("shelves", func() bool { return w.a.nsfwKnown() && !w.a.busy && len(w.a.bookshelves()) >= 5 })
	covers := map[string]*ui.Bitmap{}
	for i, title := range titles {
		h := func(k int) uint8 { return uint8(70 + (i*k*37)%170) }
		covers[title] = shotCover(color.RGBA{h(1), h(2), h(3), 255}, color.RGBA{h(3) / 2, h(1) / 2, h(2) / 2, 255}, color.RGBA{250, 230, 190, 255})
	}
	w.paint = act(func() {
		for _, m := range slices.Concat(w.a.mangas, w.a.visible) {
			m.image, m.requested, m.coverFailed = covers[m.title], true, false
		}
	})
	w.repaint = func() { w.paint(); w.tt.Frame() }
	w.repaint()
	act(w.a.openShelfSettings)()
	w.until("the page", func() bool { return w.tt.HasText("攒着看") && !w.a.shelfManageBusy() })
	w.settle()
	return w, dir
}

func (w *workShelf) previewed() {
	w.t.Helper()
	w.until("the preview", func() bool {
		p := &w.a.shelfEditor.preview
		return p.drop == nil && p.key == w.a.shelfPreviewKey(w.a.shelfEditor)
	})
	w.repaint()
	w.settle()
}

func savePreviewShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// Capture the works a smart shelf would hold. Run only when SUKIMI_SHELF_SHOTS
// names an output directory. All data is fictional.
func TestShelfPreviewShots(t *testing.T) {
	w, dir := shelfPreviewShots(t)
	both := func(name string) {
		for _, dark := range []bool{true, false} {
			w.tt.SetDark(dark)
			w.previewed()
			savePreviewShot(t, w.tt, filepath.Join(dir, name+map[bool]string{false: "-light", true: "-dark"}[dark]+".png"))
		}
	}
	w.click(zh.ShelfEdit("攒着看"))
	w.settle()
	both("pv-closed")
	w.click(zh.ShelfPreviewShow())
	both("pv-edit")
	w.tt.Resize(900, 900)
	both("pv-narrow")
	w.click(zh.ShelfPreviewMoreAria(w.moreCovers()))
	both("pv-all")
	w.tt.Resize(1100, 900)
	act(func() { w.a.shelfEditor.rules[0].num = "500"; w.a.shelfEditor.edited() })()
	w.tt.Frame()
	both("pv-none")
	act(func() { // The longest wording.
		w.a.shelfEditor.rules[0].rule.Field = shelves.FieldDownloadedUnread
		w.a.shelfEditor.edited()
	})()
	w.tt.SetLocale("en")
	w.previewed()
	savePreviewShot(t, w.tt, filepath.Join(dir, "pv-en.png"))
}

func (w *workShelf) moreCovers() int {
	_, n := w.a.shelfEditor.preview.shown()
	return n
}

// Capture the shelf menu of the library, and an empty smart shelf.
func TestLibraryShelfMenuShots(t *testing.T) {
	w, dir := shelfPreviewShots(t)
	both := func(name string) {
		for _, dark := range []bool{true, false} {
			w.tt.SetDark(dark)
			w.settle()
			w.repaint()
			w.settle()
			savePreviewShot(t, w.tt, filepath.Join(dir, name+map[bool]string{false: "-light", true: "-dark"}[dark]+".png"))
		}
	}
	smart := w.shelf("攒着看")
	act(func() { w.a.section = sectionLib; w.a.selectShelf(smart.key) })()
	w.settle()
	both("lib-tabs")
	for _, dark := range []bool{true, false} {
		w.tt.SetDark(dark) // Closes an open menu.
		w.settle()
		w.shelfMenu("")
		savePreviewShot(t, w.tt, filepath.Join(dir, "lib-menu"+map[bool]string{false: "-light", true: "-dark"}[dark]+".png"))
		w.tt.Key(0, ui.KeyEscape)
		w.settle()
	}
	w.tt.SetLocale("en")
	w.tt.Resize(860, 700)
	both("lib-narrow-en")
	w.tt.SetLocale("zh-Hans")
	w.tt.Resize(1100, 900)
	w.shelfMenuEmpty(smart)
	both("lib-empty")
}

// Record covers coming and going while conditions change.
func TestShelfPreviewMotion(t *testing.T) {
	w, dir := shelfPreviewShots(t)
	n := 0
	run := func(d time.Duration) {
		for range int(d / shotFrame) {
			w.answer()
			w.tt.Frame()
			savePreviewShot(t, w.tt, filepath.Join(dir, fmt.Sprintf("pvmotion-%04d.png", n)))
			n++
		}
	}
	step := func(text string, d time.Duration) {
		t.Helper()
		if err := w.tt.Click(text); err != nil {
			t.Fatal(err)
		}
		run(d)
	}
	run(300 * time.Millisecond)
	act(w.a.openNewSmartShelf)()
	run(600 * time.Millisecond)
	step(zh.ShelfRuleStarter("stash"), 1200*time.Millisecond)
	step(zh.ShelfPreviewShow(), 1000*time.Millisecond)
	field := zh.ShelfRuleNumber(zh.ShelfRuleField(shelves.FieldUnread))
	step(field, 300*time.Millisecond)
	for range 12 {
		w.tt.Key(0, ui.KeyUp)
		run(110 * time.Millisecond)
	}
	run(900 * time.Millisecond)
	act(func() {
		r := w.a.shelfEditor.rules[len(w.a.shelfEditor.rules)-1]
		r.num = "500"
		w.a.shelfEditor.edited()
	})()
	run(1200 * time.Millisecond)
	e := w.a.shelfEditor
	worst, most := e.deadEnd()
	if worst == nil {
		t.Fatalf("no way out: %+v", e.preview)
	}
	step(zh.ShelfPreviewDrop(w.a.shelfRuleText(zh, *worst), most), 1200*time.Millisecond)
	step(zh.ShelfPreviewHide(), 800*time.Millisecond)
	step(zh.CommonCancel(), 500*time.Millisecond)
}

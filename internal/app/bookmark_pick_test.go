package app

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// tapPage clicks the picture of a page.
func (b *bookmarkHarness) tapPage(k bookmarkmedia.Key) {
	b.t.Helper()
	at := b.picture(k)
	b.tt.ClickAt(ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
	b.settle()
}

func (b *bookmarkHarness) picks() (out []bookmarkmedia.Key) {
	items, _ := b.a.pickedBookmarks(b.a.history)
	for _, it := range items {
		out = append(out, it.Key)
	}
	return out
}

func (b *bookmarkHarness) stage(want uint8) func() bool {
	return func() bool { p := b.a.history.marks.pick; return p != nil && p.stage == want }
}

func (b *bookmarkHarness) startPicking(pages ...bookmarkmedia.Key) {
	b.t.Helper()
	b.click(zh.LibraryMultiSelect())
	b.settle()
	for _, k := range pages {
		b.tapPage(k)
	}
}

// exportTo answers the folder dialog.
func (b *bookmarkHarness) exportTo(dir string) {
	b.a.shell.openFile = func(o mygo.OpenDialogOptions) ([]string, error) {
		if !o.Directory {
			b.t.Error("the dialog does not ask for a folder")
		}
		if dir == "" {
			return nil, nil
		}
		return []string{dir}, nil
	}
}

func fileNames(t *testing.T, dir string) (out []string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		out = append(out, f.Name())
	}
	return out
}

func TestPickBookmarks(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.tt.Resize(1280, 820)
	b.openBookmarks()
	h := b.a.history
	first, second, third, fourth := b.key(0, 4, 7), b.key(1, 2, 3), b.key(0, 1, 2), b.key(1, 0, 5)
	b.startPicking(first)
	if h.marks.zoom != nil || !slices.Equal(b.picks(), []bookmarkmedia.Key{first}) || !b.tt.HasText(zh.GallerySelected(1)) {
		t.Fatalf("picked %v, enlarged %v", b.picks(), h.marks.zoom != nil)
	}
	if h.marks.pick.roll.at.IsZero() {
		t.Error("the count does not roll")
	}
	b.tt.HoldModifiers(ui.Shift)
	b.tapPage(third)
	b.tt.HoldModifiers(0)
	if got := b.picks(); !slices.Equal(got, []bookmarkmedia.Key{first, second, third}) {
		t.Errorf("a range picked %v", got)
	}
	b.tapPage(second)
	if got := b.picks(); !slices.Equal(got, []bookmarkmedia.Key{first, third}) {
		t.Errorf("another click left %v", got)
	}
	// A refresh of a list that is all there must not hold this up.
	b.a.markBookmarkGalleryStale()
	b.a.openBookmarkPage(false)
	if b.a.bookmarkGallery.state != bookmarkGalleryLoading {
		t.Fatal("no refresh is under way")
	}
	groups := b.a.buildBookmarkPage(h).groups
	act(func() { b.a.pickBookmarks(h, groups[1].key) })()
	if got := b.picks(); !slices.Equal(got, []bookmarkmedia.Key{first, third, fourth}) {
		t.Errorf("the group added up to %v", got)
	}
	act(func() { b.a.pickBookmarks(h, groups[1].key) })()
	if slices.Contains(b.picks(), fourth) {
		t.Error("the group cannot be dropped again")
	}
	act(func() { b.a.pickBookmarks(h, "") })()
	b.settle()
	if len(b.picks()) != 5 || !b.tt.HasText(zh.DetailSelectNone()) {
		t.Errorf("all of the pages: %v", b.picks())
	}

	// The same pages stay picked in another order.
	act(func() { h.marks.seg = 1 })()
	b.settle()
	if len(b.picks()) != 5 {
		t.Error("another arrangement dropped picks")
	}
	b.click(zh.GalleryRemove())
	b.settle()
	b.tt.Key(0, ui.KeyEscape)
	if b.settle(); !b.stage(pickChoosing)() || len(b.picks()) != 5 {
		t.Error("Esc did not lead back from the question")
	}
	b.tt.Key(0, ui.KeyEscape)
	if b.settle(); h.marks.pick != nil {
		t.Error("Esc did not end picking")
	}
	b.startPicking(first)
	b.showReading()
	b.settle()
	b.click(zh.HistoryTabBookmarks())
	if b.settle(); h.marks.pick != nil {
		t.Error("the reading records did not end picking")
	}
}

// Picking all also takes what the list has not loaded yet.
func TestPickAllLoadsRest(t *testing.T) {
	var marks []bookmarkMark
	for i := range 95 {
		marks = append(marks, bookmarkMark{i % 2, i % 40, i / 5, bookmarkNow().Add(-time.Duration(i) * time.Hour)})
	}
	b := newBookmarkHarness(t, bookmarkTitles, marks)
	b.openBookmarks()
	if !b.a.bookmarkGallery.hasMore {
		t.Fatal("the fixture has a single part")
	}
	b.startPicking()
	set := func(fail bool) { b.mu.Lock(); b.fail = fail; b.mu.Unlock() }
	set(true)
	b.click(zh.DetailSelectAll())
	b.until("failure", func() bool { return b.a.bookmarkGallery.state == bookmarkGalleryFailed && b.stage(pickChoosing)() })
	if b.settle(); len(b.picks()) != 0 {
		t.Error("a part of the pages was picked as if it were all")
	}
	set(false)
	b.click(zh.DetailSelectAll())
	b.until("all bookmarks", b.stage(pickChoosing))
	b.settle()
	if n := len(b.picks()); n != 95 || b.a.bookmarkGallery.hasMore {
		t.Errorf("picked %d of 95", n)
	}
}

type bookmarkPickConn interface {
	backend.Conn
	backend.PageBookmarks
}

type heldBookmarkRemoval struct {
	bookmarkPickConn
	chapter            int
	committed, release chan struct{}
}

func (c *heldBookmarkRemoval) SetPageBookmarks(ctx context.Context, chapter int, pages []int) error {
	if chapter != c.chapter {
		select {
		case <-c.committed:
			return c.bookmarkPickConn.SetPageBookmarks(ctx, chapter, pages)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	err := c.bookmarkPickConn.SetPageBookmarks(ctx, chapter, pages)
	close(c.committed)
	select {
	case <-c.release:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Hold the successful reply while the other chapter fails. A reload can
// already see the deletion on the server, before the UI starts its glide.
func (b *bookmarkHarness) holdBookmarkRemoval(chapter int) func() {
	c := &heldBookmarkRemoval{
		bookmarkPickConn: b.a.conn.(bookmarkPickConn), chapter: chapter,
		committed: make(chan struct{}), release: make(chan struct{}),
	}
	b.a.conn = c
	release := sync.OnceFunc(func() {
		b.a.conn = c.bookmarkPickConn
		close(c.release)
	})
	b.t.Cleanup(release)
	return release
}

func TestRemovePickedBookmarks(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.tt.Resize(1280, 820)
	b.openBookmarks()
	h, g := b.a.history, b.a.bookmarkGallery
	first, kept, failed := b.key(0, 4, 7), b.key(1, 2, 3), b.key(0, 1, 2)
	b.motionOn()
	b.startPicking(first, failed)
	target, was := b.picture(first), b.picture(kept)
	if target.W <= 0 || was.X-target.X <= 60 {
		t.Fatalf("the pages must start in separate columns: %v and %v", target, was)
	}
	b.click(zh.GalleryRemove())
	b.settle()
	if !b.tt.HasText(zh.GalleryRemoveNote()) || len(g.raw) != 5 {
		t.Fatal("removal does not ask first")
	}
	b.mu.Lock()
	b.deny = failed.ChapterID
	b.mu.Unlock()
	release := b.holdBookmarkRemoval(first.ChapterID)
	b.click(zh.GalleryRemoveConfirm(2))
	b.until("failed chapter before the successful reply", func() bool {
		return b.a.bookmarks.pages[first.ChapterID].pending &&
			!b.a.bookmarks.pages[failed.ChapterID].pending && g.state == bookmarkGalleryReady
	})
	if at := b.picture(kept); !g.stale || len(g.raw) != 5 || absFloat32(at.X-was.X) > 1 {
		t.Errorf("before the successful reply: stale=%v, %d pages, next page from %v to %v", g.stale, len(g.raw), was, at)
	}
	release()
	b.until("successful reply", func() bool { return !b.a.bookmarks.pages[first.ChapterID].pending })
	if at := b.picture(kept); len(g.raw) != 4 || absFloat32(at.X-was.X) > 60 {
		t.Errorf("first removal frame: %d pages, next page moved from %v to %v", len(g.raw), was, at)
	}
	b.tt.Frame()
	if at := b.picture(kept); absFloat32(at.X-was.X) > 60 {
		t.Errorf("the next page jumped from %v to %v", was, at)
	}
	b.until("partial removal", b.stage(pickRemoved))
	b.settle()
	if at := b.picture(kept); absFloat32(at.X-target.X) > 1 || absFloat32(at.Y-target.Y) > 1 {
		t.Errorf("the next page settled at %v, want the first page's place %v", at, target)
	}
	if got := b.picks(); !slices.Equal(got, []bookmarkmedia.Key{failed}) || !b.tt.HasText(zh.GalleryRemovePartly(1, 1)) {
		t.Fatalf("still picked: %v, shown: %q", got, b.tt.Texts())
	}
	b.mu.Lock()
	b.deny = 0
	b.mu.Unlock()
	b.until("reload", func() bool { return !g.stale && g.state == bookmarkGalleryReady })
	b.settle()
	b.click(zh.CommonRetry())
	b.until("removal", func() bool { return h.marks.pick == nil })
	b.settle()
	if n := len(b.a.shownBookmarks(h)); n != 3 || !b.tt.HasText(zh.GalleryRemovedPages(1)) {
		t.Errorf("%d bookmarks are left", n)
	}
	page, err := b.s.Admin().PageBookmarks(t.Context(), client.PageBookmarkQuery{})
	if err != nil || len(page.Entries) != 3 {
		t.Errorf("the server has %d bookmarks: %v", len(page.Entries), err)
	}
}

func TestExportPickedBookmarks(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.tt.Resize(1280, 820)
	hidden := true
	var mu sync.Mutex
	b.image = func(work, ch, page int) []byte {
		mu.Lock()
		defer mu.Unlock()
		if work == 1 && ch == 0 && hidden {
			return []byte{}
		}
		return nil
	}
	b.openBookmarks()
	h := b.a.history
	dir := t.TempDir()
	taken := savePageName(zh, "雾港灯塔", "第 5 话", 8) + ".png"
	if err := os.WriteFile(filepath.Join(dir, taken), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.startPicking(b.key(0, 4, 7), b.key(1, 0, 5))

	b.exportTo("")
	b.click(zh.GalleryExport())
	b.until("dismissed dialog", b.stage(pickChoosing))
	b.settle()
	if len(b.picks()) != 2 {
		t.Error("a dismissed dialog dropped the picks")
	}

	b.exportTo(dir)
	b.click(zh.GalleryExport())
	b.until("export", b.stage(pickExported))
	b.settle()
	if !b.tt.HasText(zh.GalleryExportPartly(1, 1)) || !slices.Equal(b.picks(), []bookmarkmedia.Key{b.key(1, 0, 5)}) {
		t.Fatalf("still picked: %v, shown: %q", b.picks(), b.tt.Texts())
	}
	if data, _ := os.ReadFile(filepath.Join(dir, taken)); string(data) != "mine" {
		t.Error("the export replaced a file")
	}
	data, err := os.ReadFile(filepath.Join(dir, savePageName(zh, "雾港灯塔", "第 5 话", 8)+" (1).png"))
	if err != nil || !bytes.Equal(data, fakePage(b.chs[0][4], 7)) {
		t.Errorf("the file is not the original: %v, %q", err, fileNames(t, dir))
	}

	mu.Lock()
	hidden = false
	mu.Unlock()
	b.click(zh.CommonRetry())
	b.until("second export", func() bool { return b.stage(pickExported)() && len(h.marks.pick.out.missed) == 0 })
	b.settle()
	if n := len(fileNames(t, dir)); n != 3 || !b.tt.HasText(zh.GalleryExported(1)) {
		t.Errorf("files: %q", fileNames(t, dir))
	}
	probe := newOpenPathProbe(func(string) error { return nil })
	b.a.shell.openPath = probe.open
	b.click(zh.SettingsActionOpenFolder())
	b.until("folder", func() bool { return probe.last() == dir })
	b.click(zh.LibraryExitSelection())
	if b.settle(); h.marks.pick != nil {
		t.Error("the result does not close")
	}
}

func TestExportToMissingFolder(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.tt.Resize(1280, 820)
	b.openBookmarks()
	b.startPicking(b.key(0, 4, 7), b.key(1, 2, 3))
	gone := filepath.Join(t.TempDir(), "gone")
	b.exportTo(gone)
	b.click(zh.GalleryExport())
	b.until("export", b.stage(pickExported))
	b.settle()
	if _, err := os.Stat(gone); err == nil || !b.tt.HasText(zh.GalleryExportFolderFailed()) || len(b.picks()) != 2 {
		t.Fatalf("shown: %q", b.tt.Texts())
	}
	dir := t.TempDir()
	b.exportTo(dir)
	b.click(zh.GalleryExportOtherFolder())
	b.until("second export", func() bool { p := b.a.history.marks.pick; return p.stage == pickExported && p.out.dirErr == nil })
	if n := len(fileNames(t, dir)); n != 2 {
		t.Errorf("%d files", n)
	}
}

func TestStopBookmarkExport(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.tt.Resize(1280, 820)
	b.openBookmarks()
	st, _ := b.a.bookmarkMediaStore()
	// Delete both non-first chapters so neither finishes locally while remote fetches are held.
	if _, err := st.Delete(b.key(1, 2, 3), b.key(0, 1, 2)); err != nil {
		t.Fatal(err)
	}
	hold := make(chan struct{})
	t.Cleanup(sync.OnceFunc(func() { close(hold) }))
	b.mu.Lock()
	b.hold = hold
	b.mu.Unlock()
	b.startPicking(b.key(0, 4, 7), b.key(1, 2, 3), b.key(0, 1, 2))
	dir := t.TempDir()
	b.exportTo(dir)
	b.click(zh.GalleryExport())
	b.until("first page", func() bool { return b.stage(pickExporting)() && b.a.history.marks.pick.done == 1 })
	b.settle()
	b.tapPage(b.key(0, 4, 7)) // Too late to change what is exported.
	b.tt.Key(0, ui.KeyEscape)
	b.settle()
	if len(b.picks()) != 3 || !b.tt.HasText(zh.GalleryExporting(1, 3)) {
		t.Fatalf("shown: %q", b.tt.Texts())
	}
	b.click(zh.GalleryExportStop())
	b.until("stop", b.stage(pickExported))
	b.settle()
	if !b.tt.HasText(zh.GalleryExportStopped(1)) || !slices.Equal(b.picks(), []bookmarkmedia.Key{b.key(1, 2, 3), b.key(0, 1, 2)}) {
		t.Errorf("left: %v, shown: %q", b.picks(), b.tt.Texts())
	}
	if n := len(fileNames(t, dir)); n != 1 {
		t.Errorf("%d files", n)
	}
}

// Halves of a spread are exported joined, as they show, and as one picture if both are picked.
func TestExportSpreadAsOne(t *testing.T) {
	b, _ := spreadBookmarks(t, bookmarkMark{0, 4, 8, time.Date(2026, 12, 23, 9, 0, 0, 0, time.Local)})
	b.openBookmarks()
	b.startPicking(b.key(0, 4, 7), b.key(0, 4, 8), b.key(1, 2, 3))
	dir := t.TempDir()
	b.exportTo(dir)
	b.click(zh.GalleryExport())
	b.until("export", b.stage(pickExported))
	want := []string{saveSpreadName(zh, "雾港灯塔", "第 5 话", 8, 9) + ".png", savePageName(zh, "山雀与剑", "第 3 话", 4) + ".png"}
	got := fileNames(t, dir)
	slices.Sort(want)
	if slices.Sort(got); !slices.Equal(got, want) {
		t.Fatalf("files: %q", got)
	}
	data, err := os.ReadFile(filepath.Join(dir, saveSpreadName(zh, "雾港灯塔", "第 5 话", 8, 9)+".png"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 600 || cfg.Height != 430 {
		t.Errorf("the picture is %d by %d: %v", cfg.Width, cfg.Height, err)
	}
	b.a.cfg.ReaderStitch = false
	b.exportTo(t.TempDir())
	b.a.history.marks.pick.stage = pickChoosing
	act(func() { b.a.exportPickedBookmarks(b.a.history) })()
	b.until("export of single pages", func() bool { p := b.a.history.marks.pick; return p.stage == pickExported && p.out.files == 3 })
}

// The menu exports a page without picking.
func TestExportBookmarkFromMenu(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.tt.Resize(1280, 820)
	b.openBookmarks()
	dir := t.TempDir()
	b.exportTo(dir)
	if err := b.tt.RightClick(b.label("雾港灯塔", 4, 7)); err != nil {
		t.Fatal(err)
	}
	b.settle()
	b.click(zh.GalleryExportPage())
	b.until("export", func() bool { return b.tt.HasText(zh.GalleryExported(1)) })
	if got := fileNames(t, dir); len(got) != 1 || b.a.history.marks.pick != nil {
		t.Errorf("files: %q", got)
	}
}

// SUKIMI_BOOKMARK_PICK names a directory for screenshots of picking, and a video of it at normal speed.
func TestBookmarkPickShots(t *testing.T) {
	out := os.Getenv("SUKIMI_BOOKMARK_PICK")
	if out == "" {
		t.Skip("set SUKIMI_BOOKMARK_PICK to a directory")
	}
	for name, dark := range map[string]bool{"light": false, "dark": true} {
		t.Run(name, func(t *testing.T) {
			b, _ := demoSpreadBookmarks(t)
			b.tt.SetDark(dark)
			h := b.a.history
			away := ui.Point{X: 1279, Y: 819}
			shot := func(what string) {
				b.tt.MoveTo(away)
				b.settle()
				if err := os.WriteFile(filepath.Join(out, name+"-"+what+".png"), encodeImagePNG(t, b.tt.Image()), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			keys := func() (out []bookmarkmedia.Key) {
				for _, it := range b.a.shownBookmarks(h) {
					out = append(out, it.Key)
				}
				return out
			}()
			first := b.a.shownBookmarks(h)[0]
			shot("list")
			if err := b.tt.RightClick(zh.GalleryItemLabel(first.Title, bookmarkPlace(zh, first))); err != nil {
				t.Fatal(err)
			}
			b.settle()
			shot("menu")
			b.tt.Key(0, ui.KeyEscape)
			b.settle()
			b.startPicking()
			shot("none")
			for _, k := range []int{0, 1, 3} {
				b.tapPage(keys[k])
			}
			shot("picked")
			b.click(zh.GalleryRemove())
			shot("confirm")
			b.tt.Key(0, ui.KeyEscape)
			b.settle()
			p := h.marks.pick
			state := func(what string, set func()) {
				p.run++
				act(set)()
				shot(what)
			}
			state("exporting", func() { p.stage, p.total, p.done = pickExporting, 5, 2 })
			state("exported", func() { p.stage, p.out = pickExported, bookmarkExportResult{files: 5} })
			state("missed", func() { p.out = bookmarkExportResult{files: 4, missed: keys[:1]} })
			state("folder", func() { p.out = bookmarkExportResult{dirErr: os.ErrPermission} })
			state("partly", func() { p.stage, p.total, p.done = pickRemoved, 5, 3 })
			act(func() { p.stage, h.marks.seg = pickChoosing, 1 })()
			b.pictures()
			shot("work")
			b.tt.SetLocale("en")
			shot("en")
			b.tt.Resize(760, 820)
			b.pictures()
			shot("en-narrow")
			state("en-narrow-confirm", func() { p.stage = pickConfirming })
			state("en-narrow-missed", func() { p.stage, p.out = pickExported, bookmarkExportResult{files: 4, missed: keys[:1]} })
		})
	}
	t.Run("video", func(t *testing.T) {
		b, _ := demoSpreadBookmarks(t)
		h := b.a.history
		b.motionOn()
		b.exportTo(t.TempDir())
		v := newBookmarkVideo(b)
		items := b.a.shownBookmarks(h)
		tap := func(i int) {
			at := b.picture(items[i].Key)
			b.tt.ClickAt(ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
			v.record(550 * time.Millisecond)
		}
		v.record(300 * time.Millisecond)
		b.click(zh.LibraryMultiSelect())
		v.record(600 * time.Millisecond)
		tap(1)
		tap(2)
		b.tt.HoldModifiers(ui.Shift)
		tap(6)
		b.tt.HoldModifiers(0)
		tap(4)
		b.click(zh.GalleryExport())
		v.record(1300 * time.Millisecond)
		b.until("export", b.stage(pickExported))
		v.record(700 * time.Millisecond)
		tap(6)
		b.click(zh.GalleryRemove())
		v.record(900 * time.Millisecond)
		b.click(zh.GalleryRemoveConfirm(len(b.picks())))
		v.record(2000 * time.Millisecond)
		v.save(filepath.Join(out, "bookmark-pick.mp4"))
	})
}

// The pages of a chapter are asked for once at most, however many of them are exported.
func TestExportAsksForPagesOnce(t *testing.T) {
	var marks []bookmarkMark
	for i := range 5 {
		marks = append(marks, bookmarkMark{0, 3, 2 * i, bookmarkNow().Add(-time.Duration(i) * time.Hour)})
	}
	for name, want := range map[string]int{"known": 0, "unknown": 1} {
		t.Run(name, func(t *testing.T) {
			b := newBookmarkHarness(t, bookmarkTitles, marks)
			b.tt.Resize(1280, 820)
			b.openBookmarks()
			st, _ := b.a.bookmarkMediaStore()
			for _, m := range marks {
				if _, err := st.Delete(b.key(m.work, m.ch, m.page)); err != nil {
					t.Fatal(err)
				}
			}
			if name == "unknown" {
				clear(b.a.bmThumbs.chPages)
			}
			b.mu.Lock()
			b.pageLists = 0
			b.mu.Unlock()
			b.startPicking()
			b.click(zh.DetailSelectAll())
			b.settle()
			dir := t.TempDir()
			b.exportTo(dir)
			b.click(zh.GalleryExport())
			b.until("export", b.stage(pickExported))
			b.mu.Lock()
			defer b.mu.Unlock()
			if n := len(fileNames(t, dir)); n != len(marks) || b.pageLists != want {
				t.Errorf("%d files after %d requests for the pages", n, b.pageLists)
			}
		})
	}
}

// A half that went out with its other half is not left over when the export stops before its turn.
func TestStopExportCountsJoinedHalf(t *testing.T) {
	b, _ := spreadBookmarks(t, bookmarkMark{0, 4, 8, time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local)})
	b.openBookmarks()
	st, _ := b.a.bookmarkMediaStore()
	blocked := b.key(1, 2, 3)
	if _, err := st.Delete(blocked); err != nil {
		t.Fatal(err)
	}
	hold := make(chan struct{})
	t.Cleanup(sync.OnceFunc(func() { close(hold) }))
	b.mu.Lock()
	b.hold = hold
	b.mu.Unlock()
	b.startPicking(b.key(0, 4, 7), blocked, b.key(0, 4, 8))
	b.exportTo(t.TempDir())
	b.click(zh.GalleryExport())
	// Both halves of the spread share a chapter and finish while the other chapter is held.
	b.until("spread", func() bool { return b.stage(pickExporting)() && b.a.history.marks.pick.done == 2 })
	b.settle()
	b.click(zh.GalleryExportStop())
	b.until("stop", b.stage(pickExported))
	if got := b.picks(); !slices.Equal(got, []bookmarkmedia.Key{blocked}) {
		t.Errorf("left: %v", got)
	}
}

func bookmarkPickRemakesSince(tt *ui.Tester, before int) []ui.Remake {
	var out []ui.Remake
	for _, r := range tt.Remakes()[before:] {
		if r.Remade() && strings.Contains(r.At, "bookmark_pick.go:") {
			out = append(out, r)
		}
	}
	return out
}

func hasTooltip(tt *ui.Tester, want string) bool {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleTooltip && info.Name == want {
			return true
		}
	}
	return false
}

func TestBookmarkPickBarCompactKey(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.tt.SetScale(2)
	b.openBookmarks()
	b.tt.Resize(640, 800)
	b.motionOn()
	b.startPicking(b.key(0, 4, 7))

	// At 640x800 with the sidebar expanded, the labelled actions do not fit the bar:
	// action buttons render icon-only (~41 DIP wide) and expose their label as a tooltip on hover.
	exp, ok := b.tt.AccessNamed(zh.GalleryExport())
	if !ok {
		t.Fatalf("compact export action missing accessible name %q", zh.GalleryExport())
	}
	rem, ok := b.tt.AccessNamed(zh.GalleryRemove())
	if !ok {
		t.Fatalf("compact remove action missing accessible name %q", zh.GalleryRemove())
	}
	if exp.Bounds.W > 50 || rem.Bounds.W > 50 {
		t.Fatalf("expected compact icon-only action widths (<= 50) at 640x800 with sidebar open, got export=%.1f remove=%.1f", exp.Bounds.W, rem.Bounds.W)
	}
	b.tt.MoveTo(exp.Bounds.Center())
	b.tt.Advance(600 * time.Millisecond)
	b.tt.Frame()
	if !hasTooltip(b.tt, zh.GalleryExport()) {
		t.Errorf("expected compact export button to show tooltip %q on hover", zh.GalleryExport())
	}
	b.tt.MoveTo(ui.Point{X: 1, Y: 1})
	b.settle()

	// Resizing within the compact range must not rebuild the toolbar subtree.
	before := len(b.tt.Remakes())
	for _, w := range []float32{620, 600, 580, 610, 640} {
		b.tt.Resize(w, 800)
		b.tt.Advance(time.Second / 60)
		b.tt.Frame()
	}
	if remakes := bookmarkPickRemakesSince(b.tt, before); len(remakes) != 0 {
		t.Errorf("narrow resize within compact range remade bookmark_pick.go %d times: %+v", len(remakes), remakes)
	}

	// Folding the sidebar at 760x800 crosses the compact threshold once;
	// the toolbar must rebuild at most once across the 36-frame animation.
	before = len(b.tt.Remakes())
	act(b.a.toggleSidebar)()
	for range 36 {
		b.tt.Advance(time.Second / 60)
		b.tt.Frame()
	}
	if remakes := bookmarkPickRemakesSince(b.tt, before); len(remakes) > 1 {
		t.Errorf("sidebar fold at 760x800 remade bookmark_pick.go %d times (want <= 1): %+v", len(remakes), remakes)
	}
	exp, ok = b.tt.AccessNamed(zh.GalleryExport())
	if !ok || exp.Bounds.W <= 60 {
		t.Fatalf("expected expanded export action with text label after folding sidebar, ok=%v width=%.1f", ok, exp.Bounds.W)
	}
	rem, ok = b.tt.AccessNamed(zh.GalleryRemove())
	if !ok || rem.Bounds.W <= 60 {
		t.Fatalf("expected expanded remove action with text label after folding sidebar, ok=%v width=%.1f", ok, rem.Bounds.W)
	}

	// In pickConfirming, barW is unused and folding/expanding the sidebar must not rebuild the bar.
	b.click(zh.GalleryRemove())
	b.settle()
	if !b.stage(pickConfirming)() {
		t.Fatalf("expected pickConfirming stage")
	}
	before = len(b.tt.Remakes())
	act(b.a.toggleSidebar)()
	for range 36 {
		b.tt.Advance(time.Second / 60)
		b.tt.Frame()
	}
	if remakes := bookmarkPickRemakesSince(b.tt, before); len(remakes) != 0 {
		t.Errorf("sidebar fold in pickConfirming remade bookmark_pick.go %d times (want 0): %+v", len(remakes), remakes)
	}
}

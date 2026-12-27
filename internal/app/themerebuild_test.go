package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

// A theme change rebuilds the whole view and mounts the new one before cleaning up the old one. These tests check that
// the old view's cleanup leaves alone what the new view has set up in the meantime.

// The rail opened for its search field stays open under the pointer once the field loses the focus.
func TestThemeSwitchKeepsRailSearchHover(t *testing.T) {
	w, _, _ := filedShelves(t)
	w.foldSidebar()
	for _, dark := range []bool{true, false} {
		w.tt.SetDark(dark)
		w.settle()
		w.tt.ClickAt(w.railSearch())
		w.settle()
		if !w.a.sideOpen() {
			t.Fatalf("dark=%v: the search field did not open the rail", dark)
		}
		item, _ := w.tt.AccessByRole(ui.RoleTreeItem, zh.NavHistory()) // The title of the page has the name too.
		w.tt.ClickAt(item.Bounds.Center())
		w.settle()
		if w.a.section != sectionHistory || !w.a.sideOpen() {
			t.Fatalf("dark=%v: section %q, open %v under the pointer", dark, w.a.section, w.a.sideOpen())
		}
		w.tt.MoveTo(ui.Point{X: 700, Y: 400})
		w.settle()
		if w.a.sideOpen() {
			t.Fatalf("dark=%v: the sidebar stayed open", dark)
		}
	}
}

// Changing the theme while typing keeps the field, and with it the rail, in use.
func TestThemeSwitchDuringRailSearch(t *testing.T) {
	w, _, _ := filedShelves(t)
	w.foldSidebar()
	w.tt.ClickAt(w.railSearch())
	w.settle()
	w.tt.Type("潮")
	w.tt.SetDark(true)
	w.settle()
	if !w.a.sideOpen() {
		t.Fatal("the theme change folded the sidebar while typing")
	}
	w.tt.Type("汐")
	if w.a.searchInput != "潮汐" {
		t.Fatalf("typed %q", w.a.searchInput)
	}
	w.click(zh.NavHistory())
	w.settle()
	if !w.a.sideOpen() {
		t.Fatal("the sidebar folded under the pointer")
	}
	w.tt.MoveTo(ui.Point{X: 700, Y: 400})
	w.settle()
	if w.a.sideOpen() {
		t.Fatal("the sidebar stayed open")
	}
}

// Folding must still find out that the rebuilt search field has the focus.
func TestThemeSwitchKeepsFoldingOffSearch(t *testing.T) {
	w, _, _ := filedShelves(t)
	onMac(w.harness)
	w.tt.SetDark(true)
	w.settle()
	w.tt.ClickAt(ui.Point{X: edge + sideW/2, Y: w.railSearch().Y})
	w.tt.Type("潮汐")
	if w.a.searchInput != "潮汐" {
		t.Fatalf("typed %q", w.a.searchInput)
	}
	w.tt.MoveTo(ui.Point{X: 700, Y: 400})
	w.tt.Key(ui.Ctrl|ui.Super, ui.KeyS)
	w.settle()
	if w.a.sideOpen() {
		t.Fatal("the sidebar did not fold")
	}
	w.tt.Type("之间")
	if w.a.searchInput != "潮汐" {
		t.Errorf("the hidden field took %q", w.a.searchInput)
	}
}

// The rebuilt stats page takes over the ranking still being fetched.
func TestThemeSwitchKeepsStatsRequest(t *testing.T) {
	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	release := make(chan struct{})
	var calls atomic.Int32
	stub := &statsSliceStubConn{onStats: func(ctx context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
		if q.Since.IsZero() && q.Until.IsZero() {
			return backend.StatsReport{Days: []backend.StatsDay{{Date: now, Duration: 25 * time.Minute, Chapters: 2, Pages: 30}}}, nil
		}
		calls.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
			return backend.StatsReport{}, ctx.Err()
		}
		return backend.StatsReport{UniquePages: 18, Top: []backend.StatsWork{{Manga: backend.Manga{ID: 77, Title: "虚构作品 77"}, Duration: 25 * time.Minute}}}, nil
	}}
	h := newHarnessAt(t, "NONE", nil, "", nil, now)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	act(func() {
		stub.Conn = h.a.conn
		h.a.conn = stub
		h.a.goTo(sectionStats)
	})()
	h.until("ranking requested", func() bool { return calls.Load() == 1 })
	h.tt.SetDark(true)
	h.settle()
	close(release)
	h.until("ranking", func() bool { sl := h.a.stats.slice(); return sl != nil && sl.loaded && len(sl.top) == 1 })
	if n := calls.Load(); n != 1 {
		t.Errorf("the ranking was requested %d times", n)
	}
}

// The page's own cover stays hidden under the enlarged one.
func TestThemeSwitchKeepsCoverHiddenUnderZoom(t *testing.T) {
	h, d := coverZoomHarness(t)
	h.click(zh.DetailZoomCover())
	h.settle()
	for _, dark := range []bool{true, false} {
		h.tt.SetDark(dark)
		h.settle()
		if !d.zoom || !d.coverAway {
			t.Fatalf("dark=%v: enlarged %v, page's cover hidden %v", dark, d.zoom, d.coverAway)
		}
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if d.zoom || d.coverAway {
		t.Fatalf("closed: enlarged %v, page's cover hidden %v", d.zoom, d.coverAway)
	}
}

// An enlarged bookmark stays up, as an enlarged cover does.
func TestThemeSwitchKeepsBookmarkZoom(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.openBookmarks()
	b.motionOn()
	b.click(b.label("雾港灯塔", 4, 7))
	b.settle()
	h := b.a.history
	z := h.marks.zoom
	up := z.at
	for _, dark := range []bool{true, false} {
		b.tt.SetDark(dark)
		for range 3 { // For the dialog to be laid out.
			b.tt.Frame()
		}
		if boxGap(rectBox(z.at), rectBox(up)) > 1 {
			t.Fatalf("dark=%v: the picture grows again: at %v, want %v", dark, z.at, up)
		}
		b.settle()
		if z == nil || h.marks.zoom != z || !z.open || h.marks.away == "" {
			t.Fatalf("dark=%v: the picture is %+v, its place hidden %q", dark, h.marks.zoom, h.marks.away)
		}
	}
	b.tt.Key(0, ui.KeyEscape)
	b.settle()
	if h.marks.zoom != nil || h.marks.away != "" {
		t.Fatalf("closed: the picture is %+v, its place hidden %q", h.marks.zoom, h.marks.away)
	}
	// On its way back, it is simply gone.
	b.click(b.label("雾港灯塔", 4, 7))
	b.settle()
	b.tt.Key(0, ui.KeyEscape)
	b.tt.Advance(32 * time.Millisecond)
	b.tt.SetDark(true)
	b.settle()
	if h.marks.zoom != nil || h.marks.away != "" {
		t.Fatalf("closing: the picture is %+v, its place hidden %q", h.marks.zoom, h.marks.away)
	}
}

// The Touch Bar still gives way to fields and dialogs that show after the change.
func TestThemeSwitchKeepsTouchBarYielding(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	f := &fakeTouchBar{h: h}
	h.a.shell.touchBar = f.host
	h.connect()
	h.until("library controls", func() bool { return len(f.shown) > 0 && h.tt.HasText("虚构作品 2") && len(f.last().Controls) > 1 })
	h.tt.SetDark(true)
	h.settle()
	h.post(act(func() { h.a.closeAsk = &closeAsk{open: true, pick: "tray"} }))
	h.until("dialog takes over the Touch Bar", func() bool { return f.last().Suspended && h.tt.HasText(zh.CloseWindowPrompt()) })
	h.tt.SetDark(false) // Under the open dialog.
	h.settle()
	h.until("the dialog keeps it", func() bool { return h.a.barBlocked && f.last().Suspended })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Touch Bar restored after closing the dialog", func() bool { return !f.last().Suspended && h.a.closeAsk == nil })
}

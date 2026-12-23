package app

import (
	"fmt"
	"image"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// showScrollbars keeps every bar showing, as a system set to "always" does.
func showScrollbars(tt *ui.Tester) {
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1, AlwaysShowScrollbars: true})
}

func TestThemeScrollbars(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, hc := range []bool{false, true} {
			th := appTheme(dark, hc)
			st := ui.ScrollbarStyle{}.Resolve(th.WithPreferences(ui.Preferences{HighContrast: hc}))
			if !(st.Thumb.A < st.Hover.A && st.Hover.A < st.Active.A) {
				t.Errorf("dark=%v hc=%v: rest, hover and drag do not grow bolder: %v %v %v", dark, hc, st.Thumb, st.Hover, st.Active)
			}
			bar := ui.Scrollbar{Box: ui.Rect{W: 12, H: 304}, View: 300, Content: 320, Style: st}
			if _, n := bar.Thumb(); n != 120 {
				t.Errorf("dark=%v hc=%v: thumb of a barely scrolling view = %v; want 40%% of the track, 120", dark, hc, n)
			}
		}
	}
}

// The strip's bar must show on every reading background under either app theme.
func TestStripScrollbarContrast(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 8
	h.a.cfg.Reading = "strip"
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.settle()
	for _, hc := range []bool{false, true} {
		setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1, AlwaysShowScrollbars: true, HighContrast: hc})
		for _, dark := range []bool{false, true} {
			h.tt.SetDark(dark)
			for _, bg := range []string{"black", "gray", "white"} {
				act(func() { h.a.setReaderBg(bg) })()
				h.settle()
				img := h.tt.Image()
				px := img.RGBAAt(img.Rect.Dx()-6, 12)
				got := contrastRatio(style.Color{R: px.R, G: px.G, B: px.B, A: px.A}, readerBackground(appTheme(dark, false), bg))
				if got < 1.8 {
					t.Errorf("dark=%v hc=%v background=%s: thumb contrast %.2f; want at least 1.8", dark, hc, bg, got)
				}
			}
		}
	}
}

// A press at the right end of a row must choose the row, not page the list.
func TestScrollbarsLeaveRowsClickable(t *testing.T) {
	t.Run("chapter menu", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 30, 3
		h.connect()
		h.openReader("虚构作品 2", "第 30 话")
		h.until("reader", func() bool { return h.a.screen == screenReader })
		showScrollbars(h.tt)
		h.settle()
		if err := h.tt.Focus(zh.ReaderChapters()); err != nil {
			t.Fatal(err)
		}
		h.tt.Key(0, ui.KeyEnter)
		h.until("chapter menu", func() bool { return h.a.reader.pop == popChapters })
		h.settle()
		row, ok := h.tt.Find("第 27 话 · " + zh.ReaderStatusUnread())
		if !ok {
			t.Fatalf("no row for chapter 27; texts=%q", h.tt.Texts())
		}
		h.tt.ClickAt(ui.Point{X: row.X + row.W - 4, Y: row.Y + row.H/2})
		h.until("chapter picked", func() bool { return h.a.reader.pop == popNone })
	})
	t.Run("sheet", func(t *testing.T) {
		h, _, _ := openSameTitleManyHarness(t, 20, false)
		showScrollbars(h.tt)
		h.settle()
		label := joinNonEmpty(zh.LibraryListSeparator(), "虚构同类作品", "MangaHarbor · "+zh.LibraryChapterCount(12), zh.LibraryUnreadChapters(3)) + zh.LibraryOpenDetailsSuffix()
		row, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("no row %q; texts=%q", label, h.tt.Texts())
		}
		h.tt.ClickAt(ui.Point{X: row.X + row.W - 4, Y: row.Y + row.H/2})
		h.until("row opened", func() bool { return h.a.libraryAdd == nil || !h.a.libraryAdd.sheet })
	})
}

// The bar of a menu scrolled to its end stays clear of the panel's round corner and of the rows' highlight.
func TestMenuScrollbarClearOfCornerAndRows(t *testing.T) {
	items := make([]menuChoice, 30)
	for i := range items {
		items[i] = menuChoice{label: fmt.Sprintf("选项 %d", i+1), do: func() {}}
	}
	l := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { l.host.stop() })
	tt := ui.NewTester(kitStageView(l, false, func(l *labState) {
		b := ui.ButtonBase().Label("打开").Style(style.Width(120), style.Height(32))
		b.Children(func() { ui.Text("打开") })
		l.host.choiceMenu("probe", b, style.AnchorTopStart, "测试", popSource{glass: true}, items)
	}), 420, 460)
	t.Cleanup(tt.Close)
	showScrollbars(tt)
	if err := tt.Click("打开"); err != nil {
		t.Fatal(err)
	}
	settleFast(t, tt)
	settleFast(t, tt)
	tt.Scroll(ui.Point{X: 120, Y: 250}, 0, 3000)
	settleFast(t, tt)
	last, ok := tt.Find("选项 30")
	if !ok {
		t.Fatal("the last item is missing")
	}
	img := tt.Image()
	lane := image.Rect(int(last.X+last.W), int(last.Y-60), int(last.X+last.W)+menuPad-1, int(last.Y+last.H)+menuPad)
	thumb := thumbBounds(img, lane)
	if thumb.Empty() {
		t.Fatal("no thumb beside the last items")
	}
	if left, right := thumb.Min.X-lane.Min.X, lane.Max.X-thumb.Max.X; left < 3 || right < 3 {
		t.Errorf("thumb %v leaves %d and %d DIPs in its lane %v; want at least 3", thumb, left, right, lane)
	}
	if bottom := lane.Max.Y - thumb.Max.Y; bottom < menuPad {
		t.Errorf("thumb %v ends %d DIPs above the panel's edge; want %d, clear of the corner", thumb, bottom, menuPad)
	}
}

// thumbBounds returns the box of the pixels in r clearly darker than its brightest one.
func thumbBounds(img *image.RGBA, r image.Rectangle) image.Rectangle {
	light := uint8(0)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			light = max(light, img.RGBAAt(x, y).G)
		}
	}
	var b image.Rectangle
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if img.RGBAAt(x, y).G < light-50 {
				b = b.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return b
}

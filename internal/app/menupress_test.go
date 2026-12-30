package app

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type pressMenu struct {
	a            *app
	tt           *ui.Tester
	t            *testing.T
	picked, runs int
	label        string // Replaces the first item's label when set.
}

// newPressMenu opens a menu of its natural width with room around it on every side.
func newPressMenu(t *testing.T, count int, reduceMotion bool) *pressMenu {
	t.Helper()
	h := &pressMenu{t: t, picked: -1, a: &app{cfg: &config{}, reduceMotion: reduceMotion, shell: shell{locale: func() string { return "zh-Hans" }}}}
	h.tt = ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(s.Percent(100)), s.Height(s.Percent(100))).Children(func() {
			btn := ui.Button("测试按钮").Style(s.Position(s.Absolute), s.Left(20), s.Top(120), s.Width(96), s.Height(36))
			h.a.choiceMenuLive("press", btn, s.AnchorTopLeft, "测试选项列表", popSource{glass: true}, func() []menuChoice {
				items := makeFakeMenuChoices(count, 0, 0, nil)
				for i := range items {
					items[i].do = func() { h.picked, h.runs = i, h.runs+1 }
				}
				if h.label != "" {
					items[0].label = h.label
				}
				return items
			})
		})
	}, 1000, 760, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: reduceMotion, TextScale: 1}})
	t.Cleanup(h.tt.Close)
	h.tt.SetLocale("zh-Hans")
	h.tt.Frame()
	if err := h.tt.Click("测试按钮"); err != nil {
		t.Fatal(err)
	}
	h.tt.Advance(time.Second)
	return h
}

func (h *pressMenu) menu() *choiceMenu { return h.a.menus["press"] }

func (h *pressMenu) panel() ui.Rect {
	h.t.Helper()
	n, ok := h.tt.AccessNamed("测试选项列表")
	if !ok {
		h.t.Fatal("the menu is gone")
	}
	return n.Bounds
}

func (h *pressMenu) row(i int) ui.Point {
	h.t.Helper()
	n, ok := h.tt.AccessNamed(fmt.Sprintf("虚构选项 %02d", i+1))
	if !ok {
		h.t.Fatalf("row %d is missing", i)
	}
	return n.Bounds.Center()
}

func rectNear(a, b ui.Rect, eps float32) bool {
	for _, d := range []float32{a.X - b.X, a.Y - b.Y, a.W - b.W, a.H - b.H} {
		if d > eps || d < -eps {
			return false
		}
	}
	return true
}

func TestMenuPressSwellsAndStretches(t *testing.T) {
	h := newPressMenu(t, 4, false)
	rest := h.panel()
	h.tt.Press(h.row(1), 0)
	h.tt.Advance(time.Second)
	held := h.panel()
	if held.W <= rest.W+4 || held.H <= rest.H+2 {
		t.Fatalf("holding a row did not swell the menu: %v, at rest %v", held, rest)
	}
	for _, c := range []struct {
		name string
		at   ui.Point
		ok   func(ui.Rect) bool
	}{
		{"right", ui.Point{X: rest.X + rest.W + 200, Y: rest.Y + 60}, func(r ui.Rect) bool { return r.X+r.W > held.X+held.W+5 && r.W > held.W+2 }},
		{"down", ui.Point{X: rest.X + 60, Y: rest.Y + rest.H + 200}, func(r ui.Rect) bool { return r.Y+r.H > held.Y+held.H+5 && r.H > held.H+2 }},
		{"left past the window", ui.Point{X: -400, Y: rest.Y + 60}, func(r ui.Rect) bool { return r.X < held.X-2 && r.X >= 0 }},
	} {
		h.tt.MoveTo(c.at)
		h.tt.Advance(time.Second)
		if got := h.panel(); !c.ok(got) {
			t.Errorf("pulled %s: %v, held %v", c.name, got, held)
		}
	}
	h.tt.Release(ui.Point{X: 900, Y: 700})
	h.tt.Advance(2 * time.Second)
	if got := h.panel(); !rectNear(got, rest, 0.1) {
		t.Errorf("after letting go the menu rests at %v, want %v", got, rest)
	}
	if h.picked != -1 || !h.menu().open {
		t.Errorf("letting go outside chose %d or closed the menu", h.picked)
	}
}

func TestMenuPressSlidesToRow(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		h := newPressMenu(t, 4, reduce)
		rest := h.panel()
		h.tt.Press(h.row(0), 0)
		h.tt.Advance(500 * time.Millisecond)
		if reduce && !rectNear(h.panel(), rest, 0.01) {
			t.Error("the menu moved under reduced motion")
		}
		h.tt.MoveTo(h.row(2))
		h.tt.Frame()
		if hi := h.menu().hi; hi != 2 {
			t.Errorf("highlight at %d while over row 2", hi)
		}
		h.tt.MoveTo(ui.Point{X: 900, Y: 700})
		h.tt.Frame()
		if hi := h.menu().hi; hi != -1 {
			t.Errorf("highlight at %d with the pointer outside", hi)
		}
		h.tt.MoveTo(h.row(2))
		h.tt.Release(h.row(2))
		h.tt.Frame()
		if h.picked != 2 || h.menu().open {
			t.Errorf("reduced motion %v: chose %d, want 2 and a closing menu", reduce, h.picked)
		}
		h.tt.Advance(2 * time.Second)
		if len(h.a.menus) != 0 {
			t.Error("the menu did not finish closing")
		}
	}
}

func TestMenuPressBackOnFirstRowChoosesOnce(t *testing.T) {
	h := newPressMenu(t, 4, false)
	at := h.row(1)
	h.tt.Press(at, 0)
	h.tt.MoveTo(h.row(3))
	h.tt.MoveTo(at)
	h.tt.Release(at)
	h.tt.Frame()
	if h.picked != 1 || h.runs != 1 {
		t.Errorf("chose row %d in %d runs, want row 1 once", h.picked, h.runs)
	}
}

// Swelling moves the row boundaries under a pointer that stays still.
func TestMenuPressStillPointerKeepsItsRow(t *testing.T) {
	for _, c := range []struct {
		row  int
		edge float32 // Which side of the row's center to press, just inside its boundary.
	}{{0, 1}, {3, -1}, {0, -1}, {3, 1}} {
		h := newPressMenu(t, 4, false)
		n, _ := h.tt.AccessNamed(fmt.Sprintf("虚构选项 %02d", c.row+1))
		at := n.Bounds.Center()
		at.Y += c.edge * (n.Bounds.H/2 - 0.5)
		h.tt.Press(at, 0)
		h.tt.Advance(time.Second)
		at.X++
		h.tt.MoveTo(at)
		if hi := h.menu().hi; hi != c.row {
			t.Errorf("row %d pressed at its edge highlights %d", c.row, hi)
		}
		h.tt.Release(at)
		h.tt.Frame()
		if h.picked != c.row || h.runs != 1 {
			t.Errorf("row %d pressed at its edge ran row %d, %d times", c.row, h.picked, h.runs)
		}
	}
}

func TestMenuPressEscapeWhileHeld(t *testing.T) {
	h := newPressMenu(t, 4, false)
	h.tt.Press(h.row(0), 0)
	h.tt.Advance(300 * time.Millisecond)
	to := h.row(2)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.MoveTo(to)
	h.tt.Release(to)
	h.tt.Advance(2 * time.Second)
	if h.picked != -1 || len(h.a.menus) != 0 {
		t.Errorf("chose %d with %d menus left after Escape", h.picked, len(h.a.menus))
	}
}

// A canceled press and a held row replaced by new data both end without a release.
func TestMenuPressLetsGoWithoutRelease(t *testing.T) {
	for name, end := range map[string]func(*pressMenu){
		"canceled": func(h *pressMenu) { h.tt.CancelPress() },
		"rebuilt":  func(h *pressMenu) { act(func() { h.label = "虚构改名" })() },
	} {
		h := newPressMenu(t, 4, false)
		rest := h.panel()
		h.tt.Press(h.row(0), 0)
		h.tt.Advance(500 * time.Millisecond)
		end(h)
		h.tt.Advance(2 * time.Second)
		if got := h.panel(); !rectNear(got, rest, 0.1) {
			t.Errorf("%s: the menu stays at %v, want %v", name, got, rest)
		}
	}
}

func TestMenuPressIgnoresScrolledOutRows(t *testing.T) {
	h := newPressMenu(t, 24, false)
	b := h.panel()
	h.tt.Press(h.row(1), 0)
	h.tt.Advance(300 * time.Millisecond)
	out := ui.Point{X: b.X + 60, Y: b.Y + b.H + 40}
	h.tt.MoveTo(out)
	h.tt.Release(out)
	h.tt.Frame()
	if h.picked != -1 {
		t.Errorf("chose row %d hidden below the menu", h.picked)
	}
}

func TestContextMenuPress(t *testing.T) {
	a, tt, picked := subMenuTester(t)
	if err := tt.RightClick("目标行"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	at := func(name string) ui.Rect {
		r, ok := tt.AccessNamed(name)
		if !ok {
			t.Fatalf("missing %q", name)
		}
		return r.Bounds
	}
	rest := at("打开")
	tt.Press(rest.Center(), 0)
	tt.Advance(500 * time.Millisecond)
	if got := at("打开"); got.W <= rest.W+3 {
		t.Errorf("holding a row did not swell the context menu: %v, at rest %v", got, rest)
	}
	tt.MoveTo(at("整理").Center())
	tt.Release(at("整理").Center())
	tt.Advance(time.Second)
	if a.menu == nil || a.menu.child == nil || *picked != "" {
		t.Fatalf("letting go on a submenu row should open it: picked %q", *picked)
	}
	tt.MoveTo(at("打开").Center())
	tt.Advance(time.Second)
	tt.Press(at("打开").Center(), 0)
	tt.MoveTo(at("移除").Center())
	tt.Release(at("移除").Center())
	tt.Frame()
	if *picked != "remove" || a.menu != nil {
		t.Errorf("sliding to the last row chose %q", *picked)
	}
}

// Sliding over a submenu row does not open it, but a key can while the button is held. The parent then rests.
func TestContextMenuRestsUnderSubmenuOpenedWhileHeld(t *testing.T) {
	a, tt, _ := subMenuTester(t)
	if err := tt.RightClick("目标行"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	at := func(name string) ui.Rect {
		n, ok := tt.AccessNamed(name)
		if !ok {
			t.Fatalf("missing %q", name)
		}
		return n.Bounds
	}
	rest := at("打开")
	tt.Press(rest.Center(), 0)
	tt.Advance(500 * time.Millisecond)
	tt.MoveTo(at("整理").Center())
	tt.Advance(500 * time.Millisecond)
	if a.menu.child != nil {
		t.Fatal("sliding over a submenu row opened it before the release")
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if a.menu.child == nil {
		t.Fatal("Right did not open the submenu")
	}
	tt.MoveTo(ui.Point{X: rest.X + 60, Y: 550})
	tt.Advance(2 * time.Second)
	if got := at("打开"); !rectNear(got, rest, 0.1) {
		t.Errorf("the parent moved under its submenu: %v, at rest %v", got, rest)
	}
	tt.CancelPress()
}

// drawPressCursor marks the pointer, larger while it presses.
func drawPressCursor(img *image.RGBA, at ui.Point, held bool, scale float32) {
	r := float32(5)
	if held {
		r = 9
	}
	r *= scale
	cx, cy := at.X*scale, at.Y*scale
	for y := int(cy - r - 2); y <= int(cy+r+2); y++ {
		for x := int(cx - r - 2); x <= int(cx+r+2); x++ {
			dx, dy := float32(x)-cx, float32(y)-cy
			d := dx*dx + dy*dy
			switch {
			case !image.Pt(x, y).In(img.Bounds()):
			case d <= r*r:
				img.SetRGBA(x, y, color.RGBA{R: 255, G: 120, B: 60, A: 255})
			case d <= (r+2)*(r+2):
				img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
	}
}

// pressFilm drives a pointer over the library and records it, two Tester frames a picture.
type pressFilm struct {
	*harness
	dir, theme, frames string
	n                  int
	pos                ui.Point
	held               bool
}

// SUKIMI_PRESS_VIDEO names a directory to record the menu and button press videos, SUKIMI_PRESS_DARK picks the dark theme.
// They need ffmpeg. Set SUKIMI_DEMO_DATA to the demo assets for real covers.
func newPressFilm(t *testing.T) *pressFilm {
	t.Helper()
	dir := os.Getenv("SUKIMI_PRESS_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_PRESS_VIDEO to record the press videos")
	}
	dark := os.Getenv("SUKIMI_PRESS_DARK") != ""
	useGlassStyle(t, glassRegular)
	fullGlass(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 12
	_ = useDemoData(h.fake, os.Getenv("SUKIMI_DEMO_DATA"))
	h.tt.Resize(760, 440)
	h.tt.SetDark(dark)
	h.connect()
	h.until("covers", func() bool { return len(h.a.mangas) > 0 && h.a.mangas[0].image != nil })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	f := &pressFilm{harness: h, dir: dir, theme: pickString(dark, "dark", "light"), frames: t.TempDir(), pos: ui.Point{X: 420, Y: 380}}
	f.pump()
	return f
}

func (f *pressFilm) pump() {
	for range 20 {
		f.drain("pump", func() bool { return true })
		f.tt.Advance(100 * time.Millisecond)
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *pressFilm) rest(pictures int) {
	for range pictures {
		f.tt.Frame()
		f.tt.Frame()
		out, err := os.Create(filepath.Join(f.frames, fmt.Sprintf("%04d.png", f.n)))
		if err != nil {
			f.t.Fatal(err)
		}
		img := f.tt.Image()
		drawPressCursor(img, f.pos, f.held, float32(img.Bounds().Dx())/760)
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(out, img); err != nil {
			f.t.Fatal(err)
		}
		out.Close()
		f.n++
	}
}

func (f *pressFilm) glide(to ui.Point, pictures int) {
	from := f.pos
	for i := range pictures {
		u := ui.EaseInOut(float32(i+1) / float32(pictures))
		f.pos = ui.Point{X: from.X + (to.X-from.X)*u, Y: from.Y + (to.Y-from.Y)*u}
		f.tt.MoveTo(f.pos)
		f.rest(1)
	}
}

func (f *pressFilm) press()   { f.held = true; f.tt.Press(f.pos, 0) }
func (f *pressFilm) release() { f.held = false; f.tt.Release(f.pos) }

func (f *pressFilm) spot(label string) ui.Point {
	f.t.Helper()
	n, ok := f.tt.AccessNamed(label)
	if !ok {
		f.t.Fatalf("missing %q", label)
	}
	return n.Bounds.Center()
}

func (f *pressFilm) save(name string) {
	out := filepath.Join(f.dir, name+"-"+f.theme+".mp4")
	if b, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25", "-i", filepath.Join(f.frames, "%04d.png"),
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "16", out).CombinedOutput(); err != nil {
		f.t.Fatalf("ffmpeg: %v: %s", err, b)
	}
}

func TestMenuPressVideo(t *testing.T) {
	f := newPressFilm(t)
	f.glide(f.spot(f.a.librarySortAria(zh)), 10)
	f.press()
	f.rest(2)
	f.release()
	f.rest(20)
	added, name := f.spot(zh.LibrarySortAdded()), f.spot(zh.LibrarySortTitle())
	f.glide(added, 8)
	f.press()
	f.rest(12)
	f.glide(name, 10)
	for _, to := range []ui.Point{{X: name.X, Y: 436}, {X: name.X - 260, Y: name.Y}, {X: 756, Y: name.Y}} {
		f.glide(to, 12)
		f.rest(4)
	}
	f.release()
	f.rest(18)
	f.glide(added, 10)
	f.press()
	f.rest(8)
	f.glide(name, 10)
	f.rest(4)
	f.release()
	f.rest(26)
	f.save("menu-press")
}

func TestButtonPressVideo(t *testing.T) {
	f := newPressFilm(t)
	filter := f.spot(zh.LibraryFilter())
	f.glide(filter, 10)
	f.press()
	f.rest(14)
	for _, to := range []ui.Point{{X: filter.X, Y: filter.Y + 150}, {X: filter.X + 90, Y: filter.Y + 90}} {
		f.glide(to, 10)
		f.rest(4)
	}
	f.release()
	f.rest(16)
	f.glide(f.spot(f.a.librarySortAria(zh)), 10)
	f.press()
	f.rest(14)
	f.glide(ui.Point{X: f.pos.X - 140, Y: f.pos.Y + 20}, 10)
	f.rest(4)
	f.release()
	f.rest(16)
	f.glide(f.spot(f.a.librarySortAria(zh)), 10)
	f.press()
	f.rest(2)
	f.release()
	f.rest(24)
	f.save("button-press")
}

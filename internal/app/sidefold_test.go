package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/egoist/mygo/ui"
)

func (w *workShelf) foldSidebar() {
	w.t.Helper()
	w.tt.Key(ui.Ctrl, ui.KeyB)
	w.settle()
}

// clickRow clicks the icon of a sidebar entry, which is where the rail shows it.
func (w *workShelf) clickRow(name string) {
	w.t.Helper()
	b := w.row(name)
	w.tt.ClickAt(ui.Point{X: b.X + 20, Y: b.Y + b.H/2})
	w.settle()
}

func (h *harness) row(name string) ui.Rect {
	h.t.Helper()
	n, ok := h.tt.AccessByRole(ui.RoleTreeItem, name)
	if !ok {
		h.t.Fatalf("no entry %q in %q", name, h.tt.Texts())
	}
	return n.Bounds
}

// The built-in server's name is cut in the open sidebar and falls back to a taller font.
func TestSidebarFoldKeepsSettingsBesideLocalServer(t *testing.T) {
	w, _, _ := filedShelves(t)
	w.tt.Resize(1100, 720)
	act(func() { w.a.server = connect.LocalAddr })()
	w.settle()
	if !w.tt.HasText(zh.ServerLocal()) {
		t.Fatalf("the sidebar does not name the built-in server: %q", w.tt.Texts())
	}
	open := w.row(zh.NavSettings())
	w.click(zh.NavSidebarFold())
	w.settle()
	if got := w.row(zh.NavSettings()); got.Y != open.Y || got.H != open.H {
		t.Errorf("the settings went from %+v to %+v", open, got)
	}
}

// railSearch is where the rail shows the search field's icon.
func (h *harness) railSearch() ui.Point {
	h.t.Helper()
	n, ok := h.tt.AccessByRole(ui.RoleSearch, zh.NavSearchAll())
	if !ok {
		h.t.Fatalf("no search field in %q", h.tt.Texts())
	}
	return ui.Point{X: edge + railW/2, Y: n.Bounds.Y + n.Bounds.H/2}
}

// Folding takes the text away and closes the groups up. The page moves over, and the choice is kept.
func TestSidebarFoldsToRail(t *testing.T) {
	w, weekly, _ := filedShelves(t)
	w.tt.Resize(1100, 720)
	w.settle()
	rows := []string{zh.NavHome(), zh.NavLibrary(), zh.NavDownloads(), "周更 2", "短篇 1"}
	var open []ui.Rect
	for _, r := range rows {
		open = append(open, w.row(r))
	}
	settings := w.row(zh.NavSettings())
	title, _ := w.tt.Find(zh.LibraryTitle())
	w.click(zh.NavSidebarFold())
	w.settle()
	for i, r := range rows {
		b := w.row(r)
		if b.X != open[i].X || b.Y >= open[i].Y || b.H != open[i].H || b.W != railW-2*navInset {
			t.Errorf("%s went from %+v to %+v", r, open[i], b)
		}
	}
	const next, group = sideShelfPitch, sideShelfPitch + railGroupH + navRowGap
	for _, p := range []struct {
		above, below string
		pitch        float32
	}{
		{zh.NavHome(), zh.NavLibrary(), next},
		{zh.NavStats(), zh.NavBrowse(), group},
		{zh.NavBrowse(), zh.NavDownloads(), next},
		{zh.NavDownloads(), "周更 2", group},
		{"周更 2", "短篇 1", next},
	} {
		if d := w.row(p.below).Y - w.row(p.above).Y; absFloat32(d-p.pitch) > 0.01 {
			t.Errorf("%s is %v below %s, want %v", p.below, d, p.above, p.pitch)
		}
	}
	gear := w.row(zh.NavSettings())
	if mid := gear.X + gear.W/2; mid != edge+railW/2 || gear.Y != settings.Y {
		t.Errorf("the settings went from %+v to %+v", settings, gear)
	}
	for _, gone := range []string{zh.ShelfMenuButton(), zh.CommonSectionGroup(zh.ShelfTabs()), zh.ThemeSwitchDark(), zh.NavSidebarFold()} {
		if w.hasNamed(gone) {
			t.Errorf("the rail still has %q", gone)
		}
	}
	if w.a.pageLeft() != edge+railW+sidePageGap {
		t.Errorf("the page starts at %v", w.a.pageLeft())
	}
	if !loadConfig(strings.TrimSuffix(w.a.cfg.path, "config.json")).SidebarFolded {
		t.Error("the choice was not saved")
	}

	// The shelves are switched in the rail, so the title does not offer it as well.
	w.clickRow("周更 2")
	w.wantShelf("in the rail", weekly.key, "周更", "周更 2")
	if _, ok := w.tt.AccessByRole(ui.RoleButton, zh.ShelfTabs()); ok {
		t.Error("the title switches shelves too")
	}
	w.clickRow(zh.NavLibrary())
	w.click(zh.NavSidebarUnfold())
	w.settle()
	if now := w.row("周更 2"); now != open[3] || w.a.cfg.SidebarFolded {
		t.Errorf("unfolded, the row is at %+v, want %+v", now, open[3])
	}
	if now, _ := w.tt.Find(zh.LibraryTitle()); now.X != title.X {
		t.Errorf("unfolded, the title is at %+v, want %+v", now, title)
	}
}

// The groups close up and open along with the sidebar, never the other way or in a jump, and the settings stay.
func TestRailGroupsMoveWithSidebar(t *testing.T) {
	w, _, _ := filedShelves(t)
	setPrefs(w.tt, ui.Preferences{TextScale: 1})
	w.tt.Resize(1100, 720)
	w.settle()
	settings := w.row(zh.NavSettings()).Y
	for _, dir := range []float32{-1, 1} { // Folding moves them up.
		from := w.row("短篇 1").Y
		w.tt.Key(ui.Ctrl, ui.KeyB)
		for at := from; ; {
			w.tt.Advance(16 * time.Millisecond)
			now := w.row("短篇 1").Y
			if d := (now - at) * dir; d < -0.01 || d > 20 {
				t.Fatalf("direction %v: the last shelf went from %v to %v in a frame", dir, at, now)
			}
			if y := w.row(zh.NavSettings()).Y; absFloat32(y-settings) > 0.01 {
				t.Fatalf("the settings moved from %v to %v", settings, y)
			}
			if at = now; !w.a.sideMoving() {
				break
			}
		}
		if d := (w.row("短篇 1").Y - from) * dir; d < 3*(sideHeadH-railGroupH)-10 {
			t.Errorf("direction %v: the last shelf moved by %v", dir, d)
		}
	}
}

// The rail has more room for the shelves than the open sidebar, which must not hide the one chosen at its end.
func TestUnfoldingKeepsShelfInView(t *testing.T) {
	w, _, _ := filedShelves(t)
	for i := range 14 {
		if _, err := w.s.Admin().CreateShelf(t.Context(), api.SaveShelf{Name: fmt.Sprintf("虚构 %02d", i), Match: "all", Position: 10 + i, Rules: []api.ShelfRule{{Field: "unread", Op: "gte", Number: 0}}}); err != nil {
			t.Fatal(err)
		}
	}
	act(w.a.loadLibrary)()
	w.until("the shelves", func() bool { return !w.a.busy && len(w.a.shelfTabs()) >= 17 })
	w.tt.Resize(860, 700)
	w.foldSidebar()
	list := func() ui.Rect { return w.a.sideShelf.list.Bounds() }
	// The last row that the rail shows clear of the fade.
	var name string
	for i := range 14 {
		n := fmt.Sprintf("虚构 %02d 1", i)
		if b := w.row(n); b.Y+b.H <= list().Y+list().H-sideFadeH {
			name = n
		}
	}
	w.clickRow(name)
	w.tt.MoveTo(ui.Point{X: 600, Y: 5})
	w.foldSidebar() // Back open.
	if b := w.row(name); w.selected() != name || b.Y < list().Y || b.Y+b.H > list().Y+list().H-sideFadeH+0.5 {
		t.Errorf("%q is at %+v in the list at %+v, with %q selected", name, b, list(), w.selected())
	}
}

// With the shelves' own group folded away they are not in the rail either, and the title switches them.
func TestRailLeavesFoldedShelvesToTitle(t *testing.T) {
	w, _, _ := filedShelves(t)
	w.click(zh.CommonSectionGroup(zh.ShelfTabs()))
	w.settle()
	w.foldSidebar()
	if w.hasNamed("周更 2") {
		t.Error("the rail shows folded shelves")
	}
	if _, ok := w.tt.AccessByRole(ui.RoleButton, zh.ShelfTabs()); !ok {
		t.Error("nothing switches the shelves")
	}
}

func TestRailNamesItsIcons(t *testing.T) {
	w, _, _ := filedShelves(t)
	tip := func(row string) {
		b := w.row(row)
		w.tt.MoveTo(ui.Point{X: b.X + 20, Y: b.Y + b.H/2})
		w.settle()
	}
	tip("短篇 1")
	want := zh.NavRailTip("短篇", zh.LibraryResultCount(1))
	if w.tt.HasText(want) {
		t.Error("an open sidebar repeats a name it shows")
	}
	w.tt.MoveTo(ui.Point{X: 600, Y: 5})
	w.foldSidebar()
	tip("短篇 1")
	if !w.tt.HasText(want) {
		t.Errorf("no tip %q: %q", want, w.tt.Texts())
	}
	tip(zh.NavHistory())
	if r, ok := w.tt.Find(zh.NavHistory()); !ok || w.tt.HasText(want) {
		t.Errorf("history: %+v, %q", r, w.tt.Texts())
	}
}

// Settings shows its tabs whatever the user chose, and leaving it folds the sidebar again.
func TestSettingsOpensFoldedSidebar(t *testing.T) {
	w, _, _ := filedShelves(t)
	w.foldSidebar()
	w.click(zh.NavSettings())
	w.settle()
	if w.a.pageLeft() != pageLeft || w.hasNamed(zh.NavSidebarFold()) || w.hasNamed(zh.NavSidebarUnfold()) || !w.hasNamed(zh.ThemeSwitchDark()) {
		t.Fatalf("in settings the page starts at %v: %q", w.a.pageLeft(), w.tt.Texts())
	}
	w.foldSidebar() // The shortcut has nothing to fold here.
	if !w.a.cfg.SidebarFolded {
		t.Fatal("the shortcut changed the choice from settings")
	}
	w.click(zh.SettingsActionBack())
	w.settle()
	if w.a.sideOpen() || w.a.pageLeft() != edge+railW+sidePageGap {
		t.Fatalf("after settings the page starts at %v", w.a.pageLeft())
	}
}

// The search field opens the rail for as long as it is used, without changing the choice.
func TestRailOpensForSearch(t *testing.T) {
	w, _, _ := filedShelves(t)
	w.foldSidebar()
	w.tt.ClickAt(w.railSearch())
	w.settle()
	if !w.a.sidePeek || w.a.pageLeft() != pageLeft || !w.a.cfg.SidebarFolded {
		t.Fatalf("search: peek %v, page at %v", w.a.sidePeek, w.a.pageLeft())
	}
	w.tt.Type("潮汐")
	if w.a.searchInput != "潮汐" {
		t.Fatalf("typed %q", w.a.searchInput)
	}
	// Choosing an entry takes the focus. The sidebar waits for the pointer to leave.
	w.click(zh.NavHistory())
	w.settle()
	if w.a.section != sectionHistory || !w.a.sideOpen() {
		t.Fatalf("section %q, open %v", w.a.section, w.a.sideOpen())
	}
	w.tt.MoveTo(ui.Point{X: 700, Y: 400})
	w.settle()
	if w.a.sideOpen() {
		t.Fatal("the sidebar stayed open")
	}
	// The button ends it too.
	w.tt.ClickAt(w.railSearch())
	w.settle()
	w.click(zh.NavSidebarFold())
	w.settle()
	if w.a.sideOpen() || !w.a.cfg.SidebarFolded {
		t.Fatalf("open %v, folded %v", w.a.sideOpen(), w.a.cfg.SidebarFolded)
	}
}

// Folding takes the focus from the search field, which would otherwise take keys unseen.
func TestFoldingLeavesSearch(t *testing.T) {
	w, _, _ := filedShelves(t)
	onMac(w.harness)
	w.settle()
	w.tt.ClickAt(ui.Point{X: edge + sideW/2, Y: w.row(zh.NavHome()).Y - 60})
	w.tt.Type("潮汐")
	if w.a.searchInput != "潮汐" {
		t.Fatalf("typed %q", w.a.searchInput)
	}
	w.tt.MoveTo(ui.Point{X: 700, Y: 400})
	w.tt.Key(ui.Ctrl|ui.Super, ui.KeyS)
	w.settle()
	if w.a.sideOpen() || !w.a.cfg.SidebarFolded {
		t.Fatalf("open %v, folded %v", w.a.sideOpen(), w.a.cfg.SidebarFolded)
	}
	w.tt.Type("之间")
	if w.a.searchInput != "潮汐" {
		t.Errorf("the hidden field took %q", w.a.searchInput)
	}
}

// The page follows the sidebar's edge, also when the user turns back halfway.
func TestSidebarTurnsBackHalfway(t *testing.T) {
	w, _, _ := filedShelves(t)
	setPrefs(w.tt, ui.Preferences{TextScale: 1})
	w.settle()
	var lights []float32
	w.a.shell.windowLights = func(k float32) { lights = append(lights, k) }
	w.tt.Key(ui.Ctrl, ui.KeyB)
	w.tt.Advance(32 * time.Millisecond)
	half := w.a.pageLeft()
	if half <= edge+railW+sidePageGap || half >= pageLeft {
		t.Fatalf("after 32 ms the page starts at %v", half)
	}
	if last := lights[len(lights)-1]; last <= 0 || last >= 1 {
		t.Errorf("the window buttons are at %v", last)
	}
	w.tt.Key(ui.Ctrl, ui.KeyB)
	if d := w.a.pageLeft() - half; d < -40 || d > 40 {
		t.Errorf("turning back jumped by %v", d)
	}
	w.settle()
	if w.a.pageLeft() != pageLeft || lights[len(lights)-1] != 1 {
		t.Errorf("back at %v with the window buttons at %v", w.a.pageLeft(), lights[len(lights)-1])
	}
}

// The macOS window buttons go with the sidebar's text, and only there: other screens have no sidebar to bring them back.
func TestWindowLightsLeaveWithSidebar(t *testing.T) {
	w, _, _ := filedShelves(t)
	k, full := float32(-1), false
	act(func() {
		w.a.shell.windowLights = func(v float32) { k = v }
		w.a.shell.fullScreen = func() bool { return full }
	})()
	w.settle()
	is := func(what string, want float32) {
		t.Helper()
		if k != want {
			t.Errorf("%s: the window buttons are at %v, want %v", what, k, want)
		}
	}
	is("open", 1)
	w.foldSidebar()
	is("folded", 0)
	full = true
	touch()
	w.settle()
	is("full screen", 1)
	full = false
	touch()
	w.settle()
	is("out of full screen", 0)
	w.click(zh.NavSettings())
	w.settle()
	is("settings", 1)
	w.click(zh.SettingsActionBack())
	w.settle()
	is("after settings", 0)
	act(func() { w.a.screen = screenLogin })()
	w.settle()
	is("login", 1)
}

// The menu of the shelves hangs on a button that the rail does not have.
func TestSidebarWaitsForItsMenu(t *testing.T) {
	w, _, _ := filedShelves(t)
	w.shelfMenu("")
	w.foldSidebar()
	if w.a.cfg.SidebarFolded {
		t.Fatal("the sidebar folded under its open menu")
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	w.foldSidebar()
	if !w.a.cfg.SidebarFolded {
		t.Fatal("the sidebar did not fold after the menu closed")
	}
}

func TestShelfInitial(t *testing.T) {
	for name, want := range map[string]string{"在追": "在", " weekly": "W", "👩‍🚀 太空": "👩‍🚀", "❤️ 最爱": "❤️", "é": "É", "👍🏽 好": "👍🏽", "A": "A", "": ""} {
		if got := shelfInitial(name); got != want {
			t.Errorf("%q stands as %q, want %q", name, got, want)
		}
	}
}

// Pages follow the sidebar through app.pageLeft and app.sideRoom. The constants hold only with it open.
func TestPagesFollowSidebar(t *testing.T) {
	fixed := regexp.MustCompile(`(^|[^.\w])(pageLeft|sideRoom)\b`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || strings.HasPrefix(f, "lab") || f == "chrome.go" || f == "sidefold.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			code, _, _ := strings.Cut(line, "//")
			if fixed.MatchString(code) {
				t.Errorf("%s:%d uses the open sidebar's place: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}

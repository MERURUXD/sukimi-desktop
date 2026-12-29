package app

import (
	"cmp"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func homeEditHarness(t *testing.T) *harness {
	t.Helper()
	h := homeHarness(t)
	h.tt.Resize(float32(1280), float32(3200))
	return h
}

// untilHomeEditCards waits for the cards that tests measure before edit mode. Week Updates and Reading Statistics load
// independently and take no slot outside edit mode until ready, so Haven't read in a while alone may still be in the
// Reading Statistics cell.
func (h *harness) untilHomeEditCards() {
	h.t.Helper()
	h.until("Home cards", func() bool {
		return h.weekLoaded() && h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale())) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek())) && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
}

func (h *harness) enterHomeEdit() {
	h.t.Helper()
	h.until("Home", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale()))
	})
	h.click(zh.HomeEdit())
	h.until("edit Home", func() bool { _, ok := h.tt.AccessNamed(zh.HomeFinishEditing()); return ok })
}

// The edit entry follows the cards; the bar stays fixed in the window so Done is reachable at the bottom and after scrolling to the top.
func TestHomeEditEntryAtBottomBarStaysOnScreen(t *testing.T) {
	h := homeHarness(t)
	h.tt.Resize(1280, 640)
	h.connect()
	h.until("Home", h.homeLoaded)
	scrollTo := func(y float32) {
		act(func() { h.a.homePage.scroll.ScrollTo(0, y) })()
		h.settle()
	}
	scrollTo(h.a.homePage.scroll.MaxY())
	h.click(zh.HomeEdit())
	h.settle()
	for _, y := range []float32{h.a.homePage.scroll.MaxY(), 0} {
		scrollTo(y)
		r, ok := h.tt.Find(zh.HomeFinishEditing())
		if !ok || r.Y < 0 || r.Y+r.H > 640 {
			t.Fatalf("At scroll offset %v, the Done button is at %v", y, r)
		}
	}
	h.click(zh.HomeFinishEditing())
	h.tt.Frame()
	if h.a.homePage.editing {
		t.Fatal("Clicking Done did not exit edit mode")
	}
}

func (h *harness) homeOrder() []string { return h.a.homeLayout().Visible() }

func TestHomeEditEntersAndExits(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.until("Home", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale()))
	})
	if _, ok := h.tt.AccessNamed(zh.HomeRemoveModule(zh.HomeModuleStale())); ok {
		t.Fatal("A Remove button appeared before entering edit mode")
	}
	h.a.homePage.week.monthTray = time.Now()
	h.enterHomeEdit()
	if h.a.homePage.week.trayOpen() {
		t.Error("Entering edit mode did not dismiss the monthly Updates overlay")
	}
	messages := locales.In("zh-Hans")
	for _, m := range homeModules {
		if m.off {
			continue
		}
		title := homeModuleTitle(messages, m.id)
		want := map[string]bool{
			zh.HomeRemoveModule(title):                     true,
			zh.HomeResizeModule(title, zh.HomeWidthFull()): m.span == home.Half,
			zh.HomeResizeModule(title, zh.HomeWidthHalf()): m.span == home.Full,
		}
		for label, on := range want {
			if _, ok := h.tt.AccessNamed(label); ok != on {
				t.Errorf("While editing, %q visibility was %v, want %v", label, ok, on)
			}
		}
	}
	if !h.tt.HasText(zh.HomeNoContent()) || !h.tt.HasText(homeEmptyHintText(locales.In("zh-Hans"), "later")) {
		t.Errorf("The empty Read later module was not shown in edit mode: %q", h.tt.Texts())
	}
	h.click(zh.HomeFinishEditing())
	h.tt.Frame()
	if h.tt.HasText(zh.HomeNoContent()) {
		t.Errorf("Clicking Done did not exit edit mode: %q", h.tt.Texts())
	}

	h.enterHomeEdit()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.homePage.editing {
		t.Error("Esc did not exit edit mode")
	}

	h.enterHomeEdit()
	act(func() { h.a.section = sectionLib })()
	h.tt.Frame()
	act(func() { h.a.section = sectionHome })()
	h.tt.Frame()
	if h.a.homePage.editing {
		t.Error("Edit mode remained active after leaving Home and returning")
	}

	// Card contents do not receive pointer events in edit mode. Drag the card from any point.
	h.enterHomeEdit()
	if err := h.tt.Click(zh.HomeContinueAction("", "虚构作品 1", "第 2 话")); err == nil {
		t.Error("Buttons inside cards could still be clicked in edit mode")
	}
}

// Card center in window DIP.
func (h *harness) cardCenter(title string) (x, y float32) {
	h.t.Helper()
	r, ok := h.tt.Find(title)
	if !ok {
		h.t.Fatalf("Missing card %q", title)
	}
	return r.X + r.W/2, r.Y + r.H/2
}

// drag holds the pointer at (x, y), moves in steps to (x1, y1), and leaves it held.
func (h *harness) drag(x, y, x1, y1 float32) {
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.tt.Frame()
	const steps = 8
	for i := 1; i <= steps; i++ {
		f := float32(i) / steps
		h.tt.MoveTo(ui.Point{X: x + (x1-x)*f, Y: y + (y1-y)*f})
		h.tt.Advance(16 * time.Millisecond)
	}
}

func TestHomeEditDragReorders(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	before := h.homeOrder()
	sx, sy := h.cardCenter(zh.HomeModuleStats())
	x, y := h.cardCenter(zh.HomeModuleStale())
	h.drag(x, y, sx, sy)
	h.settle()
	if got := h.homeOrder(); !slices.Equal(got, before) {
		t.Fatalf("The order changed before releasing the drag: %v", got)
	}
	if !h.a.homePage.editing {
		t.Fatal("Edit mode ended during the drag")
	}
	// Reading Statistics yields to the right cell.
	if nx, ny := h.cardCenter(zh.HomeModuleStats()); ny != sy || nx <= sx {
		t.Errorf("Reading stats did not make room: (%v,%v), originally (%v,%v)", nx, ny, sx, sy)
	}
	h.tt.Release(ui.Point{X: sx, Y: sy})
	h.settle()
	got := h.homeOrder()
	if slices.Index(got, "stale") != slices.Index(before, "stats") || slices.Index(got, "stats") != slices.Index(before, "stale") {
		t.Errorf("Order after release: %v, originally %v", got, before)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); !slices.Equal(b.Home.Visible(), got) {
		t.Errorf("Drag reorder was not saved to disk: %+v", b.Home)
	}
	if nx, ny := h.cardCenter(zh.HomeModuleStale()); nx != sx || ny != sy {
		t.Errorf("Haven't read in a while did not land in the original Reading stats cell: (%v,%v)", nx, ny)
	}

	// Motion no greater than 5 px counts as a click, not a reorder.
	x, y = h.cardCenter(zh.HomeModuleLater())
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.tt.MoveTo(ui.Point{X: x + 3, Y: y + 3})
	h.tt.Release(ui.Point{X: x + 3, Y: y + 3})
	h.settle()
	if !slices.Equal(h.homeOrder(), got) {
		t.Errorf("A brief press reordered the cards: %v", h.homeOrder())
	}
}

// With Reduce Motion off, adjacent cards wobble in opposite phases, but dragging still reorders and snaps to cells.
func TestHomeEditJigglesWithMotion(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	h.untilHomeEditCards()
	h.settle()
	still, ok := h.tt.Find(zh.HomeModuleStats())
	if !ok {
		t.Fatalf("No Reading stats card; visible text: %q", h.tt.Texts())
	}
	h.enterHomeEdit()
	h.settle()
	// Sample two beats: one card changes position and its neighbor shifts the opposite way.
	h.tt.Advance(homeBeat)
	a1, _ := h.tt.Find(zh.HomeModuleStats())
	b1, _ := h.tt.Find(zh.HomeModuleStale())
	h.tt.Advance(homeBeat)
	a2, _ := h.tt.Find(zh.HomeModuleStats())
	b2, _ := h.tt.Find(zh.HomeModuleStale())
	if a1.X == a2.X || (a2.X-a1.X)*(b2.X-b1.X) >= 0 {
		t.Errorf("Cards did not jiggle or adjacent cards moved in phase: Reading stats %v to %v, Haven't read in a while %v to %v", a1.X, a2.X, b1.X, b2.X)
	}
	if d := a1.X - still.X; d > homeJiggle+0.01 || d < -homeJiggle-0.01 {
		t.Errorf("Jiggle displacement was too large: %v", d)
	}

	sx, sy := h.cardCenter(zh.HomeModuleStats())
	x, y := h.cardCenter(zh.HomeModuleStale())
	h.drag(x, y, sx, sy)
	h.tt.Release(ui.Point{X: sx, Y: sy})
	h.settle()
	if got := h.homeOrder(); slices.Index(got, "stale") > slices.Index(got, "stats") {
		t.Errorf("Unexpected order after dragging with animations enabled: %v", got)
	}
	if nx, ny := h.cardCenter(zh.HomeModuleStale()); abs(nx-sx) > 1 || abs(ny-sy) > 1 {
		t.Errorf("The card did not land in its cell: got (%v,%v), want (%v,%v)", nx, ny, sx, sy)
	}

	h.click(zh.HomeFinishEditing())
	h.settle()
	c1, _ := h.tt.Find(zh.HomeModuleStats())
	h.tt.Advance(homeBeat)
	if c2, _ := h.tt.Find(zh.HomeModuleStats()); c1 != c2 {
		t.Errorf("Cards kept jiggling after leaving edit mode: %+v to %+v", c1, c2)
	}
}

func abs(v float32) float32 { return max(v, -v) }

func TestHomeEditDragEscPutsBack(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	before := h.homeOrder()
	x, y := h.cardCenter(zh.HomeModuleStale())
	h.drag(x, y, x, y+800)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if !h.a.homePage.editing {
		t.Fatal("Pressing Esc during a drag exited edit mode")
	}
	h.tt.Release(ui.Point{X: x, Y: y + 800})
	h.settle()
	if got := h.homeOrder(); !slices.Equal(got, before) {
		t.Errorf("Releasing after Esc still reordered the cards: %v", got)
	}
	if nx, ny := h.cardCenter(zh.HomeModuleStale()); nx != x || ny != y {
		t.Errorf("Esc did not restore the original position: got (%v,%v), originally (%v,%v)", nx, ny, x, y)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.homePage.editing {
		t.Error("Pressing Esc again after restoring the card did not exit edit mode")
	}
}

func TestHomeLongPressLiftsCard(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.untilHomeEditCards()
	before := h.homeOrder()
	// Press the title; covers and buttons inside the card can handle their own presses.
	head, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	x, y := head.X+head.W/2, head.Y+head.H/2

	// Moving before long-press recognition is an ordinary interaction.
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.tt.Frame()
	h.tt.Advance(200 * time.Millisecond)
	h.tt.MoveTo(ui.Point{X: x, Y: y + 40})
	h.tt.Advance(time.Second)
	h.tt.Release(ui.Point{X: x, Y: y + 40})
	h.settle()
	if h.a.homePage.editing || !slices.Equal(h.homeOrder(), before) {
		t.Fatalf("The card lifted before the long-press threshold: editing %v, order %v", h.a.homePage.editing, h.homeOrder())
	}

	sx, sy := h.cardCenter(zh.HomeModuleStats())
	cx, cy := h.cardCenter(zh.HomeModuleStale())
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.tt.Frame()
	h.tt.Advance(homeHoldFor + 50*time.Millisecond)
	h.tt.Frame()
	if !h.a.homePage.editing {
		t.Fatal("A long press did not enter edit mode")
	}
	// The lifted card follows the grip offset from its center even when moved to the center of Reading Statistics.
	tx, ty := sx+(x-cx), sy+(y-cy)
	for i := 1; i <= 8; i++ {
		f := float32(i) / 8
		h.tt.MoveTo(ui.Point{X: x + (tx-x)*f, Y: y + (ty-y)*f})
		h.tt.Advance(16 * time.Millisecond)
	}
	h.tt.Release(ui.Point{X: tx, Y: ty})
	h.settle()
	if got := h.homeOrder(); slices.Index(got, "stale") > slices.Index(got, "stats") {
		t.Errorf("Unexpected order after lifting with a long press and dragging to the front: %v", got)
	}
	if !h.a.homePage.editing {
		t.Error("Dropping the card exited edit mode")
	}
}

func TestHomeEditHandleDragSnaps(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	r, ok := h.tt.Find(zh.HomeResizeModule(zh.HomeModuleStats(), zh.HomeWidthFull()))
	if !ok {
		t.Fatal("No resize handle")
	}
	card, _ := h.tt.Find(zh.HomeModuleStats())
	x, y := r.X+r.W/2, r.Y+r.H/2

	// Dragging short of the midpoint and releasing snaps back to half width without a click toggling it to full width.
	h.drag(x, y, x+100, y)
	h.tt.Frame()
	if live, _ := h.tt.Find(zh.HomeModuleStats()); live.W != card.W+100 {
		t.Errorf("Width did not follow the resize drag: got %v, originally %v", live.W, card.W)
	}
	if stale, _ := h.tt.Find(zh.HomeModuleStale()); stale.Y != card.Y {
		t.Errorf("The card should still snap back to half width, and the adjacent Haven't read in a while card should not move: %+v", stale)
	}
	h.tt.Release(ui.Point{X: x + 100, Y: y})
	h.settle()
	if h.a.homeSpan("stats") != home.Half {
		t.Errorf("Releasing before crossing the midpoint produced %v", h.a.homeSpan("stats"))
	}

	// Crossing the midpoint makes the neighbor yield a full row; releasing snaps the card to full width.
	h.drag(x, y, x+300, y)
	h.settle()
	if stale, _ := h.tt.Find(zh.HomeModuleStale()); stale.Y <= card.Y {
		t.Errorf("The card is approaching the full-width snap, so Haven't read in a while should move to the next row: %+v", stale)
	}
	h.tt.Release(ui.Point{X: x + 300, Y: y})
	h.settle()
	if h.a.homeSpan("stats") != home.Full {
		t.Fatalf("Releasing after crossing the midpoint produced %v", h.a.homeSpan("stats"))
	}
	if live, _ := h.tt.Find(zh.HomeModuleStats()); live.W != 2*card.W+home.CardGap {
		t.Errorf("Width after snapping to full width: %v", live.W)
	}
}

// Capture the midway drag and midway handle-resize states for design comparison. Requires SUKIMI_HOME_SHOTS and uses TestHomeShots data.
func TestHomeEditShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_HOME_SHOTS")
	if dir == "" {
		t.Skip("Only runs when exporting home page screenshots")
	}
	h := homeHarness(t)
	if demo := cmp.Or(os.Getenv("SUKIMI_DEMO_DATA"), demoDataDir); demo != "" {
		if _, err := os.Stat(demo); err == nil {
			if err := useDemoData(h.fake, demo); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h.tt.Resize(float32(1100), float32(1500))
	h.connect()
	h.until("Home", h.homeLoaded)
	h.until("cover", h.tilesCovered)
	scrollTo := func(y float32) {
		act(func() { h.a.homePage.scroll.ScrollTo(0, y) })()
		h.settle()
	}
	scrollTo(h.a.homePage.scroll.MaxY())
	h.enterHomeEdit()
	scrollTo(0)
	for _, label := range []string{zh.HomeModuleStats(), zh.HomeModuleStale(), zh.HomeResizeModule(zh.HomeModuleStats(), zh.HomeWidthFull())} {
		r, ok := h.tt.Find(label)
		if !ok || r.Y < 0 || r.Y+r.H > 1500 {
			t.Fatalf("Target %q is outside the visible window: ok=%v rect=%v", label, ok, r)
		}
	}
	save := func(name string) {
		t.Helper()
		h.tt.Advance(time.Second)
		h.tt.Frame()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	for _, dark := range []bool{false, true} {
		h.tt.SetDark(dark)
		name := "light"
		if dark {
			name = "dark"
		}
		sx, sy := h.cardCenter(zh.HomeModuleStats())
		x, y := h.cardCenter(zh.HomeModuleStale())
		h.drag(x, y, sx+60, sy+40)
		save("drag-" + name)
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Release(ui.Point{X: sx + 60, Y: sy + 40})
		h.settle()

		r, _ := h.tt.Find(zh.HomeResizeModule(zh.HomeModuleStats(), zh.HomeWidthFull()))
		hx, hy := r.X+r.W/2, r.Y+r.H/2
		h.drag(hx, hy, hx+260, hy)
		save("resize-" + name)
		// Dragging back to the starting point before release leaves the width unchanged.
		h.tt.MoveTo(ui.Point{X: hx, Y: hy})
		h.tt.Frame()
		h.tt.Release(ui.Point{X: hx, Y: hy})
		h.settle()
	}
}

// Reading Statistics can arrive after its neighbor is drawn. The neighbor uses the free cell until then and yields it afterward.
func TestHomeLateStatsTakesItsCell(t *testing.T) {
	h := homeEditHarness(t)
	release := h.fake.Hold("ReadStats")
	defer release()
	h.connect()
	h.until("Home without Reading stats", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale()))
	})
	if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats())) {
		t.Fatal("Reading stats was drawn before its history arrived")
	}
	early, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	release()
	h.untilHomeEditCards()
	h.settle()
	stats, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStats()))
	stale, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	if stats.X != early.X || stats.Y != early.Y || stale.Y != stats.Y || stale.X <= stats.X {
		t.Errorf("Reading stats did not take its cell back: early stale %+v, stats %+v, stale %+v", early, stats, stale)
	}
}

func TestHomeEditMovesResizesAndPersists(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.untilHomeEditCards()
	stale, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	stats, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStats()))
	if stale.Y != stats.Y || stale.X <= stats.X {
		t.Fatalf("Haven't read in a while should be to the right of Reading stats by default: %+v %+v", stale, stats)
	}
	// Reorder through the context menu without entering edit mode.
	h.rowMenu(zh.HomeModuleStale(), zh.HomeMoveEarlier())
	h.tt.Frame()
	if got := h.homeOrder(); slices.Index(got, "stale") > slices.Index(got, "stats") {
		t.Errorf("Unexpected order after using the context menu to move the card earlier: %v", got)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); !slices.Equal(b.Home.Visible(), h.homeOrder()) {
		t.Errorf("The move was not saved to disk: %+v", b.Home)
	}
	// Move it back with Ctrl+Right.
	h.click(zh.HomeModuleStale())
	h.tt.Key(ui.Ctrl, ui.KeyRight)
	h.tt.Frame()
	if got := h.homeOrder(); slices.Index(got, "stale") < slices.Index(got, "stats") {
		t.Errorf("Unexpected order after Ctrl+Right: %v", got)
	}
	// macOS reserves Ctrl+Left/Right to switch Spaces, so use Command.
	setForTest(t, &macUI, true)
	h.tt.Frame()
	h.tt.Key(ui.Super, ui.KeyLeft)
	h.tt.Frame()
	if got := h.homeOrder(); slices.Index(got, "stale") > slices.Index(got, "stats") {
		t.Errorf("Unexpected order after Command+Left: %v", got)
	}
	h.tt.Key(ui.Super, ui.KeyRight)
	h.tt.Frame()
	macUI = false

	h.enterHomeEdit()
	h.click(zh.HomeResizeModule(zh.HomeModuleStale(), zh.HomeWidthFull()))
	h.tt.Frame()
	h.tt.Frame()
	if h.a.homeSpan("stale") != home.Full {
		t.Fatal("Clicking the resize handle did not switch to full width")
	}
	stale, _ = h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	stats, _ = h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStats()))
	if stale.Y <= stats.Y || stale.X != stats.X {
		t.Errorf("After resizing to full width, Haven't read in a while should start a new row: %+v %+v", stale, stats)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); b.Home.Size["stale"] != home.Full {
		t.Errorf("The width was not saved to disk: %+v", b.Home)
	}
	h.rowMenu(zh.HomeModuleStale(), zh.HomeMakeHalf())
	h.tt.Frame()
	if h.a.homeSpan("stale") != home.Half || h.a.cfg.Home.Size != nil {
		t.Errorf("Unexpected state after restoring the default width: %+v", h.a.cfg.Home)
	}
}

// Empty widgets are not drawn outside edit mode. Moving forward skips them and swaps with the visible neighbor.
func TestHomeMoveSkipsEmptyModules(t *testing.T) {
	h := homeEditHarness(t)
	h.fake.Mangas = 4
	h.fake.SetManga(4, apitest.Manga{Title: "虚构作品 4", Author: "甲作者", Unread: 2, Source: 1, Status: "ONGOING", InLibraryAt: 1_700_004_000})
	h.fake.SetChapter(apitest.ChapterID(4, 1), apitest.Chapter{Order: 1, Name: "第 1 话"})
	h.onlyShelves()
	h.connect()
	h.until("Home", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleRandom()))
	})
	if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleLater())) {
		t.Fatal("Read later should be empty")
	}
	h.rowMenu(zh.HomeModuleRandom(), zh.HomeMoveEarlier())
	h.tt.Frame()
	got := h.homeOrder()
	if slices.Index(got, "random") > slices.Index(got, "stale") {
		t.Errorf("Random picks did not skip the empty Read later module and move ahead of Haven't read in a while: %v", got)
	}
	random, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleRandom()))
	stale, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	if !(random.Y < stale.Y || (random.Y == stale.Y && random.X < stale.X)) {
		t.Errorf("In the rendered view, Random picks %v did not move ahead of Haven't read in a while %v", random, stale)
	}
}

func TestHomeEditRemovesRestoresAndResets(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	h.click(zh.HomeRemoveModule(zh.HomeModuleStale()))
	h.tt.Frame()
	if l := h.a.cfg.Home; !slices.Equal(l.Hidden, []string{"month", "stale"}) {
		t.Fatalf("Unexpected saved state after removal: %+v", l)
	}
	if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale())) {
		t.Errorf("The removed module was still visible: %q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessNamed(zh.HomeFinishEditing()); !ok {
		t.Fatal("Removing a module exited edit mode")
	}
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.click(zh.HomeAddWidgetTitle(zh.HomeModuleStale()))
	h.tt.Frame()
	if got := h.homeOrder(); got[len(got)-1] != "stale" || slices.Contains(h.a.cfg.Home.Hidden, "stale") {
		t.Errorf("The restored module should be appended at the end: %v", got)
	}
	if !h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale())) {
		t.Error("The restored module did not appear")
	}
	h.click(zh.HomeResetLayout()) // The panel stays open after adding one widget back.
	h.tt.Frame()
	if l := h.a.cfg.Home; l.Order != nil || l.Hidden != nil {
		t.Errorf("Unexpected saved state after restoring defaults: %+v", l)
	}
	if got := h.homeOrder(); !slices.Equal(got, home.Normalize(home.Layout{}, homeDefaults()).Visible()) {
		t.Errorf("Unexpected order after restoring defaults: %v", got)
	}
}

func TestHomeEditRemoveAllKeepsWayBack(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	for _, id := range h.homeOrder() {
		h.click(zh.HomeRemoveModule(homeModuleTitle(locales.In("zh-Hans"), homeModuleByID(id).id)))
		h.tt.Frame()
	}
	if got := h.homeOrder(); len(got) != 0 {
		t.Fatalf("Modules remained after removing all of them: %v", got)
	}
	h.click(zh.HomeFinishEditing())
	h.tt.Frame()
	h.click(zh.HomeEdit())
	h.tt.Frame()
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.click(zh.HomeAddWidgetTitle(zh.HomeModuleDownloads()))
	h.tt.Frame()
	if got := h.homeOrder(); !slices.Equal(got, []string{"downloads"}) {
		t.Errorf("Unexpected modules after restoring one: %v", got)
	}
}

// At the minimum height of 480 with every widget removed, the add panel fits the window and Restore Defaults is reachable.
func TestHomeEditAddPanelFitsShortWindow(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	for _, id := range h.homeOrder() {
		h.click(zh.HomeRemoveModule(homeModuleTitle(locales.In("zh-Hans"), homeModuleByID(id).id)))
		h.tt.Frame()
	}
	h.tt.Resize(float32(860), float32(480))
	h.tt.Frame()
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.tt.Frame()
	if r, ok := h.tt.Find(zh.HomeResetLayout()); !ok || r.Y+r.H > 480 {
		t.Fatalf("Reset default layout control at %v extends beyond a 480-DIP-high window", r)
	}
	h.click(zh.HomeResetLayout())
	h.tt.Frame()
	if l := h.a.cfg.Home; l.Order != nil || l.Hidden != nil {
		t.Errorf("Unexpected saved state after restoring defaults: %+v", l)
	}
}

func TestHomeEditRestoringDownloadsPollsThem(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.a.cfg.Home.Hidden = []string{"downloads"}
	h.connect()
	h.enterHomeEdit()
	if n := h.fake.Requests("Downloads"); n != 0 {
		t.Fatalf("The download queue was fetched %d times while its module was hidden", n)
	}
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.click(zh.HomeAddWidgetTitle(zh.HomeModuleDownloads()))
	h.until("downloads widget added again", func() bool { return h.tt.HasText(zh.HomeDownloadTasks(6)) })
	if n := h.fake.Requests("Downloads"); n == 0 {
		t.Error("Restoring Downloads did not fetch the queue")
	}
}

func TestHomeEditRestoringStatsFetchesThem(t *testing.T) {
	heavyTest(t)
	h, _ := statsHarness(t)
	h.tt.Resize(float32(1280), float32(3200))
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "stats")
	h.connect()
	h.enterHomeEdit()
	if n := h.fake.Requests("ReadStats"); n != 0 {
		t.Fatalf("Reading stats were fetched %d times while hidden", n)
	}
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.click(zh.HomeAddWidgetTitle(zh.HomeModuleStats()))
	h.until("restored Reading stats module", func() bool {
		return h.statsLoaded() && h.tt.HasText(zh.HomeStatsWeekDoneAria(3))
	})
	if n := h.fake.Requests("ReadStats"); n != 1 {
		t.Errorf("Reading stats fetches after restoration: got %d, want 1", n)
	}
	if got := h.homeOrder(); got[len(got)-1] != "stats" {
		t.Errorf("The restored Reading stats module should be last: %v", got)
	}
}

// Escape during handle drag exits edit mode and cancels the resize; later pointer movement neither changes nor saves the width.
func TestHomeEditEscDuringResizeEndsIt(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	r, ok := h.tt.Find(zh.HomeResizeModule(zh.HomeModuleStats(), zh.HomeWidthFull()))
	if !ok {
		t.Fatal("No resize handle")
	}
	card, _ := h.tt.Find(zh.HomeModuleStats())
	x, y := r.X+r.W/2, r.Y+r.H/2
	h.drag(x, y, x+100, y)
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if h.a.homePage.editing {
		t.Fatal("Esc did not exit edit mode")
	}
	h.tt.MoveTo(ui.Point{X: x + 300, Y: y})
	h.settle()
	h.tt.Release(ui.Point{X: x + 300, Y: y})
	h.settle()
	if live, _ := h.tt.Find(zh.HomeModuleStats()); live.W != card.W {
		t.Errorf("The card width kept following the pointer after edit mode ended: %v, originally %v", live.W, card.W)
	}
	if h.a.homeSpan("stats") != home.Half || h.a.cfg.Home.Size != nil {
		t.Errorf("The width changed after leaving edit mode: %+v", h.a.cfg.Home)
	}
}

// Restoring the default arrangement happens at once, so it can be taken back.
func TestResetHomeLayoutCanBeUndone(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	act(func() { h.a.toggleHomeSpan("continue") })()
	h.settle()
	custom := h.a.cfg.Home
	h.click(zh.HomeAddWidget())
	h.click(zh.HomeResetLayout())
	h.settle()
	if reflect.DeepEqual(h.a.cfg.Home, custom) {
		t.Fatal("reset kept the custom layout")
	}
	h.click(zh.SettingsUndo())
	h.settle()
	if !reflect.DeepEqual(h.a.cfg.Home, custom) {
		t.Errorf("undo restored %+v; want %+v", h.a.cfg.Home, custom)
	}
}

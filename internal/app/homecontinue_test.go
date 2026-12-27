package app

import (
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestContTierFollowsCardWidth(t *testing.T) {
	for _, c := range []struct {
		w    float32
		want contTier
	}{{398, contCompact}, {576, contCompact}, {639, contCompact}, {640, contTwo}, {816, contTwo}, {999, contTwo}, {1000, contThree}, {1636, contThree}} {
		if got := contTierFor(c.w); got != c.want {
			t.Errorf("Card width %v was laid out as %v, want %v", c.w, got, c.want)
		}
	}
}

func TestContProgressTicksOnlyWhenPagesKnown(t *testing.T) {
	read := func(ch home.Chapter, first *home.Chapter) homeRead {
		tg, _ := home.ReadingTarget(ch, first)
		return homeRead{Reading: home.Reading{Target: tg}, unread: 14}
	}
	known := progressOf(read(home.Chapter{ID: 1, Pages: 40, LastPage: 11, LastReadAt: 1}, nil))
	if known.filled != 12 || known.page != 12 || known.pages != 40 || known.unread != 14 {
		t.Errorf("Unexpected progress partway through a chapter with a known page count: %+v", known)
	}
	if g := progressOf(read(home.Chapter{ID: 1, Pages: 300, LastPage: 0, LastReadAt: 1}, nil)); g.filled != 1 || g.pages != 300 {
		t.Errorf("Even newly started reading should light up one segment: %+v", g)
	}
	next := progressOf(read(home.Chapter{ID: 1, Read: true, LastReadAt: 1}, &home.Chapter{ID: 2, Pages: 20}))
	if next.filled != 0 || !next.notStarted || next.unread != 14 {
		t.Errorf("Unexpected progress when the next chapter has not started: %+v", next)
	}
	unknown := progressOf(read(home.Chapter{ID: 1, LastPage: 19, LastReadAt: 1}, nil))
	if unknown.filled != 0 || !unknown.started || unknown.page != 20 || unknown.pages != 0 || unknown.unread != 14 {
		t.Errorf("Unexpected progress with an unknown page count: %+v", unknown)
	}
}

func TestContSegmentGeometry(t *testing.T) {
	for _, tc := range []struct {
		w       float32
		compact bool
	}{{340, false}, {260, true}} {
		for _, pages := range []int{1, 5, 16, 24, 40, 80, 160, 300} {
			gap, segW, _ := contSegGeom(tc.w, pages, tc.compact)
			if segW <= 0 || gap < 0 {
				t.Fatalf("w=%v pages=%d compact=%v invalid segment geometry: gap=%v segW=%v", tc.w, pages, tc.compact, gap, segW)
			}
			total := float32(pages)*segW + float32(max(pages-1, 0))*gap
			if math.Abs(float64(total-tc.w)) > 0.05 {
				t.Errorf("w=%v pages=%d total width %v differs from expected %v", tc.w, pages, total, tc.w)
			}
		}
	}
}

func TestHomeQueueHoldsFiveWorks(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas, h.fake.Chapters = 9, 4
	h.tt.Resize(float32(1440), float32(900))
	h.connect()
	h.until("Home", h.homeLoaded)
	if n := len(h.a.homePage.reads); n != homeReads {
		t.Fatalf("Also Reading has %d titles, want %d", n, homeReads)
	}
	if !h.tt.HasText("1 / 5") {
		t.Errorf("Three-column Also Reading is missing the 1 / 5 count: %q", h.tt.Texts())
	}
	second := h.a.homeManga(h.a.homePage.reads[1])
	h.click(zh.HomeSwitchManga(second.title))
	h.until("switch to manga 2", func() bool { return h.a.homePage.cur == 1 && h.tt.HasText("2 / 5") })
}

func TestHomeQueueMinisInNarrowCard(t *testing.T) {
	h := homeHarness(t)
	h.tt.Resize(float32(860), float32(900))
	h.connect()
	h.until("Home", h.homeLoaded)
	if h.tt.HasText("1 / 2") {
		t.Error("Compact mode should not have an Also Reading column")
	}
	h.click(zh.HomeSwitchManga("虚构作品 3"))
	h.until("switch to manga 3", func() bool { return h.tt.HasText(zh.HomeContinueAction("", "虚构作品 3", "第 1 话")) })
}

func TestHomeContinueCoverFliesToDetail(t *testing.T) {
	h := homeHarness(t)
	h.onlyShelves()
	h.tt.Resize(float32(1100), float32(900))
	h.connect()
	h.until("Home", h.homeLoaded)
	card, _ := h.tt.Find(zh.HomeModuleContinue())
	cov := plainGeoFor(card.W, contTierFor(card.W), max(len(h.a.homePage.reads)-1, 0)).cover
	h.tt.ClickAt(ui.Point{X: card.X + cov.x + cov.w/2, Y: card.Y + cov.y + cov.h/2})
	h.until("manga details", func() bool { return h.a.detail != nil && h.a.detail.m.id == 1 })
	if d := h.a.detail; d.slot != "continue:1" || d.slotR != coverR {
		t.Errorf("Details opened from the Continue Reading cover recorded slot %q and radius %v", d.slot, d.slotR)
	}
}

// Export Continue Reading state screenshots with fake-server assets: SUKIMI_HOME_SHOTS=/path/to/output go test ./internal/app -run ContinueShots
func TestContinueShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_HOME_SHOTS")
	if dir == "" {
		t.Skip("Only runs when exporting home page screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	save := func(h *harness, name string) {
		t.Helper()
		h.tt.MoveTo(ui.Point{X: 1, Y: 899})
		for range 3 {
			h.tt.Advance(time.Second)
			h.tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, "cont-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	covered := func(h *harness) func() bool {
		return func() bool {
			r, ok := h.a.homePage.current()
			return h.homeLoaded() && ok && h.a.homeManga(r).image != nil
		}
	}
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		h := homeHarness(t)
		h.onlyShelves()
		h.fake.Chapters = 3
		h.fake.SetChapter(apitest.ChapterID(1, 2), apitest.Chapter{Order: 2, Name: "第 2 话", PageCount: 40, LastPage: 11,
			LastReadAt: time.Now().Add(-2 * time.Hour).Unix()})
		h.tt.SetDark(dark)
		h.tt.Resize(float32(1100), float32(900))
		h.connect()
		h.until("Home and covers", covered(h))
		save(h, mode+"-ticks-1100")
		h.click(zh.HomeSwitchManga("虚构作品 2"))
		save(h, mode+"-next-1100")
		h.tt.Resize(float32(1440), float32(900))
		save(h, mode+"-next-1440")
		h.a.setHomeLayout(home.SetSpan(h.a.cfg.Home, homeDefaults(), "continue", home.Half))
		h.tt.Resize(float32(1100), float32(900))
		save(h, mode+"-half-1100")
	}
	h := homeHarness(t)
	h.fake.Hidden = map[int]int64{}
	for m := 1; m <= 3; m++ {
		for k := 1; k <= 2; k++ {
			h.fake.Hidden[apitest.ChapterID(m, k)] = time.Now().Add(24 * time.Hour).Unix()
		}
	}
	h.tt.Resize(float32(1100), float32(900))
	h.connect()
	h.until("Home", h.homeLoaded)
	save(h, "empty-1100")
	h.a.setHomeLayout(home.SetSpan(h.a.cfg.Home, homeDefaults(), "continue", home.Half))
	save(h, "empty-half-1100")
	h.tt.SetDark(true)
	save(h, "empty-half-dark-1100")
}

// When Also Reading has five works, exclude the current work. Small covers stay inside the card padding in both the narrowest half-width compact layout and the two-column layout, capping two-column thumbnails to what fits beside the action buttons.
func TestHomeQueueMinisFitNarrowestCards(t *testing.T) {
	for _, tc := range []struct {
		name string
		win  float32
		span home.Span
	}{
		{"半宽 380", 2*home.HalfMin + home.CardGap + pageLeft + shelfRight, home.Half},
		{"两栏 640", 640 + pageLeft + shelfRight, home.Full},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := homeHarness(t)
			h.fake.Mangas, h.fake.Chapters = 9, 4
			h.a.cfg.Home.Size = map[string]home.Span{"continue": tc.span}
			h.tt.Resize(float32(int(tc.win)), float32(1200))
			h.connect()
			h.until("Home", h.homeLoaded)
			h.tt.Frame()
			card, _ := h.tt.Find(zh.HomeModuleContinue())
			right := card.X + card.W - homeCardPad
			cur := h.a.homePage.cur % len(h.a.homePage.reads)
			wantShown := len(h.a.homePage.reads) - 1
			if contTierFor(card.W) == contTwo {
				g := plainGeoFor(card.W, contTwo, wantShown)
				wantShown = contShelfMaxThumbs(g.infoW, zh, 1)
				if wantShown <= 0 {
					t.Fatalf("expected at least one thumbnail in narrowest two-column Chinese card (infoW=%v)", g.infoW)
				}
			}
			otherIdx := 0
			for i, x := range h.a.homePage.reads {
				m := h.a.homeManga(x)
				r, ok := h.tt.Find(zh.HomeSwitchManga(m.title))
				if i == cur {
					if ok {
						t.Errorf("Current title %s should not also appear in the switcher: %v", m.title, r)
					}
					continue
				}
				if otherIdx >= wantShown {
					if ok {
						t.Errorf("In card %v, overflow title %s should be hidden beyond maxThumbs=%d, got %v", card, m.title, wantShown, r)
					}
					otherIdx++
					continue
				}
				otherIdx++
				if !ok || r.X < card.X || r.X+r.W > right || r.Y+r.H > card.Y+card.H {
					t.Errorf("In card %v, title %s has its mini cover at %v (found=%v)", card, m.title, r, ok)
				}
			}
		})
	}
}

func TestPlainGeoLayoutBounds(t *testing.T) {
	for _, w := range []float32{380, 572, 640, 824, 1000, 1164, 1644, 1776, 1920, 2200} {
		tier := contTierFor(w)
		for others := 0; others <= 4; others++ {
			g := plainGeoFor(w, tier, others)
			if g.cover.x < g.pad || g.cover.x+g.cover.w > w-g.pad+0.01 {
				t.Errorf("w=%v others=%v cover outside horizontal bounds: %+v", w, others, g)
			}
			if g.cover.y < g.pad || g.cover.y+g.cover.h > home.CardH-g.pad+0.01 {
				t.Errorf("w=%v others=%v cover outside vertical bounds: %+v", w, others, g)
			}
			if tier != contCompact && g.pad+g.infoW > g.cover.x {
				t.Errorf("w=%v others=%v primary info overlaps the cover: %+v", w, others, g)
			}
			if tier == contThree && others > 0 {
				if g.shelfX < g.cover.x+g.cover.w || math.Abs(float64(g.shelfX+g.shelfW-(w-g.pad))) > 0.5 || g.shelfW <= 0 {
					t.Errorf("w=%v others=%v shelf is not aligned to the right margin: %+v", w, others, g)
				}
				ids := make([]int, others)
				for i := range ids {
					ids[i] = i + 1
				}
				for _, hover := range []int{0, 1} {
					rects := contSpineRects(g, ids, hover)
					last := rects[ids[len(ids)-1]]
					if math.Abs(float64(last.X+last.W-(g.shelfX+g.shelfW))) > 0.5 {
						t.Errorf("w=%v others=%v hover=%v rightmost spine is not aligned to the shelf's right edge: last=%+v shelf=[%v..%v]",
							w, others, hover, last, g.shelfX, g.shelfX+g.shelfW)
					}
				}
			}
		}
	}
}

func TestHomeContinueSingleReadHidesShelf(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas = 1
	h.tt.Resize(float32(1440), float32(900))
	h.connect()
	h.until("Home", h.homeLoaded)
	h.tt.Frame()
	if h.tt.HasText("1 / 1") {
		t.Error("Shelf should not show a 1 / 1 count when only one title is being read")
	}
	card, _ := h.tt.Find(zh.HomeModuleContinue())
	cov := plainGeoFor(card.W, contTierFor(card.W), 0).cover
	if math.Abs(float64(cov.x+cov.w-(card.W-contPad))) > 0.5 {
		t.Errorf("Large cover is not right-aligned with only one title in progress: cov=%+v cardW=%v", cov, card.W)
	}
}

func TestHomeContinueDeckFlightAnimation(t *testing.T) {
	heavyTest(t)
	h := homeHarness(t)
	h.fake.Mangas, h.fake.Chapters = 9, 4
	setPrefs(h.tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
	h.tt.Resize(float32(1440), float32(900))
	h.connect()
	h.until("Home", h.homeLoaded)
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(time.Second)

	card, _ := h.tt.Find(zh.HomeModuleContinue())
	g := plainGeoFor(card.W, contTierFor(card.W), max(len(h.a.homePage.reads)-1, 0))
	first := h.a.homeManga(h.a.homePage.reads[0])
	second := h.a.homeManga(h.a.homePage.reads[1])
	spineBefore, ok := h.tt.Find(zh.HomeSwitchManga(second.title))
	if !ok || spineBefore.X < card.X+g.shelfX-0.5 {
		t.Fatalf("The second title was not in the right-hand spine slot before switching: %v (found=%v)", spineBefore, ok)
	}

	h.click(zh.HomeSwitchManga(second.title))
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(100 * time.Millisecond)
	firstMid, ok := h.tt.Find(zh.HomeSwitchManga(first.title))
	if !ok || !h.tt.FrameRequested() {
		t.Fatalf("No transition state while switching to the second title: found first=%v FramePending=%v", ok, h.tt.FrameRequested())
	}
	if firstMid.X <= card.X+g.cover.x+5 || firstMid.X >= card.X+g.shelfX-5 || firstMid.W >= g.cover.w-5 {
		t.Errorf("The former main cover was not in flight from center to spine: firstMid=%v coverX=%v shelfX=%v", firstMid, card.X+g.cover.x, card.X+g.shelfX)
	}

	h.tt.Advance(time.Second)
	firstSettled, _ := h.tt.Find(zh.HomeSwitchManga(first.title))
	if firstSettled.X < card.X+g.shelfX-0.5 || math.Abs(float64(firstSettled.W-spineBefore.W)) > 1 {
		t.Errorf("The first title did not settle in a spine slot: got=%v wantW approximately %v", firstSettled, spineBefore.W)
	}

	h.tt.ClickAt(ui.Point{X: card.X + g.cover.x + g.cover.w/2, Y: card.Y + g.cover.y + g.cover.h/2})
	h.until("manga details", func() bool { return h.a.detail != nil && h.a.detail.m.id == second.id })
	if h.a.detail.slot != "continue:"+strconv.Itoa(second.id) {
		t.Errorf("Opening details from the new center cover recorded slot %q", h.a.detail.slot)
	}
	act(func() {
		act(h.a.closeDetail)()
		h.a.section = sectionHome
	})()

	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.tt.Frame()
	h.click(zh.HomeSwitchManga(first.title))
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Frame()
	secondReduced, ok := h.tt.Find(zh.HomeSwitchManga(second.title))
	if !ok || secondReduced.X < card.X+g.shelfX-0.5 || h.tt.FrameRequested() {
		t.Errorf("Switching titles with reduced motion did not settle in one frame: second=%v FramePending=%v", secondReduced, h.tt.FrameRequested())
	}
}

// If one long series fills the recent-reading window, both styles still provide Resume and Details without exposing the query limit.
func TestHomeQueueDoesNotShowRecentWindowLimit(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas, h.fake.Chapters = 6, backend.RecentReadsLimit+10
	const read = backend.RecentReadsLimit + 5
	now := time.Now().Unix()
	for i := 1; i <= read; i++ {
		h.fake.SetChapter(apitest.ChapterID(1, i), apitest.Chapter{Order: i, Name: "第 " + strconv.Itoa(i) + " 话", Read: true, PageCount: 3, LastPage: 2, LastReadAt: now - int64(read-i)})
	}
	h.tt.Resize(float32(1440), float32(900))
	h.connect()
	h.until("Home", h.homeLoaded)
	p := h.a.homePage
	r, ok := p.current()
	if !ok || len(p.recent) < backend.RecentReadsLimit || len(p.reads) >= homeReads {
		t.Fatalf("Fixture did not fill the recent-reading window or leave a Continue Reading candidate: %d entries, %d books", len(p.recent), len(p.reads))
	}
	if !r.Target.Next || r.Target.Chapter.ID != apitest.ChapterID(1, read+1) {
		t.Fatalf("Continue Reading did not target the next chapter of the long title: %+v", r.Target)
	}
	cont := zh.HomeContinueAction("next", r.title, r.Target.Chapter.Name)
	details := zh.HomeMangaDetails(r.title)
	old := "仅统计最近 " + strconv.Itoa(backend.RecentReadsLimit) + " 话的阅读记录"
	for _, st := range []string{"regular", "ticket"} {
		t.Run(st, func(t *testing.T) {
			act(func() { h.a.cfg.Home.Style = map[string]string{"continue": st} })()
			for _, width := range []float32{1440, 860} {
				h.tt.Resize(width, 900)
				h.tt.Frame()
				if h.tt.HasText(old) || !h.tt.HasText(cont) || !h.tt.HasText(details) {
					t.Errorf("Unexpected button row at width %v: %q", width, h.tt.Texts())
				}
				if st == "regular" && width == 1440 {
					maybeShot(t, h, "continue-reading-clean.png")
				}
			}
		})
	}
	h.click(cont)
	h.until("continue to the next chapter", func() bool {
		return h.a.screen == screenReader && h.tt.HasText(joinDot(r.title, r.Target.Chapter.Name))
	})
}

// When the work changes, transition the primary button's cover color rather than jumping. With reduced motion, switch in a single frame.
func TestHomeContinueColorsFadeOnSwap(t *testing.T) {
	heavyTest(t)
	h := homeHarness(t)
	h.tt.Resize(float32(1440), float32(900))
	h.connect()
	h.until("Home", h.homeLoaded)
	h.motionOn()
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(time.Second)
	// Sample just inside the left rounded edge of the primary button, away from the icon and text.
	fill := func() color.RGBA {
		t.Helper()
		r, _ := h.a.homePage.current()
		m := h.a.homeManga(r)
		next := "other"
		if r.Target.Next {
			next = "next"
		}
		btn, ok := h.tt.Find(zh.HomeContinueAction(next, m.title, r.Target.Chapter.Name))
		if !ok {
			t.Fatalf("Missing Continue Reading button for %s: %q", m.title, h.tt.Texts())
		}
		img := h.tt.Image()
		k := float32(img.Bounds().Dx()) / 1440
		return img.RGBAAt(int((btn.X+6)*k), int((btn.Y+btn.H/2)*k))
	}
	before := fill()
	second := h.a.homeManga(h.a.homePage.reads[1])
	h.click(zh.HomeSwitchManga(second.title))
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(120 * time.Millisecond)
	mid := fill()
	h.tt.Advance(time.Second)
	after := fill()
	if before == after {
		t.Fatalf("The two titles' primary buttons are both %v, so a fade cannot be measured", before)
	}
	if mid == before || mid == after {
		t.Errorf("At 120 ms after switching titles, the primary button was already %v; expected a color between %v and %v", mid, before, after)
	}

	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.tt.Frame()
	first := h.a.homeManga(h.a.homePage.reads[0])
	h.click(zh.HomeSwitchManga(first.title))
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Frame()
	if got := fill(); got != before {
		t.Errorf("Switching to the first title with reduced motion left the primary button %v; expected %v in one frame", got, before)
	}
}

func TestHomeContinueCoverKeyboardAccess(t *testing.T) {
	tabToCover := func(t *testing.T, h *harness, label string, near ui.Rect) ui.AccessInfo {
		t.Helper()
		focused := func() (ui.AccessInfo, bool) {
			for _, a := range h.tt.AccessAll() {
				if a.Focused && a.Role == ui.RoleButton && a.Name == label &&
					math.Abs(float64(a.Bounds.X-near.X)) <= 4 &&
					math.Abs(float64(a.Bounds.Y-near.Y)) <= 4 &&
					math.Abs(float64(a.Bounds.W-near.W)) <= 4 {
					return a, true
				}
			}
			return ui.AccessInfo{}, false
		}
		if a, ok := focused(); ok {
			return a
		}
		for range 120 {
			h.tt.Key(0, ui.KeyTab)
			if a, ok := focused(); ok {
				return a
			}
		}
		t.Fatalf("Tab never reached cover button %q near %+v", label, near)
		return ui.AccessInfo{}
	}

	verifyCoverKeys := func(t *testing.T, h *harness, label string, coverRect ui.Rect, wantID int) {
		t.Helper()
		wantSlot := "continue:" + strconv.Itoa(wantID)

		// opened counts the detail requests of one activation. Both ends wait for requests to land: one still on its way
		// from the previous activation would otherwise be counted here, and a second one of this activation missed.
		idle := func() bool { return h.a.inflight.Load() == 0 }
		opened := func(key string, before int) {
			t.Helper()
			h.until("detail requests settled", idle)
			if got := h.fake.Requests("MangaDetail") - before; got != 1 {
				t.Errorf("%s on Continue Reading cover triggered %d MangaDetail requests, want 1", key, got)
			}
		}

		// Enter opens details from the cover once without double activation.
		tabToCover(t, h, label, coverRect)
		h.until("no requests on their way", idle)
		mangaReqs := h.fake.Requests("MangaDetail")
		h.tt.Key(0, ui.KeyEnter)
		h.until("detail opened via Enter", func() bool { return h.a.detail != nil && h.a.detail.m.id == wantID })
		if d := h.a.detail; d.slot != wantSlot {
			t.Errorf("Enter opened detail with slot %q, want %q (proving cover activated rather than Details button)", d.slot, wantSlot)
		}
		opened("Enter", mangaReqs)
		h.tt.Key(0, ui.KeyEscape)
		h.until("returned to Home", func() bool { return h.a.detail == nil && h.a.section == sectionHome })

		// Space activates on key release and opens details from the cover once.
		tabToCover(t, h, label, coverRect)
		h.until("no requests on their way", idle)
		mangaReqs = h.fake.Requests("MangaDetail")
		h.tt.KeyPress(0, ui.KeySpace)
		h.tt.Frame()
		if h.a.detail != nil {
			t.Fatal("Space keydown opened details before key release")
		}
		h.tt.KeyRelease(0, ui.KeySpace)
		h.tt.Frame()
		h.until("detail opened via Space", func() bool { return h.a.detail != nil && h.a.detail.m.id == wantID })
		if d := h.a.detail; d.slot != wantSlot {
			t.Errorf("Space opened detail with slot %q, want %q", d.slot, wantSlot)
		}
		opened("Space", mangaReqs)
		h.tt.Key(0, ui.KeyEscape)
		h.until("returned to Home", func() bool { return h.a.detail == nil && h.a.section == sectionHome })
	}

	t.Run("plain two-column contCover", func(t *testing.T) {
		h := homeHarness(t)
		h.onlyShelves()
		h.tt.Resize(float32(1100), float32(900))
		h.connect()
		h.until("Home", h.homeLoaded)
		card, _ := h.tt.Find(zh.HomeModuleContinue())
		cov := plainGeoFor(card.W, contTierFor(card.W), max(len(h.a.homePage.reads)-1, 0)).cover
		rect := ui.Rect{X: card.X + cov.x, Y: card.Y + cov.y, W: cov.w, H: cov.h}
		verifyCoverKeys(t, h, zh.HomeMangaDetails("虚构作品 1"), rect, 1)
	})

	t.Run("ticket stamp contCover", func(t *testing.T) {
		h := ticketHarness(t, 816, home.Full)
		h.connect()
		h.until("Home", h.homeLoaded)
		h.tt.Frame()
		card, _ := h.tt.Find(zh.HomeModuleContinue())
		rect := ui.Rect{X: card.X + card.W - ticketStampRight, Y: card.Y + ticketStampTop, W: ticketStampW, H: ticketStampH}
		verifyCoverKeys(t, h, zh.HomeMangaDetails("虚构作品 1"), rect, 1)
	})

	t.Run("plain three-column contDeck hero and spine", func(t *testing.T) {
		h := homeHarness(t)
		h.fake.Mangas, h.fake.Chapters = 5, 4
		h.tt.Resize(float32(1440), float32(900))
		h.connect()
		h.until("Home", h.homeLoaded)
		card, _ := h.tt.Find(zh.HomeModuleContinue())
		g := plainGeoFor(card.W, contTierFor(card.W), max(len(h.a.homePage.reads)-1, 0))
		rect := ui.Rect{X: card.X + g.cover.x, Y: card.Y + g.cover.y, W: g.cover.w, H: g.cover.h}
		first := h.a.homeManga(h.a.homePage.reads[0])
		verifyCoverKeys(t, h, zh.HomeMangaDetails(first.title), rect, first.id)

		// Non-hero spines must not expose dead empty-label RoleButton stops.
		for _, a := range h.tt.AccessAll() {
			if a.Role == ui.RoleButton && a.Name == "" {
				t.Errorf("found unnamed RoleButton in Continue Reading deck at %+v", a.Bounds)
			}
		}

		// Activating a spine via keyboard switches the active work without opening details.
		second := h.a.homeManga(h.a.homePage.reads[1])
		switchLabel := zh.HomeSwitchManga(second.title)
		reached := false
		for range 120 {
			h.tt.Key(0, ui.KeyTab)
			if got, ok := h.tt.AccessByRole(ui.RoleButton, switchLabel); ok && got.Focused {
				reached = true
				break
			}
		}
		if !reached {
			t.Fatalf("Tab never reached spine button %q", switchLabel)
		}
		h.tt.Key(0, ui.KeyEnter)
		h.until("switched to second work", func() bool { return h.a.homePage.cur == 1 })
		if h.a.detail != nil {
			t.Errorf("activating spine button also opened detail page: %+v", h.a.detail.m)
		}
	})
}

func TestContShelfMaxThumbs(t *testing.T) {
	for _, loc := range []string{"zh-Hans", "en"} {
		msgs := locales.In(loc)
		if got := contShelfMaxThumbs(120, msgs, 1); got != 0 {
			t.Errorf("locale=%s narrow infoW=120 got %d, want 0", loc, got)
		}
		if got := contShelfMaxThumbs(plainGeoFor(816, contTwo, 4).infoW, msgs, 1); got != homeReads-1 {
			t.Errorf("locale=%s wide contTwo cardW=816 got %d, want %d", loc, got, homeReads-1)
		}
		prev := -1
		for cardW := float32(640); cardW < 1000; cardW += 4 {
			got := contShelfMaxThumbs(plainGeoFor(cardW, contTwo, 4).infoW, msgs, 1)
			if got < 0 || got > homeReads-1 {
				t.Fatalf("locale=%s cardW=%v out of range: %d", loc, cardW, got)
			}
			if got < prev {
				t.Fatalf("locale=%s cardW=%v decreased from %d to %d", loc, cardW, prev, got)
			}
			prev = got
		}
	}
	// Enlarged text scale shrinks available room cleanly to 0 rather than returning negative counts.
	if got := contShelfMaxThumbs(plainGeoFor(640, contTwo, 4).infoW, locales.In("en"), 1.5); got != 0 {
		t.Errorf("en textScale=1.5 at cardW=640 got %d, want 0", got)
	}
}

func TestHomeContinueTwoColumnThumbsDoNotOverlapDetails(t *testing.T) {
	h := homeHarness(t)
	h.fake.Mangas, h.fake.Chapters = 9, 4
	h.tt.Resize(1100, 720)
	h.connect()
	h.until("Home", h.homeLoaded)
	if got := len(h.a.homePage.reads); got != homeReads {
		t.Fatalf("Continue Reading has %d works, want %d", got, homeReads)
	}

	for _, loc := range []string{"zh-Hans", "en"} {
		msgs := locales.In(loc)
		h.tt.SetLocale(loc)
		for _, dark := range []bool{false, true} {
			h.tt.SetDark(dark)
			themeName := "light"
			if dark {
				themeName = "dark"
			}
			for _, winW := range []float32{924, 980, 1100} {
				name := loc + "/" + themeName + "/" + strconv.Itoa(int(winW)) + "x720"
				t.Run(name, func(t *testing.T) {
					h.tt.Resize(winW, 720)
					h.tt.Frame()

					card, ok := h.tt.Find(msgs.HomeModuleContinue())
					if !ok {
						t.Fatalf("missing Continue Reading card %q", msgs.HomeModuleContinue())
					}
					tier := contTierFor(card.W)
					if tier != contTwo {
						t.Fatalf("card width %v gave tier %v, want contTwo", card.W, tier)
					}
					g := plainGeoFor(card.W, tier, len(h.a.homePage.reads)-1)

					cur := h.a.homePage.cur % len(h.a.homePage.reads)
					lead := h.a.homeManga(h.a.homePage.reads[cur])
					detailsLabel := msgs.HomeMangaDetails(lead.title)
					var details ui.Rect
					foundDetails := false
					for _, a := range h.tt.AccessAll() {
						if a.Role == ui.RoleButton && a.Name == detailsLabel && a.Bounds.H <= ctrlH+4 {
							details = a.Bounds
							foundDetails = true
							break
						}
					}
					if !foundDetails {
						t.Fatalf("missing Details button %q", detailsLabel)
					}

					var shown []ui.Rect
					for i, x := range h.a.homePage.reads {
						if i == cur {
							continue
						}
						m := h.a.homeManga(x)
						if a, ok := h.tt.AccessByRole(ui.RoleButton, msgs.HomeSwitchManga(m.title)); ok {
							shown = append(shown, a.Bounds)
						}
					}

					if winW >= 1100 && len(shown) != homeReads-1 {
						t.Errorf("wide two-column window (%v) showed %d thumbnails, want all %d", winW, len(shown), homeReads-1)
					}
					if len(shown) == 0 {
						return
					}

					leftThumb := shown[0]
					for _, r := range shown[1:] {
						if r.X < leftThumb.X {
							leftThumb = r
						}
					}
					detailsRight := details.X + details.W
					if detailsRight >= leftThumb.X {
						t.Errorf("leftmost thumbnail %+v overlaps Details button %+v (overlap=%.1fpx, infoW=%.1f, shown=%d)",
							leftThumb, details, detailsRight-leftThumb.X, g.infoW, len(shown))
					}
					infoRight := card.X + g.pad + g.infoW
					for _, r := range shown {
						if r.X < card.X+g.pad-0.5 || r.X+r.W > infoRight+0.5 {
							t.Errorf("thumbnail %+v outside info column [%.1f..%.1f]", r, card.X+g.pad, infoRight)
						}
					}
				})
			}
		}
	}
}

func TestContinueThumbnailToDetails(t *testing.T) {
	for _, width := range []int{860, 1160, 1440} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			h := homeHarness(t)
			h.onlyShelves()
			h.fake.Mangas, h.fake.Chapters = 9, 4
			h.tt.Resize(float32(width), 850)
			setPrefs(h.tt, ui.Preferences{TextScale: 1})
			h.connect()
			h.until("Home", h.homeLoaded)
			h.settle()
			p := h.a.homePage
			first, second := h.a.homeManga(p.reads[0]), h.a.homeManga(p.reads[1])
			h.click(zh.HomeSwitchManga(second.title))
			if width == 1440 {
				// The existing wide deck moves the spine button itself.
				h.tt.Advance(time.Second)
			} else {
				h.tt.Advance(50 * time.Millisecond)
			}
			h.click(zh.HomeSwitchManga(first.title))
			h.tt.Advance(time.Second)
			h.click(zh.HomeDetails())
			h.until("details", func() bool { return h.a.detail != nil })
			if d := h.a.detail; d.m.id != first.id || d.slot != "continue:"+strconv.Itoa(first.id) || d.slotR != coverR {
				t.Fatalf("wrong detail endpoint: %d %s %v", d.m.id, d.slot, d.slotR)
			}
			h.tt.Advance(time.Second)
			h.tt.Key(0, ui.KeyEscape)
			h.until("return to card", func() bool { return h.a.detail == nil && h.a.section == sectionHome })
		})
	}
}

// Opening details while a thumbnail is growing must pick up the visible
// image, even though the button is already in its final position.
func TestContinueFlightStartsAtMovingThumbnail(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		t.Run("reduce="+strconv.FormatBool(reduce), func(t *testing.T) {
			h := homeHarness(t)
			h.onlyShelves()
			h.fake.Mangas, h.fake.Chapters = 9, 4
			h.tt.Resize(1160, 850)
			setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: reduce})
			h.connect()
			h.until("Home", h.homeLoaded)
			h.settle()
			p := h.a.homePage
			target := h.a.homeManga(p.reads[2])
			h.click(zh.HomeSwitchManga(target.title))
			h.tt.Advance(32 * time.Millisecond)
			h.click(zh.HomeDetails())
			if h.a.detail == nil || h.a.detail.m.id != target.id {
				t.Fatal("details did not follow the selected thumbnail")
			}
			if !reduce {
				f := h.a.flight
				if f == nil || f.from.W <= contThumbW || f.from.W >= contCoverW {
					t.Fatalf("expected a cover between thumbnail and lead size: %+v", f)
				}
			} else {
				h.tt.Frame()
				if h.a.flight != nil {
					t.Fatal("reduced motion left an active cover flight")
				}
			}
		})
	}
}

// The Home read button answers the pointer as the one on the detail page does.
func TestHomeContinueButtonSwellsUnderPointer(t *testing.T) {
	h := homeHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	h.until("Home", h.homeLoaded)
	h.tt.Advance(time.Second)
	r := h.a.homePage.reads[h.a.homePage.cur]
	next := "other"
	if r.Target.Next {
		next = "next"
	}
	label := zh.HomeContinueAction(next, h.a.homeManga(r).title, r.Target.Chapter.Name)
	rest, ok := h.tt.Find(label)
	if !ok {
		t.Fatalf("could not find %q", label)
	}
	h.tt.MoveTo(rest.Center())
	h.tt.Advance(time.Second)
	over, _ := h.tt.Find(label)
	if got, want := over.W-rest.W, float32(buttonSwell*buttonHover); got < want-0.3 || got > want+0.3 {
		t.Errorf("under the pointer the button grew by %.2f, want %.2f", got, want)
	}
	h.tt.MoveTo(ui.Point{X: 2, Y: 2})
	h.tt.Advance(2 * time.Second)
	if back, _ := h.tt.Find(label); !rectNear(back, rest, 0.1) {
		t.Errorf("after the pointer left the button is at %v, want %v", back, rest)
	}
}

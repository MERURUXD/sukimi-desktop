package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestHeroColumnsShrinkContinuously(t *testing.T) {
	prevGap, prevAside := float32(gapTight), float32(asideMinW)
	for w := float32(heroMinW); w <= heroWideW+200; w++ {
		gap, aside := heroColumns(w)
		if info := w - coverW - aside - 2*gap; info < infoTight {
			t.Fatalf("At content width %v, the information panel shrank to %v", w, info)
		}
		if gap < prevGap || aside < prevAside || gap-prevGap > 1 || aside-prevAside > 1 {
			t.Fatalf("Abrupt size change at content width %v: gap %v to %v, right column %v to %v", w, prevGap, gap, prevAside, aside)
		}
		prevGap, prevAside = gap, aside
	}
	if prevGap != heroGap || prevAside != asideW {
		t.Fatalf("Wide layout should keep the gap at %v and the right column at %v; got %v and %v", heroGap, asideW, prevGap, prevAside)
	}
	if _, aside := heroColumns(heroMinW - 1); aside != 0 {
		t.Fatalf("Right column should collapse when three columns do not fit; got %v", aside)
	}
}

// Content width is window width minus the sidebar and right margin.
const (
	narrowestWindow = 860
	threeColumnsAt  = heroMinW + pageLeft + 32
)

func narrowHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.fake.SetTrackers(fakeTrackers[:1])
	fakeRichBangumi(t, h)
	h.tt.Resize(1400, 760)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, LastChapterRead: 2, TotalChapters: 24, Score: 8, DisplayScore: "8"}})
	h.a.reloadMangaTracks(1)
	h.until("linked status", func() bool { return h.tt.HasText(zh.TrackingDetails()) && h.tt.HasText("7.2") })
	return h
}

func (h *harness) widen(w float32) {
	h.tt.Resize(w, 760)
	h.settle()
}

// shows checks whether a name is in the accessibility tree. Find and HasText also see the hidden right pane.
func (h *harness) shows(label string) bool {
	_, ok := h.tt.AccessNamed(label)
	return ok
}

func trackRowLabel() string {
	r := trackProgressCounter(zh, backend.Track{LastChapterRead: 2, TotalChapters: 24})
	return zh.TrackingOpenAll("Bangumi 7.2 · " + joinNonEmpty(" · ", zh.TrackingStatusReading(), r))
}

func TestDetailKeepsRatingAtEveryWidth(t *testing.T) {
	h := narrowHarness(t)
	row := trackRowLabel()
	var headY float32
	for _, w := range []float32{1400, heroWideW + pageLeft + 32, heroWideW + pageLeft + 31, 1100, threeColumnsAt, threeColumnsAt - 1, narrowestWindow} {
		h.widen(w)
		aside, compact := h.shows(zh.TrackingBangumiAndTracking()), h.shows(row)
		if three := w >= threeColumnsAt; aside != three || compact == three {
			t.Fatalf("At window width %v: right column %v, rating row %v; visible text %q", w, aside, compact, h.tt.Texts())
		}
		head, ok := h.tt.Find(zh.DetailFilterChapters())
		if !ok {
			t.Fatalf("No chapter filter at window width %v", w)
		}
		if headY == 0 {
			headY = head.Y
		} else if head.Y != headY {
			t.Fatalf("At window width %v, chapter rows shifted from %v to %v", w, headY, head.Y)
		}
	}
}

// At minimum window width, all button and chapter controls stay inside the window, and ratings do not overlap buttons.
func TestDetailNarrowestWindowNothingOverflows(t *testing.T) {
	h := narrowHarness(t)
	h.widen(narrowestWindow)
	for _, locale := range []string{"zh-Hans", "en"} {
		h.tt.SetLocale(locale)
		h.settle()
		m := locales.In(locale)
		for _, label := range []string{m.DetailMoreActions(), m.DetailSelect(), m.DetailSortNewest(), m.DetailFilterChapters()} {
			r, ok := h.tt.Find(label)
			if !ok || r.X+r.W > narrowestWindow-32+1 {
				t.Fatalf("%s: %q overflows the content area: %v %v", locale, label, r, ok)
			}
		}
		track, _ := h.tt.Find(m.DetailFilterChapters())
		last, ok := h.tt.Find(detailChapterFilterLabel(m, 3, 0))
		if !ok || last.X+last.W > track.X+track.W+1 {
			t.Fatalf("%s: filter segment %v extends beyond track %v", locale, last, track)
		}
	}
	h.tt.SetLocale("zh-Hans")
	h.settle()
	row, ok1 := h.tt.Find(trackRowLabel())
	more, ok2 := h.tt.Find(zh.DetailMoreActions())
	if !ok1 || !ok2 || row.Y+row.H > more.Y {
		t.Fatalf("Rating row overlaps the action row: %v %v", row, more)
	}
}

// Actions stay available when folded into the ratings row. Switching back and forth does not refetch or rebuild the right pane.
func TestDetailTrackRowOpensWholePanel(t *testing.T) {
	h := narrowHarness(t)
	requests := h.fake.Requests("MangaTracks")
	subject := h.a.bangumiData().mangas[1]
	h.widen(narrowestWindow)
	if h.shows(zh.TrackingMyScore()) {
		t.Fatal("Controls in the collapsed right column should be unavailable to screen readers and keyboard navigation")
	}
	h.click(trackRowLabel())
	h.settle()
	for _, label := range []string{zh.TrackingBgmEntry(), zh.TrackingBangumiDetails(), zh.TrackingScore("8"), zh.TrackingMyScore()} {
		if !h.shows(label) {
			t.Fatalf("Tracking panel did not contain %q; visible text %q", label, h.tt.Texts())
		}
	}
	h.click(zh.TrackingBangumiDetails())
	h.until("entry details", func() bool { return h.tt.HasText(zh.TrackingChooseAnother()) })
	h.click(zh.CommonClose())
	h.until("panel closed", func() bool { return h.a.trackSheet == nil })
	for range 3 {
		h.widen(1400)
		h.widen(narrowestWindow)
	}
	if got := h.fake.Requests("MangaTracks"); got != requests || h.a.bangumiData().mangas[1] != subject {
		t.Fatalf("Changing layouts made another request: %d to %d", requests, got)
	}
}

// Export intermediate layout-transition frames: SUKIMI_UI_ARTIFACTS=/path/to/output go test ./internal/app -run TestDetailStackVisual
func TestDetailStackVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := narrowHarness(t)
	h.widen(threeColumnsAt)
	saveShot(t, h, "stack-three.png")
	h.motionOn()
	h.settle()
	h.tt.Resize(threeColumnsAt-1, 760)
	h.tt.Frame()
	for i, step := range []time.Duration{60, 60, 80} {
		h.tt.Advance(step * time.Millisecond)
		h.tt.Frame()
		writeShot(t, h, fmt.Sprintf("stack-mid%d.png", i+1))
	}
	saveShot(t, h, "stack-two.png")
	h.widen(narrowestWindow)
	saveShot(t, h, "stack-860.png")
	h.click(trackRowLabel())
	saveShot(t, h, "stack-860-panel.png")
	h.a.trackSheet.win.open = false
	touch()
	h.until("panel closed", func() bool { return h.a.trackSheet == nil })
	h.tt.SetLocale("en")
	saveShot(t, h, "stack-860-en.png")
	h.widen(threeColumnsAt)
	saveShot(t, h, "stack-1064-en.png")
	h.tt.SetDark(true)
	saveShot(t, h, "stack-1064-en-dark.png")
	h.tt.SetDark(false)
	h.fake.SetTrackers(fakeTrackers)
	h.fake.SetTracks(nil)
	h.a.loadTrackers()
	h.a.reloadMangaTracks(1)
	h.until("unlinked status", func() bool { return len(h.a.mangaTracking(1).records) == 0 && len(h.a.trackingData().trackers) == 3 })
	saveShot(t, h, "stack-1064-en-guess.png")
	h.widen(narrowestWindow)
	saveShot(t, h, "stack-860-en-guess.png")
}

// writeShot is like saveShot but does not wait for animations to finish.
func writeShot(t *testing.T, h *harness, name string) {
	t.Helper()
	f, err := os.Create(filepath.Join(os.Getenv("SUKIMI_UI_ARTIFACTS"), name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, h.tt.Image()); err != nil {
		t.Fatal(err)
	}
}

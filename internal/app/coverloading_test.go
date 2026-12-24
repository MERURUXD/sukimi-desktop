package app

import (
	"bytes"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// openSourceWithCovers opens the first source page, waits for its covers, and returns it.
func openSourceWithCovers(t *testing.T, h *harness) *sourcePage {
	t.Helper()
	h.click(zh.BrowseOpenSource("青空漫画"))
	var p *sourcePage
	h.until("all covers loaded", func() bool {
		p = h.a.browse.open
		return p != nil && !p.loading && len(p.items) > 0 && p.items[0].requested && h.coversLanded()
	})
	return p
}

// coversLanded reports whether all requested covers arrived or failed. The test delivers worker results only through until.
// Wait for the covers before comparing frames, or the loading shimmer may still be moving.
func (h *harness) coversLanded() bool {
	for _, m := range h.a.mangas {
		if m.requested && h.a.coverLoading(m) {
			return false
		}
	}
	for _, m := range h.a.strays {
		if m.requested && h.a.coverLoading(m) {
			return false
		}
	}
	return true
}

// motionOn waits for covers before disabling Reduce Motion for frame comparisons.
func (h *harness) motionOn() {
	h.until("cover", h.coversLanded)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
}

// settled lets the transition finish, then reports whether animation frames are still requested.
func settled(h *harness) bool {
	h.tt.Advance(2 * time.Second)
	h.tt.Frame()
	return h.tt.FrameRequested()
}

// shimmering steps the clock over a shimmer cycle after the transition to check if pixels still change.
// The shimmer uses a timer, so check pixels rather than FramePending.
func shimmering(h *harness) bool {
	settled(h)
	prev := h.tt.Image()
	for range 4 {
		h.tt.Advance(shimmerPeriod / 4)
		cur := h.tt.Image()
		if !bytes.Equal(prev.Pix, cur.Pix) {
			return true
		}
		prev = cur
	}
	return false
}

func TestCoverFailureStopsLoading(t *testing.T) {
	h := browseHarness(t)
	h.fake.SetCoverImage(func(id int) []byte {
		if id == 602 {
			return []byte("这不是图片")
		}
		return nil
	})
	p := openSourceWithCovers(t, h)
	var bad, good *manga
	for _, m := range p.items {
		switch m.id {
		case 602:
			bad = m
		case 601:
			good = m
		}
	}
	if bad == nil || good == nil {
		t.Fatal("The first source page did not contain IDs 601 and 602")
	}
	if !bad.coverFailed || h.a.coverLoading(bad) {
		t.Errorf("An undecodable cover should be marked failed and stop showing the loading state: failed=%v", bad.coverFailed)
	}
	if good.coverFailed || good.image == nil {
		t.Error("A valid cover should not be marked failed")
	}
}

func TestCoverShimmerOnlyWhileLoading(t *testing.T) {
	heavyTest(t)
	h := browseHarness(t)
	p := openSourceWithCovers(t, h)
	m := p.items[0]
	img := m.image
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	if shimmering(h) || h.tt.FrameRequested() {
		t.Fatal("The page kept animating after all covers loaded")
	}

	act(func() { m.image = nil })() // Simulate a request that is not yet complete or failed.
	if !h.a.coverLoading(m) {
		t.Fatal("A missing cover without a recorded failure should count as loading")
	}
	if !shimmering(h) {
		t.Error("The loading cover did not show a shimmer animation")
	}

	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	if shimmering(h) {
		t.Error("The loading placeholder still animated with Reduce Motion enabled")
	}
	setPrefs(h.tt, ui.Preferences{TextScale: 1})

	act(func() { m.coverFailed = true })()
	if shimmering(h) {
		t.Error("The cover kept showing its loading animation after the fetch failed")
	}
	act(func() { m.coverFailed = false })()

	h.tt.Frame()
	act(func() { m.image = img })()
	h.tt.Frame()
	if !h.tt.FrameRequested() {
		t.Error("The newly loaded cover did not fade in")
	}
	if settled(h) {
		t.Error("Animation frames were still requested after the fade-in ended")
	}
}

func TestCoverAlreadyLoadedDoesNotFade(t *testing.T) {
	h := browseHarness(t)
	openSourceWithCovers(t, h)
	h.tt.Key(backMods, backKey) // Returning to Browse unmounts all source-page cards.
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	if settled(h) {
		t.Fatal("The idle Browse page still requested animation frames")
	}
	// Source manga are reused by ID, so their covers are already in memory on reopen.
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.until("source", func() bool { p := h.a.browse.open; return p != nil && !p.loading && len(p.items) > 0 })
	if h.a.browse.open.items[0].image == nil {
		t.Fatal("The cover was not cached in memory when the source was reopened")
	}
	// Mount the page alone: opening it from Browse has a transition of its own, which would hide a fade.
	tt := ui.NewTesterWith(func() { h.a.sourceView(h.a.browse.open) }, testerW, 700, ui.TesterOptions{
		Preferences: ui.Preferences{TextScale: 1},
		Now:         testerNow(h.tt),
	})
	tt.Frame()
	tt.Frame() // The size binding updates after a frame. A fade would still be pending because the clock has not moved.
	if tt.FrameRequested() {
		t.Error("A cover already available on entry should not fade in")
	}
}

// Library tiles and source cards share cover painting: shimmer while loading, stop on failure, and fade in on arrival.
func TestLibraryTileCoverLoading(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavLibrary())
	h.until("library covers", func() bool {
		for _, m := range h.a.mangas {
			if m.image == nil {
				return false
			}
		}
		return true
	})
	m := h.a.mangas[0]
	img := m.image
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	if shimmering(h) {
		t.Fatal("The library kept animating after all covers loaded")
	}
	act(func() { m.image = nil })()
	if !shimmering(h) {
		t.Error("The loading cover in the library did not shimmer")
	}
	act(func() { m.coverFailed = true })()
	if shimmering(h) {
		t.Error("The library cover kept showing its loading animation after the fetch failed")
	}
	act(func() { m.coverFailed = false })()
	h.tt.Frame()
	act(func() { m.image = img })()
	h.tt.Frame()
	if !h.tt.FrameRequested() {
		t.Error("The newly loaded library cover did not fade in")
	}
}

// A failed library load must still start the cover worker for Home, Updates, and History.
func TestCoverWorkersStartWhenLibraryFails(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailDownload("Library", 100)
	h.connect()
	h.until("library load failure", func() bool { return h.a.libraryErr != nil })
	if h.a.coverJobs == nil {
		t.Fatal("Cover workers did not start when the library failed to load")
	}
}

// Show a notice if a refresh fails elsewhere, where the Library's inline error is not visible. In the Library, show only the inline error.
func TestLibraryFailureOffPageToasts(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library loading", func() bool { return h.a.libraryLoaded && !h.a.busy })
	h.fake.FailDownload("Library", 100)
	for _, tc := range []struct {
		section string
		toast   bool
	}{{sectionLib, false}, {sectionHome, true}} {
		h.post(func() { h.a.section, h.a.toastsReset = tc.section, true; h.a.loadLibrary() })
		h.until("library refresh failure", func() bool { return h.a.libraryErr != nil && !h.a.busy })
		h.tt.Frame()
		if got := h.failures() > 0; got != tc.toast {
			t.Errorf("refresh failure on page %s: notice=%v, want %v", tc.section, got, tc.toast)
		}
		h.post(func() { h.a.libraryErr = nil })
	}
}

// A visible error must update when the locale changes.
func TestLibraryErrorFollowsLocale(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailDownload("Library", 100)
	h.connect()
	h.until("library load failure", func() bool { return h.a.libraryErr != nil && !h.a.busy })
	h.post(func() { h.a.section = sectionLib })
	h.tt.Frame()
	if !h.tt.HasText(h.a.libraryErr(zh)) {
		t.Fatal("The Library page did not show the Chinese error")
	}
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	h.tt.Frame()
	if en := h.a.libraryErr(locales.In("en")); !h.tt.HasText(en) || h.tt.HasText(h.a.libraryErr(zh)) {
		t.Errorf("The error remained in Chinese after switching to English")
	}
}

// Source tiles rebuild for their own manga, not for unrelated updates such as arriving covers or queue polls.
// Those unrelated updates must preserve hover, focus, and transitions.
func TestSourceCardsSurviveUnrelatedUpdates(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.click(zh.NavBrowse())
	h.until("source", func() bool { return h.tt.HasText(zh.BrowseOpenSource("青空漫画")) })
	p := openSourceWithCovers(t, h)
	m := p.items[1]
	label := zh.BrowseCardOpenLabel(m.title)
	if h.a.mangaByID(m.id) != nil {
		label = zh.BrowseCardInLibraryLabel(m.title)
	}
	if err := h.tt.Focus(label); err != nil {
		t.Fatalf("%v; visible text: %q", err, h.tt.Texts())
	}
	h.tt.Frame()
	if !h.tt.Focused(label) {
		t.Fatal("Could not focus the card")
	}
	h.settle()
	made := h.tt.Stats().Made
	for range 3 {
		h.post(func() {}) // Trigger a refresh unrelated to the cards.
		h.until("refresh", func() bool { return true })
		h.tt.Frame()
	}
	// A row rebuild creates a dozen or more nodes per card. An unrelated refresh should create fewer nodes than cards.
	if d := h.tt.Stats().Made - made; d >= len(p.items) {
		t.Errorf("3 unrelated refreshes created %d nodes for %d cards; the entire row was rebuilt", d, len(p.items))
	}
	if !h.tt.Focused(label) {
		t.Fatal("The card lost focus after an unrelated refresh")
	}
}

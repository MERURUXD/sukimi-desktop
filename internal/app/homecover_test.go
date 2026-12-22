package app

import (
	"strings"
	"testing"
	"time"
)

// Covers arrive one by one while Home scrolls. Landing one must update the elements showing it without rebuilding the cards,
// which costs more than a frame each time.
func TestHomeKeepsCardsWhenCoversLand(t *testing.T) {
	// A poll result is content, not a cover, and may rebuild the cards.
	setForTest(t, &downloadsPoll, time.Hour)
	setForTest(t, &downloadsIdlePoll, time.Hour)
	h := newHarness(t, "NONE", nil, "self")
	h.a.landing, h.a.section = sectionHome, sectionHome
	h.a.start()
	h.until("Home and its covers", func() bool {
		return h.homeLoaded() && h.a.homePage.week.loaded && h.a.inflight.Load() == 0 && h.weekCovered() && h.coversLanded()
	})
	h.tt.Frame()

	// Drop every cover and let the mounted tiles request them again, as after an eviction.
	dropped := 0
	h.a.coverMangas(func(m *manga) bool {
		if m.image != nil {
			m.image, m.requested = nil, false
			dropped++
		}
		return true
	})
	if dropped == 0 {
		t.Fatal("Home showed no covers to land")
	}
	before := len(h.tt.Remakes())
	touchCovers()
	h.tt.Frame()
	h.until("covers to land again", func() bool { return h.weekCovered() && h.coversLanded() })
	h.tt.Frame()
	for _, r := range h.tt.Remakes()[before:] {
		if r.Remade() && strings.Contains(r.At, "homeedit.go") {
			t.Fatalf("landing covers rebuilt a Home card: %d nodes at %s (%s)", r.Made, r.At, r.Cause)
		}
	}
}

// The Continue Reading card takes its colors from the cover, so a cover that changes them does rebuild that card.
func TestHomeContinueFollowsCoverColors(t *testing.T) {
	setForTest(t, &downloadsPoll, time.Hour)
	setForTest(t, &downloadsIdlePoll, time.Hour)
	h := newHarness(t, "NONE", nil, "self")
	h.a.landing, h.a.section = sectionHome, sectionHome
	h.a.start()
	h.until("Home and its covers", func() bool {
		return h.homeLoaded() && h.a.inflight.Load() == 0 && h.coversLanded() && len(h.a.homePage.reads) > 0
	})
	h.tt.Frame()
	m := h.a.homeManga(h.a.homePage.reads[0])
	before := len(h.tt.Remakes())
	h.a.postCover(func() { m.hue, m.sat, m.tinted = m.hue+90, 0.7, true })
	landed := false
	h.a.postCover(func() { landed = true })
	h.until("the cover callback", func() bool { return landed })
	h.tt.Frame()
	for _, r := range h.tt.Remakes()[before:] {
		if r.Remade() && strings.Contains(r.At, "homeedit.go") {
			return
		}
	}
	t.Fatal("Continue Reading kept the colors of the previous cover")
}

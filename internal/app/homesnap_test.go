package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

func homeSnapSaved(h *harness) bool {
	var r homeRecentSnap
	var w homeWeekSnap
	var s homeStatsSnap
	v := homeSnapVersion(backend.Suwayomi)
	return h.a.snaps.Load(homeRecentSnapName, h.owner(), v, &r) && r.Recent != nil &&
		h.a.snaps.Load(homeWeekSnapName, h.owner(), v, &w) && w.Ups != nil &&
		h.a.snaps.Load(homeStatsSnapName, h.owner(), v, &s) && len(s.Reads) > 0
}

// homeSnapHarness connects, opens Home, and waits for all three Home snapshots to save.
func homeSnapHarness(t *testing.T) *harness {
	t.Helper()
	h := homeHarness(t)
	h.useSnaps()
	h.connect()
	h.until("Home", h.homeLoaded)
	h.until("Home snapshot saved", func() bool { return homeSnapSaved(h) })
	return h
}

// On reconnect, Continue Reading, This Week's Updates, and Reading Statistics show cached results until live data arrives.
func TestHomeSnapShownUntilFreshArrives(t *testing.T) {
	h := homeSnapHarness(t)
	var releases []func()
	for _, op := range []string{"RecentReads", "WeekUpdates", "ReadStats"} {
		release := h.fake.Hold(op)
		defer release()
		releases = append(releases, release)
	}
	h.a.connect()
	h.until("snapshot displayed first", func() bool {
		p := h.a.homePage
		return h.homeLoaded() && p.week.loaded && p.stats.loaded
	})
	p := h.a.homePage
	if !p.loading || !p.week.loading || !p.stats.loading {
		t.Fatal("The fetch stopped before fresh data arrived")
	}
	if p.stats.enterAt.IsZero() {
		t.Fatal("Stats from the snapshot have no entry timestamp, so their entry animation will not play later")
	}
	h.settle()
	if !h.tt.HasText("虚构作品 1") {
		t.Fatalf("Continue reading entries from the snapshot were not listed: %q", h.tt.Texts())
	}
	cached, ups, reads := p.recent, len(p.week.ups), len(p.stats.reads)
	if ups == 0 || reads == 0 {
		t.Fatalf("snapshot counts: %d weekly updates, %d stats entries", ups, reads)
	}
	for _, release := range releases {
		release()
	}
	h.until("latest version shown", func() bool {
		return !p.loading && !p.week.loading && !p.stats.loading && len(p.recent) > 0 && &p.recent[0] != &cached[0]
	})
}

// Do not claim marks failed while requests are pending. The Home snapshot sets p.loaded immediately, before marks or Library may have arrived.
func TestHomeSnapNoFalseMarksNotice(t *testing.T) {
	h := homeSnapHarness(t)
	h.a.snaps.Remove(h.a.snaps.Ticket(), marksSnapName)
	h.a.snaps.Remove(h.a.snaps.Ticket(), librarySnapName)
	for _, op := range []string{"Library", "GlobalMetas", "RecentReads"} {
		release := h.fake.Hold(op)
		defer release()
	}
	h.a.connect()
	h.until("snapshot displayed first", func() bool { return h.a.homePage != nil && h.a.homePage.loaded })
	h.settle()
	for _, what := range []string{zh.HomeLibraryFailed(), zh.HomeNsfwMarksFailed()} {
		if h.tt.HasText(zh.HomeHiddenNsfwNotice(what)) {
			t.Fatalf("Notice %q appeared before fetching finished", what)
		}
	}
}

func TestHomeSnapDroppedOnSignOut(t *testing.T) {
	h := homeSnapHarness(t)
	h.a.signOut()
	for _, name := range []string{homeRecentSnapName, homeWeekSnapName, homeStatsSnapName} {
		var v map[string]any
		if h.a.snaps.Load(name, h.owner(), homeSnapVersion(backend.Suwayomi), &v) {
			t.Fatalf("%s remained after sign-out", name)
		}
	}
}

// A late snapshot cannot overwrite live data. Ignore a weekly updates snapshot with a mismatched start date.
func TestHomeSnapNeverReplacesFresh(t *testing.T) {
	a := &app{}
	fresh := []backend.Read{{Manga: backend.Manga{ID: 1}}}
	p := &homePage{recent: fresh, loaded: true}
	a.applyHomeRecent(p, homeRecentSnap{Recent: []backend.Read{}})
	if len(p.recent) != 1 {
		t.Fatal("A snapshot replaced fresh Continue reading data")
	}
	p.week = homeWeek{want: 100, asOf: 100, loaded: true, ups: []home.Update{{Manga: 1}}}
	a.applyHomeWeek(p, homeWeekSnap{Start: 100, AsOf: 100, Ups: []home.Update{}})
	if len(p.week.ups) != 1 {
		t.Fatal("A snapshot replaced fresh weekly updates")
	}
	p.week = homeWeek{want: 100, asOf: 100}
	a.applyHomeWeek(p, homeWeekSnap{Start: 90, AsOf: 100, Ups: []home.Update{{Manga: 1}}})
	if p.week.loaded {
		t.Fatal("A weekly update snapshot with a mismatched start date was used")
	}
	p.stats = homeStats{loaded: true, reads: []statRead{{}}}
	a.applyHomeStats(p, homeStatsSnap{Reads: []statReadSnap{}})
	if len(p.stats.reads) != 1 {
		t.Fatal("A snapshot replaced fresh stats")
	}
}

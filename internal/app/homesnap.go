package app

import (
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

// Store successful Home fetches as separate snapshots for Continue Reading (recent reads and account ID), weekly updates, and reading statistics.
// Show saved data on first open and replace each snapshot with its concurrent fresh result. Skip any snapshot whose live result arrived first.
// Sign-in, sign-out, and server switches clear the snapshot directory to keep cached data scoped to its account.
const (
	homeRecentSnapName = "home/recent"
	homeWeekSnapName   = "home/week"
	homeStatsSnapName  = "home/stats"
	homeSnapFormat     = "4"
)

func homeSnapVersion(kind backend.Kind) string { return snapVersion(kind, homeSnapFormat) }

type homeRecentSnap struct {
	Recent []backend.Read `json:"recent"`
}

type homeWeekSnap struct {
	Start int64                `json:"start"`
	AsOf  int64                `json:"asOf"`
	Ups   []home.Update        `json:"ups"`
	Works map[int]weekWorkSnap `json:"works"`
}

type weekWorkSnap struct {
	Title  string `json:"title"`
	Cover  string `json:"cover"`
	Source string `json:"source"`
}

type homeStatsSnap struct {
	Reads []statReadSnap `json:"reads"`
}

type statReadSnap struct {
	home.StatRead
	HiddenAt int64 `json:"hiddenAt,omitempty"`
}

func (a *app) saveHomeRecent(r []backend.Read) {
	s := homeRecentSnap{Recent: r}
	a.saveSnap(homeRecentSnapName, homeSnapVersion(a.kind()), s)
}

// works is the metadata gathered for this fetch, not homeWeek.works, which the UI can still modify.
func (a *app) saveHomeWeek(start, asOf int64, ups []home.Update, works map[int]weekWork) {
	if ups == nil {
		ups = []home.Update{} // An empty week is a valid result. Reserve nil for unreadable older snapshots.
	}
	s := homeWeekSnap{Start: start, AsOf: asOf, Ups: ups, Works: make(map[int]weekWorkSnap, len(works))}
	for id, x := range works {
		s.Works[id] = weekWorkSnap{x.title, x.cover, x.source}
	}
	a.saveSnap(homeWeekSnapName, homeSnapVersion(a.kind()), s)
}

func (a *app) saveHomeStats(reads []statRead) {
	s := homeStatsSnap{Reads: make([]statReadSnap, len(reads))}
	for i, r := range reads {
		s.Reads[i] = statReadSnap{r.StatRead, r.hiddenAt}
	}
	a.saveSnap(homeStatsSnapName, homeSnapVersion(a.kind()), s)
}

// showHomeSnap runs after the initial requests have been issued.
func (a *app) showHomeSnap(p *homePage) {
	if a.snaps == nil {
		return
	}
	snaps, server, version := a.snaps, a.account, homeSnapVersion(a.kind())
	a.later(func() func() {
		var recent homeRecentSnap
		var week homeWeekSnap
		var stats homeStatsSnap
		hasRecent := snaps.Load(homeRecentSnapName, server, version, &recent) && recent.Recent != nil
		hasWeek := snaps.Load(homeWeekSnapName, server, version, &week) && week.Ups != nil
		hasStats := snaps.Load(homeStatsSnapName, server, version, &stats) && stats.Reads != nil
		return func() {
			if a.homePage != p {
				return
			}
			if hasRecent {
				a.applyHomeRecent(p, recent)
			}
			if hasWeek {
				a.applyHomeWeek(p, week)
			}
			if hasStats {
				a.applyHomeStats(p, stats)
			}
		}
	})
}

func (a *app) applyHomeRecent(p *homePage, s homeRecentSnap) {
	if p.recent != nil {
		return
	}
	p.recent, p.loaded = s.Recent, true
	p.recentRev++
	a.fillHome(p)
}

// Require the requested start and the rolling-week start to match, so a date rollover or a changed calendar range cannot show stale dates.
func (a *app) applyHomeWeek(p *homePage, s homeWeekSnap) {
	w := &p.week
	if w.loaded || s.Start != w.want || s.AsOf != w.asOf {
		return
	}
	for id, x := range s.Works {
		if _, ok := w.works[id]; !ok {
			w.work(id, x.Title, x.Cover, x.Source)
		}
	}
	w.ups, w.start, w.loaded = s.Ups, s.Start, true
	w.rev++
}

// Leave st.gen unchanged so homeLazy can still issue a fresh statistics request.
func (a *app) applyHomeStats(p *homePage, s homeStatsSnap) {
	st := &p.stats
	if st.loaded {
		return
	}
	reads := make([]statRead, len(s.Reads))
	for i, r := range s.Reads {
		reads[i] = statRead{r.StatRead, r.HiddenAt}
	}
	st.reads, st.loaded, st.enterAt = reads, true, a.now
	st.rev++
}

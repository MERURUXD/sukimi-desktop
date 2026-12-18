package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

type nsfwWorkMarksBackend interface {
	backend.Conn
	backend.WorkMarks
}

func nsfwWorkFixture() *app {
	user := 1
	return &app{
		cfg:           &config{},
		conn:          struct{ nsfwWorkMarksBackend }{},
		libraryLoaded: true,
		marks: markState{
			user:   &user,
			cached: map[string]bool{marks.NSFW: true},
			loads:  map[string]*markLoad{marks.NSFW: {ok: true}},
			values: map[string]string{},
		},
	}
}

func TestWorkNSFWInheritsAcrossMembersAndRespectsRelease(t *testing.T) {
	a := nsfwWorkFixture()
	first := &manga{id: 1, source: "11"}
	second := &manga{id: 2, source: "22", categories: []int{4}}
	uncollected := &manga{id: 3}
	a.mangas = []*manga{first, second}
	group := &backend.WorkMarkGroup{
		Work:    backend.Work{ID: 7, PrimaryMangaID: first.id, MangaIDs: []int{1, 2, 3}},
		Sources: map[int]string{1: "11", 2: "22", 3: "33"},
		Values:  map[string]string{},
	}
	a.marks.personal = personalMarkState{
		ready: true, groups: map[int]*backend.WorkMarkGroup{1: group, 2: group, 3: group},
	}
	a.marks.values[marks.NSFWCategoryKey(4)] = "1"
	a.marks.values[marks.NSFWSourceKey("33")] = "1"
	a.marks.values[marks.NSFWSourceKey("44")] = "1"
	a.marks.values[marks.NSFWMangaKey(first.id)] = "0"
	a.marks.values[marks.NSFWMangaKey(second.id)] = "1"
	members := []*manga{first, second, uncollected}
	for _, m := range members {
		if reason := a.nsfwReason(m); reason != marks.NSFWCategory || !a.homeHidden(m) || !a.nsfwBlurred(m) {
			t.Errorf("member %d should inherit the category warning; got %v", m.id, reason)
		}
		if v := a.personalNSFWWriteValue(m, false); v != "0" {
			t.Errorf("work-level release value for member %d = %q", m.id, v)
		}
	}

	delete(a.marks.values, marks.NSFWCategoryKey(4))
	a.marks.rev++
	if reason := a.nsfwReason(second); reason != marks.NSFWSource {
		t.Errorf("the catalog source of a member outside the library should warn for the whole work; got %v", reason)
	}

	group.Values[marks.NSFW] = "0"
	group.HiddenCoverMangaIDs = []int{3}
	fromWarnedSource := &manga{id: first.id, source: "44"}
	if a.allNSFW(members) || a.homeHidden(first) || a.nsfwBlurred(second) {
		t.Error("work-level release should override the aggregate result")
	}
	for _, m := range []*manga{uncollected, fromWarnedSource} {
		if a.homeHidden(m) || a.nsfwBlurred(m) || a.nsfwReason(m) != marks.NotNSFW {
			t.Errorf("member %d's cover did not honor the work-level release", m.id)
		}
	}
	group.PrimaryMangaID = second.id
	group.Values[marks.NSFW] = "1"
	if !a.allNSFW(members) || !a.nsfwBlurred(first) || !a.nsfwBlurred(second) {
		t.Error("manual mark should apply to all members")
	}
}

func TestWorkNSFWPendingSnapshotKeepsHoveredCoverBlurred(t *testing.T) {
	a := nsfwWorkFixture()
	a.marks.loads[marks.NSFW].ok = false // Only a stale marks snapshot is available.
	m := &manga{id: 1}
	a.mangas = []*manga{m}
	var level *ui.Animated
	tt := ui.NewTester(func() {
		level = a.nsfwBlurLevel(m, func() bool { return true })
	}, 100, 100)
	tt.Frame()
	if level.Peek() != 1 || !a.homeHidden(m) || a.noticeCoverShown(m) {
		t.Fatal("hover, Home or a notification exposed the cover before the work marks snapshot was ready")
	}
	a.marks.personal.ready = true
	touch()
	tt.Advance(nsfwBlurAnim.Duration)
	if level.Peek() != 0 || a.homeHidden(m) {
		t.Fatal("a non-NSFW cover remained obscured after the snapshot arrived")
	}
	a.libraryStale = true
	touch()
	tt.Frame()
	if level.Peek() != 1 || !a.homeHidden(m) {
		t.Fatal("cover became visible when new marks arrived but library categories still came from a snapshot")
	}
	a.marks.personal.ready = false
	touch()
	tt.Frame()
	if level.Peek() != 1 {
		t.Fatal("the first frame after returning to the pending state was not fully blurred")
	}
}

func TestWorkNSFWFlightBlursPendingCoverOnFirstFrame(t *testing.T) {
	a := nsfwWorkFixture()
	m := &manga{id: 1, image: splitColorBitmap(100, 120)}
	a.section = sectionLib
	a.flight = &flight{m: m, toDetail: true, from: ui.Rect{X: 10, Y: 10, W: 100, H: 120}}
	tt := ui.NewTester(a.flightView, 130, 150)
	tt.Frame()
	pixel := func() (red, blue uint8) {
		p := tt.Image().RGBAAt(56, 70)
		return p.R, p.B
	}
	if red, blue := pixel(); red < 40 || blue < 40 {
		t.Fatalf("cover was not blurred on the first flight frame: red %d, blue %d", red, blue)
	}
	a.marks.personal.ready = true
	touch()
	tt.Advance(nsfwBlurAnim.Duration)
	if red, blue := pixel(); red < 240 || blue > 15 {
		t.Fatalf("non-NSFW cover remained blurred in flight after the state was ready: red %d, blue %d", red, blue)
	}
}

func TestWorkNSFWSourceOverrideAndPendingFilter(t *testing.T) {
	a := nsfwWorkFixture()
	m := &manga{id: 1, source: "11"}
	a.mangas = []*manga{m}
	a.shelf.category = allCategories
	a.shelf.filter.nsfw = triOnly
	a.marks.adult = map[string]bool{"22": true}
	group := &backend.WorkMarkGroup{Work: backend.Work{ID: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Sources: map[int]string{1: "11", 2: "22"}, Values: map[string]string{}}
	a.marks.personal.groups = map[int]*backend.WorkMarkGroup{1: group, 2: group}
	check := func(want bool) {
		t.Helper()
		a.marks.rev++
		a.refreshShelf()
		if a.isNSFW(m) != want || (len(a.visible) > 0) != want || a.homeHidden(m) != want || a.nsfwBlurred(m) != want {
			t.Fatalf("want NSFW=%v; got reason %v and filter %d", want, a.nsfwReason(m), len(a.visible))
		}
	}
	a.refreshShelf()
	if a.isNSFW(m) || len(a.visible) != 0 || !a.nsfwBlurred(m) || !a.homeHidden(m) {
		t.Fatal("without a snapshot, covers should be protected but not match the filter")
	}
	a.marks.personal.ready = true
	check(true)
	key := marks.NSFWSourceKey("22")
	a.marks.values[key] = "0"
	check(false)
	m.categories = []int{3}
	a.marks.values[marks.NSFWCategoryKey(3)] = "1"
	check(true)
	group.Values[marks.NSFW] = "0"
	delete(a.marks.values, key)
	check(false)
	group.Values[marks.NSFW] = "1"
	check(true)
}

func TestWorkNSFWFailedSnapshotAndRetry(t *testing.T) {
	callbacks := make(chan func(), 4)
	a := newApp(&config{}, &backend.MemoryTokens{}, func(f func()) { callbacks <- f })
	t.Cleanup(a.stop)
	b := &workMarkUIBackend{snapshotErr: backend.ErrIncomplete}
	a.conn = b
	a.marks.user = new(1)
	a.libraryLoaded = true
	a.shelf.category = allCategories
	a.shelf.filter.nsfw = triOnly
	m := &manga{id: 1, source: "11"}
	a.mangas = []*manga{m}
	reload := func() {
		a.loadPersonalMarks()
		applyWorkMarkUICallback(t, callbacks)
		a.refreshShelf()
	}
	reload()
	if a.nsfwKnown() || !a.nsfwBlurred(m) || len(a.visible) != 0 || a.isNSFW(m) {
		t.Fatal("load failure should not turn temporary protection into a real mark")
	}
	b.snapshotErr = nil
	a.marks.adult = map[string]bool{"11": false}
	b.snapshot.AdultSources = map[string]bool{"11": true}
	reload()
	if !a.nsfwKnown() || len(a.visible) != 1 || !a.isNSFW(m) {
		t.Fatal("filter did not update after a successful retry")
	}
	b.snapshot.AdultSources = map[string]bool{}
	reload()
	if a.isNSFW(m) || len(a.visible) != 0 {
		t.Fatal("old rating overwrote the new snapshot")
	}
	a.conn = nil
	a.browse = &browse{}
	a.takeSources(a.browse, []backend.Source{{ID: "11", Name: "虚构来源", Unavailable: true, Rating: backend.Adult}}, nil)
	_, targets := a.nsfwTargets()
	if !a.isNSFW(m) || len(a.browse.sources) != 0 || len(targets) != 1 || targets[0].id != "11" {
		t.Fatal("uninstalled source should retain its rating and privacy settings entry")
	}
}

package main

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
			t.Errorf("成员 %d 应继承分类警告，得到 %v", m.id, reason)
		}
		if v := a.personalNSFWWriteValue(m, false); v != "0" {
			t.Errorf("成员 %d 的作品放行值 = %q", m.id, v)
		}
	}

	delete(a.marks.values, marks.NSFWCategoryKey(4))
	a.marks.rev++
	if reason := a.nsfwReason(second); reason != marks.NSFWSource {
		t.Errorf("未收藏成员的索引图源应产生整部作品警告，得到 %v", reason)
	}

	group.Values[marks.NSFW] = "0"
	group.HiddenCoverMangaIDs = []int{3}
	fromWarnedSource := &manga{id: first.id, source: "44"}
	if a.allNSFW(members) || a.homeHidden(first) || a.nsfwBlurred(second) {
		t.Error("作品级放行应覆盖聚合判定")
	}
	for _, m := range []*manga{uncollected, fromWarnedSource} {
		if a.homeHidden(m) || a.nsfwBlurred(m) || a.nsfwReason(m) != marks.NotNSFW {
			t.Errorf("成员 %d 的实际封面未遵循作品放行", m.id)
		}
	}
	group.PrimaryMangaID = second.id
	group.Values[marks.NSFW] = "1"
	if !a.allNSFW(members) || !a.nsfwBlurred(first) || !a.nsfwBlurred(second) {
		t.Error("手动标记应对所有成员生效")
	}
}

func TestWorkNSFWPendingSnapshotKeepsHoveredCoverBlurred(t *testing.T) {
	a := nsfwWorkFixture()
	a.marks.loads[marks.NSFW].ok = false // 只有旧标记快照
	m := &manga{id: 1}
	a.mangas = []*manga{m}
	var level *ui.Animated
	tt := ui.NewTester(func() {
		level = a.nsfwBlurLevel(m, func() bool { return true })
	}, 100, 100)
	tt.Frame()
	if level.Peek() != 1 || !a.homeHidden(m) || a.noticeCoverShown(m) {
		t.Fatal("作品标记快照未就绪时，悬停、首页或通知露出封面")
	}
	a.marks.personal.ready = true
	touch()
	tt.Advance(nsfwBlurAnim.Duration)
	if level.Peek() != 0 || a.homeHidden(m) {
		t.Fatal("快照到达后非 NSFW 封面仍受遮挡")
	}
	a.libraryStale = true
	touch()
	tt.Frame()
	if level.Peek() != 1 || !a.homeHidden(m) {
		t.Fatal("新标记已到而书库分类仍是快照时露出了作品")
	}
	a.marks.personal.ready = false
	touch()
	tt.Frame()
	if level.Peek() != 1 {
		t.Fatal("回到未就绪状态的第一帧没有完全模糊")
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
		t.Fatalf("飞行首帧封面未模糊：红 %d，蓝 %d", red, blue)
	}
	a.marks.personal.ready = true
	touch()
	tt.Advance(nsfwBlurAnim.Duration)
	if red, blue := pixel(); red < 240 || blue > 15 {
		t.Fatalf("状态就绪后非 NSFW 飞行封面仍模糊：红 %d，蓝 %d", red, blue)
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
			t.Fatalf("期望 NSFW=%v，实际原因 %v，筛选 %d", want, a.nsfwReason(m), len(a.visible))
		}
	}
	a.refreshShelf()
	if a.isNSFW(m) || len(a.visible) != 0 || !a.nsfwBlurred(m) || !a.homeHidden(m) {
		t.Fatal("未取得快照时应保护封面且不命中筛选")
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
		t.Fatal("加载失败时不能将临时保护当成真实标记")
	}
	b.snapshotErr = nil
	a.marks.adult = map[string]bool{"11": false}
	b.snapshot.AdultSources = map[string]bool{"11": true}
	reload()
	if !a.nsfwKnown() || len(a.visible) != 1 || !a.isNSFW(m) {
		t.Fatal("重试成功后未更新筛选")
	}
	b.snapshot.AdultSources = map[string]bool{}
	reload()
	if a.isNSFW(m) || len(a.visible) != 0 {
		t.Fatal("旧分级覆盖了新快照")
	}
	a.conn = nil
	a.browse = &browse{}
	a.takeSources(a.browse, []backend.Source{{ID: "11", Name: "虚构来源", Unavailable: true, Rating: backend.Adult}}, nil)
	_, targets := a.nsfwTargets()
	if !a.isNSFW(m) || len(a.browse.sources) != 0 || len(targets) != 1 || targets[0].id != "11" {
		t.Fatal("已卸载来源应保留分级和隐私设置入口")
	}
}

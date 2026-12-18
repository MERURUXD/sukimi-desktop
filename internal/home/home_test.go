package home

import (
	"reflect"
	"testing"
)

const day = 86400

func TestReadingTarget(t *testing.T) {
	next := &Chapter{ID: 2, Name: "第 2 话", Pages: 20}
	cases := []struct {
		name        string
		last        Chapter
		firstUnread *Chapter
		ok          bool
		id          int
		isNext      bool
		started     bool
		page, pages int
		bar         bool
		pct         float32
	}{
		{"读到一半、知道页数", Chapter{ID: 1, Pages: 30, LastPage: 11, LastReadAt: 100}, nil, true, 1, false, true, 12, 30, true, 0.4},
		{"不知道页数不画条", Chapter{ID: 1, LastPage: 8, LastReadAt: 100}, nil, true, 1, false, true, 9, 0, false, 0},
		{"页码超过页数按页数算", Chapter{ID: 1, Pages: 5, LastPage: 9, LastReadAt: 100}, nil, true, 1, false, true, 5, 5, true, 1},
		{"读完了接下一话", Chapter{ID: 1, Read: true, LastReadAt: 100}, next, true, 2, true, false, 0, 0, false, 0},
		{"下一话也翻过几页", Chapter{ID: 1, Read: true, LastReadAt: 100}, &Chapter{ID: 2, Pages: 10, LastPage: 4, LastReadAt: 90}, true, 2, true, true, 5, 10, true, 0.5},
		{"都读完了", Chapter{ID: 1, Read: true, LastReadAt: 100}, nil, false, 0, false, false, 0, 0, false, 0},
	}
	for _, c := range cases {
		got, ok := ReadingTarget(c.last, c.firstUnread)
		if ok != c.ok || got.Chapter.ID != c.id || got.Next != c.isNext || got.Started != c.started ||
			got.Page != c.page || got.Pages != c.pages || got.Bar != c.bar || got.Pct != c.pct {
			t.Errorf("%s: unexpected reading target %+v %v", c.name, got, ok)
		}
	}
}

func TestContinue(t *testing.T) {
	now := int64(100 * day)
	read := func(manga, id int, at int64, done, visible bool) Read {
		return Read{Manga: manga, Chapter: Chapter{ID: id, Read: done, LastReadAt: at}, Visible: visible}
	}
	reads := []Read{
		read(1, 102, now-3600, false, true),
		read(1, 101, now-7200, true, true),  // An older chapter of the same title.
		read(2, 201, now-day, false, false), // This read was hidden from history.
		read(2, 200, now-2*day, false, true),
		read(3, 301, now-3*day, true, true), // Completed, with no following chapter.
		read(4, 401, now-4*day, false, true),
		read(5, 501, now-5*day, false, true),
		read(6, 601, now-6*day, false, true), // The fifth title exceeds the four-title limit.
	}
	var got []int
	for _, r := range Continue(reads, now, 4) {
		got = append(got, r.Manga*1000+r.Target.Chapter.ID)
	}
	if want := []int{1102, 2200, 4401, 5501}; !reflect.DeepEqual(got, want) {
		t.Errorf("Continue Reading = %v; want %v", got, want)
	}
	old := []Read{read(7, 701, now-15*day, false, true), read(8, 801, now-day, false, true)}
	if got := Continue(old, now, 4); len(got) != 1 || got[0].Manga != 8 {
		t.Errorf("reading activity from two weeks earlier appeared in Continue Reading: %+v", got)
	}
}

func TestVisible(t *testing.T) {
	cases := []struct {
		at     int64
		hidden int64
		want   bool
	}{
		{100, 0, true},
		{100, 100, false},
		{101, 100, true},
		{101, 200, false},
	}
	for _, c := range cases {
		if got := Visible(c.at, c.hidden); got != c.want {
			t.Errorf("Visible(%d, %v) = %v", c.at, c.hidden, got)
		}
	}
}

func TestStaleAndNotStarted(t *testing.T) {
	now := int64(100 * day)
	cases := []struct {
		name         string
		w            Work
		stale, fresh bool
	}{
		{"读到一半、三周没看", Work{Unread: 3, LastReadAt: now - 21*day, Visible: true}, true, false},
		{"刚好十四天不算", Work{Unread: 3, LastReadAt: now - 14*day, Visible: true}, false, false},
		{"读完了不算", Work{Unread: 0, LastReadAt: now - 30*day, Visible: true}, false, false},
		{"历史里删掉了", Work{Unread: 3, LastReadAt: now - 30*day}, false, false},
		{"一话没读", Work{Unread: 5, Visible: true}, false, true},
		{"导入的已读章节没有阅读时间", Work{Unread: 5, EverRead: true, Visible: true}, false, false},
		{"没有章节", Work{}, false, false},
	}
	for _, c := range cases {
		if got := Stale(c.w, now); got != c.stale {
			t.Errorf("%s：Stale = %v", c.name, got)
		}
		if got := NotStarted(c.w); got != c.fresh {
			t.Errorf("%s：NotStarted = %v", c.name, got)
		}
	}
}

// Expected values were produced by running the web client's picks.ts unchanged in Node.
func TestPicksMatchWeb(t *testing.T) {
	for s, want := range map[string]uint32{"": 2872998923, "a": 444641715, "abc": 482950588, "random:s1:7": 1045170150, "随机": 3367258166} {
		if got := hash(s); got != want {
			t.Errorf("hash(%q) = %d; web app returns %d", s, got, want)
		}
	}
	id := func(x int) int { return x }
	if got := Pick([]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 3, "seed", id); !reflect.DeepEqual(got, []int{6, 4, 7}) {
		t.Errorf("Pick = %v", got)
	}
	if got := Pick([]int{11, 12, 13}, 5, "x", id); !reflect.DeepEqual(got, []int{11, 13, 12}) {
		t.Errorf("Pick returned too few items: %v", got)
	}
	if got := Pick([]int(nil), 3, "x", id); len(got) != 0 {
		t.Errorf("Pick with an empty input returned %v", got)
	}
	batches := [][]int{{2, 4, 5}, {1, 3, 5}, {6, 4, 1}, {4, 5, 1}, {3, 1, 5}, {1, 5, 6}}
	for b, want := range batches {
		if got := PickBatch([]int{1, 2, 3, 4, 5, 6, 7}, 3, "random:abc", b, id); !reflect.DeepEqual(got, want) {
			t.Errorf("batch %d = %v; web app returns %v", b, got, want)
		}
	}
	for b, want := range [][]int{{5, 9}, {9, 5}, {5, 9}, {9, 5}} {
		if got := PickBatch([]int{5, 9}, 2, "k", b, id); !reflect.DeepEqual(got, want) {
			t.Errorf("two-title batch %d = %v; web app returns %v", b, got, want)
		}
	}
}

func TestNormalize(t *testing.T) {
	ids := []string{"stale", "later", "random"}
	cases := []struct {
		name string
		in   Layout
		want Layout
	}{
		{"没存过用默认", Layout{}, Layout{Order: ids}},
		{"不认识的和重复的去掉、缺的补在后面", Layout{Order: []string{"random", "x", "random", "stale"}, Hidden: []string{"x", "later", "later"}},
			Layout{Order: []string{"random", "stale", "later"}, Hidden: []string{"later"}}},
	}
	for _, c := range cases {
		if got := Normalize(c.in, Default{Order: ids}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s：%+v", c.name, got)
		}
	}

	// A module not present in an older saved order returns to its default slot instead of being appended.
	ids = []string{"week", "stats", "stale", "later", "random", "downloads"}
	added := []struct {
		name string
		in   Layout
		want []string
	}{
		{"上一版的默认顺序", Layout{Order: []string{"stale", "later", "random"}}, ids},
		{"上一版调过顺序", Layout{Order: []string{"random", "stale", "later"}, Hidden: []string{"later"}},
			[]string{"week", "stats", "random", "downloads", "stale", "later"}},
		{"已经挪过的不动", Layout{Order: []string{"stale", "week", "later", "random", "stats", "downloads"}},
			[]string{"stale", "week", "later", "random", "stats", "downloads"}},
	}
	for _, c := range added {
		if got := Normalize(c.in, Default{Order: ids}); !reflect.DeepEqual(got.Order, c.want) {
			t.Errorf("%s: got %v; want %v", c.name, got.Order, c.want)
		}
	}
	// A module hidden by default stays hidden if absent from the saved order. An explicitly restored module is present in the order and stays visible.
	def := Default{Order: []string{"week", "month", "stats"}, Hidden: []string{"month"}}
	off := []struct {
		name string
		in   Layout
		want Layout
	}{
		{"没存过", Layout{}, Layout{Order: []string{"week", "month", "stats"}, Hidden: []string{"month"}}},
		{"上一版没有它", Layout{Order: []string{"stats", "week"}, Hidden: []string{"stats"}},
			Layout{Order: []string{"stats", "week", "month"}, Hidden: []string{"stats", "month"}}},
		{"加回过", Layout{Order: []string{"month", "week", "stats"}}, Layout{Order: []string{"month", "week", "stats"}}},
		{"加回后又藏起", Layout{Order: []string{"week", "stats", "month"}, Hidden: []string{"month"}},
			Layout{Order: []string{"week", "stats", "month"}, Hidden: []string{"month"}}},
	}
	for _, c := range off {
		if got := Normalize(c.in, def); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v; want %+v", c.name, got, c.want)
		}
	}
}

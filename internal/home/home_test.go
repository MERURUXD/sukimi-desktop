package home

import (
	"reflect"
	"strings"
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
		page        string
		bar         bool
		pct         float32
	}{
		{"读到一半、知道页数", Chapter{ID: 1, Pages: 30, LastPage: 11, LastReadAt: 100}, nil, true, 1, false, "12 / 30 页", true, 0.4},
		{"不知道页数不画条", Chapter{ID: 1, LastPage: 8, LastReadAt: 100}, nil, true, 1, false, "读到第 9 页", false, 0},
		{"页码超过页数按页数算", Chapter{ID: 1, Pages: 5, LastPage: 9, LastReadAt: 100}, nil, true, 1, false, "5 / 5 页", true, 1},
		{"读完了接下一话", Chapter{ID: 1, Read: true, LastReadAt: 100}, next, true, 2, true, "尚未开始", false, 0},
		{"下一话也翻过几页", Chapter{ID: 1, Read: true, LastReadAt: 100}, &Chapter{ID: 2, Pages: 10, LastPage: 4, LastReadAt: 90}, true, 2, true, "5 / 10 页", true, 0.5},
		{"都读完了", Chapter{ID: 1, Read: true, LastReadAt: 100}, nil, false, 0, false, "", false, 0},
	}
	for _, c := range cases {
		got, ok := ReadingTarget(c.last, c.firstUnread)
		if ok != c.ok || got.Chapter.ID != c.id || got.Next != c.isNext || got.Page != c.page || got.Bar != c.bar || got.Pct != c.pct {
			t.Errorf("%s：得到 %+v %v", c.name, got, ok)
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
		read(1, 101, now-7200, true, true),  // 同一部更早的一话
		read(2, 201, now-day, false, false), // 历史里删掉了
		read(2, 200, now-2*day, false, true),
		read(3, 301, now-3*day, true, true), // 读完了也没有下一话
		read(4, 401, now-4*day, false, true),
		read(5, 501, now-5*day, false, true),
		read(6, 601, now-6*day, false, true), // 第五部，超出四部
	}
	var got []int
	for _, r := range Continue(reads, now, 4) {
		got = append(got, r.Manga*1000+r.Target.Chapter.ID)
	}
	if want := []int{1102, 2200, 4401, 5501}; !reflect.DeepEqual(got, want) {
		t.Errorf("继续阅读 %v，想要 %v", got, want)
	}
	old := []Read{read(7, 701, now-15*day, false, true), read(8, 801, now-day, false, true)}
	if got := Continue(old, now, 4); len(got) != 1 || got[0].Manga != 8 {
		t.Errorf("两周前读的也进了继续阅读：%+v", got)
	}
}

func TestVisible(t *testing.T) {
	cases := []struct {
		at     int64
		hidden []int64
		want   bool
	}{
		{100, nil, true},
		{100, []int64{100}, false},
		{101, []int64{100}, true},
		{101, []int64{100, 200}, false},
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

func TestAgo(t *testing.T) {
	now := int64(1000 * day)
	cases := []struct {
		ago  int64
		want string
	}{
		{30, "刚刚"},
		{5 * 60, "5 分钟前"},
		{2 * 3600, "2 小时前"},
		{30 * 3600, "昨天"},
		{3 * day, "3 天前"},
		{45 * day, "1 个月前"},
		{400 * day, "1 年前"},
	}
	for _, c := range cases {
		if got := Ago(now-c.ago, now); got != c.want {
			t.Errorf("Ago(-%d) = %q，想要 %q", c.ago, got, c.want)
		}
	}
	if got := Elapsed(21 * day); got != "21 天" {
		t.Errorf("Elapsed = %q", got)
	}
}

// 期望值是用网页版 picks.ts 原样在 node 里跑出来的。
func TestPicksMatchWeb(t *testing.T) {
	for s, want := range map[string]uint32{"": 2872998923, "a": 444641715, "abc": 482950588, "random:s1:7": 1045170150, "随机": 3367258166} {
		if got := hash(s); got != want {
			t.Errorf("hash(%q) = %d，网页版 %d", s, got, want)
		}
	}
	id := func(x int) int { return x }
	if got := Pick([]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 3, "seed", id); !reflect.DeepEqual(got, []int{6, 4, 7}) {
		t.Errorf("Pick = %v", got)
	}
	if got := Pick([]int{11, 12, 13}, 5, "x", id); !reflect.DeepEqual(got, []int{11, 13, 12}) {
		t.Errorf("Pick 不够数 = %v", got)
	}
	if got := Pick([]int(nil), 3, "x", id); len(got) != 0 {
		t.Errorf("Pick 空 = %v", got)
	}
	batches := [][]int{{2, 4, 5}, {1, 3, 5}, {6, 4, 1}, {4, 5, 1}, {3, 1, 5}, {1, 5, 6}}
	for b, want := range batches {
		if got := PickBatch([]int{1, 2, 3, 4, 5, 6, 7}, 3, "random:abc", b, id); !reflect.DeepEqual(got, want) {
			t.Errorf("第 %d 批 %v，网页版 %v", b, got, want)
		}
	}
	for b, want := range [][]int{{5, 9}, {9, 5}, {5, 9}, {9, 5}} {
		if got := PickBatch([]int{5, 9}, 2, "k", b, id); !reflect.DeepEqual(got, want) {
			t.Errorf("两部换一批第 %d 批 %v，网页版 %v", b, got, want)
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
		if got := Normalize(c.in, Layout{Order: ids}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s：%+v", c.name, got)
		}
	}

	// 上一版存下的顺序里没有后加的模块：放回默认位置，不补到最后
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
		if got := Normalize(c.in, Layout{Order: ids}); !reflect.DeepEqual(got.Order, c.want) {
			t.Errorf("%s：%v，想要 %v", c.name, got.Order, c.want)
		}
	}
	// 默认藏起的：存下的顺序里没有它（没存过、上一版没有、恢复默认）就藏起；加回过的在顺序里，不再藏
	def := Layout{Order: []string{"week", "month", "stats"}, Hidden: []string{"month"}}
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
			t.Errorf("%s：%+v，想要 %+v", c.name, got, c.want)
		}
	}
}

func TestPack(t *testing.T) {
	span := func(id string) Span {
		if strings.HasPrefix(id, "F") {
			return Full
		}
		return Half
	}
	cases := []struct {
		ids  []string
		cols int
		want string
	}{
		{[]string{"h1", "F1", "h2"}, 2, "h1 h2|F1"},
		{[]string{"F1", "h1", "h2", "h3"}, 2, "F1|h1 h2|h3"},
		{[]string{"h1", "F1", "F2", "h2", "h3"}, 2, "h1 h2|F1|F2|h3"},
		{[]string{"h1", "F1", "h2"}, 1, "h1|F1|h2"},
	}
	for _, c := range cases {
		var rows []string
		for _, r := range Pack(c.ids, span, c.cols) {
			rows = append(rows, strings.Join(r, " "))
		}
		if got := strings.Join(rows, "|"); got != c.want {
			t.Errorf("Pack(%v, %d) = %s，想要 %s", c.ids, c.cols, got, c.want)
		}
	}
}

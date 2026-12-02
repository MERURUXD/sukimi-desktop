package marks

import (
	"maps"
	"testing"
)

// 键名照网页版 later.ts 的 laterKey / laterPrefix，去掉账号号（Suwayomi 的实现在线上拼回去）。
func TestKeysMatchWeb(t *testing.T) {
	if got := Key(Later, 42); got != "sukimi.later.42" {
		t.Fatalf("Key = %q", got)
	}
	if got := Prefix(Later); got != "sukimi.later." {
		t.Fatalf("Prefix = %q", got)
	}
	if got := Key(Favorite, 7); got != "sukimi.favorite.7" {
		t.Fatalf("Key = %q", got)
	}
}

func TestTimesKeepsOnlyValidEntries(t *testing.T) {
	metas := map[string]string{
		"sukimi.later.5":    "1700000000",
		"sukimi.later.6":    " 1700000001.9 ", // 网页版 Number 认空白和小数
		"sukimi.later.7":    "",               // Number("") 是 0
		"sukimi.later.8.0":  "1",              // 8.0 也是整数 8
		"sukimi.later.0":    "1",              // id 要大于 0
		"sukimi.later.-3":   "1",
		"sukimi.later.1.5":  "1", // 非整数 id
		"sukimi.later.abc":  "1",
		"sukimi.later.11":   "-1", // 负时间
		"sukimi.later.12":   "abc",
		"sukimi.later.13":   "Infinity",
		"sukimi.later.":     "1",
		"sukimi.favorite.5": "1",
	}
	got := Times(Later, metas)
	want := map[int]int64{5: 1700000000, 6: 1700000001, 7: 0, 8: 1}
	if !maps.Equal(got, want) {
		t.Fatalf("Times = %v, want %v", got, want)
	}
}

func TestCaughtUp(t *testing.T) {
	for _, c := range []struct {
		name        string
		hasChapters bool
		unread      int
		lastReadAt  int64
		want        bool
	}{
		{"加入后读完", true, 0, 101, true},
		{"没有章节不算", false, 0, 101, false},
		{"还有没读的", true, 1, 101, false},
		{"加入前就读完了", true, 0, 100, false},
	} {
		if got := CaughtUp(c.hasChapters, c.unread, c.lastReadAt, 100); got != c.want {
			t.Errorf("%s: CaughtUp = %v", c.name, got)
		}
	}
}

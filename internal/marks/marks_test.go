package marks

import (
	"maps"
	"testing"
)

// 键名逐字照网页版 later.ts 的 laterKey / laterPrefix。
func TestKeysMatchWeb(t *testing.T) {
	if got := Key(Later, 3, 42); got != "sukimi.later.3.42" {
		t.Fatalf("Key = %q", got)
	}
	if got := Prefix(Later, 0); got != "sukimi.later.0." {
		t.Fatalf("Prefix = %q", got)
	}
	if got := Key(Favorite, 1, 7); got != "sukimi.favorite.1.7" {
		t.Fatalf("Key = %q", got)
	}
}

func TestTimesKeepsOnlyValidEntriesOfThisAccount(t *testing.T) {
	metas := map[string]string{
		"sukimi.later.1.5":    "1700000000",
		"sukimi.later.1.6":    " 1700000001.9 ", // 网页版 Number 认空白和小数
		"sukimi.later.1.7":    "",               // Number("") 是 0
		"sukimi.later.1.8.0":  "1",              // 8.0 也是整数 8
		"sukimi.later.10.9":   "1",              // 别的账号，前缀 1. 不会匹配 10.
		"sukimi.later.2.5":    "1",
		"sukimi.later.1.0":    "1", // id 要大于 0
		"sukimi.later.1.-3":   "1",
		"sukimi.later.1.1.5":  "1", // 非整数 id
		"sukimi.later.1.abc":  "1",
		"sukimi.later.1.11":   "-1", // 负时间
		"sukimi.later.1.12":   "abc",
		"sukimi.later.1.13":   "Infinity",
		"sukimi.later.1.":     "1",
		"sukimi.favorite.1.5": "1",
		"sukimi.later.5":      "1", // 旧单用户格式，不带账号
	}
	got := Times(Later, 1, metas)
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

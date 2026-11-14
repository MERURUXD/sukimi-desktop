package marks

import "testing"

// 键名、取值逐字照网页版 nsfw.ts。
func TestNSFWKeysMatchWeb(t *testing.T) {
	for got, want := range map[string]string{
		NSFWMangaKey(1, 5):        "sukimi.nsfw.1.m.5",
		NSFWCategoryKey(0, 3):     "sukimi.nsfw.0.c.3",
		NSFWSourceKey(2, "12345"): "sukimi.nsfw.2.s.12345",
	} {
		if got != want {
			t.Fatalf("键是 %q，要 %q", got, want)
		}
	}
}

func TestParseNSFWKeepsOnlyValidEntriesOfThisAccount(t *testing.T) {
	k := ParseNSFW(1, map[string]string{
		"sukimi.nsfw.1.m.5":     "1",
		"sukimi.nsfw.1.m.6":     "0",
		"sukimi.nsfw.1.m.7":     "2", // 只认 1 和 0
		"sukimi.nsfw.1.m.08":    "1", // 前导零不认
		"sukimi.nsfw.1.m.9.1":   "1", // 多一段
		"sukimi.nsfw.1.c.3":     "1",
		"sukimi.nsfw.1.c.4":     "0", // 分类只认 1
		"sukimi.nsfw.1.s.12345": "1",
		"sukimi.nsfw.1.s.0":     "1", // 来源 id 不能是 0 开头
		"sukimi.nsfw.1.s.abc":   "1",
		"sukimi.nsfw.10.m.11":   "1", // 别的账号
		"sukimi.nsfw.1.x.1":     "1",
	})
	if len(k.Manga) != 2 || !k.Manga[5] || k.Manga[6] || len(k.Categories) != 1 || !k.Categories[3] ||
		len(k.Sources) != 1 || !k.Sources["12345"] {
		t.Fatalf("解析成 %+v", k)
	}
}

func TestNSFWReasonManualWinsAndWriteDropsRedundantKeys(t *testing.T) {
	k := NSFWMarks{Manga: map[int]bool{1: true, 2: false}, Categories: map[int]bool{3: true}, Sources: map[string]bool{"9": true}}
	cases := []struct {
		id     int
		cats   []int
		source string
		want   NSFWReason
	}{
		{1, nil, "", NSFWManual},
		{2, []int{3}, "9", NotNSFW}, // 手动放行压过分类和来源
		{4, []int{3}, "9", NSFWCategory},
		{4, nil, "9", NSFWSource},
		{4, nil, "8", NotNSFW},
	}
	for _, c := range cases {
		if got := k.Reason(c.id, c.cats, c.source); got != c.want {
			t.Fatalf("%d 的判定是 %d，要 %d", c.id, got, c.want)
		}
	}
	if k.Write(nil, "9", true) != "" || k.Write(nil, "9", false) != "0" || k.Write(nil, "", true) != "1" || k.Write(nil, "", false) != "" {
		t.Fatal("写入值和网页版 nsfwWrite 不一致")
	}
}

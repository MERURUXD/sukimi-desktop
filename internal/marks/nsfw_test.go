package marks

import "testing"

// Keys and values match the web client's nsfw.ts, without the account suffix.
func TestNSFWKeysMatchWeb(t *testing.T) {
	for got, want := range map[string]string{
		NSFWMangaKey(5):        "sukimi.nsfw.m.5",
		NSFWCategoryKey(3):     "sukimi.nsfw.c.3",
		NSFWSourceKey("12345"): "sukimi.nsfw.s.12345",
	} {
		if got != want {
			t.Fatalf("key is %q; want %q", got, want)
		}
	}
}

func TestParseNSFWKeepsOnlyValidEntries(t *testing.T) {
	k := ParseNSFW(map[string]string{
		"sukimi.nsfw.m.5":     "1",
		"sukimi.nsfw.m.6":     "0",
		"sukimi.nsfw.m.7":     "2", // Accept only 1 and 0.
		"sukimi.nsfw.m.08":    "1", // Reject leading zeros.
		"sukimi.nsfw.m.9.1":   "1", // Unexpected extra component.
		"sukimi.nsfw.c.3":     "1",
		"sukimi.nsfw.c.4":     "0", // Categories accept only 1.
		"sukimi.nsfw.s.12345": "1",
		"sukimi.nsfw.s.0":     "1", // Source IDs cannot start with 0.
		"sukimi.nsfw.s.abc":   "1",
		"sukimi.nsfw.x.1":     "1",
	})
	if len(k.Manga) != 2 || !k.Manga[5] || k.Manga[6] || len(k.Categories) != 1 || !k.Categories[3] ||
		len(k.Sources) != 1 || !k.Sources["12345"] {
		t.Fatalf("unexpected parsed entries: %+v", k)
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
		{2, []int{3}, "9", NotNSFW}, // An explicit allow overrides category and source marks.
		{4, []int{3}, "9", NSFWCategory},
		{4, nil, "9", NSFWSource},
		{4, nil, "8", NotNSFW},
	}
	for _, c := range cases {
		if got := k.Reason(c.id, c.cats, c.source); got != c.want {
			t.Fatalf("classification for %d is %d; want %d", c.id, got, c.want)
		}
	}
	if k.Write(nil, "9", true) != "" || k.Write(nil, "9", false) != "0" || k.Write(nil, "", true) != "1" || k.Write(nil, "", false) != "" {
		t.Fatal("wire value disagrees with the web app's nsfwWrite")
	}
}

func TestNSFWMangaValueReadsTheKey(t *testing.T) {
	values := map[string]string{NSFWMangaKey(7): "1", NSFWMangaKey(70): "0", NSFWMangaKey(maxSafe): "1", NSFWCategoryKey(8): "1"}
	for _, id := range []int{7, 70, maxSafe, 8, 0, -7} {
		if got, want := NSFWMangaValue(values, id), values[NSFWMangaKey(id)]; got != want {
			t.Errorf("NSFWMangaValue(%d) = %q, want %q", id, got, want)
		}
	}
}

package hanzi

import (
	"slices"
	"testing"
)

func TestConvert(t *testing.T) {
	for _, tc := range []struct{ in, simplified, traditional string }{
		{"今朝搖曳依舊", "今朝摇曳依旧", "今朝搖曳依舊"},
		{"今朝摇曳依旧", "今朝摇曳依旧", "今朝搖曳依舊"},
		{"星海旅團 第2卷", "星海旅团 第2卷", "星海旅團 第2卷"},
		{"ゆるキャン△ Vol.1", "ゆるキャン△ Vol.1", "ゆるキャン△ Vol.1"},
		{"", "", ""},
	} {
		if got := Simplified(tc.in); got != tc.simplified {
			t.Errorf("Simplified(%q) = %q; want %q", tc.in, got, tc.simplified)
		}
		if got := Traditional(tc.in); got != tc.traditional {
			t.Errorf("Traditional(%q) = %q; want %q", tc.in, got, tc.traditional)
		}
	}
}

// Multiple Traditional candidates must converge on the same form, or title matching would depend on the spelling chosen.
func TestSimplifiedFoldsVariants(t *testing.T) {
	for _, pair := range [][2]string{{"頭髮", "頭發"}, {"後宮", "后宫"}, {"乾杯", "干杯"}} {
		if Simplified(pair[0]) != Simplified(pair[1]) {
			t.Errorf("%q and %q map to different simplified forms: %q, %q", pair[0], pair[1], Simplified(pair[0]), Simplified(pair[1]))
		}
	}
}

func TestSpellings(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"星海旅团", []string{"星海旅团", "星海旅團"}},
		{"星海旅團", []string{"星海旅團", "星海旅团"}},
		{"Dungeon Meshi", []string{"Dungeon Meshi"}},
		{"天使", []string{"天使"}},
	} {
		if got := Spellings(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("Spellings(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
}

func TestTablesLoaded(t *testing.T) {
	tables()
	if len(toSimplified) < 3000 || len(toTraditional) < 2000 {
		t.Fatalf("too few mapping entries: traditional to simplified %d, simplified to traditional %d", len(toSimplified), len(toTraditional))
	}
}

package markmove

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	suwayomibackend "github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// Source (Suwayomi) uses Mihon source IDs directly. Entries 5 and 6 use source 7001; entry 9 belongs to removed source 7009.
func suwayomi() Side {
	return Side{
		Origins: backend.OriginIndex{
			Manga: []backend.MangaOrigin{{ID: 5, Source: "7001", URL: "/m/fog"}, {ID: 6, Source: "7001", URL: "/m/star"}, {ID: 9, Source: "7009", URL: "/m/gone"}},
			Mihon: map[string][]string{"7001": {"7001"}, "7002": {"7002"}, "7009": {"7009"}},
		},
		Categories: []backend.Category{{ID: 0, Default: true}, {ID: 3, Name: "追更", Meta: map[string]string{"sukimi.shelf": "1"}}, {ID: 4, Name: "完结"}},
		Marks: map[string]string{
			"sukimi.later.5":      "1700000000",
			"sukimi.favorite.6":   "1700000001",
			"sukimi.tags.5":       `{"add":["治愈"],"hide":[]}`,
			"sukimi.nsfw.m.6":     "0",
			"sukimi.nsfw.c.4":     "1",
			"sukimi.nsfw.s.7002":  "1",
			"sukimi.later.9":      "1700000002", // The title is not in the target library.
			"sukimi.nsfw.s.7003":  "1",          // The target does not have this source.
			"sukimi.nsfw.x.1":     "1",          // Unrecognized identity.
			"sukimi.later.abc":    "1",          // Unrecognized identity.
			"sukimi.favorite.007": "1",          // Leading zero; the web client rejects it too.
		},
	}
}

// Target (Shiki) has its own IDs: source 41 declares Mihon ID 7001, and 42 declares 7002.
func shiki() Side {
	return Side{
		Origins: backend.OriginIndex{
			Manga: []backend.MangaOrigin{{ID: 105, Source: "41", URL: "/m/fog"}, {ID: 106, Source: "41", URL: "/m/star"}, {ID: 107, Source: "42", URL: "/m/fog"}},
			Mihon: map[string][]string{"41": {"7001"}, "42": {"7002"}},
		},
		Categories: []backend.Category{{ID: 0, Default: true}, {ID: 1, Name: "完结"}, {ID: 2, Name: "追更"}},
		Marks:      map[string]string{"sukimi.favorite.106": "1600000000"},
	}
}

func TestMakePreservesSourceNSFWOverrides(t *testing.T) {
	from, to := suwayomi(), shiki()
	from.Marks = map[string]string{"sukimi.nsfw.s.7001": "0", "sukimi.nsfw.s.7002": "1"}
	from.Categories = nil
	to.Marks["sukimi.nsfw.s.42"] = "0"
	p := Make(from, to, nil)
	want := []backend.MetaEntry{{Key: "sukimi.nsfw.s.41", Value: "0"}}
	if !slices.Equal(p.Set, want) || p.Moved != 1 || p.Kept != 1 {
		t.Fatalf("Migration should copy explicit off overrides and preserve existing off overrides at the destination: %+v", p)
	}
}

func TestMakeRekeysWhatItKnows(t *testing.T) {
	p := Make(suwayomi(), shiki(), nil)
	got := map[string]string{}
	for _, e := range p.Set {
		got[e.Key] = e.Value
	}
	want := map[string]string{
		"sukimi.later.105":  "1700000000",
		"sukimi.tags.105":   `{"add":["治愈"],"hide":[]}`,
		"sukimi.nsfw.m.106": "0",
		"sukimi.nsfw.c.1":   "1",
		"sukimi.nsfw.s.42":  "1",
	}
	if len(got) != len(want) {
		t.Fatalf("Wrote %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if !slices.Equal(p.Shelve, []int{2}) {
		t.Errorf("Shelved state: %v", p.Shelve)
	}
	// The target already has favorite mark 106; do not overwrite it.
	if p.Moved != 6 || p.Kept != 1 || p.Unmatched != 2 || p.Unknown != 3 {
		t.Errorf("Counts: %+v", p)
	}
	for _, e := range p.Set {
		if strings.Contains(e.Key, ".5") && !strings.Contains(e.Key, "105") {
			t.Errorf("Copied the source work ID unchanged: %s", e.Key)
		}
	}
}

// Running the move again writes nothing.
func TestMakeTwiceWritesNothing(t *testing.T) {
	from, to := suwayomi(), shiki()
	p := Make(from, to, nil)
	for _, e := range p.Set {
		to.Marks[e.Key] = e.Value
	}
	for i, c := range to.Categories {
		if slices.Contains(p.Shelve, c.ID) {
			to.Categories[i].Meta = map[string]string{"sukimi.shelf": "1"}
		}
	}
	again := Make(from, to, nil)
	if len(again.Set) != 0 || len(again.Shelve) != 0 || again.Moved != 0 || again.Kept != p.Moved+p.Kept {
		t.Fatalf("Second run returned %+v", again)
	}
}

// A duplicate category name on either side does not match.
func TestMakeSkipsAmbiguousCategories(t *testing.T) {
	from, to := suwayomi(), shiki()
	to.Categories = append(to.Categories, backend.Category{ID: 9, Name: "完结"})
	p := Make(from, to, nil)
	if slices.ContainsFunc(p.Set, func(e backend.MetaEntry) bool { return strings.HasPrefix(e.Key, "sukimi.nsfw.c.") }) {
		t.Fatalf("Matched an ambiguous category name: %v", p.Set)
	}
}

// Unplaced lists entry 9, which has no library match. Once the caller resolves a target entry, its marks are written under the target keys.
func TestMakeUsesFoundManga(t *testing.T) {
	from, to := suwayomi(), shiki()
	if got := Unplaced(from, to); !slices.Equal(got, []int{9}) {
		t.Fatalf("Unplaced = %v", got)
	}
	before := Make(from, to, nil)
	p := Make(from, to, map[int]int{9: 120})
	if p.Moved != before.Moved+1 || p.Unmatched != before.Unmatched-1 {
		t.Fatalf("moved %d→%d, unmatched %d→%d", before.Moved, p.Moved, before.Unmatched, p.Unmatched)
	}
	if !slices.ContainsFunc(p.Set, func(e backend.MetaEntry) bool { return e.Key == "sukimi.later.120" && e.Value == "1700000002" }) {
		t.Fatalf("set = %+v", p.Set)
	}
}

func collidingSides() (Side, Side) {
	from := Side{
		Origins: backend.OriginIndex{
			Manga: []backend.MangaOrigin{
				{ID: 5, Source: "7001", URL: "/m/fog"},
				{ID: 15, Source: "7002", URL: "/m/fog"},
			},
			Mihon: map[string][]string{
				"7001": {"7001"},
				"7002": {"7002"},
			},
		},
		Categories: []backend.Category{
			{ID: 1, Default: true},
			{ID: 2, Default: true},
		},
		Marks: map[string]string{},
	}
	to := Side{
		Origins: backend.OriginIndex{
			Manga: []backend.MangaOrigin{
				{ID: 105, Source: "41", URL: "/m/fog"},
			},
			Mihon: map[string][]string{
				"41": {"7001", "7002"},
			},
		},
		Categories: []backend.Category{
			{ID: 9, Default: true},
		},
		Marks: map[string]string{},
	}
	return from, to
}

func assertUniqueSetKeys(t *testing.T, set []backend.MetaEntry) {
	t.Helper()
	seen := make(map[string]bool, len(set))
	for _, e := range set {
		if seen[e.Key] {
			t.Fatalf("duplicate destination key %q in Plan.Set: %+v", e.Key, set)
		}
		seen[e.Key] = true
	}
}

func TestMakeWithGroupsDeduplicatesAndMergesConflictingDestinationKeys(t *testing.T) {
	for _, tc := range []struct {
		name     string
		marks    map[string]string
		wantSet  []backend.MetaEntry
		wantMove int
	}{
		{
			name: "later keeps latest timestamp",
			marks: map[string]string{
				"sukimi.later.5":  "1700000010",
				"sukimi.later.15": "1700000025",
			},
			wantSet:  []backend.MetaEntry{{Key: "sukimi.later.105", Value: "1700000025"}},
			wantMove: 1,
		},
		{
			name: "favorite keeps latest including zero and ignores invalid",
			marks: map[string]string{
				"sukimi.favorite.5":  "0",
				"sukimi.favorite.15": "not-a-time",
			},
			wantSet:  []backend.MetaEntry{{Key: "sukimi.favorite.105", Value: "0"}},
			wantMove: 1,
		},
		{
			name: "later omits when all conflicting values are malformed",
			marks: map[string]string{
				"sukimi.later.5":  "bad",
				"sukimi.later.15": "-10",
			},
			wantSet:  nil,
			wantMove: 0,
		},
		{
			name: "tags unions add over hide in deterministic ID order",
			marks: map[string]string{
				"sukimi.tags.5":  `{"add":["雾","Forest"],"hide":["森林","北"]}`,
				"sukimi.tags.15": `{"add":["forest","森林"],"hide":["雾","海"]}`,
			},
			wantSet:  []backend.MetaEntry{{Key: "sukimi.tags.105", Value: `{"add":["雾","Forest","森林"],"hide":["北","海"]}`}},
			wantMove: 1,
		},
		{
			name: "tags falls back to valid entry when peer is malformed JSON",
			marks: map[string]string{
				"sukimi.tags.5":  `{"add":`,
				"sukimi.tags.15": `{"add":["治愈"],"hide":[]}`,
			},
			wantSet:  []backend.MetaEntry{{Key: "sukimi.tags.105", Value: `{"add":["治愈"],"hide":[]}`}},
			wantMove: 1,
		},
		{
			name: "tags omits when all colliding values are malformed JSON",
			marks: map[string]string{
				"sukimi.tags.5":  `{broken`,
				"sukimi.tags.15": `null`,
			},
			wantSet:  nil,
			wantMove: 0,
		},
		{
			name: "manga NSFW manual hide prevails over manual allow",
			marks: map[string]string{
				"sukimi.nsfw.m.5":  "0",
				"sukimi.nsfw.m.15": "1",
			},
			wantSet:  []backend.MetaEntry{{Key: "sukimi.nsfw.m.105", Value: "1"}},
			wantMove: 1,
		},
		{
			name: "manga NSFW unanimous manual allow emits 0",
			marks: map[string]string{
				"sukimi.nsfw.m.5":  "0",
				"sukimi.nsfw.m.15": "0",
			},
			wantSet:  []backend.MetaEntry{{Key: "sukimi.nsfw.m.105", Value: "0"}},
			wantMove: 1,
		},
		{
			name: "manga NSFW allow with malformed peer inherits instead of allowing",
			marks: map[string]string{
				"sukimi.nsfw.m.5":  "0",
				"sukimi.nsfw.m.15": "allow",
			},
			wantSet:  nil,
			wantMove: 0,
		},
		{
			name: "manga NSFW hide prevails over malformed peer",
			marks: map[string]string{
				"sukimi.nsfw.m.5":  "1",
				"sukimi.nsfw.m.15": "allow",
			},
			wantSet:  []backend.MetaEntry{{Key: "sukimi.nsfw.m.105", Value: "1"}},
			wantMove: 1,
		},
		{
			name: "source NSFW manual hide prevails over manual allow",
			marks: map[string]string{
				"sukimi.nsfw.s.7001": "0",
				"sukimi.nsfw.s.7002": "1",
			},
			wantSet:  []backend.MetaEntry{{Key: "sukimi.nsfw.s.41", Value: "1"}},
			wantMove: 1,
		},
		{
			name: "source NSFW unanimous manual allow emits 0",
			marks: map[string]string{
				"sukimi.nsfw.s.7001": "0",
				"sukimi.nsfw.s.7002": "0",
			},
			wantSet:  []backend.MetaEntry{{Key: "sukimi.nsfw.s.41", Value: "0"}},
			wantMove: 1,
		},
		{
			name: "source NSFW allow with malformed peer inherits instead of allowing",
			marks: map[string]string{
				"sukimi.nsfw.s.7001": "0",
				"sukimi.nsfw.s.7002": "bad",
			},
			wantSet:  nil,
			wantMove: 0,
		},
		{
			name: "category NSFW accepts 1 and ignores invalid peer",
			marks: map[string]string{
				"sukimi.nsfw.c.1": "0",
				"sukimi.nsfw.c.2": "1",
			},
			wantSet:  []backend.MetaEntry{{Key: "sukimi.nsfw.c.9", Value: "1"}},
			wantMove: 1,
		},
		{
			name: "category NSFW omits when no colliding value is 1",
			marks: map[string]string{
				"sukimi.nsfw.c.1": "0",
				"sukimi.nsfw.c.2": "bad",
			},
			wantSet:  nil,
			wantMove: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := collidingSides()
			from.Marks = tc.marks
			p := MakeWithGroups(from, to, nil, nil)
			assertUniqueSetKeys(t, p.Set)
			if !slices.Equal(p.Set, tc.wantSet) || p.Moved != tc.wantMove || p.Kept != 0 || p.Unmatched != 0 || p.Unknown != 0 {
				t.Fatalf("plan = %+v, want Set=%+v Moved=%d", p, tc.wantSet, tc.wantMove)
			}
			// Applying the plan and replanning must be a no-op with matching Kept count.
			for _, e := range p.Set {
				to.Marks[e.Key] = e.Value
			}
			again := MakeWithGroups(from, to, nil, nil)
			if len(again.Set) != 0 || again.Moved != 0 || again.Kept != p.Moved+p.Kept {
				t.Fatalf("replan = %+v, want empty Set, Moved=0, Kept=%d", again, p.Moved+p.Kept)
			}
		})
	}
}

func TestMakeWithGroupsDeterministicAcrossRepeatedRuns(t *testing.T) {
	from, to := collidingSides()
	from.Marks = map[string]string{
		"sukimi.later.5":     "1700000010",
		"sukimi.later.15":    "1700000025",
		"sukimi.favorite.5":  "1700000030",
		"sukimi.favorite.15": "1700000005",
		"sukimi.tags.5":      `{"add":["治愈","日常"],"hide":["悬疑"]}`,
		"sukimi.tags.15":     `{"add":["悬疑"],"hide":["治愈","校园"]}`,
		"sukimi.nsfw.m.5":    "0",
		"sukimi.nsfw.m.15":   "1",
		"sukimi.nsfw.s.7001": "0",
		"sukimi.nsfw.s.7002": "1",
		"sukimi.nsfw.c.1":    "1",
		"sukimi.nsfw.c.2":    "0",
	}
	first := MakeWithGroups(from, to, nil, nil)
	assertUniqueSetKeys(t, first.Set)
	if first.Moved != len(first.Set) {
		t.Fatalf("Moved = %d, len(Set) = %d", first.Moved, len(first.Set))
	}
	for range 30 {
		got := MakeWithGroups(from, to, nil, nil)
		assertUniqueSetKeys(t, got.Set)
		if !slices.Equal(got.Set, first.Set) || got.Moved != first.Moved || got.Kept != first.Kept ||
			got.Unmatched != first.Unmatched || got.Unknown != first.Unknown {
			t.Fatalf("non-deterministic plan: got %+v, want %+v", got, first)
		}
	}
}

func TestMakeWithGroupsExistingDestinationSkippedOnceOnCollision(t *testing.T) {
	from, to := collidingSides()
	from.Marks = map[string]string{
		"sukimi.nsfw.m.5":    "0",
		"sukimi.nsfw.m.15":   "1",
		"sukimi.nsfw.s.7001": "0",
		"sukimi.nsfw.s.7002": "1",
	}
	from.Categories = []backend.Category{
		{ID: 1, Default: true, Meta: map[string]string{marks.ShelfKey: "1"}},
		{ID: 2, Default: true, Meta: map[string]string{marks.ShelfKey: "1"}},
	}
	to.Marks["sukimi.nsfw.m.105"] = "0"
	to.Marks["sukimi.nsfw.s.41"] = "0"
	p := MakeWithGroups(from, to, nil, nil)
	if len(p.Set) != 0 || !slices.Equal(p.Shelve, []int{9}) || p.Moved != 1 || p.Kept != 2 {
		t.Fatalf("plan = %+v, want empty Set, Shelve=[9], Moved=1, Kept=2", p)
	}
	to.Categories[0].Meta = map[string]string{marks.ShelfKey: "1"}
	again := MakeWithGroups(from, to, nil, nil)
	if len(again.Set) != 0 || len(again.Shelve) != 0 || again.Moved != 0 || again.Kept != p.Moved+p.Kept {
		t.Fatalf("replan = %+v, want Moved=0, Kept=%d", again, p.Moved+p.Kept)
	}
}

func TestMakeWithGroupsPlanPassesSuwayomiSetGlobalMeta(t *testing.T) {
	from, to := collidingSides()
	from.Marks = map[string]string{
		"sukimi.later.5":     "1700000010",
		"sukimi.later.15":    "1700000025",
		"sukimi.tags.5":      `{"add":["雾"],"hide":[]}`,
		"sukimi.tags.15":     `{"add":["海"],"hide":[]}`,
		"sukimi.nsfw.m.5":    "0",
		"sukimi.nsfw.m.15":   "1",
		"sukimi.nsfw.s.7001": "0",
		"sukimi.nsfw.s.7002": "1",
	}
	p := MakeWithGroups(from, to, nil, nil)
	assertUniqueSetKeys(t, p.Set)

	fake := apitest.New("NONE")
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	sess := suwayomibackend.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, func() {})
	if err := sess.SetGlobalMeta(t.Context(), p.Set); err != nil {
		t.Fatalf("Suwayomi SetGlobalMeta rejected planned edits: %v (Set=%+v)", err, p.Set)
	}
	for _, f := range Features {
		got, err := sess.GlobalMeta(t.Context(), marks.Prefix(f))
		if err != nil {
			t.Fatalf("GlobalMeta(%q) failed: %v", f, err)
		}
		for _, e := range p.Set {
			if strings.HasPrefix(e.Key, marks.Prefix(f)) && got[e.Key] != e.Value {
				t.Errorf("stored %s = %q, want %q", e.Key, got[e.Key], e.Value)
			}
		}
	}
}

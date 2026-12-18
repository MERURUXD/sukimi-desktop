package shiki_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// A Shiki JSON body is limited to 1 MiB. Split writes that exceed the byte limit even if they are within the item count.
// Otherwise the whole batch returns too_large and nothing is written.
func TestMetaWritesSplitPastServerBodyLimit(t *testing.T) {
	_, se := seeded(t)
	value := strings.Repeat("v", 120)
	entries := make([]backend.MetaEntry, api.MaxBatch)
	keys := make([]string, api.MaxBatch)
	for i := range entries {
		keys[i] = fmt.Sprintf("sukimi.test.body.%05d", i)
		entries[i] = backend.MetaEntry{Key: keys[i], Value: value}
	}
	if b, _ := json.Marshal(entries); len(b) <= 1<<20 {
		t.Fatalf("Test data is only %d bytes and does not exceed the server limit", len(b))
	}
	if err := se.SetGlobalMeta(ctx, entries); err != nil {
		t.Fatal(err)
	}
	got, err := se.GlobalMeta(ctx, "sukimi.test.body.")
	if err != nil || len(got) != api.MaxBatch || got[keys[api.MaxBatch-1]] != value {
		t.Fatalf("Unexpected readback result: %d entries, %v", len(got), err)
	}
	if err := se.DeleteGlobalMeta(ctx, keys); err != nil {
		t.Fatal(err)
	}
	if got, err := se.GlobalMeta(ctx, "sukimi.test.body."); err != nil || len(got) != 0 {
		t.Fatalf("Unexpected result after deletion: %d entries remain, %v", len(got), err)
	}
}

// Import matches Suwayomi entries by Mihon source and URL. Titles and URLs across a full library can easily exceed 1 MiB.
func TestResolveOriginsSplitsPastServerBodyLimit(t *testing.T) {
	_, se := seeded(t)
	refs := make([]backend.MangaRef, api.MaxBatch)
	for i := range refs {
		refs[i] = backend.MangaRef{ID: i + 1, Mihon: "4242", SourceName: "虚构图源",
			URL: fmt.Sprintf("/manga/%05d/a-fairly-long-slug-of-the-fictional-series", i), Title: fmt.Sprintf("一部标题相当长的虚构漫画作品 %05d", i)}
	}
	refs[0].URL = "/m/star" // Resolve the entry already in the library to its existing title ID.
	ids, err := se.ResolveOrigins(ctx, refs)
	if err != nil {
		t.Fatal(err)
	}
	lib, _ := se.Library(ctx)
	if len(ids) != len(refs) || ids[0] != byTitle(t, lib, "星海").ID {
		t.Fatalf("Unexpected origin resolution result: %d titles, first title %v", len(ids), ids[:1])
	}
	if slices.Contains(ids, 0) || len(slices.Compact(slices.Sorted(slices.Values(ids)))) != len(refs) {
		t.Fatal("Resolved results include an empty or duplicate title")
	}
}

// A tag edit may occupy 64 KiB, so editing about twenty titles can exceed the 1 MiB cap.
func TestSetWorkMarksSplitsPastServerBodyLimit(t *testing.T) {
	const n = 20
	b := shikitest.Backup{Sources: []shikitest.Source{{Name: "虚构图源", SourceID: 4242}}}
	for i := range n {
		b.Manga = append(b.Manga, shikitest.Manga{Source: 4242, URL: fmt.Sprintf("/m/%d", i), Title: fmt.Sprintf("作品 %02d", i), Favorite: true})
	}
	se := seededWith(t, b)
	lib, err := se.Library(ctx)
	if err != nil || len(lib.Manga) != n {
		t.Fatalf("Unexpected library result: %d titles, %v", len(lib.Manga), err)
	}
	tags := make([]string, 2300)
	for i := range tags {
		tags[i] = fmt.Sprintf("fictional-tag-name-%05d", i)
	}
	value, _ := json.Marshal(map[string][]string{"add": tags})
	var edits []backend.WorkMarkEdit
	for _, m := range lib.Manga {
		edits = append(edits, backend.WorkMarkEdit{MangaID: m.ID, Feature: "tags", Value: string(value)})
	}
	if b, _ := json.Marshal(edits); len(b) <= 1<<20 || len(value) > 64<<10 {
		t.Fatalf("Unexpected test data sizes: %d bytes total, %d bytes per entry", len(b), len(value))
	}
	if err := se.SetWorkMarks(ctx, edits); err != nil {
		t.Fatal(err)
	}
	snap, err := se.WorkMarks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Values) == 0 && len(snap.Groups) == 0 {
		t.Fatal("The tags were not written")
	}
}

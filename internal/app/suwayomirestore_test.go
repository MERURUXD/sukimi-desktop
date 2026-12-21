package app

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net/http/httptest"
	"slices"
	"testing"

	shikiserver "github.com/MERURUXD/shiki"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/markmove"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestMoveSuwayomiMarksToShikiWork(t *testing.T) {
	ctx := t.Context()
	s, err := shikiserver.New(ctx, shikiserver.Options{DataDir: t.TempDir(), Embedded: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	to, other := shiki.NewLocal(s.Handler()), shiki.NewLocal(s.Handler())
	ids, err := to.ResolveOrigins(ctx, []backend.MangaRef{
		{Mihon: "4242", URL: "/m/star", Title: "星海"},
		{Mihon: "4242", URL: "/m/star-alt", Title: "星海另一版"},
		{Mihon: "4242", URL: "/m/standalone", Title: "林间"},
	})
	if err != nil || len(ids) != 3 {
		t.Fatalf("could not prepare the destination work: %v, %v", ids, err)
	}
	primary, alternate, standalone := ids[0], ids[1], ids[2]
	for _, id := range []int{primary, standalone} {
		if _, err := to.AddToLibrary(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	dst, err := to.Origins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	work, err := to.CreateWork(ctx, backend.WorkEdit{
		PrimaryMangaID: primary, MangaIDs: []int{primary, alternate},
	})
	if err != nil {
		t.Fatal(err)
	}
	src := suwayomiMarks{
		side: markmove.Side{
			Origins: backend.OriginIndex{
				Mihon: map[string][]string{"4242": {"4242"}},
				Manga: []backend.MangaOrigin{
					{ID: 101, Source: "4242", URL: "/m/star"},
					{ID: 103, Source: "4242", URL: "/m/standalone"},
				},
			},
			Marks: map[string]string{
				"sukimi.favorite.101": "20",
				"sukimi.favorite.102": "100",
				"sukimi.later.102":    "130",
				"sukimi.nsfw.m.101":   "0",
				"sukimi.nsfw.m.102":   "0",
				"sukimi.tags.101":     `{"add":["雾"],"hide":["森林"]}`,
				"sukimi.tags.102":     `{"add":["森林"],"hide":["雾","海洋"]}`,
				"sukimi.favorite.103": "200",
				"sukimi.nsfw.s.4242":  "1",
			},
		},
		refs: []backend.MangaRef{{ID: 102, Mihon: "4242", URL: "/m/star-alt"}},
	}
	// Use a separate session to explicitly clear the mark after snapshot read. The transaction must preserve that clear.
	racing := &interleavedWorkMarkRestore{Session: to, beforeSet: func(ctx context.Context) error {
		return other.SetWorkMarks(ctx, []backend.WorkMarkEdit{
			{MangaID: alternate, WorkID: work.ID, Feature: marks.Later, Value: ""},
		})
	}}
	if _, err := moveMarks(ctx, src, racing); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("concurrent clearing should report a conflict; got %v", err)
	}
	checkWork := func(want map[string]string) {
		t.Helper()
		snapshot, err := to.WorkMarks(ctx)
		if err != nil || len(snapshot.Groups) != 1 || snapshot.Groups[0].ID != work.ID ||
			!maps.Equal(snapshot.Groups[0].Values, want) {
			t.Fatalf("work marks %+v, %v; want %v", snapshot.Groups, err, want)
		}
	}
	checkWork(map[string]string{marks.Later: ""})
	p, err := moveMarks(ctx, src, to)
	if err != nil || p.Moved != 5 || p.Kept != 1 || p.Unmatched != 0 || p.Unknown != 0 {
		t.Fatalf("unexpected retry result: %+v, %v", p, err)
	}
	checkWork(map[string]string{
		marks.Later: "", marks.Favorite: "100", marks.NSFW: "0",
		marks.Tags: `{"add":["雾","森林"],"hide":["海洋"]}`,
	})
	legacy, err := legacyRestoreMarks(ctx, to)
	// API 20 projects preset membership onto the legacy keys of every member.
	wantLegacy := map[string]string{
		marks.Key(marks.Favorite, primary):    "100",
		marks.Key(marks.Favorite, alternate):  "100",
		marks.Key(marks.Favorite, standalone): "200",
	}
	for _, m := range dst.Manga {
		wantLegacy[marks.NSFWSourceKey(m.Source)] = "1"
	}
	if err != nil || !maps.Equal(legacy, wantLegacy) {
		t.Fatalf("legacy marks %v, %v; want %v", legacy, err, wantLegacy)
	}
	p, err = moveMarks(ctx, src, to)
	if err != nil || p.Moved != 0 || p.Kept != 6 {
		t.Fatalf("unexpected repeat migration result: %+v, %v", p, err)
	}
}

type interleavedWorkMarkRestore struct {
	*shiki.Session
	beforeSet func(context.Context) error
}

func (c *interleavedWorkMarkRestore) SetWorkMarks(ctx context.Context, edits []backend.WorkMarkEdit) error {
	if err := c.beforeSet(ctx); err != nil {
		return err
	}
	return c.Session.SetWorkMarks(ctx, edits)
}

// While connected to Shiki, restore a backup from a Suwayomi server that requires sign-in using the same confirmation panel.
// Match marks by source and address, then write them using Shiki work, category, and source IDs. For works outside Shiki's library,
// find or create the work in Shiki without adding it to the library before writing. Original Suwayomi remote keys from the backup are not interpreted as Shiki marks.
// Repeating restore writes nothing. Keep Suwayomi read-only, clear the password after use, and leave Shiki sign-in unaffected.
func TestShikiRestoresFromSuwayomi(t *testing.T) {
	heavyTest(t)
	const account = 3 // Suwayomi stores marks per account, with the account ID in each key.
	wire := map[string]string{
		"sukimi.later.1":     "1700000000",
		"sukimi.favorite.1":  "1700000001",
		"sukimi.tags.1":      `{"add":["治愈"],"hide":[]}`,
		"sukimi.nsfw.m.1":    "0",
		"sukimi.nsfw.c.3":    "1",
		"sukimi.nsfw.s.4242": "1",
		"sukimi.later.2":     "1700000002", // A work outside the library must be found or created in Shiki.
		"sukimi.nsfw.s.3":    "1",          // Shiki creates work 2's source only when looking up the work.
	}
	// The Suwayomi backup includes global and category metadata.
	book := shikiBook()
	book.Categories = []shikitest.Category{
		{Name: "完结", Order: 1},
		{Name: "搁置箱", Order: 2, Meta: map[string]string{marks.ShelfKey: "1"}},
	}
	book.Manga[0].Categories = []int64{1, 2}
	// Chapter 1 has page bookmarks for two accounts. Shiki must use the account authenticated to fetch the backup, not guess from the backup.
	first := &book.Manga[0].Chapters[len(book.Manga[0].Chapters)-1]
	first.Meta = map[string]string{
		backend.PageBookmarksKey + "." + itoa(account): "1,4",
		backend.PageBookmarksKey + ".9":                "2",
	}
	book.Meta = map[string]string{}
	for key, value := range wire {
		book.Meta[suwayomi.WireMarkKey(account, key)] = value
	}
	maker := shikitest.Start(t)
	maker.Import(maker.Admin(), book)
	var file bytes.Buffer
	if _, err := maker.Admin().ExportBackup(t.Context(), &file); err != nil {
		t.Fatal(err)
	}

	old := apitest.New("UI_LOGIN")
	old.SetUser(account)
	star := apitest.FakeManga(1)
	star.Source, star.URL = 4242, "/m/star"
	old.SetManga(1, star)
	old.SetCategories([]apitest.Category{
		{ID: 0, Name: "Default", Default: true},
		{ID: 3, Name: "完结", Order: 1},
		{ID: 4, Name: "搁置箱", Order: 2, Meta: map[string]string{marks.ShelfKey: "1"}},
	})
	for key, value := range wire {
		old.SetGlobalMeta(suwayomi.WireMarkKey(account, key), value)
	}
	old.SetBackup(file.Bytes())
	oldSrv := httptest.NewServer(old)
	t.Cleanup(oldSrv.Close)

	s := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("main window", func() bool { return h.a.screen == screenMain && !h.a.busy })
	token, _ := h.store.Load()
	act(func() { h.a.settingsTab = "backup" })()
	h.click(zh.NavSettings())
	h.until("Backup tab", func() bool { return h.tt.HasText(zh.SettingsSuwayomiImport()) })

	act(func() { h.a.suwayomiImport.addr = h.url })() // Shiki's own data.
	h.click(zh.SettingsSuwayomiImportStart())
	h.until("non-Suwayomi server to be detected", func() bool { return h.tt.HasText(zh.SettingsSuwayomiImportNotSuwayomi()) })
	act(func() { h.a.suwayomiImport.addr = "" })()
	h.typeInto(zh.SettingsSuwayomiImportAddress(), oldSrv.URL)
	h.typeInto(zh.AuthUsername(), apitest.Username)

	// A wrong password shows an error without opening confirmation.
	h.typeInto(zh.AuthPassword(), "wrong")
	h.click(zh.SettingsSuwayomiImportStart())
	h.until("error for an incorrect password", func() bool { return h.a.suwayomiImport.err != nil && !h.a.backupView.fetching })
	if h.a.backupView.sheet {
		t.Fatal("confirmation dialog opened despite failed sign-in")
	}

	// Cancel in confirmation after fetching to discard the backup and marks without restoring anything.
	h.typeInto(zh.AuthPassword(), apitest.Password)
	h.click(zh.SettingsSuwayomiImportStart())
	h.until("confirmation dialog", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
	h.click(zh.CommonCancel())
	if v := h.a.backupView; v.sheet || v.data != nil || v.carry != nil || v.restoring {
		t.Fatalf("backup to restore was retained after canceling: %+v", v)
	}
	if origins, err := h.a.conn.Origins(t.Context()); err != nil || len(origins.Manga) != 0 {
		t.Fatalf("restore ran after cancellation: %+v, %v", origins, err)
	}

	restore := func(when string, moved, kept int) {
		t.Helper()
		h.typeInto(zh.AuthPassword(), apitest.Password)
		h.click(zh.SettingsSuwayomiImportStart())
		if h.a.suwayomiImport.pass != "" {
			t.Fatal("password remained in the form after submission")
		}
		h.until(when+"confirmation dialog", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
		if !h.tt.HasText("虚构图源") {
			t.Fatalf("The %s confirmation did not list missing sources: %q", when, h.tt.Texts())
		}
		h.click(zh.SettingsRestoreStart())
		h.until(when+"restore to finish and bring in marks", func() bool {
			return h.tt.HasText(zh.SettingsRestoreComplete()) && h.tt.HasText(zh.SettingsSuwayomiImportMarksDone(moved, kept, 0, 0))
		})
	}
	// Shiki imports the legacy shelf into the discarded preset, which already holds the shelved state.
	restore("第一次", 8, 1)

	ctx := t.Context()
	origins, err := h.a.conn.Origins(ctx)
	if err != nil || len(origins.Manga) != 1 {
		t.Fatalf("unexpected Shiki library: %+v, %v", origins, err)
	}
	m := origins.Manga[0]
	cats, err := h.a.conn.Categories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	catID := map[string]int{}
	shelved := map[string]bool{}
	for _, c := range cats {
		catID[c.Name] = c.ID
		_, shelved[c.Name] = c.Meta[marks.ShelfKey]
	}
	got := map[string]string{}
	for _, f := range markmove.Features {
		meta, err := h.a.conn.GlobalMeta(ctx, marks.Prefix(f))
		if err != nil {
			t.Fatal(err)
		}
		maps.Copy(got, meta)
	}
	// Remote keys brought over unchanged are retained for a future Suwayomi restore, but are not treated as marks here.
	for key := range book.Meta {
		if _, ok := got[key]; !ok {
			t.Fatalf("restore lost global metadata %s from the backup", key)
		}
		delete(got, key)
	}
	id := itoa(m.ID)
	outside, err := h.a.conn.(backend.OriginResolver).ResolveOrigins(ctx, []backend.MangaRef{{Mihon: "3", URL: "/manga/2"}})
	if err != nil {
		t.Fatal(err)
	}
	sums, err := h.a.conn.MangaSummaries(ctx, outside)
	if err != nil || len(sums) != 1 || sums[0].Title != "虚构作品 2" {
		t.Fatalf("unexpected title outside the library: %+v, %v", sums, err)
	}
	want := map[string]string{
		"sukimi.later." + itoa(outside[0]):   "1700000002",
		"sukimi.nsfw.s." + sums[0].SourceID:  "1",
		"sukimi.later." + id:                 "1700000000",
		"sukimi.favorite." + id:              "1700000001",
		"sukimi.tags." + id:                  `{"add":["治愈"],"hide":[]}`,
		"sukimi.nsfw.m." + id:                "0",
		"sukimi.nsfw.c." + itoa(catID["完结"]): "1",
		"sukimi.nsfw.s." + m.Source:          "1",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("marks on Shiki are %v; want %v", got, want)
	}
	lib, err := h.a.conn.Library(ctx)
	if err != nil || len(lib.Manga) != 1 || !slices.ContainsFunc(lib.Manga[0].Categories, func(c backend.Category) bool { return c.ID == catID["弃置"] }) {
		t.Fatalf("Missing discarded membership after import: %+v, %v", lib, err)
	}
	if !shelved["弃置"] || catID["搁置箱"] != 0 || shelved["完结"] {
		t.Fatalf("unexpected deferred marks: %v", shelved)
	}
	h.until("library to recognize Read Later", func() bool { return h.a.isLater(m.ID) })
	detail, err := h.a.conn.MangaDetail(ctx, m.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range detail.Chapters {
		want := []int(nil)
		if ch.Name == first.Name {
			want = []int{1, 4}
		}
		if !slices.Equal(ch.PageBookmarks, want) {
			t.Fatalf("page bookmarks for %s are %v; want %v", ch.Name, ch.PageBookmarks, want)
		}
	}

	restore("再一次", 0, 9)
	for _, op := range []string{"SetGlobalMeta", "SetGlobalMetas", "DeleteGlobalMetas", "SetCategoryMeta"} {
		if n := old.Requests(op); n != 0 {
			t.Fatalf("sent %d requests to Suwayomi for %s", n, op)
		}
	}
	if now, _ := h.store.Load(); now != token || h.a.conn == nil || h.a.conn.Kind() != backend.Shiki {
		t.Fatal("restoring from Suwayomi altered the Shiki connection or sign-in")
	}
}

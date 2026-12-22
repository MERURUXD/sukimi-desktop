package app

import (
	"errors"
	"strconv"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

func TestShikiWorkMarksFollowWorkAcrossMembers(t *testing.T) {
	ctx := t.Context()
	server := shikitest.Start(t)
	admin := server.Admin()
	seed := shikiBook()
	seed.Manga = append(seed.Manga,
		shikitest.Manga{Source: 4242, URL: "/m/alternate", Title: "星海别版", Favorite: true},
		shikitest.Manga{Source: 4242, URL: "/m/third", Title: "星海三版", Favorite: true})
	server.Import(admin, seed)
	lib, err := admin.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]int64)
	for _, book := range lib.Entries {
		ids[book.Manga.Title] = book.Manga.ID
	}
	a, b, c := ids["星海"], ids["星海别版"], ids["星海三版"]
	for _, id := range []int64{a, c} {
		key := "sukimi.favorite." + strconv.FormatInt(id, 10)
		if err := admin.SetMeta(ctx, api.MetaEntry{MetaKey: api.MetaKey{Scope: "global", Key: key}, Value: "100"}); err != nil {
			t.Fatal(err)
		}
	}
	work, err := admin.CreateWork(ctx, api.SaveWork{PrimaryMangaID: a, MangaIDs: []int64{a, b}})
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.RemoveFromLibrary(ctx, b); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(server)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("both members inherit the shared favorite state", func() bool {
		if !h.a.marksReady(marks.Favorite) || !h.a.isFavorite(int(a)) || !h.a.isFavorite(int(b)) {
			return false
		}
		fav, ok := h.a.bookshelf(onFavorite)
		return ok && h.a.offersShelf(fav, shelfTargets{ids: []int{int(b)}})
	})
	book := h.a.mangaByID(int(a))
	h.a.setNSFWSource(book.source, true)
	h.until("work inherits the source-wide mark", func() bool { return h.a.nsfwBlurred(book) && h.a.nsfwReason(book) == marks.NSFWSource })
	h.a.nsfwMenuItem(book)[0].do()
	h.until("work explicitly allowed", func() bool { return h.a.personalMarkValue(marks.NSFW, int(b)) == "0" && !h.a.nsfwBlurred(book) })
	h.setShelf(onFavorite, false, int(b))
	h.until("both members cleared after clearing the other member", func() bool {
		return !h.a.isFavorite(int(a)) && !h.a.isFavorite(int(b))
	})
	cleared, err := admin.WorkMarks(ctx)
	if err != nil || len(cleared.Works) != 1 || cleared.Works[0].ID != work.ID {
		t.Fatalf("Reading cleared work marks: %+v, %v", cleared, err)
	}
	if value, exists := cleared.Works[0].Values[marks.Favorite]; !exists || value != "" {
		t.Fatalf("Server did not store the explicitly cleared state: %+v", cleared)
	}
	// Since API 20, the incoming member's preset membership applies to the whole work.
	next, err := admin.ReplaceWork(ctx, work.ID, api.SaveWork{Revision: work.Revision, PrimaryMangaID: b, MangaIDs: []int64{a, b, c}})
	if err != nil {
		t.Fatal(err)
	}
	h.a.reloadPersonalMembership()
	h.until("shared favorite inherited from the newly linked member", func() bool {
		member := h.a.personalWork(int(c))
		return h.a.marksReady(marks.Favorite) && member != nil && member.Revision == next.Revision &&
			h.a.isFavorite(int(a)) && h.a.isFavorite(int(b)) && h.a.isFavorite(int(c))
	})
	fresh, err := admin.WorkMarks(ctx)
	if err != nil || len(fresh.Works) != 1 || fresh.Works[0].ID != work.ID {
		t.Fatalf("Work marks after reading back: %+v, %v", fresh, err)
	}
	if fresh.Works[0].Values[marks.NSFW] != "0" || h.a.nsfwBlurred(h.a.mangaByID(int(c))) || h.a.homeHidden(book) {
		t.Fatal("Changing the preferred source did not preserve the explicit allow for the whole work")
	}
	h.a.setNSFW([]*manga{book}, true)
	h.until("protection restored after applying the mark again", func() bool { return h.a.nsfwBlurred(book) && h.a.homeHidden(h.a.mangaByID(int(c))) })
	if value := fresh.Works[0].Values[marks.Favorite]; value != "100" {
		t.Fatalf("Expected the incoming favorite timestamp: %+v", fresh)
	}
}

func TestShikiUndoWorkLinkPreservesMarksAcrossDesktopBoundary(t *testing.T) {
	ctx := t.Context()
	server := shikitest.Start(t)
	admin := server.Admin()
	seed := shikiBook()
	seed.Manga = append(seed.Manga,
		shikitest.Manga{Source: 4242, URL: "/m/alternate", Title: "星海别版", Favorite: true},
		shikitest.Manga{Source: 4242, URL: "/m/third", Title: "星海三版", Favorite: true})
	server.Import(admin, seed)
	lib, err := admin.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]int)
	for _, book := range lib.Entries {
		ids[book.Manga.Title] = int(book.Manga.ID)
	}
	a, b, c := ids["星海"], ids["星海别版"], ids["星海三版"]
	setLegacy := func(feature string, id int, value string) {
		t.Helper()
		key := api.MetaKey{Scope: "global", Key: marks.Key(feature, id)}
		if err := admin.SetMeta(ctx, api.MetaEntry{MetaKey: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	setLegacy(marks.Favorite, a, "10")
	setLegacy(marks.Later, c, "20")

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(server)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	works := h.a.conn.(backend.Works)

	link := func(candidate int) workLinkUndo {
		t.Helper()
		change, err := linkWork(ctx, works, a, candidate, a)
		if err != nil || change.linked.ID == 0 {
			t.Fatalf("Link result: %+v, %v", change, err)
		}
		return workLinkUndo{current: a, candidate: candidate, workLinkChange: change}
	}
	snapshot := func() api.WorkMarks {
		t.Helper()
		s, err := admin.WorkMarks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := link(b)
	if err := unlinkWorkMember(ctx, works, first); err != nil {
		t.Fatal(err)
	}
	if s := snapshot(); len(s.Works) != 0 || s.Values[marks.Key(marks.Favorite, a)] != "10" ||
		s.Values[marks.Key(marks.Favorite, b)] != "" {
		t.Fatalf("Undoing the initial link did not restore the source marks: %+v", s)
	}

	base := link(b)
	if err := admin.SetWorkMarks(ctx, []api.WorkMarkEdit{{MangaID: int64(a), WorkID: base.linked.ID, Feature: marks.NSFW, Value: "0"}}); err != nil {
		t.Fatal(err)
	}
	nsfw := api.MetaKey{Scope: "global", Key: marks.NSFWMangaKey(c)}
	if err := admin.SetMeta(ctx, api.MetaEntry{MetaKey: nsfw, Value: "1"}); err != nil {
		t.Fatal(err)
	}
	appendLink := link(c)
	if s := snapshot(); s.Works[0].Values[marks.Later] != "20" || s.Works[0].Values[marks.NSFW] != "1" {
		t.Fatalf("Adding a hidden source did not hide the work and adopt unset marks: %+v", s)
	}
	h.a.loadLibraryMarks(false)
	h.until("a hidden member hides the linked work", func() bool {
		work := h.a.personalWork(c)
		m := h.a.mangaByID(c)
		return work != nil && work.Revision == appendLink.linked.Revision && m != nil &&
			h.a.nsfwKnown() && h.a.isNSFW(m) && h.a.nsfwBlurred(m)
	})
	if err := unlinkWorkMember(ctx, works, appendLink); err != nil {
		t.Fatal(err)
	}
	if s := snapshot(); len(s.Works) != 1 || s.Works[0].ID != base.linked.ID ||
		s.Works[0].Values[marks.Later] != "" || s.Works[0].Values[marks.NSFW] != "0" || s.Values[marks.Key(marks.Later, c)] != "20" {
		t.Fatalf("Undoing the source addition did not restore work and source marks: %+v", s)
	}

	appendLink = link(c)
	workID := appendLink.linked.ID
	if err := admin.SetWorkMarks(ctx, []api.WorkMarkEdit{{MangaID: int64(c), WorkID: workID, Feature: marks.NSFW, Previous: "1", Value: "0"}}); err != nil {
		t.Fatal(err)
	}
	if err := unlinkWorkMember(ctx, works, appendLink); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("Undo was allowed after another session changed the marks: %v", err)
	}
	if s := snapshot(); len(s.Works) != 1 || len(s.Works[0].MangaIDs) != 3 || s.Works[0].Values[marks.NSFW] != "0" {
		t.Fatalf("Conflicting undo changed effective marks or membership: %+v", s)
	}
	openSettingsTab(h, "backup")
	h.until("separate backup notices for omitted work groups and marks", func() bool {
		return h.tt.HasText(zh.SettingsBackupWorksOmitted(1)) && h.tt.HasText(zh.SettingsBackupWorkMarksOmitted(1))
	})
}

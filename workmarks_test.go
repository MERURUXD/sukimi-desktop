package main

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
	h.until("两个成员继承同一份特别关心状态", func() bool {
		if !h.a.marksReady(marks.Favorite) || !h.a.isFavorite(int(a)) || !h.a.isFavorite(int(b)) {
			return false
		}
		return len(h.a.favoriteMenuItem(int(b))) == 1
	})
	book := h.a.mangaByID(int(a))
	h.a.setNSFWSource(book.source, true)
	h.until("作品继承整源标记", func() bool { return h.a.nsfwBlurred(book) && h.a.nsfwReason(book) == marks.NSFWSource })
	h.a.nsfwMenuItem(book)[0].do()
	h.until("作品明确放行", func() bool { return h.a.personalMarkValue(marks.NSFW, int(b)) == "0" && !h.a.nsfwBlurred(book) })
	h.a.setFavorites([]int{int(b)}, false)
	h.until("另一个成员取消后，两边都取消", func() bool {
		return !h.a.isFavorite(int(a)) && !h.a.isFavorite(int(b))
	})
	next, err := admin.ReplaceWork(ctx, work.ID, api.SaveWork{Revision: work.Revision, PrimaryMangaID: b, MangaIDs: []int64{a, b, c}})
	if err != nil {
		t.Fatal(err)
	}
	h.a.reloadPersonalMembership()
	h.until("更换首选并加入有旧标记的成员后，同一份状态仍是取消", func() bool {
		member := h.a.personalWork(int(c))
		return h.a.marksReady(marks.Favorite) && member != nil && member.Revision == next.Revision &&
			!h.a.isFavorite(int(a)) && !h.a.isFavorite(int(b)) && !h.a.isFavorite(int(c))
	})
	fresh, err := admin.WorkMarks(ctx)
	if err != nil || len(fresh.Works) != 1 || fresh.Works[0].ID != work.ID {
		t.Fatalf("读回作品标记：%+v，%v", fresh, err)
	}
	if fresh.Works[0].Values[marks.NSFW] != "0" || h.a.nsfwBlurred(h.a.mangaByID(int(c))) || h.a.homeHidden(book) {
		t.Fatal("切换首选来源后未保留整部作品放行")
	}
	h.a.setNSFW([]*manga{book}, true)
	h.until("重新标记恢复保护", func() bool { return h.a.nsfwBlurred(book) && h.a.homeHidden(h.a.mangaByID(int(c))) })
	if value, exists := fresh.Works[0].Values[marks.Favorite]; !exists || value != "" {
		t.Fatalf("服务端没有保存明确取消的状态：%+v", fresh)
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
			t.Fatalf("关联 %+v，%v", change, err)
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
		t.Fatalf("撤销首次关联后未恢复来源标记：%+v", s)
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
	if s := snapshot(); s.Works[0].Values[marks.Later] != "20" || s.Works[0].Values[marks.NSFW] != "0" {
		t.Fatalf("追加来源没有保留明确设置并吸收未设置的标记：%+v", s)
	}
	h.a.loadLibraryMarks(false)
	h.until("新成员封面遵循作品放行", func() bool {
		work := h.a.personalWork(c)
		m := h.a.mangaByID(c)
		return work != nil && work.Revision == appendLink.linked.Revision && m != nil &&
			h.a.nsfwKnown() && !h.a.isNSFW(m) && !h.a.nsfwBlurred(m)
	})
	if err := unlinkWorkMember(ctx, works, appendLink); err != nil {
		t.Fatal(err)
	}
	if s := snapshot(); len(s.Works) != 1 || s.Works[0].ID != base.linked.ID ||
		s.Works[0].Values[marks.Later] != "" || s.Values[marks.Key(marks.Later, c)] != "20" {
		t.Fatalf("撤销追加来源后未恢复作品和来源标记：%+v", s)
	}

	appendLink = link(c)
	workID := appendLink.linked.ID
	if err := admin.SetWorkMarks(ctx, []api.WorkMarkEdit{{MangaID: int64(c), WorkID: workID, Feature: marks.NSFW, Previous: "0", Value: "1"}}); err != nil {
		t.Fatal(err)
	}
	if err := unlinkWorkMember(ctx, works, appendLink); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("另一会话改过标记后仍可撤销：%v", err)
	}
	if s := snapshot(); len(s.Works) != 1 || len(s.Works[0].MangaIDs) != 3 || s.Works[0].Values[marks.NSFW] != "1" {
		t.Fatalf("冲突撤销改动了有效标记或成员：%+v", s)
	}
	openSettingsTab(h, "backup")
	h.until("备份页分别说明作品分组与标记的遗漏", func() bool {
		return h.tt.HasText(zh.SettingsBackupWorksOmitted(1)) && h.tt.HasText(zh.SettingsBackupWorkMarksOmitted(1))
	})
}

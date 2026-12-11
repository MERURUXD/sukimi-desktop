package main

import (
	"strconv"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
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
	if value, exists := fresh.Works[0].Values[marks.Favorite]; !exists || value != "" {
		t.Fatalf("服务端没有保存明确取消的状态：%+v", fresh)
	}
}

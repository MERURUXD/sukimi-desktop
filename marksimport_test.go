package main

import (
	"maps"
	"net/http/httptest"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/markmove"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// 连着 Shiki 从一台要登录的 Suwayomi 带来标记：同一图源同一地址的作品对上，换成 Shiki 的作品号、
// 分类号与图源号写过去，搁置分类按名字标上；Shiki 书库里没有的作品在 Shiki 上找或建（不加入书库）再写；
// 再带一次什么也不写。Suwayomi 那边只读，
// 密码用完就清，Shiki 的登录不受影响。
func TestShikiImportsMarksFromSuwayomi(t *testing.T) {
	s := shikitest.Start(t)
	book := shikiBook()
	book.Categories = []shikitest.Category{{Name: "完结", Order: 0}, {Name: "搁置箱", Order: 1}}
	s.Import(s.Admin(), book)

	old := apitest.New("UI_LOGIN")
	old.SetUser(3) // Suwayomi 的标记按账号存，键里带账号号
	star := apitest.FakeManga(1)
	star.Source, star.URL = 4242, "/m/star"
	old.SetManga(1, star)
	old.SetCategories([]apitest.Category{
		{ID: 0, Name: "Default", Default: true},
		{ID: 3, Name: "完结", Order: 1},
		{ID: 4, Name: "搁置箱", Order: 2, Meta: map[string]string{marks.ShelfKey: "1"}},
	})
	for key, value := range map[string]string{
		"sukimi.later.1":     "1700000000",
		"sukimi.favorite.1":  "1700000001",
		"sukimi.tags.1":      `{"add":["治愈"],"hide":[]}`,
		"sukimi.nsfw.m.1":    "0",
		"sukimi.nsfw.c.3":    "1",
		"sukimi.nsfw.s.4242": "1",
		"sukimi.later.2":     "1700000002", // 两边书库里都没有
		"sukimi.nsfw.s.3":    "1",          // 作品 2 的图源，Shiki 上要等找作品时才建
	} {
		old.SetGlobalMeta(suwayomi.WireMarkKey(3, key), value)
	}
	oldSrv := httptest.NewServer(old)
	t.Cleanup(oldSrv.Close)

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("书库", func() bool { return h.tt.HasText("星海") })
	token, _ := h.store.Load()
	h.a.settingsTab = tabServer
	h.click(zh.NavSettings())
	h.until("服务端分栏", func() bool { return h.tt.HasText(zh.SettingsMarksImport()) })

	h.a.marksImport.addr = h.url // Shiki 自己
	h.click(zh.SettingsMarksImportStart())
	h.until("认出不是 Suwayomi", func() bool { return h.tt.HasText(zh.SettingsMarksImportNotSuwayomi()) })
	h.a.marksImport.addr = ""
	h.typeInto(zh.SettingsMarksImportAddress(), oldSrv.URL)
	h.typeInto(zh.AuthUsername(), apitest.Username)
	h.typeInto(zh.AuthPassword(), apitest.Password)

	h.click(zh.SettingsMarksImportStart())
	if h.a.marksImport.pass != "" {
		t.Fatal("密码发出后还留在表单里")
	}
	h.until("带完", func() bool { return h.tt.HasText(zh.SettingsMarksImportDone(9, 0, 0, 0)) })

	ctx := t.Context()
	origins, err := h.a.conn.Origins(ctx)
	if err != nil || len(origins.Manga) != 1 {
		t.Fatalf("Shiki 书库 %+v，%v", origins, err)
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
	id := itoa(m.ID)
	outside, err := h.a.conn.(backend.OriginResolver).ResolveOrigins(ctx, []backend.MangaRef{{Mihon: "3", URL: "/manga/2"}})
	if err != nil {
		t.Fatal(err)
	}
	sums, err := h.a.conn.MangaSummaries(ctx, outside)
	if err != nil || len(sums) != 1 || sums[0].Title != "虚构作品 2" {
		t.Fatalf("书库外的作品 %+v，%v", sums, err)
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
		t.Fatalf("Shiki 上的标记 %v，应为 %v", got, want)
	}
	if !shelved["搁置箱"] || shelved["完结"] {
		t.Fatalf("搁置标记 %v", shelved)
	}
	h.until("书库认出稍后再看", func() bool { return h.a.isLater(m.ID) })

	h.typeInto(zh.AuthPassword(), apitest.Password)
	h.click(zh.SettingsMarksImportStart())
	h.until("再带一次", func() bool { return h.tt.HasText(zh.SettingsMarksImportDone(0, 9, 0, 0)) })
	for _, op := range []string{"SetGlobalMeta", "SetGlobalMetas", "DeleteGlobalMetas", "SetCategoryMeta"} {
		if n := old.Requests(op); n != 0 {
			t.Fatalf("往 Suwayomi 发了 %d 次 %s", n, op)
		}
	}
	if now, _ := h.store.Load(); now != token || h.a.conn == nil {
		t.Fatal("带标记动了 Shiki 的登录")
	}
}

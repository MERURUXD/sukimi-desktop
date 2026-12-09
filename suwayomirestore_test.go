package main

import (
	"bytes"
	"maps"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/markmove"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// 连着 Shiki 从一台要登录的 Suwayomi 恢复：那边生成的备份经同一个确认面板恢复到 Shiki，
// 随后标记按图源与地址对上、换成 Shiki 的作品号、分类号与图源号写过去；Shiki 书库里没有的作品
// 在 Shiki 上找或建（不加入书库）再写。备份里原样带着的 Suwayomi 线上键不会被当成 Shiki 的标记。
// 再恢复一次什么也不写。Suwayomi 那边只读，密码用完就清，Shiki 的登录不受影响。
func TestShikiRestoresFromSuwayomi(t *testing.T) {
	heavyTest(t)
	const account = 3 // Suwayomi 的标记按账号存，键里带账号号
	wire := map[string]string{
		"sukimi.later.1":     "1700000000",
		"sukimi.favorite.1":  "1700000001",
		"sukimi.tags.1":      `{"add":["治愈"],"hide":[]}`,
		"sukimi.nsfw.m.1":    "0",
		"sukimi.nsfw.c.3":    "1",
		"sukimi.nsfw.s.4242": "1",
		"sukimi.later.2":     "1700000002", // 书库外的作品，Shiki 上要找或建
		"sukimi.nsfw.s.3":    "1",          // 作品 2 的图源，Shiki 上要等找作品时才建
	}
	// 那边的备份：Suwayomi 的备份带着全局元数据与分类元数据
	book := shikiBook()
	book.Categories = []shikitest.Category{
		{Name: "完结", Order: 1},
		{Name: "搁置箱", Order: 2, Meta: map[string]string{marks.ShelfKey: "1"}},
	}
	book.Manga[0].Categories = []int64{1}
	// 第 1 话上记着两个账号的页书签：Shiki 只能按取备份时登录的账号认，不能按备份猜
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
	h.until("进主界面", func() bool { return h.a.screen == screenMain && !h.a.busy })
	token, _ := h.store.Load()
	act(func() { h.a.settingsTab = "backup" })()
	h.click(zh.NavSettings())
	h.until("备份分栏", func() bool { return h.tt.HasText(zh.SettingsSuwayomiImport()) })

	act(func() { h.a.suwayomiImport.addr = h.url })() // Shiki 自己
	h.click(zh.SettingsSuwayomiImportStart())
	h.until("认出不是 Suwayomi", func() bool { return h.tt.HasText(zh.SettingsSuwayomiImportNotSuwayomi()) })
	act(func() { h.a.suwayomiImport.addr = "" })()
	h.typeInto(zh.SettingsSuwayomiImportAddress(), oldSrv.URL)
	h.typeInto(zh.AuthUsername(), apitest.Username)

	// 密码错了：报错，不弹确认框
	h.typeInto(zh.AuthPassword(), "wrong")
	h.click(zh.SettingsSuwayomiImportStart())
	h.until("密码错了报错", func() bool { return h.a.suwayomiImport.err != nil && !h.a.backupView.fetching })
	if h.a.backupView.sheet {
		t.Fatal("登录失败还弹了确认框")
	}

	// 取来后在确认框里取消：丢掉备份与标记，什么也不恢复
	h.typeInto(zh.AuthPassword(), apitest.Password)
	h.click(zh.SettingsSuwayomiImportStart())
	h.until("确认框", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
	h.click(zh.CommonCancel())
	if v := h.a.backupView; v.sheet || v.data != nil || v.carry != nil || v.restoring {
		t.Fatalf("取消后还留着要恢复的备份：%+v", v)
	}
	if origins, err := h.a.conn.Origins(t.Context()); err != nil || len(origins.Manga) != 0 {
		t.Fatalf("取消了还恢复了 %+v，%v", origins, err)
	}

	restore := func(when string, moved, kept int) {
		t.Helper()
		h.typeInto(zh.AuthPassword(), apitest.Password)
		h.click(zh.SettingsSuwayomiImportStart())
		if h.a.suwayomiImport.pass != "" {
			t.Fatal("密码发出后还留在表单里")
		}
		h.until(when+"确认框", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
		if !h.tt.HasText("虚构图源") {
			t.Fatalf("%s确认框没列出没装的图源：%q", when, h.tt.Texts())
		}
		h.click(zh.SettingsRestoreStart())
		h.until(when+"恢复完并带来标记", func() bool {
			return h.tt.HasText(zh.SettingsRestoreComplete()) && h.tt.HasText(zh.SettingsSuwayomiImportMarksDone(moved, kept, 0, 0))
		})
	}
	restore("第一次", 8, 1) // 搁置随分类元数据恢复过来，标记时已在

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
	// 备份原样带来的线上键还在（再恢复回 Suwayomi 时用得上），但不是这边认的标记
	for key := range book.Meta {
		if _, ok := got[key]; !ok {
			t.Fatalf("恢复丢了备份里的全局元数据 %s", key)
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
			t.Fatalf("%s 的页书签 %v，应为 %v", ch.Name, ch.PageBookmarks, want)
		}
	}

	restore("再一次", 0, 9)
	for _, op := range []string{"SetGlobalMeta", "SetGlobalMetas", "DeleteGlobalMetas", "SetCategoryMeta"} {
		if n := old.Requests(op); n != 0 {
			t.Fatalf("往 Suwayomi 发了 %d 次 %s", n, op)
		}
	}
	if now, _ := h.store.Load(); now != token || h.a.conn == nil || h.a.conn.Kind() != backend.Shiki {
		t.Fatal("从 Suwayomi 恢复动了 Shiki 的连接或登录")
	}
}

package shiki_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

const day = int64(86400_000)

// 虚构书库：「星海」在「追更」分类里，读过第 1 话（有阅读时间）；「雾港」在默认分类里，
// 只有第 1 话的已读标记、没有阅读时间。章节按 Mihon 的习惯从新到旧排。
func library() shikitest.Backup {
	chapters := func(prefix string, read int) []shikitest.Chapter {
		var out []shikitest.Chapter
		for k := 3; k >= 1; k-- {
			out = append(out, shikitest.Chapter{
				URL: prefix + "/" + string(rune('0'+k)), Name: "第 " + string(rune('0'+k)) + " 话",
				ChapterNumber: float32(k), SourceOrder: int64(3 - k), Read: k <= read,
				DateUpload: 1_700_000_000_000 + int64(k)*day,
			})
		}
		return out
	}
	return shikitest.Backup{
		Categories: []shikitest.Category{{Name: "追更", Order: 0}},
		Sources:    []shikitest.Source{{Name: "虚构图源", SourceID: 4242}},
		Manga: []shikitest.Manga{
			{Source: 4242, URL: "/m/star", Title: "星海", Author: "甲", Favorite: true, Categories: []int64{0},
				Chapters: chapters("/m/star", 1), History: []shikitest.History{{URL: "/m/star/1", LastRead: 1_760_000_000_000}}},
			{Source: 4242, URL: "/m/fog", Title: "雾港", Favorite: true, Chapters: chapters("/m/fog", 1)},
		},
	}
}

func seeded(t *testing.T) (*shikitest.Server, *sk.Session) {
	t.Helper()
	s := shikitest.Start(t)
	s.Import(s.Admin(), library())
	return s, login(t, s, &backend.MemoryTokens{}, nil)
}

func byTitle(t *testing.T, lib backend.Library, title string) backend.Manga {
	t.Helper()
	i := slices.IndexFunc(lib.Manga, func(m backend.Manga) bool { return m.Title == title })
	if i < 0 {
		t.Fatalf("书库里没有「%s」：%+v", title, lib.Manga)
	}
	return lib.Manga[i]
}

func TestLibraryHasDefaultCategoryAndSummaries(t *testing.T) {
	_, se := seeded(t)
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Categories) != 2 || !lib.Categories[0].Default || lib.Categories[0].ID != 0 || lib.Categories[1].Name != "追更" {
		t.Fatalf("categories = %+v", lib.Categories)
	}
	star, fog := byTitle(t, lib, "星海"), byTitle(t, lib, "雾港")
	if len(star.Categories) != 1 || star.Categories[0].ID != lib.Categories[1].ID || len(fog.Categories) != 0 {
		t.Fatalf("分类：星海 %+v，雾港 %+v", star.Categories, fog.Categories)
	}
	if star.SourceName != "虚构图源" || star.Author != "甲" || !star.InLibrary || star.Chapters != 3 || star.Unread != 2 || star.AddedAt == 0 {
		t.Fatalf("星海 = %+v", star)
	}
	if star.LastRead == nil || star.LastRead.Name != "第 1 话" || star.LastRead.ReadAt != 1_760_000_000 || !star.EverRead {
		t.Fatalf("星海最近阅读 = %+v", star.LastRead)
	}
	if fog.LastRead != nil || !fog.EverRead {
		t.Fatalf("只有已读标记的也算读过：%+v", fog)
	}
	if star.LatestUploadedAt != (1_700_000_000_000+3*day)/1000 {
		t.Fatalf("最新发布 = %d", star.LatestUploadedAt)
	}
}

// 界面按从旧到新排、Order 从 1 起（同 Suwayomi）；排反了下一话、标前面已读都会反着来。
func TestDetailListsChaptersOldestFirst(t *testing.T) {
	_, se := seeded(t)
	lib, _ := se.Library(ctx)
	d, err := se.MangaDetail(ctx, byTitle(t, lib, "星海").ID, false)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for i, ch := range d.Chapters {
		names = append(names, ch.Name)
		if ch.Order != i+1 || ch.Number != float64(i+1) {
			t.Errorf("%s 的 Order = %d、Number = %v", ch.Name, ch.Order, ch.Number)
		}
	}
	if !slices.Equal(names, []string{"第 1 话", "第 2 话", "第 3 话"}) {
		t.Fatalf("章节 = %v", names)
	}
	if d.SourceName != "虚构图源" || d.LastReadChapter != d.Chapters[0].ID || !d.Chapters[0].Read || d.Chapters[1].Read {
		t.Fatalf("detail = %+v", d)
	}
}

func TestProgressAnswersUnread(t *testing.T) {
	_, se := seeded(t)
	lib, _ := se.Library(ctx)
	star := byTitle(t, lib, "星海")
	d, _ := se.MangaDetail(ctx, star.ID, false)
	second, third := d.Chapters[1].ID, d.Chapters[2].ID

	u, err := se.SaveProgress(ctx, backend.Progress{Chapter: second, Page: 4, At: 1_770_000_000})
	if err != nil || u != (backend.Unread{Manga: star.ID, Count: 2}) {
		t.Fatalf("没读完：%+v, %v", u, err)
	}
	if u, err = se.SaveProgress(ctx, backend.Progress{Chapter: second, Page: 9, Read: true, At: 1_770_000_100}); err != nil || u.Count != 1 {
		t.Fatalf("读完：%+v, %v", u, err)
	}
	if us, err := se.MarkChapters(ctx, []int{second, third}, true); err != nil || !slices.Equal(us, []backend.Unread{{Manga: star.ID, Count: 0}}) {
		t.Fatalf("标已读：%+v, %v", us, err)
	}
	if us, err := se.MarkChapters(ctx, []int{second}, false); err != nil || us[0].Count != 1 {
		t.Fatalf("标未读：%+v, %v", us, err)
	}
	d, _ = se.MangaDetail(ctx, star.ID, false)
	ch := d.Chapters[1]
	if ch.Read || ch.LastPage != 0 || ch.LastReadAt != 1_770_000_100 || d.LastReadChapter != second {
		t.Fatalf("标未读后：%+v，最近读 %d", ch, d.LastReadChapter)
	}
}

// 书库整个标已读时章节常常过万，Shiki 一次只收 api.MaxBatch 话：要分批发，
// 跨批的作品回最后一批的未读数。
func TestMarkChaptersSplitsPastServerBatch(t *testing.T) {
	chapters := func(prefix string, n int) []shikitest.Chapter {
		out := make([]shikitest.Chapter, n)
		for i := range out {
			k := n - i
			out[i] = shikitest.Chapter{URL: prefix + "/" + strconv.Itoa(k), Name: "第 " + strconv.Itoa(k) + " 话",
				ChapterNumber: float32(k), SourceOrder: int64(i)}
		}
		return out
	}
	se := seededWith(t, shikitest.Backup{
		Sources: []shikitest.Source{{Name: "虚构图源", SourceID: 4242}},
		Manga: []shikitest.Manga{
			{Source: 4242, URL: "/m/long", Title: "长卷", Favorite: true, Chapters: chapters("/m/long", api.MaxBatch)},
			{Source: 4242, URL: "/m/short", Title: "短篇", Favorite: true, Chapters: chapters("/m/short", 3)},
		},
	})
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	long, short := byTitle(t, lib, "长卷").ID, byTitle(t, lib, "短篇").ID
	states, err := se.ChaptersOf(ctx, []int{long, short})
	if err != nil {
		t.Fatal(err)
	}
	var longIDs, shortIDs []int
	for _, ch := range states {
		if ch.Manga == long {
			longIDs = append(longIDs, ch.ID)
		} else {
			shortIDs = append(shortIDs, ch.ID)
		}
	}
	if len(longIDs) != api.MaxBatch || len(shortIDs) != 3 {
		t.Fatalf("章节数 %d、%d", len(longIDs), len(shortIDs))
	}
	// 两部作品都跨两批
	ids := slices.Concat(longIDs[:api.MaxBatch-1], shortIDs, longIDs[api.MaxBatch-1:])
	got, err := se.MarkChapters(ctx, ids, true)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(got, func(a, b backend.Unread) int { return a.Manga - b.Manga })
	want := []backend.Unread{{Manga: long, Count: 0}, {Manga: short, Count: 0}}
	slices.SortFunc(want, func(a, b backend.Unread) int { return a.Manga - b.Manga })
	if !slices.Equal(got, want) {
		t.Fatalf("未读 %+v", got)
	}
	lib, _ = se.Library(ctx)
	if m := byTitle(t, lib, "长卷"); m.Unread != 0 {
		t.Fatalf("长卷还有 %d 话没读", m.Unread)
	}
}

func TestBookmarksRoundTrip(t *testing.T) {
	_, se := seeded(t)
	lib, _ := se.Library(ctx)
	d, _ := se.MangaDetail(ctx, byTitle(t, lib, "星海").ID, false)
	ch := d.Chapters[0].ID
	if err := se.SetBookmarks(ctx, []int{ch}, true); err != nil {
		t.Fatal(err)
	}
	if err := se.SetPageBookmarks(ctx, ch, []int{3, 7}); err != nil {
		t.Fatal(err)
	}
	d, _ = se.MangaDetail(ctx, d.ID, false)
	if got := d.Chapters[0]; !got.Bookmarked || !slices.Equal(got.PageBookmarks, []int{3, 7}) {
		t.Fatalf("书签 = %+v", got)
	}
	if err := se.SetPageBookmarks(ctx, ch, nil); err != nil {
		t.Fatal(err)
	}
	d, _ = se.MangaDetail(ctx, d.ID, false)
	if got := d.Chapters[0].PageBookmarks; len(got) != 0 {
		t.Fatalf("清空后页书签 = %v", got)
	}
}

func TestLibraryMembership(t *testing.T) {
	_, se := seeded(t)
	lib, _ := se.Library(ctx)
	star, fog, follow := byTitle(t, lib, "星海"), byTitle(t, lib, "雾港"), lib.Categories[1].ID
	shelf, err := se.CreateCategory(ctx, "搁置", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := se.SetCategoryMeta(ctx, shelf, "sukimi.shelf", "1"); err != nil {
		t.Fatal(err)
	}
	got, err := se.ChangeCategories(ctx, []int{star.ID, fog.ID}, []int{shelf}, []int{follow})
	if err != nil {
		t.Fatal(err)
	}
	want := []backend.Category{{ID: shelf, Meta: map[string]string{"sukimi.shelf": "1"}}}
	if len(got) != 2 {
		t.Fatalf("改分类回显 %+v", got)
	}
	for _, mc := range got {
		if len(mc.Categories) != 1 || mc.Categories[0].ID != want[0].ID || mc.Categories[0].Meta["sukimi.shelf"] != "1" {
			t.Fatalf("%d 的分类 = %+v", mc.Manga, mc.Categories)
		}
	}
	if err := se.RemoveFromLibrary(ctx, []int{fog.ID}); err != nil {
		t.Fatal(err)
	}
	m, err := se.AddToLibrary(ctx, fog.ID)
	if err != nil || !m.InLibrary || m.SourceName != "虚构图源" || m.Title != "雾港" {
		t.Fatalf("重新加入：%+v, %v", m, err)
	}
	// 移出书库不丢阅读记录
	if m.Unread != 2 {
		t.Fatalf("重新加入后未读 = %d", m.Unread)
	}
}

func TestCategoryManagement(t *testing.T) {
	_, se := seeded(t)
	id, err := se.CreateCategory(ctx, "新番", false)
	if err != nil {
		t.Fatal(err)
	}
	shelf, err := se.CreateCategory(ctx, "搁置", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := se.RenameCategory(ctx, id, "本季"); err != nil {
		t.Fatal(err)
	}
	if err := se.SetCategoryUpdate(ctx, 0, backend.InclusionExclude); err != nil {
		t.Fatal(err)
	}
	cats, err := se.Categories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := func() (out []string) {
		for _, c := range cats {
			out = append(out, c.Name)
		}
		return out
	}
	if !slices.Equal(names(), []string{"", "追更", "本季", "搁置"}) {
		t.Fatalf("分类 = %v", names())
	}
	if def := cats[0]; !def.Default || def.Count != 1 || def.IncludeInUpdate != backend.InclusionExclude {
		t.Fatalf("默认分类 = %+v", def)
	}
	if cats[1].Count != 1 || cats[3].IncludeInUpdate != backend.InclusionExclude || cats[2].IncludeInUpdate != backend.InclusionUnset {
		t.Fatalf("分类详情 = %+v", cats)
	}
	// 把「本季」挪到「追更」的位置
	if err := se.MoveCategory(ctx, id, cats[1].Order); err != nil {
		t.Fatal(err)
	}
	if cats, err = se.Categories(ctx); err != nil || !slices.Equal(names(), []string{"", "本季", "追更", "搁置"}) {
		t.Fatalf("挪过以后 %v, %v", names(), err)
	}
	if err := se.DeleteCategory(ctx, shelf); err != nil {
		t.Fatal(err)
	}
	for _, f := range []func() error{
		func() error { return se.DeleteCategory(ctx, 0) },
		func() error { return se.RenameCategory(ctx, 0, "x") },
		func() error { return se.MoveCategory(ctx, 0, 0) },
	} {
		if err := f(); err == nil || errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("改默认分类：%v", err)
		}
	}
}

// 元数据按用户分：键里不带账号号，别的用户看不到。
func TestMetaIsPerUser(t *testing.T) {
	s, se := seeded(t)
	lib, _ := se.Library(ctx)
	star, fog := byTitle(t, lib, "星海").ID, byTitle(t, lib, "雾港").ID
	if err := se.SetGlobalMeta(ctx, []backend.MetaEntry{{Key: "sukimi.later.1", Value: "100"}, {Key: "sukimi.later.2", Value: "200"}, {Key: "other", Value: "x"}}); err != nil {
		t.Fatal(err)
	}
	if m, err := se.GlobalMeta(ctx, "sukimi.later."); err != nil || len(m) != 2 || m["sukimi.later.2"] != "200" {
		t.Fatalf("按前缀读：%v, %v", m, err)
	}
	if m, err := se.GlobalMetaKeys(ctx, []string{"other", "missing"}); err != nil || len(m) != 1 || m["other"] != "x" {
		t.Fatalf("按键读：%v, %v", m, err)
	}
	if err := se.DeleteGlobalMeta(ctx, []string{"sukimi.later.1", "missing"}); err != nil {
		t.Fatal(err)
	}
	if m, _ := se.GlobalMeta(ctx, "sukimi.later."); len(m) != 1 {
		t.Fatalf("删后 %v", m)
	}

	for _, id := range []int{star, fog} {
		if err := se.SetMangaMeta(ctx, id, []backend.MetaEntry{{Key: "sukimi.reader.dir", Value: "rtl"}, {Key: "keep", Value: "1"}}); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := se.MangasWithMeta(ctx, "sukimi.reader."); err != nil || len(ids) != 2 {
		t.Fatalf("记了阅读设置的作品 %v, %v", ids, err)
	}
	if err := se.DeleteMangaMeta(ctx, []int{star}, "sukimi.reader."); err != nil {
		t.Fatal(err)
	}
	if m, _ := se.MangaMeta(ctx, star); len(m) != 1 || m["keep"] != "1" {
		t.Fatalf("星海的元数据 %v", m)
	}
	if m, _ := se.MangaMeta(ctx, fog); m["sukimi.reader.dir"] != "rtl" {
		t.Fatalf("雾港的元数据 %v", m)
	}

	s.AddUser("reader", "reader-pass")
	other := sk.NewSession(s.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := other.Login(ctx, "reader", "reader-pass"); err != nil {
		t.Fatal(err)
	}
	if m, err := other.GlobalMeta(ctx, ""); err != nil || len(m) != 0 {
		t.Fatalf("别的用户读到 %v, %v", m, err)
	}
	if m, err := other.MangaMeta(ctx, fog); err != nil || len(m) != 0 {
		t.Fatalf("别的用户读到作品元数据 %v, %v", m, err)
	}
}

// 页图要插件才有，真 Shiki 测不到：用录好的响应。页按 Index 排，缺页报不完整。
func TestChapterPagesFollowIndex(t *testing.T) {
	var answer atomic.Value
	answer.Store(`[{"index":1,"url":"/api/v1/chapters/7/pages/1"},{"index":0,"url":"/api/v1/chapters/7/pages/0"}]`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/chapters/7/pages" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, answer.Load().(string))
	}))
	t.Cleanup(ts.Close)
	se := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	pages, err := se.ChapterPages(ctx, 7)
	if err != nil || !slices.Equal(pages, []string{"/api/v1/chapters/7/pages/0", "/api/v1/chapters/7/pages/1"}) {
		t.Fatalf("pages = %v, %v", pages, err)
	}
	answer.Store(`[{"index":0,"url":"/a"},{"index":2,"url":"/c"}]`)
	if _, err := se.ChapterPages(ctx, 7); !errors.Is(err, backend.ErrIncomplete) {
		t.Fatalf("缺页：%v", err)
	}
}

// 图源列表一时取不到：书库照样读出来，图源名用上次取到的。
func TestLibrarySurvivesSourcesFailure(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), library())
	var failSources atomic.Bool
	h := s.Shiki.Handler()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failSources.Load() && r.URL.Path == "/api/v1/sources" {
			http.Error(w, "boom", http.StatusBadGateway)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	name := byTitle(t, lib, "星海").SourceName
	failSources.Store(true)
	lib, err = se.Library(ctx)
	if err != nil {
		t.Fatalf("图源列表取不到时书库整份报错：%v", err)
	}
	if got := byTitle(t, lib, "星海").SourceName; got != name {
		t.Errorf("图源名没沿用上次的：%q，应为 %q", got, name)
	}
}

package app

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// memWorks 在假服务端前面补上作品分组：分组只记在内存里，书库照原样投影成未归组的条目。
type memWorks struct {
	backend.Conn
	mu     sync.Mutex
	works  map[int64]backend.Work
	nextID int64
	// gate 不为空时新建作品先等它关上；createErr 让新建失败
	gate      chan struct{}
	createErr error
}

func newMemWorks(conn backend.Conn) *memWorks {
	return &memWorks{Conn: conn, works: map[int64]backend.Work{}}
}

func (s *memWorks) WorksSupported(context.Context) (bool, error) { return true, nil }

func (s *memWorks) LibraryWorks(ctx context.Context) (backend.WorkLibrary, error) {
	lib, err := s.Library(ctx)
	if err != nil {
		return backend.WorkLibrary{}, err
	}
	out := backend.WorkLibrary{Categories: lib.Categories}
	for _, m := range lib.Manga {
		out.Entries = append(out.Entries, backend.WorkLibraryEntry{Manga: m})
	}
	return out, nil
}

func (s *memWorks) Work(_ context.Context, id int64) (backend.Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w, ok := s.works[id]; ok {
		return w, nil
	}
	return backend.Work{}, backend.ErrNotFound
}

func (s *memWorks) WorkForManga(_ context.Context, mangaID int) (backend.Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.works {
		if slices.Contains(w.MangaIDs, mangaID) {
			return w, nil
		}
	}
	return backend.Work{}, backend.ErrNotFound
}

func (s *memWorks) LatestWorkChapter(context.Context, backend.Work) (backend.WorkChapter, error) {
	return backend.WorkChapter{}, nil
}

func (s *memWorks) CreateWork(_ context.Context, req backend.WorkEdit) (backend.Work, error) {
	if s.gate != nil {
		<-s.gate
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createErr != nil {
		return backend.Work{}, s.createErr
	}
	s.nextID++
	w := backend.Work{ID: s.nextID, Revision: 1, PrimaryMangaID: req.PrimaryMangaID, MangaIDs: slices.Clone(req.MangaIDs)}
	s.works[w.ID] = w
	return w, nil
}

func (s *memWorks) ReplaceWork(_ context.Context, id int64, req backend.WorkEdit) (backend.Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.works[id]
	if !ok || w.Revision != req.Revision {
		return backend.Work{}, backend.ErrRejected
	}
	w = backend.Work{ID: id, Revision: w.Revision + 1, PrimaryMangaID: req.PrimaryMangaID, MangaIDs: slices.Clone(req.MangaIDs)}
	s.works[id] = w
	return w, nil
}

func (s *memWorks) DeleteWork(_ context.Context, id, revision int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w, ok := s.works[id]; !ok || w.Revision != revision {
		return backend.ErrRejected
	}
	delete(s.works, id)
	return nil
}

func (s *memWorks) only() (backend.Work, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.works {
		return w, len(s.works)
	}
	return backend.Work{}, 0
}

// maybeShot 只在导出截图时保存，不跳过后面的检查。
func maybeShot(t *testing.T, h *harness, name string) {
	t.Helper()
	if os.Getenv("SUKIMI_UI_ARTIFACTS") != "" {
		saveShot(t, h, name)
	}
}

func TestWorkLinkResultsRanksSameTitleFirst(t *testing.T) {
	src := func(id string) source { return source{id: id, name: "图源" + id} }
	hit := func(id string, items ...*manga) *searchHit {
		return &searchHit{src: src(id), items: items, inLib: map[int]bool{}}
	}
	member := &manga{id: 3, title: "今朝摇曳依旧"}
	variant := &manga{id: 4, title: "今朝搖曳依舊"}
	same := &manga{id: 5, title: "今朝摇曳依旧！"}
	other := &manga{id: 6, title: "今朝摇曳依旧 画集"}
	here := &manga{id: 7, title: "今朝摇曳依旧 单行本"}
	hits := []*searchHit{hit("1", member, variant, other), hit("2", same), hit("9", here)}
	cur := &manga{id: 1, title: "今朝摇曳依旧"}
	best, _, groups := workLinkResults(hits, "9", cur, []int{3}, nil, "")
	if len(best) != 2 || best[0].m != variant || !best[0].variant || best[1].m != same || best[1].variant {
		t.Fatalf("最可能是同一部的应是繁简同名与只差标点的两部，得到 %+v", best)
	}
	if len(groups) != 2 || groups[0].src.id != "1" || len(groups[0].rows) != 2 || groups[0].rows[0].m != member ||
		groups[1].src.id != "9" || !groups[1].current {
		t.Fatalf("其余按图源分组、已关联的留在原组、当前图源在最后，得到 %+v", groups)
	}
	many := hit("3")
	for i := range workLinkGroupSize + 3 {
		many.items = append(many.items, &manga{id: 100 + i, title: "别的书"})
	}
	if _, _, groups := workLinkResults([]*searchHit{many}, "", cur, nil, nil, ""); len(groups[0].rows) != workLinkGroupSize {
		t.Fatalf("每个图源最多列 %d 条，得到 %d", workLinkGroupSize, len(groups[0].rows))
	}
}

// 图源搜不到的书库条目（本地漫画、书名不同的）也能关联：同名的排最前，含搜索词的列在「书库里」，图源结果里不再重复。
func TestWorkLinkEmptyInAllLanguagesDoesNotOfferSameSearch(t *testing.T) {
	const q = "没有结果的测试书名"
	s := &workLinkSearch{
		q: q, spellings: []string{q}, all: true, lang: "zh",
		srcState: loadState{loaded: true},
		hits:     []*searchHit{{src: source{id: "2", name: "竹林书屋"}, state: searchNone}},
	}
	d := &detail{m: &manga{id: 1}, work: &workDetail{search: q, link: s, linkAll: true}}
	a := &app{}
	tt := ui.NewTester(func() { a.workLinkView(d, zh) }, 640, 320)
	t.Cleanup(tt.Close)
	if !tt.HasText(zh.WorkSearchEmpty(1, q)) || !tt.HasText(zh.BrowseAllLanguages()) {
		t.Fatalf("应保留无匹配状态和语言筛选：%q", tt.Texts())
	}
	if tt.HasText("或者搜全部语言") {
		t.Errorf("已搜全部语言，不应再次建议同一操作：%q", tt.Texts())
	}
}

func TestWorkLinkResultsListsLibrary(t *testing.T) {
	cur := &manga{id: 1, title: "今朝摇曳依旧"}
	member := &manga{id: 3, title: "今朝摇曳依旧"}
	local := &manga{id: 20, title: "今朝搖曳依舊", source: "0"}
	renamed := &manga{id: 21, title: "今朝摇曳 合订本", source: "0"}
	byName := &manga{id: 22, title: "别的书", sourceName: "今朝的书架"}
	unrelated := &manga{id: 23, title: "雨夜邮差"}
	shared := &manga{id: 24, title: "今朝摇曳 画集"}
	remote := &manga{id: 25, title: "今朝摇曳 外传"}
	hits := []*searchHit{{src: source{id: "2", name: "竹林书屋"}, items: []*manga{shared, remote}, inLib: map[int]bool{shared.id: true}}}
	library := []*manga{cur, member, local, renamed, byName, unrelated, shared}
	best, lib, groups := workLinkResults(hits, "2", cur, []int{1, 3}, library, "今朝搖曳")
	if len(best) != 1 || best[0].m != local || !best[0].inLib || !best[0].variant {
		t.Fatalf("书库里繁简同名的本地条目应排最前，得到 %+v", best)
	}
	if len(lib) != 2 || lib[0].m != renamed || lib[1].m != shared || !lib[0].inLib {
		t.Fatalf("书库里应列出书名含搜索词的，不含正在看的、已关联的和无关的，得到 %+v", lib)
	}
	if len(groups) != 1 || len(groups[0].rows) != 1 || groups[0].rows[0].m != remote {
		t.Fatalf("书库里列过的不应在图源结果里重复，得到 %+v", groups)
	}
	if _, lib, _ := workLinkResults(nil, "", cur, nil, library, "今朝的书架"); len(lib) != 1 || lib[0].m != byName {
		t.Fatalf("图源名含搜索词的也应列出，得到 %+v", lib)
	}
}

// 关联进行中关掉了同名面板、之后关联失败：面板重新打开给出重试，放弃后能接着加别的。
func TestSameTitleSheetReopensWhenLinkFailsAfterDismiss(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	fresh := apitest.FakeManga(602)
	fresh.Title = "虛構作品 1"
	h.fake.SetManga(602, fresh)
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	works := newMemWorks(h.a.conn)
	works.gate, works.createErr = make(chan struct{}), backend.ErrRejected
	h.a.conn = works
	m := h.a.mangaRef(602, fresh.Title, "")
	h.a.openDetailFrom(m, sectionLib)
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.click(zh.LibraryAddToLibrary())
	h.until("同名面板", func() bool { return h.tt.HasText(zh.LibrarySameTitleQuestion()) })
	h.click(zh.LibrarySameTitleLink())
	op := h.a.libraryAdd
	if op == nil || op.phase != libraryAddSaving {
		t.Fatal("点关联后应在写入")
	}
	act(func() { op.sheet = false })() // 写入时按 Esc 关掉面板
	h.tt.Frame()
	if h.a.libraryAdd != op {
		t.Fatal("写入中关掉面板不应取消这次添加")
	}
	close(works.gate)
	h.until("关联失败后面板重新打开", func() bool {
		return op.phase == libraryAddLinkFailed && op.sheet && h.tt.HasText(zh.LibrarySameTitleRetryLink())
	})
	h.click(zh.LibrarySameTitleLater())
	h.until("放弃后放开", func() bool { return h.a.libraryAdd == nil })
	if !h.a.inLibrary(m) {
		t.Fatal("关联失败时条目已加入书库，应留在书库")
	}
}

func TestWorkLinkTargetsSameLanguageCurrentLast(t *testing.T) {
	sources := []source{
		{id: "1", name: "青空漫画", lang: "zh"}, {id: "2", name: "竹林书屋", lang: "zh-Hant"},
		{id: "3", name: "MangaHarbor", lang: "en"}, {id: "4", name: "Multi Mirror", lang: "all"},
		{id: "0", name: "本地漫画", lang: "localsourcelang"},
	}
	ids := func(hits []*searchHit) []string {
		var out []string
		for _, h := range hits {
			out = append(out, h.src.id)
		}
		return out
	}
	if got := ids(workLinkTargets(sources, "1", false)); !slices.Equal(got, []string{"2", "4", "1"}) {
		t.Fatalf("同语言图源 = %v", got)
	}
	if got := ids(workLinkTargets(sources, "1", true)); !slices.Equal(got, []string{"2", "3", "4", "1"}) {
		t.Fatalf("全部语言图源 = %v", got)
	}
	if got := ids(workLinkTargets(sources, "0", false)); !slices.Equal(got, []string{"1", "2", "3", "4"}) {
		t.Fatalf("本地漫画不搜自己，也不知道语言，应搜全部：%v", got)
	}
}

func TestUnlinkWorkMemberRestoresGroup(t *testing.T) {
	const current, candidate, third = 7, 8, 9
	for _, tc := range []struct {
		name    string
		work    backend.Work
		change  workLinkChange
		gone    bool
		primary int
		members []int
	}{
		{"新建的分组整个删掉", backend.Work{PrimaryMangaID: candidate, MangaIDs: []int{candidate, current}}, workLinkChange{joined: candidate, created: true}, true, 0, nil},
		{"已有分组只去掉这一个", backend.Work{PrimaryMangaID: third, MangaIDs: []int{third, current, candidate}}, workLinkChange{joined: candidate}, false, third, []int{third, current}},
		{"它成了首选就把首选还给正在看的", backend.Work{PrimaryMangaID: candidate, MangaIDs: []int{third, current, candidate}}, workLinkChange{joined: candidate}, false, current, []int{third, current}},
		{"候选原本就在分组里，只去掉并进去的正在看的", backend.Work{PrimaryMangaID: third, MangaIDs: []int{third, candidate, current}}, workLinkChange{joined: current}, false, third, []int{third, candidate}},
		{"本来就在同一组，什么都不改", backend.Work{PrimaryMangaID: third, MangaIDs: []int{third, candidate, current}}, workLinkChange{}, false, third, []int{third, candidate, current}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newMemWorks(nil)
			w, _ := s.CreateWork(t.Context(), backend.WorkEdit{PrimaryMangaID: tc.work.PrimaryMangaID, MangaIDs: tc.work.MangaIDs})
			if err := unlinkWorkMember(t.Context(), s, workLinkUndo{current: current, candidate: candidate, workLinkChange: tc.change}); err != nil {
				t.Fatal(err)
			}
			got, err := s.Work(t.Context(), w.ID)
			if tc.gone {
				if err == nil {
					t.Fatalf("分组还在：%+v", got)
				}
				return
			}
			if err != nil || got.PrimaryMangaID != tc.primary || !slices.Equal(got.MangaIDs, tc.members) {
				t.Fatalf("撤销后 %+v，%v", got, err)
			}
		})
	}
}

// 全局搜索按繁简两种写法搜同语言图源，关联不在书库的条目时先加入书库，撤销时一并移出。
func TestWorkLinkSearchAddsToLibraryAndUndoes(t *testing.T) {
	const current, found = 602, 701 // 701 是竹林书屋（图源 2）搜索结果里的一部
	h := newHarness(t, "NONE", nil, "")
	here := apitest.FakeManga(current)
	here.Title, here.Source = "今朝摇曳依旧", 1
	h.fake.SetManga(current, here)
	there := apitest.FakeManga(found)
	there.Title, there.Source = "今朝搖曳依舊", 2
	h.fake.SetManga(found, there)
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	works := newMemWorks(h.a.conn)
	h.a.conn = works
	h.a.openDetailFrom(h.a.mangaRef(current, here.Title, "/api/v1/manga/602/thumbnail"), sectionLib)
	h.until("支持分组的详情", func() bool {
		d := h.a.detail
		return d != nil && !d.loading && d.work != nil && d.work.supported && !d.work.loading
	})
	h.click(zh.DetailMoreActions())
	h.until("更多菜单中的作品来源", func() bool { return h.tt.HasText(zh.WorkSources()) })
	shown := h.a.detail.m
	cover := shown.path
	h.click(zh.WorkSources())
	h.until("单来源的作品来源", func() bool { return h.tt.HasText(zh.WorkSearchOtherSources()) })
	if h.a.detail.m != shown || shown.path != cover || cover == "" {
		t.Fatalf("打开作品来源后正在看的条目被换掉或丢了封面：%q → %q", cover, shown.path)
	}
	h.click(zh.WorkSearchOtherSources())
	h.until("搜完同语言图源", func() bool { return h.tt.HasText(zh.WorkSearchProgress(2, 2)) })
	if !h.tt.HasText(zh.WorkAlsoSearching(there.Title)) || !h.tt.HasText(zh.WorkBestMatches()) || !h.tt.HasText(zh.WorkVariantTitle()) {
		t.Fatalf("应按繁体写法也搜，并把繁简同名排在最前；界面 %q", h.tt.Texts())
	}
	maybeShot(t, h, "work-link-search.png")
	h.click(zh.WorkLinkNamed(joinNonEmpty(" · ", there.Title, "竹林书屋")))
	h.until("加入书库并关联", func() bool {
		w, n := works.only()
		return n == 1 && h.a.inLibrary(h.a.mangaRef(found, "", "")) && h.tt.HasText(zh.WorkLinked()) &&
			h.tt.HasText(zh.WorkLinkedToast("竹林书屋")) && slices.Contains(w.MangaIDs, current)
	})
	if w, _ := works.only(); w.PrimaryMangaID != found || h.fake.Requests("AddLibraryManga") != 1 {
		t.Fatalf("正在看的不在书库，应以新加入书库的为首选：%+v，加入书库 %d 次", w, h.fake.Requests("AddLibraryManga"))
	}
	h.until("服务端成员集到了，乐观标记清掉", func() bool {
		w := h.a.detail.work
		return len(w.linked) == 0 && slices.Contains(w.work.MangaIDs, found) && h.tt.HasText(zh.WorkLinked())
	})
	h.click(zh.WorkUndo())
	h.until("撤销关联并移出书库", func() bool {
		_, n := works.only()
		return n == 0 && !h.a.inLibrary(h.a.mangaRef(found, "", "")) && h.fake.Requests("RemoveLibraryMangas") == 1
	})
}

// 加入书库时遇到繁简同名，主操作把新的这部关联到书库里那一部。
func TestSameTitleSheetLinksVariantTitle(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	fresh := apitest.FakeManga(602)
	fresh.Title = "虛構作品 1"
	h.fake.SetManga(602, fresh)
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	works := newMemWorks(h.a.conn)
	h.a.conn = works
	m := h.a.mangaRef(602, fresh.Title, "")
	h.a.openDetailFrom(m, sectionLib)
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	// 书库里那一部是别处刚加的，本地书库列表还没有：同名面板按重新取的书库给出，关联也照样能做
	act(func() { h.a.mangas = slices.DeleteFunc(h.a.mangas, func(m *manga) bool { return m.id == 1 }) })()
	h.click(zh.LibraryAddToLibrary())
	h.until("同名面板", func() bool {
		return h.tt.HasText(zh.LibrarySameTitleQuestion()) && h.tt.HasText(zh.LibrarySameTitleVariant())
	})
	if h.fake.Requests("AddLibraryManga") != 0 {
		t.Fatal("同名面板弹出前就写了服务端")
	}
	maybeShot(t, h, "same-title-link.png")
	h.click(zh.LibrarySameTitleLink())
	h.until("加入书库并关联", func() bool {
		w, n := works.only()
		return n == 1 && h.a.inLibrary(m) && h.a.libraryAdd == nil && w.PrimaryMangaID == 1 && slices.Equal(w.MangaIDs, []int{1, 602})
	})
	if !h.tt.HasText(zh.LibrarySameTitleLinked("虚构作品 1")) {
		t.Fatalf("关联后应提示；界面 %q", h.tt.Texts())
	}
}

// 别处刚收藏、本地书库还没刷新的搜索结果：按服务端的收藏状态，不再加入书库，撤销也不移出。
func TestWorkLinkKeepsEntryCollectedElsewhere(t *testing.T) {
	const current, found = 602, 701
	h := newHarness(t, "NONE", nil, "")
	here := apitest.FakeManga(current)
	here.Title, here.Source = "今朝摇曳依旧", 1
	h.fake.SetManga(current, here)
	there := apitest.FakeManga(found)
	there.Title, there.Source = "今朝搖曳依舊", 2
	h.fake.SetManga(found, there)
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	if _, err := h.a.conn.AddToLibrary(t.Context(), found); err != nil {
		t.Fatal(err)
	}
	works := newMemWorks(h.a.conn)
	h.a.conn = works
	h.a.openDetailFrom(h.a.mangaRef(current, here.Title, ""), sectionLib)
	h.until("支持分组的详情", func() bool {
		d := h.a.detail
		return d != nil && !d.loading && d.work != nil && d.work.supported && !d.work.loading
	})
	act(func() { h.a.detail.work.open = true; h.a.startWorkLink(h.a.detail) })()
	h.until("搜到别处收藏的那一部", func() bool { return h.tt.HasText(zh.WorkSearchProgress(2, 2)) && h.tt.HasText(zh.WorkBestMatches()) })
	if h.a.inLibrary(h.a.mangaRef(found, "", "")) {
		t.Fatal("本地书库已经有它，测不到别处收藏的情况")
	}
	h.click(zh.WorkLinkNamed(joinNonEmpty(" · ", there.Title, "竹林书屋")))
	h.until("关联", func() bool { _, n := works.only(); return n == 1 && h.tt.HasText(zh.WorkLinkedToast("竹林书屋")) })
	h.click(zh.WorkUndo())
	h.until("撤销关联", func() bool { _, n := works.only(); return n == 0 && h.tt.HasText(zh.WorkUndone()) })
	if add, rm := h.fake.Requests("AddLibraryManga"), h.fake.Requests("RemoveLibraryMangas"); add != 1 || rm != 0 {
		t.Fatalf("只应有别处那一次收藏，不应移出：加入 %d 次，移出 %d 次", add, rm)
	}
}

func TestWorkLinkAlternatePreservesLibrary(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	seed := shikiBook()
	seed.Manga = append(seed.Manga, shikitest.Manga{Source: 4242, URL: "/alternate", Title: "备用版", Favorite: true})
	s.Import(admin, seed)
	ctx := t.Context()
	lib, err := admin.Library(ctx)
	if err != nil || len(lib.Entries) != 2 {
		t.Fatal(lib, err)
	}
	current, alternate := lib.Entries[0].Manga.ID, lib.Entries[1].Manga.ID
	if err := admin.RemoveFromLibrary(ctx, alternate); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	a := h.a
	h.until("作品书库", func() bool { return a.workEditor != nil && a.mangaByID(int(current)) != nil })
	a.openDetailFrom(a.mangaByID(int(current)), sectionLib)
	h.until("来源详情", func() bool {
		d := a.detail
		return d != nil && !d.loading && d.work != nil && d.work.supported && !d.work.loading
	})
	a.linkWorkCandidate(a.detail, a.mangaRef(int(alternate), "备用", ""), false)
	h.until("备用已关联", func() bool { return a.shelfWorks[int(alternate)] != nil })
	check := func() {
		t.Helper()
		if got, err := admin.Library(ctx); err != nil || len(got.Entries) != 1 || got.Entries[0].Manga.ID != current {
			t.Fatalf("关联不应收藏备用来源 %+v %v", got, err)
		}
	}
	check()
	h.click(zh.WorkUndo())
	h.until("撤销关联", func() bool { return a.shelfWorks[int(alternate)] == nil })
	check()
}

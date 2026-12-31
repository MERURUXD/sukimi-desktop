package app

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestWorkDetailShikiSourcesAndContinue(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	fixture := shikiBook()
	const firstTitle, otherTitle, otherSource = "星海", "「星海」", "星海新版图源"
	fixture.Sources = append(fixture.Sources, shikitest.Source{Name: otherSource, SourceID: 4243})
	second := fixture.Manga[0]
	second.Source, second.URL, second.Title = 4243, "/m/star-volume", otherTitle
	second.Chapters = slices.Clone(second.Chapters)
	for i := range second.Chapters {
		second.Chapters[i].URL = "/volume" + second.Chapters[i].URL
	}
	fixture.Manga = append(fixture.Manga, second)
	s.Import(admin, fixture)

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("both source entries in the library", func() bool { return h.tt.HasText(firstTitle) && h.tt.HasText(otherTitle) })
	h.click(firstTitle)
	h.until("details with work grouping available", func() bool {
		d := h.a.detail
		return d != nil && !d.loading && d.work != nil && d.work.supported && !d.work.loading
	})
	original := h.a.detail
	showSources := func() {
		t.Helper()
		h.click(zh.DetailMoreActions())
		h.until("Work Sources in the More menu", func() bool { return h.tt.HasText(zh.WorkSources()) })
		h.click(zh.WorkSources())
		h.until("Work Sources panel", func() bool { return h.tt.HasText(zh.WorkSearchOtherSources()) || h.tt.HasText(zh.WorkLinkMore()) })
	}
	otherName := joinNonEmpty(" · ", otherTitle, otherSource)
	sourceMenu := func(item string) {
		t.Helper()
		h.click(zh.WorkSourceActions(otherName))
		h.until("source's More Actions menu", func() bool { return h.tt.HasText(item) })
		h.click(item)
	}
	showSources()
	h.until("same-title candidate in the library", func() bool { return h.tt.HasText(zh.WorkMaybeSame()) })
	h.click(zh.WorkLinkNamed(otherName))
	h.until("both sources linked", func() bool {
		return h.tt.HasText(zh.WorkSourcesCount(2)) && h.tt.HasText(zh.WorkActivity()) && h.tt.HasText(zh.WorkLinkedToast(otherSource))
	})

	works := h.a.conn.(backend.Works)
	group, err := works.WorkForManga(t.Context(), original.m.id)
	if err != nil || group.PrimaryMangaID != original.m.id || len(group.MangaIDs) != 2 {
		t.Fatalf("Work group: %+v, %v", group, err)
	}
	otherID := group.MangaIDs[0]
	if otherID == original.m.id {
		otherID = group.MangaIDs[1]
	}
	d2, err := h.a.conn.MangaDetail(t.Context(), otherID, false)
	if err != nil || len(d2.Chapters) < 2 {
		t.Fatalf("Details for the other source: %v, %v", d2, err)
	}
	otherChapter := d2.Chapters[1]
	readAt := time.Now().Add(-time.Minute).Unix()
	if _, err := h.a.conn.SaveProgress(t.Context(), backend.Progress{Chapter: otherChapter.ID, Page: 2, At: readAt}); err != nil {
		t.Fatal(err)
	}
	h.click(zh.WorkActivity())
	h.until("chapter history only", func() bool {
		return h.tt.HasExactText(otherChapter.Name) && h.tt.HasExactText(zh.WorkActivityChapters(1))
	})
	if h.tt.HasText(zh.WorkActivityPages(0)) || h.tt.HasText(zh.WorkActivityTime("0:00:00")) {
		t.Fatal("Metrics that were not collected for a session should not be displayed as zero")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("Escape returns from activity to the sources", func() bool { return original.work.open && original.work.mode == workSheetSources })
	h.tt.Key(0, ui.KeyEscape)
	h.until("source panel closed", func() bool { return !original.work.open })
	showSources()
	pages := 4
	covered := []api.PageRange{{Start: 0, End: 3}}
	if _, err := admin.RecordReading(t.Context(), api.ReadingSession{
		ChapterID: int64(otherChapter.ID), StartedAt: time.Unix(readAt, 0), DurationMs: 4000,
		SessionID: "fixture-volume-visit", PageCount: &pages, Pages: &covered,
	}); err != nil {
		t.Fatal(err)
	}

	h.click(zh.WorkActivity())
	h.until("work history and statistics", func() bool {
		return h.tt.HasText(otherChapter.Name) && h.tt.HasText(zh.WorkActivityTime("0:00:04"))
	})
	if !h.tt.HasText(joinNonEmpty(" · ", zh.WorkActivityChapters(1), zh.WorkActivitySessions(1), zh.WorkActivityPages(3))) {
		t.Fatalf("Work statistics: %q", h.tt.Texts())
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("back to the sources", func() bool { return original.work.mode == workSheetSources })
	h.tt.Key(0, ui.KeyEscape)
	h.until("back to preferred source details", func() bool { return h.a.detail == original && !original.work.open })
	h.click(zh.CommonContinueReading())
	h.until("source choice required for missing source", func() bool { return h.tt.HasText(zh.WorkLastReadUnavailable()) })
	if h.a.reader != nil {
		t.Fatal("A missing source should not cause a jump to the same chapter number in the preferred source")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("close selection panel", func() bool { return !original.work.open })
	saveWorkFixtureChapter(t, h, d2, otherChapter.ID, pages)

	h.click(zh.CommonContinueReading())
	h.until("reading resumed from the local copy of the volume", func() bool {
		return h.a.reader != nil && len(h.a.reader.pages) == pages
	})
	r := h.a.reader
	if r.d.m.id != otherID || r.here().id != otherChapter.ID || r.index != 2 || !r.pages[r.index].local {
		t.Fatalf("Opened the wrong version or page: source %d, page %d, page object %+v", r.d.m.id, r.index, r.pages[r.index])
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("back to volume details", func() bool {
		d := h.a.detail
		return h.a.screen == screenMain && d != nil && d.m.id == otherID && d.work != nil && !d.work.loading
	})
	showSources()
	sourceMenu(zh.WorkMakePrimary())
	h.until("preferred source updated", func() bool {
		w := h.a.detail.work
		return w.work.PrimaryMangaID == otherID && !w.loading && !w.writing
	})
	sourceMenu(zh.WorkUnlinkSource())
	h.until("current source unlinked", func() bool {
		w := h.a.detail.work
		return w.work.ID == 0 && !w.loading && !w.writing
	})
	retained, err := works.Work(t.Context(), group.ID)
	if err != nil || retained.PrimaryMangaID != original.m.id || !slices.Equal(retained.MangaIDs, []int{original.m.id}) {
		t.Fatalf("Remaining members after unlinking: %+v, %v", retained, err)
	}
	still, err := h.a.conn.MangaDetail(t.Context(), otherID, false)
	if err != nil || still.Chapters[1].LastPage != 2 {
		t.Fatalf("Source progress after unlinking: %+v, %v", still.Chapters, err)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.until("volume's source panel closed", func() bool { return !h.a.detail.work.open })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to the library", func() bool { return h.a.detail == nil && h.tt.HasExactText(firstTitle) })
	h.click(firstTitle)
	h.until("work group of the remaining source", func() bool {
		d := h.a.detail
		return d != nil && d.work != nil && d.work.work.ID == group.ID && !d.work.loading
	})
	showSources()
	h.click(zh.WorkDissolve())
	h.until("ungroup confirmation", func() bool { return h.tt.HasText(zh.WorkDissolveHint()) })
	h.tt.Advance(repeatClickTime)
	confirmDissolve(t, h)
	h.until("remaining work group disbanded", func() bool {
		w := h.a.detail.work
		return w.work.ID == 0 && !w.loading && !w.writing
	})
	if _, err := works.Work(t.Context(), group.ID); !errors.Is(err, backend.ErrNotFound) {
		t.Fatalf("Old work group is still queryable after disbanding: %v", err)
	}
}

func saveWorkFixtureChapter(t *testing.T, h *harness, data backend.MangaDetail, chapterID, pages int) {
	t.Helper()
	store := h.a.offStore()
	d := &detail{m: &manga{id: data.ID, title: data.Title}}
	d.fill(data)
	now := time.Now().Unix()
	if err := store.PutManga(offlineManga(d), now); err != nil {
		t.Fatal(err)
	}
	writer, err := store.Begin(data.ID, chapterID)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Abort()
	page := pngBytes(t)
	for range pages {
		if err := writer.Add(page); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Commit(now); err != nil {
		t.Fatal(err)
	}
}

type workDetailFake struct {
	backend.Conn
	backend.Works
	group      backend.Work
	latest     backend.Read
	detail     backend.MangaDetail
	supported  bool
	activity   bool
	lookups    atomic.Int32
	lookupErr  error
	summaryErr error
}

func (f *workDetailFake) WorksSupported(context.Context) (bool, error) {
	return f.supported, nil
}

func (f *workDetailFake) WorkForManga(context.Context, int) (backend.Work, error) {
	f.lookups.Add(1)
	return f.group, f.lookupErr
}

func (f *workDetailFake) LatestWorkChapter(context.Context, backend.Work) (backend.WorkChapter, error) {
	return backend.WorkChapter{MangaID: f.latest.Manga.ID, ChapterID: f.latest.Chapter.ID}, nil
}

func (f *workDetailFake) WorkReadingSupported(context.Context) (bool, error) {
	return f.activity, nil
}

func (f *workDetailFake) WorkHistory(context.Context, int64, backend.ReadsQuery) (backend.Page[backend.Read], error) {
	if !f.activity {
		return backend.Page[backend.Read]{}, backend.ErrNotSupported
	}
	return backend.Page[backend.Read]{Items: []backend.Read{f.latest}}, nil
}

func (f *workDetailFake) WorkReadingStats(context.Context, int64) (backend.WorkReadingSummary, error) {
	return backend.WorkReadingSummary{}, nil
}

func (f *workDetailFake) MangaSummaries(_ context.Context, ids []int) ([]backend.Manga, error) {
	if f.summaryErr != nil {
		return nil, f.summaryErr
	}
	var summaries []backend.Manga
	for _, id := range ids {
		summaries = append(summaries, backend.Manga{ID: id, Title: "虚构条目", SourceID: "60"})
	}
	return summaries, nil
}

func TestWorkDetailReadActionAfterLookupFails(t *testing.T) {
	transient := errors.New("fixture unavailable")
	for _, tc := range []struct {
		name    string
		lookup  error
		summary error
		verb    string
	}{
		{"归属暂时未知", transient, nil, zh.CommonRetry()},
		{"仅来源摘要未加载", nil, transient, zh.CommonContinueReading()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &workDetailFake{
				supported: true, lookupErr: tc.lookup, summaryErr: tc.summary,
				group: backend.Work{ID: 44, PrimaryMangaID: 7, MangaIDs: []int{7, 9}},
			}
			queue := make(chan func(), 1)
			d := &detail{m: &manga{id: 7}, chapters: []chapter{{id: 13, name: "本来源第一话"}}}
			a := &app{detail: d, section: sectionLib, sessionCtx: t.Context(), conn: f, post: func(apply func()) { queue <- apply }}
			a.initWorkDetail(d)
			defer d.cancelWorkDetail()
			nextWorkResult(t, queue)()
			verb, label, click := a.detailReadTarget(d, zh, entryHero)
			if verb != tc.verb || click == nil || label == d.chapters[0].name {
				t.Fatalf("Reading entry point after a temporary lookup failure = %q %q", verb, label)
			}
			if tc.lookup != nil {
				f.lookupErr = nil
				click()
				nextWorkResult(t, queue)()
				verb, _, click = a.detailReadTarget(d, zh, entryHero)
				if verb != zh.CommonContinueReading() || click == nil {
					t.Fatalf("Retry should restore work-level reading; got %q", verb)
				}
			}
		})
	}
}

func (f *workDetailFake) MangaDetail(_ context.Context, mangaID int, _ bool) (backend.MangaDetail, error) {
	if mangaID != f.detail.ID {
		return backend.MangaDetail{ID: mangaID}, nil
	}
	return f.detail, nil
}

func (f *workDetailFake) Sources(context.Context) ([]backend.Source, error) {
	return nil, nil
}

func TestWorkDetailResumeWithdrawnChapter(t *testing.T) {
	read := backend.Chapter{ID: 52, Name: "第 2 话", ChapterState: backend.ChapterState{LastReadAt: 100, LastPage: 2}, Missing: true}
	f := &workDetailFake{
		group:    backend.Work{ID: 44, PrimaryMangaID: 7, MangaIDs: []int{7, 9}},
		latest:   backend.Read{Manga: backend.Manga{ID: 9}, Chapter: read},
		detail:   backend.MangaDetail{ID: 9, SourceID: "60", Chapters: []backend.Chapter{{ID: 51, Name: "第 1 话"}, read}},
		activity: true,
	}
	noLocalPage := func(int) bool { return false }
	got, err := resolveWorkRead(t.Context(), f, 7, 0, 0, noLocalPage)
	if err != nil || !got.unavailable {
		t.Fatalf("A withdrawn chapter should require choosing a source; got %+v, %v", got, err)
	}
	f.detail.Chapters[1].Downloaded = true
	for _, level7 := range []bool{true, false} {
		f.activity = level7
		got, err = resolveWorkRead(t.Context(), f, 7, 0, 0, noLocalPage)
		if err != nil || got.unavailable || got.manga.ID != 9 || got.chapterID != 52 || got.detail.Chapters[1].LastPage != 2 {
			t.Fatalf("Expected to resume a downloaded chapter from the exact source; got %+v, %v", got, err)
		}
	}
	_, err = resolveWorkRead(t.Context(), f, 7, 13, 52, noLocalPage)
	if !errors.Is(err, backend.ErrNotFound) {
		t.Fatalf("A stale view should not open an unlinked source; got %v", err)
	}
}

func TestWorkDetailCapabilityAndStaleResult(t *testing.T) {
	for _, tc := range []struct {
		name     string
		works    bool
		activity bool
	}{
		{"旧 Shiki", false, false},
		{"仅分组", true, false},
		{"分组与活动", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &workDetailFake{
				group:     backend.Work{ID: 44, PrimaryMangaID: 7, MangaIDs: []int{7}},
				supported: tc.works, activity: tc.activity,
			}
			queue := make(chan func(), 1)
			d := &detail{m: &manga{id: 7}}
			a := &app{detail: d, sessionCtx: t.Context(), conn: f, post: func(apply func()) { queue <- apply }}
			a.initWorkDetail(d)
			defer d.cancelWorkDetail()
			nextWorkResult(t, queue)()
			if d.work.supported != tc.works || d.work.activitySupported != tc.activity || (f.lookups.Load() > 0) != tc.works {
				t.Fatalf("Unexpected capabilities or requests: grouping=%v activity=%v queries=%d", d.work.supported, d.work.activitySupported, f.lookups.Load())
			}
			a.refreshWorkDetail(d)
			apply := nextWorkResult(t, queue)
			a.detail = &detail{m: &manga{id: 15}}
			d.work.work = backend.Work{}
			apply()
			if d.work.work.ID != 0 || a.detail.work != nil {
				t.Fatal("Old detail results were applied after switching sources")
			}
			a.detail = d
			a.refreshWorkDetail(d)
			apply = nextWorkResult(t, queue)
			a.gen++
			apply()
			if d.work.work.ID != 0 {
				t.Fatal("The old account's group was applied after switching accounts")
			}
		})
	}
}

type workDeleteRecorder struct {
	backend.Conn
	backend.Works
	deleted chan [2]int64
}

func (r workDeleteRecorder) DeleteWork(_ context.Context, id, revision int64) error {
	r.deleted <- [2]int64{id, revision}
	return nil
}

func TestWorkDetailDissolveDuringRefresh(t *testing.T) {
	recorder := workDeleteRecorder{deleted: make(chan [2]int64, 1)}
	d := &detail{m: &manga{id: 7}, work: &workDetail{
		ctx: t.Context(), supported: true, checked: true, loading: true,
		open: true, mode: workSheetDissolve, work: backend.Work{ID: 44, Revision: 3},
	}}
	a := &app{detail: d, section: sectionLib, conn: recorder, post: func(func()) {}}
	a.dissolveWork(d)
	select {
	case got := <-recorder.deleted:
		if want := [2]int64{44, 3}; got != want {
			t.Fatalf("Disband request %v, want %v", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("Background refresh blocked the disband confirmation")
	}
}

func nextWorkResult(t *testing.T, results <-chan func()) func() {
	t.Helper()
	select {
	case fn := <-results:
		return fn
	case <-time.After(5 * time.Second):
		t.Fatal("No background load result arrived")
		return nil
	}
}

type workLinkRecorder struct {
	backend.Works
	groups map[int]backend.Work
	id     int64
	edit   backend.WorkEdit
	wrote  bool
}

func (r *workLinkRecorder) WorkForManga(_ context.Context, id int) (backend.Work, error) {
	if w, ok := r.groups[id]; ok {
		return w, nil
	}
	return backend.Work{}, backend.ErrNotFound
}

func (r *workLinkRecorder) CreateWork(_ context.Context, edit backend.WorkEdit) (backend.Work, error) {
	r.edit, r.wrote = edit, true
	return backend.Work{}, nil
}

func (r *workLinkRecorder) ReplaceWork(_ context.Context, id int64, edit backend.WorkEdit) (backend.Work, error) {
	r.id, r.edit, r.wrote = id, edit, true
	return backend.Work{}, nil
}

func TestWorkDetailLinkFromBrowsedSource(t *testing.T) {
	const browsed, favorite, otherMember = 21, 22, 23
	group := backend.Work{ID: 71, Revision: 3, PrimaryMangaID: otherMember, MangaIDs: []int{favorite, otherMember}}
	t.Run("初次关联保留收藏来源为首选", func(t *testing.T) {
		f := &workLinkRecorder{}
		err := linkWorkMembers(t.Context(), f, browsed, favorite, favorite)
		if err != nil || !f.wrote || f.id != 0 || f.edit.PrimaryMangaID != favorite ||
			!slices.Equal(f.edit.MangaIDs, []int{favorite, browsed}) {
			t.Fatalf("Create group returned %+v, %v", f, err)
		}
	})
	t.Run("追加到收藏来源的分组", func(t *testing.T) {
		f := &workLinkRecorder{groups: map[int]backend.Work{favorite: group}}
		err := linkWorkMembers(t.Context(), f, browsed, favorite, favorite)
		if err != nil || !f.wrote || f.id != group.ID || f.edit.Revision != group.Revision ||
			f.edit.PrimaryMangaID != group.PrimaryMangaID || !slices.Equal(f.edit.MangaIDs, []int{favorite, otherMember, browsed}) {
			t.Fatalf("Add members returned %+v, %v", f, err)
		}
	})
	t.Run("拒绝合并两个已有分组", func(t *testing.T) {
		f := &workLinkRecorder{groups: map[int]backend.Work{favorite: group, browsed: {ID: 72, Revision: 1, PrimaryMangaID: browsed, MangaIDs: []int{browsed}}}}
		err := linkWorkMembers(t.Context(), f, browsed, favorite, favorite)
		var reason catalogError
		if !errors.As(err, &reason) || reason(zh) != zh.WorkDifferentGroups() || f.wrote {
			t.Fatalf("Both groups should reject writes; got %+v, %v", f, err)
		}
	})
}

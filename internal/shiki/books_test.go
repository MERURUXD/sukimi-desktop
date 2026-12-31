package shiki_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

const day = int64(86400_000)

// Fixture library: 「星海」 is in 「追更」 and has a recorded chapter 1 read. 「雾港」 is uncategorized,
// with chapter 1 marked read but no read timestamp. Chapters arrive newest first in Mihon order.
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
		t.Fatalf("Library did not contain %s: %+v", title, lib.Manga)
	}
	return lib.Manga[i]
}

func categoryByName(t *testing.T, lib backend.Library, name string) backend.Category {
	t.Helper()
	for _, c := range lib.Categories {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("Missing category %q in %+v", name, lib.Categories)
	return backend.Category{}
}

func TestLibraryHasDefaultCategoryAndSummaries(t *testing.T) {
	_, se := seeded(t)
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Categories) != 5 || !lib.Categories[0].Default || lib.Categories[0].ID != 0 || lib.Categories[4].Name != "追更" {
		t.Fatalf("categories = %+v", lib.Categories)
	}
	star, fog := byTitle(t, lib, "星海"), byTitle(t, lib, "雾港")
	if len(star.Categories) != 1 || star.Categories[0].ID != categoryByName(t, lib, "追更").ID || len(fog.Categories) != 0 {
		t.Fatalf("Categories: Xinghai %+v, Wugang %+v", star.Categories, fog.Categories)
	}
	if star.SourceName != "虚构图源" || star.Author != "甲" || !star.InLibrary || star.Chapters != 3 || star.Unread != 2 || star.AddedAt == 0 {
		t.Fatalf("Xinghai = %+v", star)
	}
	if star.LastRead == nil || star.LastRead.Name != "第 1 话" || star.LastRead.ReadAt != 1_760_000_000 || !star.EverRead {
		t.Fatalf("Xinghai recent reading = %+v", star.LastRead)
	}
	if fog.LastRead != nil || !fog.EverRead {
		t.Fatalf("A chapter with only the read flag set should count as read: %+v", fog)
	}
	if star.LatestUploadedAt != (1_700_000_000_000+3*day)/1000 {
		t.Fatalf("Latest release = %d", star.LatestUploadedAt)
	}
}

// The UI needs oldest-first order starting at 1, as in Suwayomi. Reversing it would break Next Chapter and Mark Earlier Read.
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
			t.Errorf("%s has Order = %d, Number = %v", ch.Name, ch.Order, ch.Number)
		}
	}
	if !slices.Equal(names, []string{"第 1 话", "第 2 话", "第 3 话"}) {
		t.Fatalf("Chapters = %v", names)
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
		t.Fatalf("Unfinished: %+v, %v", u, err)
	}
	if u, err = se.SaveProgress(ctx, backend.Progress{Chapter: second, Page: 9, Read: true, At: 1_770_000_100}); err != nil || u.Count != 1 {
		t.Fatalf("Finished: %+v, %v", u, err)
	}
	if us, err := se.MarkChapters(ctx, []int{second, third}, true); err != nil || !slices.Equal(us, []backend.Unread{{Manga: star.ID, Count: 0}}) {
		t.Fatalf("Marked read: %+v, %v", us, err)
	}
	if us, err := se.MarkChapters(ctx, []int{second}, false); err != nil || us[0].Count != 1 {
		t.Fatalf("Marked unread: %+v, %v", us, err)
	}
	d, _ = se.MangaDetail(ctx, star.ID, false)
	ch := d.Chapters[1]
	if ch.Read || ch.LastPage != 0 || ch.LastReadAt != 1_770_000_100 || d.LastReadChapter != second {
		t.Fatalf("After marking unread: %+v, last read %d", ch, d.LastReadChapter)
	}
}

// A whole-library read marking can exceed api.MaxBatch and must be split into requests.
// Use a title's last unread count if the title spans batches.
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
		t.Fatalf("Chapter counts: %d and %d", len(longIDs), len(shortIDs))
	}
	// Both titles appear in both batches.
	ids := slices.Concat(longIDs[:api.MaxBatch-1], shortIDs, longIDs[api.MaxBatch-1:])
	got, err := se.MarkChapters(ctx, ids, true)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(got, func(a, b backend.Unread) int { return a.Manga - b.Manga })
	want := []backend.Unread{{Manga: long, Count: 0}, {Manga: short, Count: 0}}
	slices.SortFunc(want, func(a, b backend.Unread) int { return a.Manga - b.Manga })
	if !slices.Equal(got, want) {
		t.Fatalf("Unread: %+v", got)
	}
	lib, _ = se.Library(ctx)
	if m := byTitle(t, lib, "长卷"); m.Unread != 0 {
		t.Fatalf("Long volume still has %d unread chapters", m.Unread)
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
		t.Fatalf("Bookmarks = %+v", got)
	}
	if err := se.SetPageBookmarks(ctx, ch, nil); err != nil {
		t.Fatal(err)
	}
	d, _ = se.MangaDetail(ctx, d.ID, false)
	if got := d.Chapters[0].PageBookmarks; len(got) != 0 {
		t.Fatalf("Page bookmarks after clearing = %v", got)
	}
}

func TestLibraryMembership(t *testing.T) {
	_, se := seeded(t)
	lib, _ := se.Library(ctx)
	star, fog, follow := byTitle(t, lib, "星海"), byTitle(t, lib, "雾港"), categoryByName(t, lib, "追更").ID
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
		t.Fatalf("Category change response: %+v", got)
	}
	for _, mc := range got {
		if len(mc.Categories) != 1 || mc.Categories[0].ID != want[0].ID || mc.Categories[0].Meta["sukimi.shelf"] != "1" {
			t.Fatalf("Categories for %d = %+v", mc.Manga, mc.Categories)
		}
	}
	if err := se.RemoveFromLibrary(ctx, []int{fog.ID}); err != nil {
		t.Fatal(err)
	}
	m, err := se.AddToLibrary(ctx, fog.ID)
	if err != nil || !m.InLibrary || m.SourceName != "虚构图源" || m.Title != "雾港" {
		t.Fatalf("Adding to the library again: %+v, %v", m, err)
	}
	// Removing an entry from the library keeps its reading history.
	if m.Unread != 2 {
		t.Fatalf("Unread count after adding again = %d", m.Unread)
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
	if !slices.Equal(names(), []string{"", "特别关心", "稍后再看", "弃置", "追更", "本季", "搁置"}) {
		t.Fatalf("Categories = %v", names())
	}
	if def := cats[0]; !def.Default || def.Count != 1 || def.IncludeInUpdate != backend.InclusionExclude {
		t.Fatalf("Default category = %+v", def)
	}
	if cats[4].Count != 1 || cats[6].IncludeInUpdate != backend.InclusionExclude || cats[5].IncludeInUpdate != backend.InclusionUnset {
		t.Fatalf("Category details = %+v", cats)
	}
	// Move 「本季」 into the slot occupied by 「追更」.
	if err := se.MoveCategory(ctx, id, cats[4].Order); err != nil {
		t.Fatal(err)
	}
	if cats, err = se.Categories(ctx); err != nil || !slices.Equal(names(), []string{"", "特别关心", "稍后再看", "弃置", "本季", "追更", "搁置"}) {
		t.Fatalf("After moving: %v, %v", names(), err)
	}
	if err := se.DeleteCategory(ctx, shelf); err != nil {
		t.Fatal(err)
	}
	for _, f := range []func() error{
		func() error { return se.DeleteCategory(ctx, 0) },
		func() error { return se.RenameCategory(ctx, 0, "x") },
		func() error { return se.MoveCategory(ctx, 0, 0) },
		func() error { return se.SetCategoryMeta(ctx, 0, "example", "1") },
	} {
		if err := f(); !errors.Is(err, backend.ErrDefaultCategory) {
			t.Fatalf("Changing the default category returned %v; want ErrDefaultCategory", err)
		}
	}
}

// Metadata is account-scoped. Its key needs no account suffix and other users cannot read it.
func TestMetaIsPerUser(t *testing.T) {
	s, se := seeded(t)
	lib, _ := se.Library(ctx)
	star, fog := byTitle(t, lib, "星海").ID, byTitle(t, lib, "雾港").ID
	if err := se.SetGlobalMeta(ctx, []backend.MetaEntry{{Key: "sukimi.later.1", Value: "100"}, {Key: "sukimi.later.2", Value: "200"}, {Key: "other", Value: "x"}}); err != nil {
		t.Fatal(err)
	}
	if m, err := se.GlobalMeta(ctx, "sukimi.later."); err != nil || len(m) != 2 || m["sukimi.later.2"] != "200" {
		t.Fatalf("Read by prefix: %v, %v", m, err)
	}
	if m, err := se.GlobalMetaKeys(ctx, []string{"other", "missing"}); err != nil || len(m) != 1 || m["other"] != "x" {
		t.Fatalf("Read by key: %v, %v", m, err)
	}
	if err := se.DeleteGlobalMeta(ctx, []string{"sukimi.later.1", "missing"}); err != nil {
		t.Fatal(err)
	}
	if m, _ := se.GlobalMeta(ctx, "sukimi.later."); len(m) != 1 {
		t.Fatalf("After deleting: %v", m)
	}

	for _, id := range []int{star, fog} {
		if err := se.SetMangaMeta(ctx, id, []backend.MetaEntry{{Key: "sukimi.reader.dir", Value: "rtl"}, {Key: "keep", Value: "1"}}); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := se.MangasWithMeta(ctx, "sukimi.reader."); err != nil || len(ids) != 2 {
		t.Fatalf("Titles with remembered reading settings: %v, %v", ids, err)
	}
	if err := se.DeleteMangaMeta(ctx, []int{star}, "sukimi.reader."); err != nil {
		t.Fatal(err)
	}
	if m, _ := se.MangaMeta(ctx, star); len(m) != 1 || m["keep"] != "1" {
		t.Fatalf("Xinghai metadata: %v", m)
	}
	if m, _ := se.MangaMeta(ctx, fog); m["sukimi.reader.dir"] != "rtl" {
		t.Fatalf("Wugang metadata: %v", m)
	}

	s.AddUser("reader", "reader-pass")
	other := sk.NewSession(s.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := other.Login(ctx, "reader", "reader-pass"); err != nil {
		t.Fatal(err)
	}
	if m, err := other.GlobalMeta(ctx, ""); err != nil || len(m) != 0 {
		t.Fatalf("Read as another user: %v, %v", m, err)
	}
	if m, err := other.MangaMeta(ctx, fog); err != nil || len(m) != 0 {
		t.Fatalf("Work metadata read as another user: %v, %v", m, err)
	}
}

// Use a recorded page response because a live Shiki server needs a plugin here. Sort by Index and reject missing pages as incomplete.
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
		t.Fatalf("Missing pages: %v", err)
	}
}

// A temporary source-list failure does not fail the library load; reuse the last known source names.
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
		t.Fatalf("A source list failure caused the whole library request to fail: %v", err)
	}
	if got := byTitle(t, lib, "星海").SourceName; got != name {
		t.Errorf("Source name did not retain the previous value: got %q, want %q", got, name)
	}
}

// When /api/v1/sources fails with 401 after the source-name cache is primed,
// sourceNamesOn must propagate ErrNoToken and cancel sibling requests instead of returning stale cached names.
func TestSourceNamesPropagatesUnauthorizedAndCancelsSiblings(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), library())

	var (
		unauthSources   atomic.Bool
		siblingCanceled atomic.Bool
		libArrived      = make(chan struct{})
		closeArrived    sync.Once
		handlerWG       sync.WaitGroup
	)
	h := s.Shiki.Handler()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unauthSources.Load() {
			switch r.URL.Path {
			case "/api/v1/sources":
				select {
				case <-libArrived:
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnauthorized, Message: "session expired"})
				return
			case "/api/v1/auth/refresh":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnauthorized, Message: "session expired"})
				return
			case "/api/v1/library":
				handlerWG.Add(1)
				defer handlerWG.Done()
				closeArrived.Do(func() { close(libArrived) })
				select {
				case <-r.Context().Done():
					siblingCanceled.Store(true)
					return
				case <-time.After(3 * time.Second):
				}
			}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)

	signaled := make(chan struct{}, 4)
	se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, func() { signaled <- struct{}{} })
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}

	// Prime the source-name cache.
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := byTitle(t, lib, "星海").SourceName; got != "虚构图源" {
		t.Fatalf("primed SourceName = %q, want %q", got, "虚构图源")
	}

	// Trigger 401 on /api/v1/sources (and /api/v1/auth/refresh) while /api/v1/library is in flight.
	unauthSources.Store(true)
	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err = se.Library(reqCtx)
	handlerWG.Wait()
	if !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("Library after 401 on /api/v1/sources = %v, want ErrNoToken", err)
	}
	if !siblingCanceled.Load() {
		t.Fatal("401 from sourceNamesOn did not cancel sibling /api/v1/library request")
	}
	select {
	case <-signaled:
	case <-time.After(2 * time.Second):
		t.Fatal("onSignedOut was not notified on 401 from /api/v1/sources")
	}
}

// Once a session epoch is marked lost by a 401 on another request, a subsequent
// sourceNamesOn call (even if /api/v1/sources returns 503 or 200) must return ErrNoToken
// and must not retain or repopulate cached source names.
func TestSourceNamesRejectsLostSession(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), library())

	var mode atomic.Int32 // 0: normal, 1: /me 401, 2: /sources 503
	h := s.Shiki.Handler()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 1:
			if r.URL.Path == "/api/v1/me" || r.URL.Path == "/api/v1/auth/refresh" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnauthorized, Message: "session expired"})
				return
			}
		case 2:
			if r.URL.Path == "/api/v1/sources" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnavailable, Message: "directory unavailable"})
				return
			}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)

	se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := se.Library(ctx); err != nil {
		t.Fatal(err)
	}

	// Mark the current epoch as lost via 401 on /api/v1/me.
	mode.Store(1)
	if _, err := se.Me(ctx); !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("Me after 401 = %v, want ErrNoToken", err)
	}

	// Subsequent Library call where /api/v1/sources returns 503 must still return ErrNoToken.
	mode.Store(2)
	if _, err := se.Library(ctx); !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("Library on lost session with 503 sources = %v, want ErrNoToken", err)
	}

	// Even when /api/v1/sources succeeds on a lost session, sourceNamesOn must reject with ErrNoToken.
	mode.Store(0)
	if _, err := se.Library(ctx); !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("Library on lost session with 200 sources = %v, want ErrNoToken", err)
	}
}

// Switching accounts via SignOut, ChangePassword, or direct Login must clear cached source names
// so a 503 on /api/v1/sources for the next account never leaks the previous account's source names.
func TestSourceNamesIsolatedAcrossAccountSwitches(t *testing.T) {
	backupFor := func(sourceName, title string) shikitest.Backup {
		return shikitest.Backup{
			Sources: []shikitest.Source{{Name: sourceName, SourceID: 4242}},
			Manga: []shikitest.Manga{{
				Source:   4242,
				URL:      "/m/" + title,
				Title:    title,
				Favorite: true,
			}},
		}
	}

	cases := []struct {
		name     string
		switchFn func(t *testing.T, se *sk.Session)
	}{
		{
			name: "SignOut",
			switchFn: func(t *testing.T, se *sk.Session) {
				if err := se.SignOut(); err != nil {
					t.Fatal(err)
				}
				if err := se.Login(ctx, "bob", "bob-pass"); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "ChangePassword",
			switchFn: func(t *testing.T, se *sk.Session) {
				if err := se.ChangePassword(ctx, "alice-pass", "alice-new-pass"); err != nil {
					t.Fatal(err)
				}
				if err := se.Login(ctx, "bob", "bob-pass"); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "DirectLogin",
			switchFn: func(t *testing.T, se *sk.Session) {
				if err := se.Login(ctx, "bob", "bob-pass"); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := shikitest.Start(t)
			s.AddUser("alice", "alice-pass")
			s.AddUser("bob", "bob-pass")
			s.Import(s.Login("alice", "alice-pass"), backupFor("账号A图源", "星海"))
			s.Import(s.Login("bob", "bob-pass"), backupFor("账号B图源", "雾港"))

			var failSources atomic.Bool
			h := s.Shiki.Handler()
			front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if failSources.Load() && r.URL.Path == "/api/v1/sources" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusServiceUnavailable)
					_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeUnavailable, Message: "directory unavailable"})
					return
				}
				h.ServeHTTP(w, r)
			}))
			t.Cleanup(front.Close)

			se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
			if err := se.Login(ctx, "alice", "alice-pass"); err != nil {
				t.Fatal(err)
			}

			// Prime cache as account A.
			libA, err := se.Library(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got := byTitle(t, libA, "星海").SourceName; got != "账号A图源" {
				t.Fatalf("account A SourceName = %q, want %q", got, "账号A图源")
			}

			// Switch to account B on the same Session, then fail /api/v1/sources with 503.
			tc.switchFn(t, se)
			failSources.Store(true)

			libB, err := se.Library(ctx)
			if err != nil {
				t.Fatalf("account B Library with 503 on sources failed: %v", err)
			}
			if got := byTitle(t, libB, "雾港").SourceName; got != "" {
				t.Fatalf("account B leaked previous account source name: got %q, want empty", got)
			}
		})
	}
}

func TestLibraryReadingPositionWithoutHistory(t *testing.T) {
	s := shikitest.Start(t)
	b := library()
	first := &b.Manga[1].Chapters[2]
	first.Read, first.LastPageRead = false, 5
	s.Import(s.Admin(), b)
	se := login(t, s, &backend.MemoryTokens{}, nil)
	lib, err := se.Library(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m := byTitle(t, lib, "雾港")
	if !m.EverRead || m.LastRead != nil || m.Unread != 3 {
		t.Fatalf("Position without reading time: %+v", m)
	}
}

func TestLibraryProgressOutsideFirstUnread(t *testing.T) {
	s := shikitest.Start(t)
	b := library()
	chs := b.Manga[1].Chapters
	chs[2].Read, chs[1].LastPageRead = false, 5
	s.Import(s.Admin(), b)
	se := login(t, s, &backend.MemoryTokens{}, nil)
	lib, err := se.Library(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if m := byTitle(t, lib, "雾港"); !m.EverRead || m.LastRead != nil || m.Unread != 3 {
		t.Fatalf("Progress on a later chapter without a reading date: %+v", m)
	}
}

package shiki_test

import (
	"context"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// 「星海」 has read chapters 1 and 2, with chapter 2 read later. Chapter 3 is unread.
func readTwice() shikitest.Backup {
	b := library()
	star := &b.Manga[0]
	for i := range star.Chapters {
		star.Chapters[i].Read = star.Chapters[i].ChapterNumber <= 2
	}
	star.History = []shikitest.History{{URL: "/m/star/1", LastRead: 1_760_000_000_000}, {URL: "/m/star/2", LastRead: 1_760_000_500_000}}
	return b
}

func seededWith(t *testing.T, b shikitest.Backup) *sk.Session {
	t.Helper()
	s := shikitest.Start(t)
	s.Import(s.Admin(), b)
	return login(t, s, &backend.MemoryTokens{}, nil)
}

func names(reads []backend.Read) (out []string) {
	for _, r := range reads {
		out = append(out, r.Manga.Title+" "+r.Chapter.Name)
	}
	return out
}

func TestHistoryPagesNewestFirstAndStopsAtSince(t *testing.T) {
	se := seededWith(t, readTwice())
	p, err := se.History(ctx, backend.ReadsQuery{Limit: 1})
	if err != nil || !slices.Equal(names(p.Items), []string{"星海 第 2 话"}) || p.Next == "" || p.Total != -1 {
		t.Fatalf("Unexpected first page: %v next=%q total=%d, %v", names(p.Items), p.Next, p.Total, err)
	}
	if r := p.Items[0]; r.Chapter.LastReadAt != 1_760_000_500 || !r.Chapter.Read || r.Manga.Title != "星海" {
		t.Fatalf("Tracking record: %+v", r)
	}
	if p, err = se.History(ctx, backend.ReadsQuery{Cursor: p.Next, Limit: 1}); err != nil || !slices.Equal(names(p.Items), []string{"星海 第 1 话"}) {
		t.Fatalf("Unexpected second page: %v, %v", names(p.Items), err)
	}
	p, err = se.History(ctx, backend.ReadsQuery{Limit: 10, Since: 1_760_000_100})
	if err != nil || !slices.Equal(names(p.Items), []string{"星海 第 2 话"}) || p.Next != "" {
		t.Fatalf("Unexpected history after since: %v next=%q, %v", names(p.Items), p.Next, err)
	}
}

// Shiki removes the history entry without changing the read flag.
func TestHideHistoryKeepsReadState(t *testing.T) {
	se := seededWith(t, readTwice())
	p, _ := se.History(ctx, backend.ReadsQuery{Limit: 10})
	second := p.Items[0].Chapter.ID
	if err := se.HideHistory(ctx, []int{second}, p.Items[0].Chapter.LastReadAt); err != nil {
		t.Fatal(err)
	}
	if p, _ = se.History(ctx, backend.ReadsQuery{Limit: 10}); !slices.Equal(names(p.Items), []string{"星海 第 1 话"}) {
		t.Fatalf("Unexpected history after hiding: %v", names(p.Items))
	}
	d, _ := se.MangaDetail(ctx, p.Items[0].Manga.ID, false)
	if !d.Chapters[1].Read {
		t.Fatal("Hiding history cleared read status as well")
	}
	if err := se.HideHistory(ctx, nil, 0); err != nil {
		t.Fatalf("Hiding nothing failed: %v", err)
	}
}

func TestRecentReadsCarryFirstUnread(t *testing.T) {
	se := seededWith(t, readTwice())
	reads, err := se.RecentReads(ctx)
	if err != nil || len(reads) != 2 {
		t.Fatalf("Unexpected recent reads: %v, %v", names(reads), err)
	}
	r := reads[0]
	if r.Chapter.Name != "第 2 话" || r.Manga.Title != "星海" || r.Manga.Unread != 1 || !r.Manga.InLibrary || r.Manga.SourceName != "虚构图源" {
		t.Fatalf("Unexpected most recent entry: %+v", r)
	}
	if r.FirstUnread == nil || r.FirstUnread.Name != "第 3 话" || r.FirstUnread.Number != 3 {
		t.Fatalf("Unexpected first unread chapter: %+v", r.FirstUnread)
	}
}

func TestUpdatesAndSummaries(t *testing.T) {
	se := seededWith(t, library())
	// Imported chapters belong to the entry's initial fetch and are not updates.
	if p, err := se.Updates(ctx, backend.UpdatesQuery{Limit: 1000}); err != nil || len(p.Items) != 0 || p.Total != -1 {
		t.Fatalf("Unexpected updates: %+v, %v", p, err)
	}
	lib, _ := se.Library(ctx)
	fog := byTitle(t, lib, "雾港")
	got, err := se.MangaSummaries(ctx, []int{fog.ID, 999999})
	if err != nil || len(got) != 1 || got[0].Title != "雾港" || got[0].SourceName != "虚构图源" || !got[0].InLibrary {
		t.Fatalf("Unexpected summary: %+v, %v", got, err)
	}
	if got, err := se.MangaSummaries(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("Unexpected empty summary: %+v, %v", got, err)
	}
}

// After subscribing, observe the update check start and finish on the event stream; completion adds the last-check time.
func TestWatchFollowsLibraryUpdate(t *testing.T) {
	se := seededWith(t, library())
	var mu sync.Mutex
	var lives []bool
	var jobs []backend.UpdateJob
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		se.Watch(watch, backend.Watcher{Live: func(up bool) { mu.Lock(); lives = append(lives, up); mu.Unlock() },
			Job: func(j backend.UpdateJob) { mu.Lock(); jobs = append(jobs, j); mu.Unlock() }})
	}()
	t.Cleanup(func() { stop(); <-done })
	waitFor(t, "live updates connected", func() bool { mu.Lock(); defer mu.Unlock(); return len(jobs) > 0 && len(lives) > 0 && lives[0] })
	if _, err := se.UpdateLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "check starts and finishes", func() bool {
		mu.Lock()
		defer mu.Unlock()
		started := slices.IndexFunc(jobs, func(j backend.UpdateJob) bool { return j.Running })
		return started >= 0 && !jobs[len(jobs)-1].Running
	})
	if at, err := se.LastUpdate(ctx); err != nil || at == 0 {
		t.Fatalf("Unexpected last check time: %d, %v", at, err)
	}
	if j, err := se.UpdateStatus(ctx); err != nil || j.Running {
		t.Fatalf("Unexpected status: %+v, %v", j, err)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Report a broken stream, reconnect automatically, and flag that changes during the gap may have been missed.
func TestWatchReconnects(t *testing.T) {
	s := shikitest.Start(t)
	front := httptest.NewServer(s.Shiki.Handler())
	t.Cleanup(front.Close)
	se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var lives []bool
	var all int
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		se.Watch(watch, backend.Watcher{Live: func(up bool) { mu.Lock(); lives = append(lives, up); mu.Unlock() }, Job: func(backend.UpdateJob) {},
			Changed: func(c backend.Change) {
				if c.AllManga {
					mu.Lock()
					all++
					mu.Unlock()
				}
			}})
	}()
	t.Cleanup(func() { stop(); <-done })
	waitFor(t, "live updates connected", func() bool { mu.Lock(); defer mu.Unlock(); return len(lives) == 1 })
	front.CloseClientConnections()
	waitFor(t, "disconnect and reconnect", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Equal(lives, []bool{true, false, true}) && all == 1
	})
}

// Library, read, and mark changes on another device arrive here with their change categories and title IDs.
func TestWatchReportsChangesFromOtherDevice(t *testing.T) {
	s, se := seeded(t)
	other := login(t, s, &backend.MemoryTokens{}, nil)
	var mu sync.Mutex
	var got []backend.Change
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	live := make(chan bool, 4)
	go func() {
		defer close(done)
		se.Watch(watch, backend.Watcher{Live: func(up bool) { live <- up }, Job: func(backend.UpdateJob) {},
			Changed: func(c backend.Change) { mu.Lock(); got = append(got, c); mu.Unlock() }})
	}()
	t.Cleanup(func() { stop(); <-done })
	if !<-live {
		t.Fatal("The event stream did not connect")
	}
	seen := func(what string, ok func(backend.Change) bool) {
		t.Helper()
		waitFor(t, what, func() bool { mu.Lock(); defer mu.Unlock(); return slices.ContainsFunc(got, ok) })
	}
	lib, _ := other.Library(ctx)
	star := byTitle(t, lib, "星海")
	d, err := other.MangaDetail(ctx, star.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.MarkChapters(ctx, []int{d.Chapters[0].ID}, true); err != nil {
		t.Fatal(err)
	}
	seen("已读变更", func(c backend.Change) bool { return slices.Contains(c.Manga, star.ID) })
	if err := other.SetGlobalMeta(ctx, []backend.MetaEntry{{Key: "sukimi.test.x", Value: "1"}}); err != nil {
		t.Fatal(err)
	}
	seen("标记变更", func(c backend.Change) bool { return c.Meta })
	if err := other.RemoveFromLibrary(ctx, []int{star.ID}); err != nil {
		t.Fatal(err)
	}
	seen("书库变更", func(c backend.Change) bool { return c.Library })
	mu.Lock()
	all := slices.ContainsFunc(got, func(c backend.Change) bool { return c.AllManga })
	mu.Unlock()
	if all {
		t.Error("The first connection should not report all data as changed")
	}
}

// Administrative changes to plugins or source settings emit a sources event for all users and should invalidate source data.
// Include changes missed during reconnection in the full invalidation.
func TestSourcesEventIsAChange(t *testing.T) {
	ch, ok := sk.ChangeOf(api.Event{Type: api.EventSources, Changed: &api.Changed{}})
	if !ok || !ch.Sources || ch.IsZero() {
		t.Fatalf("Unexpected change reported for the sources event: %+v, %v", ch, ok)
	}
	if !backend.ChangedAll.Sources {
		t.Fatal("The all-changed event after reconnect did not include sources")
	}
}

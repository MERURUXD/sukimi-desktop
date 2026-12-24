package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// workShelf connects to Shiki with book imported. Before sign-in, group sources by their book indices in groups, with the first source in each group preferred.
// The first Library load already returns work cards. requests records each server request.
type workShelf struct {
	*harness
	s        *shikitest.Server
	ids      []int
	paint    func() // Puts the fictional covers back after a reload.
	repaint  func() // The same, with a frame to show them.
	mu       sync.Mutex
	requests []string
}

// withHistory records reading book entry k through chapter at (the same index as the chapter address in unifiedBook), at time ms.
func withHistory(b shikitest.Backup, k, at int, ms int64) shikitest.Backup {
	b.Manga[k].History = append(b.Manga[k].History, shikitest.History{URL: fmt.Sprintf("/u%d/%d", k, at), LastRead: ms})
	return b
}

func newWorkShelf(t *testing.T, book shikitest.Backup, groups ...[]int) *workShelf {
	t.Helper()
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, book)
	lib, err := admin.Library(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	w := &workShelf{harness: h, s: s}
	for _, m := range book.Manga {
		for _, e := range lib.Entries {
			if e.Manga.Title == m.Title {
				w.ids = append(w.ids, int(e.Manga.ID))
			}
		}
	}
	if len(w.ids) != len(book.Manga) {
		t.Fatalf("unexpected library entry: %+v", lib.Entries)
	}
	for _, group := range groups {
		var members []int64
		for _, k := range group {
			members = append(members, int64(w.ids[k]))
		}
		if _, err := admin.CreateWork(t.Context(), api.SaveWork{PrimaryMangaID: members[0], MangaIDs: members}); err != nil {
			t.Fatal(err)
		}
	}
	inner := s.Shiki.Handler()
	// Reading the library before the push stream first connects makes the app reload everything once more
	// (see TestChangesBeforeFirstPushConnectionAreCaughtUp). On a slow machine that reload lands in the middle of a test,
	// so hold library reads until the app reports the stream as connected.
	subscribed := make(chan struct{})
	release := sync.OnceFunc(func() { close(subscribed) })
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/library" {
			select {
			case <-subscribed:
			case <-r.Context().Done():
			}
		}
		w.mu.Lock()
		w.requests = append(w.requests, r.Method+" "+r.URL.Path)
		w.mu.Unlock()
		inner.ServeHTTP(rw, r)
	})))
	t.Cleanup(func() {
		release()
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.submitShikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("push stream connected", func() bool { return h.a.live })
	release()
	h.until("library work card", func() bool { return h.tt.HasText(book.Manga[groups[0][0]].Title) && !h.a.busy })
	h.settle()
	return w
}

// shelfStatus returns the accessible status description (also the tooltip) for the Library row named name, such as 3 chapters unread. If the row is absent, ok is false.
func (w *workShelf) shelfStatus(name string) (desc string, ok bool) {
	for _, n := range w.tt.AccessAll() {
		if n.Name == name && n.Description != "" {
			return n.Description, true
		}
	}
	_, ok = w.tt.AccessNamed(name)
	return "", ok
}

// sourceMarks counts the source-count badges in Library.
func (w *workShelf) sourceMarks() (n int) {
	for _, a := range w.tt.AccessAll() {
		for k := 2; k < 10; k++ {
			if a.Name == zh.LibraryWorkSources(k) {
				n++
			}
		}
	}
	return n
}

// 「潮汐之间」 has three sources: 「竹林书屋」 has chapters 1–10, read through 9; 「青空漫画」 has 1–12, read through 8 more recently; 「纸上书店」 has three volumes.
// 「群星之歌」 is a single-source work.
func tidesBook() shikitest.Backup {
	b := unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话", 1, 10), read: numbered("第%d话", 1, 9)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%d話", 1, 12), read: numbered("第%d話", 1, 8)},
		unifiedSource{source: "纸上书店", title: "潮汐之间 单行本", chapters: numbered("第%d卷", 1, 3)},
		unifiedSource{source: "星火书社", title: "群星之歌", chapters: numbered("第%d话", 1, 6), read: numbered("第%d话", 1, 1)},
	)
	b = withHistory(b, 0, 8, 1_780_000_000_000)
	b = withHistory(b, 1, 7, 1_780_100_000_000)
	return withHistory(b, 3, 0, 1_779_000_000_000)
}

// Multi-source cards show a source count at the bottom right. Single-source cards are unchanged. The unread count first uses the most recently read source (「青空漫画」, 8 of 12 read).
// The tooltip names that source. Once details computes the unified view, the card uses the merged count: 1–9 are read on some source, 10–12 remain, and volumes use incompatible numbering and are excluded.
// The tooltip then shows how many sources were merged. A single-source card has no tooltip explanation.
func TestLibraryWorkCardMarkAndUnread(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	if n := w.sourceMarks(); n != 1 {
		t.Fatalf("Found %d source count badges; expected one on the work card only; accessibility tree %+v", n, w.tt.AccessAll())
	}
	if _, ok := w.tt.AccessNamed(zh.LibraryWorkSources(3)); !ok {
		t.Fatalf("Work card is missing %s", zh.LibraryWorkSources(3))
	}
	if _, ok := w.tt.AccessNamed("3"); ok {
		t.Error("Screen reader announced the number in the source badge separately")
	}
	if desc, ok := w.shelfStatus(zh.LibraryUnreadChapters(4)); desc != zh.LibraryUnreadFromSource("青空漫画") {
		t.Fatalf("Work card unread description (row present: %v) is %q, want %q", ok, desc, zh.LibraryUnreadFromSource("青空漫画"))
	}
	if desc, ok := w.shelfStatus(zh.LibraryUnreadChapters(5)); !ok || desc != "" {
		t.Fatalf("Single-source card unread row (present: %v) has an extra description %q", ok, desc)
	}

	w.click("潮汐之间")
	w.until("chapters from all sources loaded in details", func() bool {
		d := w.a.detail
		if d == nil || d.loading || d.work == nil || !d.work.multi() {
			return false
		}
		missing, _ := d.membersMissing()
		return len(missing) == 0
	})
	w.settle()
	w.tt.Key(0, ui.KeyEscape)
	w.until("return to the library", func() bool { return w.a.detail == nil && w.tt.HasText(zh.LibraryUnreadChapters(3)) })
	if desc, _ := w.shelfStatus(zh.LibraryUnreadChapters(3)); desc != zh.LibraryUnreadUnified(3) {
		t.Fatalf("After computing the unified view, work card unread description is %q, want %q", desc, zh.LibraryUnreadUnified(3))
	}
}

// Library request count is independent of member count. Derive card counts from existing library data, without fetching member details. Both cases have only one card.
func TestLibraryWorkCardRequestsIndependentOfMembers(t *testing.T) {
	load := func(t *testing.T, members int) []string {
		var srcs []unifiedSource
		for k := range members {
			srcs = append(srcs, unifiedSource{source: fmt.Sprintf("图源%d", k+1), title: fmt.Sprintf("长夜行 %d", k+1), chapters: numbered("第%d话", 1, 5)})
		}
		group := make([]int, members)
		for k := range group {
			group[k] = k
		}
		w := newWorkShelf(t, unifiedBook(srcs...), group)
		if _, ok := w.tt.AccessNamed(zh.LibraryWorkSources(members)); !ok {
			t.Fatalf("Work card is missing %s", zh.LibraryWorkSources(members))
		}
		// Entering the main UI also starts background requests for sidebar badges, including updates and their sources.
		// Wait for the tasks queued by later before measuring so unrelated requests cannot inflate the count.
		idle := func() bool {
			if w.a.busy || w.a.marks.asking || w.a.inflight.Load() > 0 {
				return false
			}
			for _, l := range w.a.marks.loads {
				if l.busy {
					return false
				}
			}
			return true
		}
		w.until("post-login loading complete", idle)
		w.settle()
		w.mu.Lock()
		w.requests = nil
		w.mu.Unlock()
		act(w.a.loadLibrary)()
		w.until("library reloaded", idle)
		w.settle()
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.requests
	}
	var two, four []string
	t.Run("2 members", func(t *testing.T) { two = load(t, 2) })
	t.Run("4 members", func(t *testing.T) { four = load(t, 4) })
	if len(two) == 0 || len(two) != len(four) {
		t.Fatalf("Loading the library with two members made %d requests, versus %d with four members:\n%q\n%q", len(two), len(four), two, four)
	}
	for _, r := range four {
		if strings.Contains(r, "/manga/") {
			t.Errorf("Loading the library fetched data for an individual work: %s", r)
		}
	}
}

// Compute merged counts only from the current server chapter results. With a snapshot member (fresh is false) or a refresh in flight, keep using a single source's count.
func TestLibraryWorkTallyNeedsFreshMembers(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	w.click("潮汐之间")
	w.until("chapters from all sources loaded in details", func() bool {
		d := w.a.detail
		if d == nil || d.loading || d.work == nil || !d.work.multi() {
			return false
		}
		missing, _ := d.membersMissing()
		return len(missing) == 0
	})
	w.settle()
	d := w.a.detail
	id := d.work.work.ID
	if _, ok := w.a.tallies[id]; !ok {
		t.Fatal("Merged count should be recorded once all members have been fetched")
	}
	act(func() {
		delete(w.a.tallies, id)
		d.member(d.work.work.MangaIDs[1]).fresh = false // This member currently displays a snapshot.
		touch()
	})()
	act(func() { w.a.chapterView(d) })()
	if _, ok := w.a.tallies[id]; ok {
		t.Fatal("Merged count was recorded while some members were still represented by snapshots")
	}
}

// When the server reports a member changed, invalidate the merged count on returning to Library. A non-favorited member may have been read elsewhere, with no library summary change.
// The work card falls back to a single source's count.
func TestLibraryWorkTallyDroppedOnMemberChange(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	w.click("潮汐之间")
	w.until("chapters from all sources loaded in details", func() bool {
		d := w.a.detail
		if d == nil || d.loading || d.work == nil || !d.work.multi() {
			return false
		}
		missing, _ := d.membersMissing()
		return len(missing) == 0
	})
	w.settle()
	work := w.a.detail.work.work
	w.tt.Key(0, ui.KeyEscape)
	w.until("return to the library", func() bool { return w.a.detail == nil })
	if _, ok := w.a.tallies[work.ID]; !ok {
		t.Fatal("Merged count should be recorded once all members have been fetched")
	}
	w.a.changes.Change = backend.Change{Manga: []int{work.MangaIDs[2]}}
	act(w.a.applyChanges)()
	if _, ok := w.a.tallies[work.ID]; ok {
		t.Fatal("Merged count should be invalidated after membership changes")
	}
}

// When the server reports a member changed with details open, do not record a merged count while that member's refresh is queued, in flight, or failed.
// Record the merged count again once fresh data arrives.
func TestLibraryWorkTallyWaitsForChangedMember(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	w.click("潮汐之间")
	w.until("chapters from all sources loaded in details", func() bool {
		d := w.a.detail
		if d == nil || d.loading || d.work == nil || !d.work.multi() {
			return false
		}
		missing, _ := d.membersMissing()
		return len(missing) == 0
	})
	w.settle()
	d := w.a.detail
	id, member := d.work.work.ID, d.member(d.work.work.MangaIDs[2])
	act(func() {
		w.a.changes.Change = backend.Change{Manga: []int{member.m.id}}
		w.a.applyChanges()
		touch()
		w.a.chapterView(d)
	})()
	if !member.stale {
		t.Fatal("Members reported changed by the server should be marked stale")
	}
	if _, ok := w.a.tallies[id]; ok {
		t.Fatal("Merged count was recorded before the changed member was fetched again")
	}
	w.until("merged count recorded after refetch", func() bool {
		act(func() { touch(); w.a.chapterView(d) })()
		_, ok := w.a.tallies[id]
		return !member.stale && ok
	})
}

// Even though a multi-source card and its details are separate objects for one entry, the cover still flies into details and back to its tile.
func TestLibraryWorkCardCoverFlies(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	w.motionOn()
	w.click("潮汐之间")
	if f := w.a.flight; f == nil || !f.toDetail {
		t.Fatal("Clicking the work card did not animate into details")
	}
	w.tt.Advance(time.Second)
	w.tt.Key(0, ui.KeyEscape)
	f := w.a.flight
	if f == nil || f.toDetail {
		t.Fatal("Returning to the library did not start the flight animation")
	}
	w.tt.Advance(16 * time.Millisecond)
	if f.to.W == 0 {
		t.Fatal("Return animation could not find the work card cover")
	}
}

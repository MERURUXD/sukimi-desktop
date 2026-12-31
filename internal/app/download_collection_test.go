package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

type inventoryConn struct {
	fakeDownloadPolicyConn
	pages chan []backend.CompletedDownload
	kept  []int
}

func (c *inventoryConn) CompletedDownloads(ctx context.Context) ([]backend.CompletedDownload, error) {
	select {
	case rows := <-c.pages:
		return rows, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *inventoryConn) EnqueueDownloads(_ context.Context, ids []int) error {
	c.kept = slices.Clone(ids)
	return nil
}

func TestDownloadInventoryDuringLibraryLoadAndContinuousCompletions(t *testing.T) {
	c := &inventoryConn{pages: make(chan []backend.CompletedDownload, 2)}
	e := newPolicyTestEnv(t, c)
	a := e.a
	a.mangas = []*manga{{id: 1}, {id: 2, downloaded: 1}}
	a.loadLibraryDownloads()
	q := a.downloads
	if q == nil || !q.collection.loading {
		t.Fatal("initial library did not request availability")
	}
	a.refreshDownloadCollection(q)
	a.refreshDownloadCollection(q)
	first := []backend.CompletedDownload{{Chapter: 11, Manga: 1, Missing: true}, {Chapter: 21, Manga: 2, Unavailable: true}}
	c.pages <- first
	e.waitUntil("readable file while the next scan is pending", func() bool {
		return q.collection.loading && q.collection.byChapter[11].Chapter == 11
	})
	// A later library summary omits the withdrawn file but still includes
	// the broken one. The complete inventory is the better source.
	a.mangas[0].downloaded, a.mangas[1].downloaded = 0, 1
	books := a.libraryShelfManga()
	if !books[0].hasDownloads() || books[1].hasDownloads() {
		t.Fatal("library flags differ from the readable collection")
	}
	c.pages <- append(slices.Clone(first), backend.CompletedDownload{Chapter: 22, Manga: 2})
	e.waitUntil("one coalesced refresh", func() bool { return !q.collection.loading && a.inflight.Load() == 0 })
	a.loadLibraryDownloads()
	if q.collection.loading || !a.libraryShelfManga()[1].hasDownloads() {
		t.Fatal("unexpected repeat scan or valid file lost")
	}
}

func TestDownloadKeepPromotesOneExistingEditionWithoutNewActivity(t *testing.T) {
	c := &inventoryConn{}
	versions := []chapterLoc{{&detail{chapters: []chapter{{id: 11}}}, 0}, {&detail{chapters: []chapter{{id: 21}}}, 0}}
	items := map[int]backend.CompletedDownload{21: {Chapter: 21}}
	a := &app{conn: c, downloads: &downloads{collection: downloadCollection{byChapter: items}}}
	if got := a.automaticDownload(versions); got != 21 {
		t.Fatalf("wanted to keep existing secondary edition, got %d", got)
	}
	items[11] = backend.CompletedDownload{Chapter: 11, Retained: true}
	if got := a.automaticDownload(versions); got != 0 {
		t.Fatal("another edition was already retained")
	}
	cmd := downloadCommand{kind: downloadEnqueue, ids: []int{13}, keep: []int{21}}
	var tasks []backend.DownloadTask
	_, err := executeDownload(t.Context(), c, cmd, nil, func(chunk []backend.DownloadTask) { tasks = append(tasks, chunk...) })
	if err != nil || !slices.Equal(c.kept, []int{13, 21}) || !slices.Equal(tasks, []backend.DownloadTask{{Chapter: 13}}) {
		t.Fatalf("protected %v, new completions %v, error %v", c.kept, tasks, err)
	}
}

func TestDownloadedFilterIncludesDeviceOnlyOnce(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	d := h.a.detail
	d.filter = 2
	view := h.a.buildChapterView(d)
	if view.counts[2] != 3 || len(view.chapterLines()) != 3 {
		t.Fatalf("server has two and this device has one, counts=%v", view.counts)
	}
	d.chapters[d.indexOf(id)].downloaded = true
	if got := h.a.buildChapterView(d).counts[2]; got != 3 {
		t.Fatalf("duplicate locations counted as %d", got)
	}
}

func TestEmbeddedDownloadsHaveOneActionAndKeepLegacyChapters(t *testing.T) {
	h, id := offlineHarness(t)
	items := func() []menuItem { return h.a.chapterMenuItems(h.a.detail, id, zh) }
	has := func(label string) bool {
		return slices.ContainsFunc(items(), func(m menuItem) bool { return m.label == label })
	}
	remote := h.a.server
	h.a.server = connect.LocalAddr
	if !has(zh.DetailDownload()) || has(zh.DetailSaveLocally()) {
		t.Fatal("embedded menu must have a single download action")
	}
	h.a.server = remote
	if !has(zh.DetailDownload()) || !has(zh.DetailSaveLocally()) {
		t.Fatal("remote download needs a device alternative")
	}
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.a.server = connect.LocalAddr
	if has(zh.DetailSaveLocally()) || has(zh.DetailDownload()) || !has(zh.DownloadsDeleteLegacy()) {
		t.Fatal("a legacy file should remain manageable without another download")
	}
}

func TestPausedQueueAfterRequeueRemainsPaused(t *testing.T) {
	q := downloads{loaded: true, queue: []download{{state: backend.DownloadQueued}}}
	if got := q.note(&q.queue[0], zh); got != zh.DownloadsStatusPaused() {
		t.Errorf("requeued chapter is shown as %q", got)
	}
	if got, _ := homeDownloadState(zh, &q, q.queue[0]); got != zh.HomeDownloadPaused() {
		t.Errorf("home shows %q", got)
	}
	if !q.canToggle() {
		t.Error("resume disabled")
	}
}

func TestDownloadCompletionRefreshesOpenDetail(t *testing.T) {
	h := detailHarness(t, 4)
	h.fake.SetQueue([]apitest.Download{})
	h.click(zh.DetailSelect())
	h.click(zh.DetailChapterRowUnread("第 4 话"))
	h.click(zh.DetailDownload())
	h.until("queued", func() bool { return !h.a.downloadBusy() && h.a.downloads != nil && h.a.downloads.pending() > 0 })
	d := h.a.detail
	id := apitest.ChapterID(1, 4)
	h.fake.FinishDownload(id, false)
	act(h.a.loadDownloads)()
	h.until("download confirmed without leaving the detail", func() bool {
		i := d.indexOf(id)
		return i >= 0 && d.chapters[i].downloaded && h.a.downloads.pending() == 0
	})
	if h.a.detail != d || h.a.buildChapterView(d).counts[2] != 1 {
		t.Fatal("detail was replaced or did not refresh")
	}
}

func TestDownloadsPausedAccessibleNamesFollowUnchangedQueue(t *testing.T) {
	h := downloadHarness(t)
	q := h.a.downloads
	active := downloadRowLabel(apitest.FakeQueue(3)[0])
	paused := zh.DownloadsItemAccessible("虚构作品 1", "第 1 话", zh.DownloadsStatusPaused())
	group := zh.DownloadsGroupAccessible("虚构作品 2", 2)
	h.click(zh.DownloadsPauseAll())
	h.until("paused names", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleListItem, paused)
		_, g := h.tt.AccessByRole(ui.RoleDisclosure, joinNonEmpty(" · ", group, zh.DownloadsStatusPaused()))
		return q.command == nil && ok && g
	})
	h.click(zh.DownloadsResumeAll())
	h.until("resumed names", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleListItem, active)
		_, g := h.tt.AccessByRole(ui.RoleDisclosure, group)
		return q.command == nil && ok && g
	})
}

func TestDownloadRecentDoesNotPromoteReplacement(t *testing.T) {
	q := &downloads{tab: downloadRecent, sourceLookup: &downloadSourceLookup{available: map[string]bool{"3": true}}}
	a := &app{conn: &fakeDownloadPolicyConn{}, downloads: q}
	history := []offline.DownloadActivity{{Batch: 1, Chapter: 11, Manga: 1, TaskID: "original", Completed: 100}}
	local := []offline.Manga{{ID: 1, SourceID: "3", Chapters: []offline.Chapter{{ID: 11, Pages: 4}}}}
	actions := func() []menuItem {
		files := downloadEditions(q.collection.byChapter, local, false)
		b := recentDownloadBooks(files, history)[0]
		return a.savedChapterActions(q, b, b.chapters[0])
	}
	checkDownloadShelfActions(t, actions(), true)
	// Read-ahead recreated the server file while the original device copy survived.
	q.collection.byChapter = map[int]backend.CompletedDownload{11: {Chapter: 11, Manga: 1, SourceID: "3", TaskID: "replacement"}}
	checkDownloadShelfActions(t, actions(), false)
}

func TestDownloadUpdateOpensEditionConfirmedAfterFeedLoad(t *testing.T) {
	a, u := copiesFeed(update{manga: 1, name: "第12话"}, update{manga: 2, name: "第12话"})
	a.updates, a.downloads = u, &downloads{}
	a.updateDays(u)
	if ch := a.feedChapterAt(u, 0); ch.manga != 1 || a.updateSaved(ch, nil) {
		t.Fatal("expected the preferred unsaved edition before completion")
	}
	// An automatic download can finish between queue polls without a feed refresh.
	file := backend.CompletedDownload{Chapter: u.rows[1].id, Manga: 2}
	a.acceptDownloadCollection(a.downloads, []backend.CompletedDownload{file}, false, nil)
	if ch := a.feedChapterAt(u, 0); !a.updateSaved(ch, nil) || ch.id != file.Chapter {
		t.Errorf("saved=%v, opens chapter %d, want downloaded chapter %d", a.updateSaved(ch, nil), ch.id, file.Chapter)
	}
	u.rows[0].lastPage = 3
	if ch := a.feedChapterAt(u, 0); ch.manga != 1 {
		t.Fatal("the new download displaced a copy in progress")
	}
	u.rows[0].lastPage = 0
	a.downloads.missing = true
	if ch := a.feedChapterAt(u, 0); ch.manga != 1 || a.updateSaved(ch, nil) {
		t.Fatal("an unavailable volume still determined the edition to open")
	}
	a.downloads.missing = false
	a.acceptDownloadCollection(a.downloads, nil, false, nil)
	if ch := a.feedChapterAt(u, 0); ch.manga != 1 || a.updateSaved(ch, nil) {
		t.Fatal("a removed download still determined the edition to open")
	}
}

func TestDownloadUpdateMatchesAvailabilityOfTheDownloadedEdition(t *testing.T) {
	a := &app{downloads: &downloads{collection: downloadCollection{unavailable: map[int]int{1: 10}}}}
	ch := feedChapter{ids: []int{1, 2}, downloadedIDs: []int{1}}
	if a.updateSaved(ch, nil) {
		t.Fatal("an unrelated copy made the broken file look readable")
	}
	a.downloads.collection.byChapter = map[int]backend.CompletedDownload{2: {Chapter: 2, Manga: 20}}
	if !a.updateSaved(ch, nil) {
		t.Fatal("the working copy was not recognized")
	}
	a.downloads.missing = true
	if a.updateSaved(ch, nil) {
		t.Fatal("an unavailable volume counted as available")
	}
}

func TestDownloadDeletionSurvivesRefreshFailure(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetQueue([]apitest.Download{})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("server inventory", func() bool { return h.a.downloads != nil && len(h.a.downloads.collection.byChapter) == 2 })
	q := h.a.downloads
	snapshot := q.collection.byChapter
	h.fake.SetFailOperation("SavedChapters", true)
	act(func() { h.a.runDownload(downloadCommand{kind: downloadDelete, ids: []int{2001}}) })()
	h.until("deletion followed by failed refresh", func() bool { return q.command == nil && q.collection.err != nil })
	if len(snapshot) != 2 || len(q.collection.byChapter) != 1 || q.collection.byChapter[2002].Chapter != 2002 {
		t.Fatalf("history snapshot or unaffected files changed: %#v %#v", snapshot, q.collection.byChapter)
	}
	h.fake.SetFailOperation("SavedChapters", false)
	h.a.section = sectionLib
	q.collection.checked = time.Now().Add(-downloadsIdlePoll)
	act(h.a.loadDownloads)()
	h.until("refresh while away from Downloads", func() bool { return q.collection.err == nil && q.collection.byChapter[2002].Chapter == 2002 })
}

func TestDownloadHistoryIgnoresDetachedStoreAndCancelledSession(t *testing.T) {
	var j downloadJournal
	st, other := &offline.Store{}, &offline.Store{}
	j.bind(st)
	ctx, cancel := context.WithCancel(t.Context())
	writes := 0
	write := func() error { writes++; return nil }
	_ = j.write(ctx, st, write)
	cancel()
	_ = j.write(ctx, st, write)
	j.bind(other)
	_ = j.write(t.Context(), st, write)
	_ = j.write(t.Context(), other, write)
	if writes != 2 {
		t.Fatalf("unexpected %d history writes", writes)
	}
}

func TestDownloadLegacyInventoryRemembersLastQueueItem(t *testing.T) {
	q := &downloads{queue: []download{{chapter: 17, manga: 3, title: "Outside the library", state: backend.DownloadQueued}}, command: &downloadCommand{}}
	a := app{downloads: q}
	a.applyDownloads(q, backend.DownloadQueue{})
	books := a.knownDownloadBooks(q)
	if len(books) != 1 || books[0].id != 3 || books[0].title != "Outside the library" {
		t.Fatalf("lost departed task: %+v", books)
	}
}

func TestReadAheadSkipsLegacyDownloadsWithinEmbeddedWindow(t *testing.T) {
	h, saved := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), saved)
	d := h.a.detail
	anchor := apitest.ChapterID(2, 1)
	second := apitest.ChapterID(2, 2)
	d.chapters = append(d.chapters, chapter{id: apitest.ChapterID(2, 4)})
	plan := func() []int {
		p := h.a.planReadAhead(&reader{}, step{d, anchor}, 2)
		if p.Window.Anchor != anchor {
			t.Fatalf("lost the active chapter: %+v", p)
		}
		return p.Window.Chapters
	}
	if got := plan(); !slices.Equal(got, []int{second, saved}) {
		t.Fatalf("the remote server owns its own window, got %v", got)
	}
	h.a.server = connect.LocalAddr
	if got := plan(); !slices.Equal(got, []int{second}) {
		t.Fatalf("embedded read-ahead should skip saved files without reaching past the window, got %v", got)
	}
}

func TestEmbeddedDownloadsNameBothRemovalTargets(t *testing.T) {
	env := newPolicyTestEnv(t, &inventoryConn{})
	a, q := env.a, &downloads{}
	a.downloads = q
	entry := savedEdition{CompletedDownload: backend.CompletedDownload{Chapter: 7, Manga: 1, Retained: true}, device: true, server: true}
	for _, lang := range []string{"zh-Hans", "en"} {
		t.Run(lang, func(t *testing.T) {
			a.shell.locale = func() string { return lang }
			m := a.messages()
			a.server = "https://library.example"
			remote := a.editionActions(q, entry, 0)
			if remote[len(remote)-1].label != m.DownloadsServerDelete() || remote[len(remote)-2].label != m.DetailDeleteLocalCopy() {
				t.Fatal("remote removal must distinguish the shared server from this device")
			}
			a.server = connect.LocalAddr
			both := a.editionActions(q, entry, 0)
			device, builtIn := both[len(both)-2], both[len(both)-1]
			if device.label == m.DetailDeleteLocalCopy() || builtIn.label == m.DownloadsDeleteChapter() || device.label == builtIn.label {
				t.Errorf("ambiguous targets with two files on the same computer: %q / %q", device.label, builtIn.label)
			}
			if device.confirmHint == "" || builtIn.confirmHint == "" || device.confirmHint == builtIn.confirmHint || device.confirm == builtIn.confirm {
				t.Errorf("confirmations should name the file that will remain: %q / %q", device.confirmHint, builtIn.confirmHint)
			}
			single := entry
			single.device = false
			only := a.editionActions(q, single, 0)
			if del := only[len(only)-1]; del.label != m.DownloadsDeleteChapter() || del.confirmHint != "" {
				t.Fatal("a single embedded download should not suggest a second file")
			}
		})
	}
}

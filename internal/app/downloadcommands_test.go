package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func downloadHarness(t *testing.T) *harness {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	return h
}

func downloadRowLabel(d apitest.Download) string {
	state := downloadStateLabel(zh, backend.DownloadState(strings.ToLower(d.State)))
	return zh.DownloadsItemAccessible(apitest.FakeManga(d.Manga).Title, "第 "+itoa(d.Chapter%1000)+" 话", state)
}

func downloadMenu(t *testing.T, h *harness, d apitest.Download, action string) {
	t.Helper()
	label := downloadRowLabel(d)
	if _, ok := h.tt.Find(label); !ok {
		// When a work has multiple chapters, expand the work card to find this chapter.
		k := dlCell{section: downloadSectionOf(backend.DownloadState(strings.ToLower(d.State))), manga: d.Manga}
		h.click(zh.DownloadsGroupAccessible(apitest.FakeManga(d.Manga).Title, len(h.a.downloads.chapters(k))))
		h.settle()
	}
	if err := h.tt.RightClick(label); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(action)
}

func waitDownload(h *harness, notice string) {
	h.t.Helper()
	h.until(notice, func() bool { return !h.a.downloadBusy() && h.tt.HasText(notice) })
}

func queueIDs(q []apitest.Download) []int {
	var ids []int
	for _, d := range q {
		ids = append(ids, d.Chapter)
	}
	return ids
}

func TestDownloadPauseContinueRetryAndRemove(t *testing.T) {
	h := downloadHarness(t)
	h.click(zh.DownloadsPauseAll())
	waitDownload(h, zh.DownloadsCommandStopSuccess())
	if !h.tt.HasText(zh.DownloadsStatusPaused()) || !h.tt.HasText(zh.DownloadsResumeAll()) {
		t.Fatal("Pause result was not visible")
	}
	h.click(zh.DownloadsResumeAll())
	waitDownload(h, zh.DownloadsCommandStartSuccess())
	if !h.tt.HasText(zh.DownloadsPauseAll()) {
		t.Fatal("Resume result was not visible")
	}
	h.click(zh.DownloadsRetryChapter("第 2 话"))
	waitDownload(h, zh.DownloadsCommandRetrySuccess())
	if h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFailed())) {
		t.Fatal("Failed chapters remained after retry")
	}
	writes := h.fake.DownloadWrites()
	if len(writes) != 4 || writes[2].Op != "DequeueDownloads" || writes[3].Op != "EnqueueDownloads" || !slices.Equal(writes[3].IDs, []int{1002}) {
		t.Fatalf("Chapter was not removed before requeuing: %+v", writes)
	}
	q := h.fake.DownloadQueue()
	if q[len(q)-1].Chapter != 1002 {
		t.Fatal("Retried chapter did not go to the end of the queue")
	}
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1002, State: "QUEUED"}, zh.DownloadsMoveToTop())
	waitDownload(h, zh.DownloadsCommandTopSuccess())
	if h.fake.DownloadQueue()[0].Chapter != 1002 {
		t.Fatal("Chapter was not moved to the top of the queue")
	}
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1002, State: "QUEUED"}, zh.DownloadsRemoveFromQueue())
	waitDownload(h, zh.DownloadsCommandRemoveSuccess())
	if slices.Contains(queueIDs(h.fake.DownloadQueue()), 1002) {
		t.Fatal("Target chapter was not removed")
	}
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1001, State: "DOWNLOADING"}, zh.DownloadsCancelDownload())
	waitDownload(h, zh.DownloadsCommandRemoveSuccess())
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{2001, 2002, 3001, 3002}) {
		t.Fatal("Cancellation changed an unrelated item")
	}
}

func TestDownloadClearOnlyQueuedAndDeleteFinished(t *testing.T) {
	h := downloadHarness(t)
	q := apitest.FakeQueue(3)
	q[5].State = "FINISHED"
	h.fake.SetQueue(q)
	h.until("completed chapters", func() bool { return h.a.downloads.counts()[backend.DownloadFinished] == 1 })
	h.click(zh.DownloadsMore())
	h.click(zh.DownloadsClearQueued(3))
	if len(h.fake.DownloadQueue()) != 6 {
		t.Fatal("Clearing the queue did not ask first")
	}
	h.tt.Advance(repeatClickTime)
	h.click(zh.DownloadsConfirmRemove(3))
	waitDownload(h, zh.DownloadsCommandRemoveSuccess())
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1001, 1002, 3002}) {
		t.Fatal("Clearing the queue removed an active, failed, or finished download")
	}
	h.tt.Advance(time.Second)
	h.click(zh.DownloadsMore())
	h.click(zh.DownloadsDeleteFinished())
	if len(h.fake.DownloadQueue()) != 3 {
		t.Fatal("Deleting finished downloads did not ask first")
	}
	h.tt.Advance(repeatClickTime)
	h.click(zh.DownloadsConfirmDelete(1))
	waitDownload(h, zh.DownloadsCommandDeleteSuccess())
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1001, 1002}) {
		t.Fatal("Deleting finished downloads also removed items in other states")
	}
	if h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFinished())) {
		t.Fatal("UI did not refresh after deletion")
	}
	h.tt.Advance(time.Second)
	h.click(zh.DownloadsMore())
	h.click(zh.DownloadsViewDownloaded())
	h.until("library download filter", func() bool {
		return !h.a.busy && h.a.section == sectionLib && h.tt.HasText(zh.LibraryFilterActiveCount(1))
	})
	if !slices.Equal(titles(h.a.visible), []string{"虚构作品 2"}) {
		t.Fatalf("Unexpected download filter result: %v", titles(h.a.visible))
	}
}

func TestDownloadRetryPartialFailureKeepsRetryTargetAndPreventsDuplicate(t *testing.T) {
	h := downloadHarness(t)
	h.fake.FailDownload("EnqueueDownloads", 1)
	h.click(zh.DownloadsRetryChapter("第 2 话"))
	h.until("retryable error", func() bool { return h.tt.HasText(zh.DownloadsRetryAction()) })
	if !strings.Contains(strings.Join(h.tt.Texts(), " "), strings.TrimSuffix(zh.DownloadsCommandFailed(zh.DownloadsCommandRetry(), ""), "：")) {
		t.Fatal("Error was not displayed")
	}
	if slices.Contains(queueIDs(h.fake.DownloadQueue()), 1002) {
		t.Fatal("After the second step failed, the UI still showed the target chapter as present on the server")
	}
	h.a.loadDownloads()
	h.until("polling completion", func() bool { return !h.a.downloads.loading })
	if !h.tt.HasText(zh.DownloadsRetryAction()) {
		t.Fatal("Polling removed the option to retry the failure")
	}
	h.click(zh.DownloadsRetryAction())
	h.a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{1002}})
	waitDownload(h, zh.DownloadsCommandRetrySuccess())
	if h.fake.Requests("EnqueueDownloads") != 2 {
		t.Fatal("Repeated clicks sent duplicate requests")
	}
	if !slices.Contains(queueIDs(h.fake.DownloadQueue()), 1002) {
		t.Fatal("Item was not requeued after the partial failure")
	}
}

func TestDownloadDetailAndLibraryEntrypoints(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 4)
	h.fake.SetQueue([]apitest.Download{})
	h.click(zh.DetailSelect())
	h.click(zh.DetailChapterRowUnread("第 4 话"))
	h.click(zh.DetailDownload())
	h.until("downloads on the detail page", func() bool { return h.fake.Requests("EnqueueDownloads") == 1 && !h.a.downloadBusy() })
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1004}) {
		t.Fatal("Detail view downloaded unselected items")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to the library", func() bool { return h.a.detail == nil })
	if err := h.tt.RightClick("虚构作品 1"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.LibraryOrganize())
	h.click(zh.LibraryDownloadUnread())
	waitDownload(h, zh.DownloadsCommandUnreadSuccess())
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{1004, 1002, 1003}) {
		t.Fatalf("Unexpected result from Download Unread in the context menu: %v", queueIDs(h.fake.DownloadQueue()))
	}
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 2")
	h.click("虚构作品 3")
	h.click(zh.LibraryBulkDownloadUnread())
	waitDownload(h, zh.DownloadsCommandUnreadSuccess())
	writes := h.fake.DownloadWrites()
	if !slices.Equal(writes[len(writes)-1].IDs, []int{2003, 2004, 3001, 3002, 3003, 3004}) {
		t.Fatalf("Bulk Download Unread included read or already downloaded items: %+v", writes)
	}
}

// gateDownloadResponse holds a generated response before returning it, reliably reproducing a late stale snapshot.
func gateDownloadResponse(t *testing.T, h *harness, op string) (<-chan struct{}, chan struct{}) {
	t.Helper()
	ready, release := make(chan struct{}), make(chan struct{})
	var gated atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OperationName string `json:"operationName"`
		}
		if r.Body != nil {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &req)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
		}
		rec := httptest.NewRecorder()
		h.fake.ServeHTTP(rec, r)
		if req.OperationName == op && gated.CompareAndSwap(false, true) {
			close(ready)
			<-release
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	h.a.conn = suwayomi.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	return ready, release
}

func TestDownloadOldPollCannotRestoreRemovedItem(t *testing.T) {
	h := downloadHarness(t)
	h.until("polling idle", func() bool { return !h.a.downloads.loading })
	ready, release := gateDownloadResponse(t, h, "Downloads")
	h.a.loadDownloads()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("Old snapshot request was not sent")
	}
	h.a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{1002}})
	waitDownload(h, zh.DownloadsCommandRemoveSuccess())
	close(release)
	h.until("old snapshot discarded", func() bool { return !h.a.downloads.loading })
	if h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFailed())) {
		t.Fatal("Stale poll overwrote the removal result")
	}
}

func TestDownloadSessionResetDiscardsOldCommand(t *testing.T) {
	h := downloadHarness(t)
	ready, release := gateDownloadResponse(t, h, "StopDownloader")
	h.click(zh.DownloadsPauseAll())
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("Command was not sent")
	}
	h.a.resetSession()
	h.a.screen = screenConnect
	close(release)
	h.until("old task returns", func() bool {
		return h.tt.HasText(zh.AuthServerAddress()) && h.a.downloads == nil
	})
	if h.tt.HasText(zh.DownloadsCommandStopSuccess()) {
		t.Fatal("Success message from the old session appeared after switching sessions")
	}
}

func TestDownloadMutationFailuresAreVisibleAndRetryable(t *testing.T) {
	heavyTest(t)
	for _, tc := range []struct {
		name, op string
		cmd      downloadCommand
	}{
		{"暂停", "StopDownloader", downloadCommand{kind: downloadStop}},
		{"移出", "DequeueDownloads", downloadCommand{kind: downloadRemove, ids: []int{1002}}},
		{"置顶", "ReorderDownload", downloadCommand{kind: downloadTop, ids: []int{3002}}},
		{"加入", "EnqueueDownloads", downloadCommand{kind: downloadEnqueue, ids: []int{3003}}},
		{"查未读", "DownloadUnreadIds", downloadCommand{kind: downloadUnread, ids: []int{1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := downloadHarness(t)
			before := queueIDs(h.fake.DownloadQueue())
			h.fake.FailDownload(tc.op, 1)
			h.a.runDownload(tc.cmd)
			h.until("retryable error", func() bool { return h.tt.HasText(zh.DownloadsRetryAction()) })
			if !strings.Contains(strings.Join(h.tt.Texts(), " "), strings.TrimSuffix(zh.DownloadsCommandFailed(tc.cmd.label(zh), ""), "：")) {
				t.Fatal("Error was not visible")
			}
			if !slices.Equal(queueIDs(h.fake.DownloadQueue()), before) {
				t.Fatal("Failed operation changed the queue")
			}
			h.click(zh.DownloadsRetryAction())
			waitDownload(h, tc.cmd.success(zh))
			if h.fake.Requests(tc.op) != 2 {
				t.Fatal("Target operation was not sent again")
			}
		})
	}
}

func TestDownloadPollingResumesAfterReturning(t *testing.T) {
	h := downloadHarness(t)
	// Polling remains active outside Downloads: the timer still fetches on schedule, using the idle interval.
	// Wait for an actual additional fetch, not for polling to stop.
	before := h.fake.Requests("Downloads")
	h.click(zh.NavLibrary())
	h.until("polling continues after leaving Downloads", func() bool { return h.fake.Requests("Downloads") > before })
	h.fake.SetQueue([]apitest.Download{})
	h.click(zh.NavDownloads())
	h.until("empty queue with saved chapters", func() bool {
		return len(h.a.downloads.queue) == 0 && !h.tt.HasText(zh.DownloadsQueueEmpty()) && len(h.a.downloads.books.rows) > 0 &&
			h.hasNamed(zh.DownloadsMore()) && !h.hasNamed(zh.DownloadsPauseAll()) && !h.hasNamed(zh.DownloadsResumeAll()) && !h.tt.HasText(zh.DownloadsEmptyTitle())
	})
}

func TestDownloadDeleteFailureAndDetailCounts(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// Exercise the queue-only fallback independently of the permanent listing.
	h.fake.SetFailOperation("SavedChapters", true)
	h.fake.SetQueue([]apitest.Download{{Manga: 1, Chapter: 1002, State: "FINISHED"}, {Manga: 3, Chapter: 3001, State: "QUEUED"}})
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("downloaded chapters", func() bool { return h.tt.HasText(zh.DetailChapterFilterDownloaded(1)) })
	h.settle()
	h.click(zh.NavDownloads())
	h.until("Completed queue", func() bool { return h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFinished())) })
	h.fake.FailDownload("DeleteDownloads", 1)
	downloadMenu(t, h, apitest.Download{Manga: 1, Chapter: 1002, State: "FINISHED"}, zh.DownloadsDeleteChapter())
	h.until("deletion error", func() bool { return h.tt.HasText(zh.DownloadsRetryAction()) })
	if !h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFinished())) {
		t.Fatal("Downloaded item was removed prematurely after the failure")
	}
	h.click(zh.DownloadsRetryAction())
	waitDownload(h, zh.DownloadsCommandDeleteSuccess())
	if !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{3001}) {
		t.Fatal("Deletion affected a chapter other than the target")
	}
	h.click(zh.NavLibrary())
	h.until("download state updates in the detail view", func() bool { return h.tt.HasText(detailChapterFilterLabel(zh, 2, 0)) })
}

func TestDownloadUnreadEmptyDoesNotWrite(t *testing.T) {
	h := downloadHarness(t)
	h.a.runDownload(downloadCommand{kind: downloadUnread, ids: []int{2}})
	waitDownload(h, zh.DownloadsNoUnreadChapters())
	if h.fake.Requests("EnqueueDownloads") != 0 {
		t.Fatal("Sent an enqueue request with no unread chapters")
	}
}

func TestDownloadAlreadyDownloadedNoticeStillLoadsQueue(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.click("虚构作品 2")
	h.until("downloaded chapter details", func() bool { return h.tt.HasText(zh.DetailChapterFilterDownloaded(2)) })
	h.settle()
	h.click(zh.DetailSelect())
	h.click(zh.DetailSelectAll())
	h.click(zh.DetailDownload())
	h.until("all selected chapters already downloaded", func() bool { return h.tt.HasText(zh.DownloadsSelectedAlreadyDownloaded()) })
	if h.fake.Requests("EnqueueDownloads") != 0 {
		t.Fatal("Already downloaded chapters were enqueued again")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.click(zh.NavDownloads())
	h.until("download queue displayed", func() bool {
		return h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFailed())) && h.tt.HasText(zh.DownloadsPauseAll())
	})
}

func TestDownloadCancelledCommandDoesNotWrite(t *testing.T) {
	h := downloadHarness(t)
	ctx, cancel := context.WithCancel(h.a.sessionCtx)
	cancel()
	_, err := executeDownload(ctx, h.a.gql(), downloadCommand{kind: downloadRetry, ids: []int{1002}}, nil, nil)
	if err == nil || h.fake.Requests("DequeueDownloads") != 0 || h.fake.Requests("EnqueueDownloads") != 0 {
		t.Fatal("Canceled session still wrote to the queue")
	}
}

// Retry from the banner runs through act. Show pending feedback while the request is in flight, not only when it finishes.
func TestDownloadToastRetryShowsProgressAtOnce(t *testing.T) {
	h := downloadHarness(t)
	h.fake.FailDownload("EnqueueDownloads", 1)
	h.click(zh.DownloadsRetryChapter("第 2 话"))
	h.until("retryable error", func() bool { return h.tt.HasText(zh.DownloadsRetryAction()) })
	release := h.fake.Hold("EnqueueDownloads")
	defer release()
	h.click(zh.DownloadsRetryAction())
	// Draw without running background callbacks; touch from other results could otherwise mask the missing refresh.
	h.tt.Frame()
	h.tt.Frame()
	if !h.a.downloadBusy() {
		t.Fatal("Clicking Retry did not start a command")
	}
	if !h.tt.HasText(zh.DownloadsCommandRetryProgress()) {
		t.Fatalf("No progress indicator while the retry request was in flight; visible text: %q", h.tt.Texts())
	}
	release()
	waitDownload(h, zh.DownloadsCommandRetrySuccess())
}

// downloadBulkItem uses confirmItem so the first choice arms the item in place,
// rapid repeat clicks within repeatClickTime keep it armed, and a later choice runs the command.
func TestDownloadBulkItemConfirmsInPlaceAndGuardsRepeatClick(t *testing.T) {
	h := downloadHarness(t)
	q := apitest.FakeQueue(3)
	q[5].State = "FINISHED"
	h.fake.SetQueue(q)
	h.until("completed chapters", func() bool { return h.a.downloads.counts()[backend.DownloadFinished] == 1 })

	it := h.a.downloadBulkItem("delete", "confirm", downloadCommand{kind: downloadDelete, ids: []int{3002}})
	if it.armed == nil || it.armed() || it.confirm != "confirm" {
		t.Fatalf("unexpected initial bulk item state: armed=%v confirm=%q", it.armed != nil, it.confirm)
	}
	act(it.do)()
	if !it.armed() || len(h.fake.DownloadQueue()) != 6 {
		t.Fatal("first choice should arm in place without running")
	}
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Frame()
	act(it.do)()
	if !it.armed() || len(h.fake.DownloadQueue()) != 6 {
		t.Fatal("repeat click within repeatClickTime should keep item armed without running")
	}
	h.tt.Advance(repeatClickTime)
	h.tt.Frame()
	act(it.do)()
	if it.armed() {
		t.Fatal("confirmed choice should disarm the item")
	}
	waitDownload(h, zh.DownloadsCommandDeleteSuccess())
	if slices.Contains(queueIDs(h.fake.DownloadQueue()), 3002) {
		t.Fatal("confirmed bulk delete did not remove chapter 3002")
	}
}

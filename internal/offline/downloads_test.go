package offline

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestDownloadHistoryBelongsToThisDeviceAndAccount(t *testing.T) {
	root := t.TempDir()
	st := open(t, root)
	now := time.Now()
	batch := now.UnixNano()
	if err := st.StartDownloads(batch, backend.ChapterTasks([]int{1, 2, 3})); err != nil {
		t.Fatal(err)
	}
	files := map[int]backend.CompletedDownload{1: {Manga: 2, Chapter: 1, Name: "One", Title: "Fiction"}, 4: {Manga: 3, Chapter: 4, Title: "Someone else"}}
	if done, err := st.SettleDownloads(batch, files, map[int]string{2: ""}, true); err != nil || len(done) != 0 {
		t.Fatalf("premature batch completion %v, err %v", done, err)
	}
	re := open(t, root)
	if !re.HasPendingDownloads() {
		t.Fatal("restart lost the pending request")
	}
	h := re.DownloadHistory(now)
	if len(h) != 1 || h[0].Batch != batch || h[0].Name != "One" || h[0].Title != "Fiction" {
		t.Fatalf("Unexpected completed downloads: %+v", h)
	}
	if err := re.ClearDownloadHistory(); err != nil {
		t.Fatal(err)
	}
	files[2] = backend.CompletedDownload{Chapter: 2, Manga: 2, Name: "Two"}
	files[3] = backend.CompletedDownload{Chapter: 3, Manga: 2, Name: "Cancelled elsewhere"}
	if done, err := re.SettleDownloads(batch, files, nil, true); err != nil || len(done) != 1 || done[0].Batch != batch || !slices.Equal(done[0].Tasks, []backend.DownloadTask{{Chapter: 2}}) {
		t.Fatalf("unexpected completion %v, err %v", done, err)
	}
	if done, err := re.SettleDownloads(batch, files, nil, true); err != nil || len(done) != 0 {
		t.Fatalf("duplicate completion %v, err %v", done, err)
	}
	if re.HasPendingDownloads() {
		t.Fatal("finished requests still require polling")
	}
	h = re.DownloadHistory(now)
	if len(h) != 1 || h[0].Chapter != 2 {
		t.Fatalf("Expected the outstanding download only: %+v", h)
	}
	if got := re.DownloadHistory(now.Add(8 * 24 * time.Hour)); len(got) > 0 {
		t.Fatalf("Expired: %+v", got)
	}
	other := server
	other.ID = "https://second.invalid"
	o, err := Open(root, other, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.DownloadHistory(now)) != 0 {
		t.Fatal("Leaked download history across servers")
	}
	if err := Discard(root, server, addr); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(Dir(root, server), downloadFile)); !os.IsNotExist(err) {
		t.Errorf("History survived discard: %v", err)
	}
}

func TestDownloadHistoryDoesNotTurnStaleOrPartialEvidenceIntoCompletion(t *testing.T) {
	st := open(t, t.TempDir())
	batch := time.Now().UnixNano()
	if err := st.StartDownloads(batch, backend.ChapterTasks([]int{17})); err != nil {
		t.Fatal(err)
	}
	files := map[int]backend.CompletedDownload{17: {Chapter: 17, Title: "Book"}}
	if _, err := st.SettleDownloads(batch-1, files, nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleDownloads(batch, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if len(st.DownloadHistory(time.Now())) != 0 {
		t.Error("A stale inventory completed a new request")
	}
	if _, err := st.SettleDownloads(batch, files, nil, true); err != nil {
		t.Fatal(err)
	}
	if len(st.DownloadHistory(time.Now())) != 1 {
		t.Error("A partial result cancelled a pending request")
	}
}

func TestDownloadHistoryCancelIsIndependentOfOtherFiles(t *testing.T) {
	s := open(t, t.TempDir())
	batch := time.Now().UnixNano()
	if err := s.StartDownloads(batch, backend.ChapterTasks([]int{2, 3})); err != nil {
		t.Fatal(err)
	}
	if err := s.StartDownloads(batch+1, backend.ChapterTasks([]int{4})); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelDownloads(batch, []int{2, 4}); err != nil {
		t.Fatal(err)
	}
	files := map[int]backend.CompletedDownload{2: {Chapter: 2}, 3: {Chapter: 3}, 4: {Chapter: 4}}
	if _, err := s.SettleDownloads(batch+1, files, nil, false); err != nil {
		t.Fatal(err)
	}
	records := s.DownloadHistory(time.Now())
	if len(records) != 2 || records[0].Chapter != 3 || records[1].Chapter != 4 {
		t.Fatalf("cancelled chapter resurfaced or later request lost: %+v", records)
	}
}

func TestDownloadHistoryTracksQueueIdentityAcrossCancellationAndRestart(t *testing.T) {
	root := t.TempDir()
	a := open(t, root)
	batch := time.Now().UnixNano()
	requested := []backend.DownloadTask{
		{Chapter: 1, TaskID: "won-race"},
		{Chapter: 2, TaskID: "cancelled"},
		{Chapter: 3, TaskID: "another-account-cancelled"},
		{Chapter: 4, TaskID: "failed"},
	}
	if err := a.StartDownloads(batch, requested); err != nil {
		t.Fatal(err)
	}
	if err := a.CancelDownloads(batch+1, []int{1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := a.StartDownloads(batch+2, []backend.DownloadTask{{Chapter: 4, TaskID: "retry"}}); err != nil {
		t.Fatal(err)
	}
	st := open(t, root)
	files := map[int]backend.CompletedDownload{
		1: {Chapter: 1, TaskID: "won-race"},
		3: {Chapter: 3, TaskID: "another-account-requeued"},
		4: {Chapter: 4, TaskID: "retry"},
	}
	done, err := st.SettleDownloads(batch+2, files, nil, true)
	if err != nil || len(done) != 2 || st.HasPendingDownloads() {
		t.Fatalf("settled batches = %+v, pending = %v, error = %v", done, st.HasPendingDownloads(), err)
	}
	h := st.DownloadHistory(time.Now())
	if len(h) != 2 || h[0].Chapter != 1 || h[0].Batch != batch || h[1].Chapter != 4 || h[1].Batch != batch+2 {
		t.Fatalf("account claimed another task or lost its own: %+v", h)
	}
}

func TestDownloadHistoryFollowsAReceiptThroughChapterMerges(t *testing.T) {
	st := open(t, t.TempDir())
	batch := time.Now().UnixNano()
	if err := st.StartDownloads(batch, []backend.DownloadTask{{Chapter: 7, TaskID: "same-task"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleDownloads(batch, nil, map[int]string{8: "same-task"}, true); err != nil || !st.HasPendingDownloads() {
		t.Fatalf("queued chapter moved away: %v", err)
	}
	files := map[int]backend.CompletedDownload{9: {Chapter: 9, TaskID: "same-task"}}
	done, err := st.SettleDownloads(batch, files, nil, true)
	if err != nil || len(done) != 1 || !slices.Equal(done[0].Tasks, []backend.DownloadTask{{Chapter: 9, TaskID: "same-task"}}) {
		t.Fatalf("completed after second move = %+v, %v", done, err)
	}
}

func TestDownloadHistoryRetryProtectsOriginalFile(t *testing.T) {
	root := t.TempDir()
	st := open(t, root)
	batch := time.Now().UnixNano()
	if err := st.StartDownloads(batch, backend.ChapterTasks([]int{1})); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(st.dir, downloadFile)
	if err := os.Rename(path, path+".kept"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}

	again := open(t, root)
	rev := again.DownloadRevision()
	if !again.DownloadHistoryUnavailable() || again.ClearDownloadHistory() == nil {
		t.Fatal("accepted an empty replacement while history was unreadable")
	}
	if err := os.Rename(path, path+".blocked"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[{"), 0600); err != nil {
		t.Fatal(err)
	}
	if again.RetryDownloadHistory() == nil || !again.DownloadHistoryUnavailable() || again.DownloadRevision() != rev {
		t.Fatal("loaded a partial history on retry")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "[{" {
		t.Fatalf("retry replaced malformed data: %q, %v", b, err)
	}
	if err := os.Rename(path+".kept", path); err != nil {
		t.Fatal(err)
	}
	if err := again.RetryDownloadHistory(); err != nil || again.DownloadHistoryUnavailable() || !again.HasPendingDownloads() || again.DownloadRevision() == rev {
		t.Fatalf("did not recover the original request: %v", err)
	}
	if err := again.StartDownloads(batch+1, backend.ChapterTasks([]int{2})); err != nil {
		t.Fatal(err)
	}
	st = open(t, root)
	if len(st.downloads) != 2 || st.downloads[0].Chapter != 1 || st.downloads[1].Chapter != 2 {
		t.Fatalf("lost a request after recovery: %+v", st.downloads)
	}
}

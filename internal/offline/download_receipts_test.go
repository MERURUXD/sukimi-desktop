package offline

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestDownloadHistoryFinishesWhenLastRequestLeaves(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		legacy, retry, clear bool
	}{
		{name: "cancel"},
		{name: "legacy cancel", legacy: true},
		{name: "retry", retry: true},
		{name: "clear history", clear: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			st := open(t, root)
			batch := time.Now().UnixNano()
			tasks := backend.ChapterTasks([]int{1, 2})
			if !tc.legacy {
				tasks[0].TaskID, tasks[1].TaskID = "first", "second"
			}
			if err := st.StartDownloads(batch, tasks); err != nil {
				t.Fatal(err)
			}
			files := map[int]backend.CompletedDownload{1: {Chapter: 1, TaskID: tasks[0].TaskID}}
			queue := map[int]string{2: tasks[1].TaskID}
			if done, err := st.SettleDownloads(batch, files, queue, !tc.legacy); err != nil || len(done) != 0 {
				t.Fatalf("completion before cancellation: %v, %v", done, err)
			}
			if tc.clear {
				if err := st.ClearDownloadHistory(); err != nil {
					t.Fatal(err)
				}
			}
			if tc.retry {
				queue[2] = "retry"
				if err := st.StartDownloads(batch+1, []backend.DownloadTask{{Chapter: 2, TaskID: "retry"}}); err != nil {
					t.Fatal(err)
				}
			} else {
				delete(queue, 2)
				if err := st.CancelDownloads(batch+1, []int{2}); err != nil {
					t.Fatal(err)
				}
			}
			st = open(t, root)
			if tc.legacy {
				if done, err := st.SettleDownloads(batch+1, nil, nil, false); err != nil || len(done) != 0 || !st.HasPendingDownloads() {
					t.Fatalf("inconclusive inventory consumed the notice: %v, %v", done, err)
				}
			} else if !tc.retry {
				if done, err := st.SettleDownloads(batch+1, files, queue, false); err != nil || len(done) != 0 {
					t.Fatalf("partial inventory retired a receipt: %v, %v", done, err)
				}
			}
			done, err := st.SettleDownloads(batch+1, files, queue, !tc.legacy)
			if err != nil {
				t.Fatal(err)
			}
			if tc.clear {
				if len(done) != 0 || len(st.DownloadHistory(time.Now())) != 0 {
					t.Fatalf("cleared history resurfaced: %v", done)
				}
			} else if len(done) != 1 || done[0].Batch != batch || !slices.Equal(done[0].Tasks, tasks[:1]) {
				t.Fatalf("missing partial completion: %v", done)
			}
			if done, err := open(t, root).SettleDownloads(batch+1, files, queue, true); err != nil || len(done) != 0 {
				t.Fatalf("repeated completion: %v, %v", done, err)
			}
		})
	}
}

// A user can pause a server download for longer than the history window.
// Only a completion timestamp can date a file with an exact receipt.
func TestDownloadHistoryLateCompletion(t *testing.T) {
	root := t.TempDir()
	st := open(t, root)
	now := time.Now()
	batch := now.Add(-downloadLifetime - 2*time.Hour).UnixNano()
	if err := st.StartDownloads(batch, []backend.DownloadTask{
		{Chapter: 1, TaskID: "paused"}, {Chapter: 2, TaskID: "old"},
		{Chapter: 3, TaskID: "gone"}, {Chapter: 4, Manga: 44},
	}); err != nil {
		t.Fatal(err)
	}
	st = open(t, root)
	if !st.HasPendingDownloads() || len(st.DownloadHistory(now)) != 0 || len(st.DownloadMangaIDs(now)) != 0 {
		t.Fatal("lost a pending receipt or kept an expired legacy request")
	}
	files := map[int]backend.CompletedDownload{
		2: {Chapter: 2, TaskID: "old", CompletedAt: now.Add(-downloadLifetime - time.Hour).Unix()},
		4: {Chapter: 4, Manga: 44},
	}
	if done, err := st.SettleDownloads(now.UnixNano(), files, map[int]string{1: "paused"}, true); err != nil || len(done) != 0 || len(st.DownloadHistory(now)) != 0 {
		t.Fatalf("premature or expired completion: %v, %v", done, err)
	}
	st = open(t, root)
	files[1] = backend.CompletedDownload{Chapter: 1, TaskID: "paused", CompletedAt: now.Unix()}
	done, err := st.SettleDownloads(now.UnixNano(), files, nil, true)
	if err != nil || len(done) != 1 || !slices.Equal(done[0].Tasks, []backend.DownloadTask{{Chapter: 1, TaskID: "paused"}}) || st.HasPendingDownloads() {
		t.Fatalf("wrong completions after resuming: %v, %v", done, err)
	}
	if got := st.DownloadHistory(now); len(got) != 1 || got[0].TaskID != "paused" || got[0].Completed != now.Unix() {
		t.Fatalf("recent history = %+v", got)
	}
	if got := st.DownloadHistory(now.Add(downloadLifetime)); len(got) != 0 {
		t.Fatalf("late completion did not expire: %+v", got)
	}
}

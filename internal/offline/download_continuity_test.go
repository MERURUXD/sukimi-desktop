package offline

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestDownloadHistoryConfirmedReceiptFollowsSuccessor(t *testing.T) {
	root := t.TempDir()
	st := open(t, root)
	now := time.Now()
	batch := now.Add(-2 * time.Hour).UnixNano()
	at := now.Add(-time.Hour).Unix()
	if err := st.StartDownloads(batch, []backend.DownloadTask{{Chapter: 71, TaskID: "original"}}); err != nil {
		t.Fatal(err)
	}
	files := map[int]backend.CompletedDownload{71: {Chapter: 71, Manga: 7, TaskID: "original", CompletedAt: at}}
	if done, err := st.SettleDownloads(batch, files, nil, true); err != nil || len(done) != 1 {
		t.Fatalf("initial completion = %v, %v", done, err)
	}
	if err := st.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, st, 7, 71, "local page")
	st = open(t, root)
	check := func(id int) DownloadActivity {
		t.Helper()
		h := st.DownloadHistory(now)
		if len(h) != 1 || h[0].TaskID != "original" || h[0].Batch != batch || h[0].Completed != at || h[0].Chapter != id || st.HasPendingDownloads() {
			t.Fatalf("expected one settled receipt at %d, got %+v", id, h)
		}
		return h[0]
	}
	check(71)
	files[71] = backend.CompletedDownload{Chapter: 71, TaskID: "replacement"}
	if done, err := st.SettleDownloads(batch, files, map[int]string{81: "original"}, false); err != nil || len(done) != 0 {
		t.Fatalf("unverified move = %v, %v", done, err)
	}
	check(71)
	files[81] = backend.CompletedDownload{Chapter: 81, Manga: 8, Name: "New chapter", Title: "New book", TaskID: "original", CompletedAt: now.Unix()}
	if done, err := st.SettleDownloads(batch-1, files, nil, true); err != nil || len(done) != 0 {
		t.Fatalf("stale inventory = %v, %v", done, err)
	}
	check(71)
	files[91] = backend.CompletedDownload{Chapter: 91, Manga: 9, TaskID: "original"}
	if done, err := st.SettleDownloads(batch, files, nil, true); err != nil || len(done) != 0 {
		t.Fatalf("ambiguous receipts = %v, %v", done, err)
	}
	check(71)
	delete(files, 91)
	if done, err := st.SettleDownloads(batch, files, nil, true); err != nil || len(done) != 0 {
		t.Fatalf("repeated notice after merge = %v, %v", done, err)
	}
	st = open(t, root)
	if d := check(81); d.Manga != 8 || d.Title != "New book" || d.Name != "New chapter" || !st.Has(71) {
		t.Fatalf("lost successor metadata or original device copy: %+v", d)
	}
	if h := st.DownloadHistory(time.Unix(at, 0).Add(downloadLifetime)); len(h) != 0 {
		t.Fatalf("a merge extended history: %+v", h)
	}
}

func TestDownloadHistoryDelayedNoticeChecksReceipt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		first     string
		successor bool
		want      []backend.DownloadTask
	}{
		{"replaced", "first", false, []backend.DownloadTask{{Chapter: 72, TaskID: "last"}}},
		{"legacy replaced", "", false, []backend.DownloadTask{{Chapter: 72, TaskID: "last"}}},
		{"moved", "first", true, []backend.DownloadTask{{Chapter: 81, TaskID: "first"}, {Chapter: 72, TaskID: "last"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := open(t, t.TempDir())
			batch := time.Now().UnixNano()
			if err := st.StartDownloads(batch, []backend.DownloadTask{{Chapter: 71, TaskID: tc.first}, {Chapter: 72, TaskID: "last"}}); err != nil {
				t.Fatal(err)
			}
			files := map[int]backend.CompletedDownload{71: {Chapter: 71, TaskID: tc.first}}
			if done, err := st.SettleDownloads(batch, files, map[int]string{72: "last"}, true); err != nil || len(done) != 0 {
				t.Fatalf("premature notice = %v, %v", done, err)
			}
			files[71] = backend.CompletedDownload{Chapter: 71, TaskID: "other"}
			files[72] = backend.CompletedDownload{Chapter: 72, TaskID: "last"}
			if tc.successor {
				files[81] = backend.CompletedDownload{Chapter: 81, TaskID: tc.first}
			}
			done, err := st.SettleDownloads(batch, files, nil, true)
			if err != nil || len(done) != 1 || !slices.Equal(done[0].Tasks, tc.want) || st.HasPendingDownloads() {
				t.Fatalf("notice = %+v, %v, want %v", done, err, tc.want)
			}
		})
	}
}

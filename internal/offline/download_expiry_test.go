package offline

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// The process can remain running across the entire seven-day window.
// Do not rely on opening the store or a preceding write to prune requests.
func TestDownloadHistoryWakeAfterExpiry(t *testing.T) {
	for _, mode := range []string{"settle", "resubmit", "recover"} {
		t.Run(mode, func(t *testing.T) {
			st := open(t, t.TempDir())
			now := time.Now()
			old := now.Add(-downloadLifetime - time.Hour).UnixNano()
			rows := []DownloadActivity{
				{Batch: old, Chapter: 71, Manga: 7},
				{Batch: old, Chapter: 72, TaskID: "paused"},
			}
			if mode == "recover" {
				if err := st.own(); err != nil {
					t.Fatal(err)
				}
				if err := writeJSON(filepath.Join(st.dir, downloadFile), rows); err != nil {
					t.Fatal(err)
				}
				st.downloadErr = errors.New("volume temporarily unavailable")
				if err := st.RetryDownloadHistory(); err != nil {
					t.Fatal(err)
				}
			} else {
				st.downloads = rows
			}
			if mode == "resubmit" {
				if err := st.StartDownloads(now.UnixNano(), []backend.DownloadTask{{Chapter: 71, Manga: 7}}); err != nil {
					t.Fatal(err)
				}
			}
			files := map[int]backend.CompletedDownload{
				71: {Manga: 7, Chapter: 71},
				72: {Manga: 7, Chapter: 72, TaskID: "paused", CompletedAt: now.Unix()},
			}
			done, err := st.SettleDownloads(now.UnixNano(), files, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			got := st.DownloadHistory(time.Now())
			want := 1
			if mode == "resubmit" {
				want++
			}
			if len(got) != want || len(done) != want || st.HasPendingDownloads() {
				t.Fatalf("settled after wake: history=%+v notices=%+v", got, done)
			}
			for _, d := range got {
				if d.Chapter == 71 && d.Batch != now.UnixNano() || d.Chapter == 72 && d.Batch != old {
					t.Fatalf("wrong request claimed completion: %+v", d)
				}
			}
		})
	}
}

func TestDownloadHistoryUsesDeviceCommitTime(t *testing.T) {
	for _, delay := range []time.Duration{time.Hour, downloadLifetime + time.Hour} {
		t.Run(delay.String(), func(t *testing.T) {
			st := open(t, t.TempDir())
			if err := st.PutManga(work(), 1); err != nil {
				t.Fatal(err)
			}
			w, err := st.Begin(7, 71)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Add([]byte("test page")); err != nil {
				t.Fatal(err)
			}
			saved := time.Now().Add(-delay)
			if err := w.Commit(saved.Unix()); err != nil {
				t.Fatal(err)
			}
			if err := st.FinishDeviceDownload(DownloadActivity{Batch: saved.Add(-time.Minute).UnixNano(), Manga: 7, Chapter: 71}); err != nil {
				t.Fatal(err)
			}
			got := st.DownloadHistory(time.Now())
			if delay < downloadLifetime {
				if len(got) != 1 || got[0].Completed != saved.Unix() {
					t.Fatalf("history retry changed completion time: %+v, saved=%d", got, saved.Unix())
				}
			} else if len(got) != 0 || !st.Has(71) {
				t.Fatalf("expired activity returned or removed a readable chapter: %+v", got)
			}
		})
	}
}

package offline

import (
	"maps"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestDownloadLegacyMangaIDsSurviveReopenAndExpire(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	now := time.Now()
	batch := now.Add(-24 * time.Hour).UnixNano()
	tasks := []backend.DownloadTask{
		{Chapter: 11, Manga: 1}, {Chapter: 12, Manga: 1},
		{Chapter: 21, Manga: 2}, {Chapter: 31, Manga: 3, TaskID: "receipt"}, {Chapter: 41},
	}
	if err := s.StartDownloads(batch, tasks); err != nil {
		t.Fatal(err)
	}
	files := map[int]backend.CompletedDownload{21: {Chapter: 21, Manga: 2}}
	if _, err := s.SettleDownloads(batch, files, nil, false); err != nil {
		t.Fatal(err)
	}
	s = open(t, root)
	if got := s.DownloadMangaIDs(now); !maps.Equal(got, map[int]bool{1: true, 2: true}) {
		t.Fatalf("pending and confirmed books after restart: %v", got)
	}
	if got := s.DownloadMangaIDs(now.Add(downloadLifetime - time.Hour)); !maps.Equal(got, map[int]bool{2: true}) {
		t.Fatalf("pending requests should expire before their later confirmations: %v", got)
	}
	if got := s.DownloadMangaIDs(now.Add(downloadLifetime + time.Hour)); len(got) != 0 {
		t.Fatalf("expired books: %v", got)
	}
	if err := s.ClearDownloadHistory(); err != nil {
		t.Fatal(err)
	}
	if got := s.DownloadMangaIDs(now); !maps.Equal(got, map[int]bool{1: true}) {
		t.Fatalf("clearing history should keep only pending books: %v", got)
	}
}

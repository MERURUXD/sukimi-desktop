package suwayomi

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestCompletedDownloadsAcrossPagesAndOutsideLibrary(t *testing.T) {
	f := apitest.New("NONE")
	f.Mangas, f.Chapters = 202, 2
	f.FinishDownload(apitest.ChapterID(301, 2), false)
	s := librarySession(t, f)
	got, err := s.CompletedDownloads(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 203 || got[0].Chapter != 301002 || got[0].Manga != 301 || got[0].Name == "" || got[0].Cover == "" || got[0].CompletedAt != 0 || got[202].Chapter != 2001 || f.Requests("SavedChapters") != 2 {
		t.Fatalf("incomplete saved listing: %d items, %d calls", len(got), f.Requests("SavedChapters"))
	}
}

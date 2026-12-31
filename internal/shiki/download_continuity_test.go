package shiki_test

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestDownloadListingsPreserveReadingPosition(t *testing.T) {
	_, se := seeded(t)
	lib, err := se.Library(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m := byTitle(t, lib, "星海")
	d, err := se.StoredMangaDetail(t.Context(), m.ID)
	if err != nil || len(d.Chapters) < 2 {
		t.Fatalf("stored chapters = %+v, %v", d.Chapters, err)
	}
	const at = 1_770_000_000
	id := d.Chapters[1].ID
	if _, err := se.SaveProgress(t.Context(), backend.Progress{Chapter: id, Page: 4, At: at}); err != nil {
		t.Fatal(err)
	}
	list, err := se.DownloadListings(t.Context(), []int{m.ID})
	chs := list[m.ID]
	if err != nil || len(chs) < 2 || !chs[0].Read || chs[1].ID != id || chs[1].Read || chs[1].LastPage != 4 || chs[1].LastReadAt != at {
		t.Fatalf("lost reading state: %+v, %v", chs, err)
	}
}

package app

import (
	"os"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// Capture full Downloads pages at different widths and color schemes for design comparison. Run only when SUKIMI_DOWNLOADS_SHOTS names an output directory.
func TestDownloadsShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_DOWNLOADS_SHOTS")
	if dir == "" {
		t.Skip("Run only when exporting Downloads screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 6, 8
	var q []apitest.Download
	add := func(manga, from, to int, state string) {
		for k := from; k <= to; k++ {
			q = append(q, apitest.Download{Manga: manga, Chapter: apitest.ChapterID(manga, k), State: state})
		}
	}
	add(1, 1, 1, "DOWNLOADING")
	q[0].Progress = 0.38
	add(1, 2, 2, "ERROR")
	q[1].Tries = 3
	add(1, 3, 3, "QUEUED")
	add(2, 1, 2, "QUEUED")
	add(3, 1, 6, "QUEUED")
	add(4, 1, 1, "QUEUED")
	add(4, 2, 2, "ERROR")
	add(5, 1, 3, "FINISHED")
	add(6, 4, 4, "FINISHED")
	h.fake.SetQueue(q)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 6 })
	h.click(zh.NavDownloads())
	h.until("queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })

	shot := func(name string, w, hgt float32, dark bool) {
		h.tt.Resize(w, hgt)
		h.tt.SetDark(dark)
		settingsShot(t, h, dir, name)
	}
	shot("downloads-1280-dark", 1280, 820, true)
	shot("downloads-1280-light", 1280, 820, false)
	shot("downloads-900-dark", 900, 820, true)
	shot("downloads-2048-dark", 2048, 1000, true)
	h.click(zh.DownloadsGroupAccessible("虚构作品 1", 2))
	shot("downloads-2048-open-dark", 2048, 1000, true)
	shot("downloads-1280-open-dark", 1280, 820, true)
}

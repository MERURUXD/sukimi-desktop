package app

import (
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
	"slices"
	"testing"
)

func TestDownloadFinishedBookMenu(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replace bool
	}{
		{"only this book's finished tasks", false},
		{"different tasks with the same count", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Mangas, h.fake.Chapters = 3, 5
			queue := []apitest.Download{
				{Manga: 1, Chapter: 1001, State: "FINISHED"},
				{Manga: 2, Chapter: 2001, State: "FINISHED"},
				{Manga: 1, Chapter: 1002, State: "FINISHED"},
				{Manga: 2, Chapter: 2002, State: "FINISHED"},
				{Manga: 1, Chapter: 1004, State: "QUEUED"},
			}
			h.fake.SetQueue(queue)
			h.fake.SetDownloaded(1003, true)
			h.connect()
			h.until("library ready", func() bool { return len(h.a.mangas) == 3 })
			h.click(zh.NavDownloads())
			h.until("completed tasks in inventory", func() bool {
				q := h.a.downloads
				return q != nil && q.loaded && q.books.byID[1] != nil && len(q.books.byID[1].chapters) == 3 && q.books.byID[2] != nil && !q.loading
			})
			h.settle()
			q := h.a.downloads
			label, ok := findFocusableAccessContaining(h.tt, ui.RoleDisclosure, "虚构作品 1")
			if !ok {
				t.Fatal("missing book disclosure")
			}
			if tc.replace {
				if err := h.tt.Focus(label.Name); err != nil {
					t.Fatal(err)
				}
				h.tt.Key(ui.Shift, ui.KeyF10)
			} else if err := h.tt.RightClick(label.Name); err != nil {
				t.Fatal(err)
			}
			h.tt.Frame()
			if h.a.menu == nil || !h.tt.HasText(zh.DownloadsFinishedForBook(2)) {
				t.Fatal("completed work lost its group action after leaving the queue list")
			}
			h.click(zh.DownloadsServerDelete())
			if len(h.fake.DownloadWrites()) != 0 || !h.tt.HasText(zh.DownloadsGroupServerImpact()) {
				t.Fatal("expected confirmation with the effect on other devices")
			}
			if tc.replace {
				queue[2].Chapter = 1003
				h.fake.SetQueue(queue)
				h.a.loadDownloads()
				h.until("replacement queue", func() bool { return !q.loading && q.byChapter(1003) != nil })
			}
			h.tt.Advance(repeatClickTime)
			h.click(zh.DownloadsConfirmDelete(2))
			if tc.replace {
				h.until("stale selection blocked", func() bool { return h.tt.HasText(zh.DownloadsChanged()) || len(h.fake.DownloadWrites()) > 0 })
				if writes := h.fake.DownloadWrites(); len(writes) != 0 {
					t.Fatalf("stale menu deleted files: %v", writes)
				}
				return
			}
			h.until("only this group's files removed", func() bool {
				b := q.books.byID[1]
				return !h.a.downloadBusy() && b != nil && len(b.chapters) == 1
			})
			if got := h.fake.DownloadWrites(); len(got) != 1 || got[0].Op != "DeleteDownloads" || !slices.Equal(got[0].IDs, []int{1001, 1002}) {
				t.Fatalf("deleted %v", got)
			}
			if q.books.byID[1].chapters[0].preferred().Chapter != 1003 || !slices.Equal(queueIDs(h.fake.DownloadQueue()), []int{2001, 2002, 1004}) {
				t.Fatal("changed another file, book or waiting task")
			}
		})
	}
}

package app

import (
	"testing"
	"time"
)

// remakeThenWait changes something on screen shortly before the next click: a confirmation that
// has been up for a while must still take it.
func remakeThenWait(h *harness) {
	h.tt.Advance(time.Second)
	act(func() {})()
	h.tt.Frame()
	h.tt.Advance(100 * time.Millisecond)
}

func TestRepeatClickDoesNotRemoveFromLibrary(t *testing.T) {
	h := shelfHarness(t)
	h.click(zh.LibraryMultiSelect())
	h.click("虚构作品 2")
	h.settle()
	clickRepeatedly(h, zh.LibraryRemoveFromLibrary())
	if h.a.libraryWriting || h.fake.Requests("RemoveLibraryMangas") != 0 {
		t.Fatal("repeated clicks removed the title")
	}
	remakeThenWait(h)
	h.click(zh.LibraryConfirmRemoveFromLibrary())
	h.until("removed", func() bool { return h.fake.Requests("RemoveLibraryMangas") == 1 && !h.a.libraryWriting })
}

func TestRepeatClickDoesNotDeleteLocalCopy(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.a.detail.togglePicking()
	h.tt.Frame()
	h.click(zh.DetailChapterRowUnread("第 3 话"))
	h.settle()
	clickRepeatedly(h, zh.DetailDeleteLocalCopy())
	if !h.a.offlineHas(id) {
		t.Fatal("repeated clicks deleted the local copy")
	}
	remakeThenWait(h)
	h.click(zh.DetailConfirmDeleteLocalCopy())
	h.until("deleted", func() bool { return !h.a.offlineHas(id) })
}

func TestRepeatClickDoesNotRemoveBookmarks(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.tt.Resize(1280, 820)
	b.openBookmarks()
	b.startPicking(b.key(0, 4, 7), b.key(0, 1, 2))
	b.settle()
	clickRepeatedly(b.harness, zh.GalleryRemove())
	if !b.stage(pickConfirming)() || len(b.a.bookmarkGallery.raw) != 5 {
		t.Fatal("repeated clicks removed the bookmarks")
	}
	remakeThenWait(b.harness)
	b.click(zh.GalleryRemoveConfirm(2))
	b.until("removed", func() bool { return len(b.a.bookmarkGallery.raw) == 3 })
}

func TestRepeatClickDoesNotApplyReaderSettingsGlobally(t *testing.T) {
	h := readerHarness(t, "rtl", 2, row2)
	act(func() { h.a.setDouble(true) })()
	h.click(zh.ReaderSettings())
	h.until("panel with the override count", func() bool { return h.tt.HasText(zh.ReaderWorkOverrides(1)) })
	h.settle()
	clickRepeatedly(h, zh.ReaderApplyGlobal())
	if h.a.prefsDone != "" || !h.a.prefsConfirm {
		t.Fatalf("repeated clicks applied the settings globally: done %q, asking %v", h.a.prefsDone, h.a.prefsConfirm)
	}
	remakeThenWait(h)
	h.click(zh.ReaderApplyGlobal())
	h.until("applied", func() bool { return h.a.prefsDone == prefsApplied })
}

func TestRepeatClickDoesNotForgetMissingDownloads(t *testing.T) {
	h, c := missingFilesHarness(t, false)
	clickRepeatedly(h, zh.DownloadsMissingForget())
	if _, forgets := c.calls(); forgets != 0 || !h.a.downloads.forgetAsk {
		t.Fatalf("repeated clicks forgot %d times", forgets)
	}
	remakeThenWait(h)
	h.click(zh.DownloadsMissingConfirm())
	waitDownload(h, zh.DownloadsCommandForgetSuccess())
}

package app

import (
	"image"
	"image/color"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func init() { downloadsPoll = 20 * time.Millisecond }

func TestDownloadsGroupedAndRefreshed(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	// Failures get one card per chapter. Active and queued chapters share the Queue, grouped by work: work 1 has one active chapter, and works 2 and 3 have two each.
	var got []string
	for _, r := range h.a.downloads.listRows(1) {
		switch r.kind {
		case dlQueueSection:
			got = append(got, string(r.state)+":"+itoa(r.count))
		case dlQueueCells:
			k := r.cells[0]
			got = append(got, "m"+itoa(k.manga)+"×"+itoa(len(h.a.downloads.chapters(k))))
		}
	}
	if want := "error:1 m1×1 queued:5 m1×1 m2×2 m3×2"; joinWords(got) != want {
		t.Errorf("Groups %q, want %q", joinWords(got), want)
	}
	if !h.tt.HasText(zh.DownloadsStatusDownloading(1) + " · " + zh.DownloadsStatusQueued(4) + " · " + zh.DownloadsStatusFailed(1)) {
		t.Errorf("Unexpected status row; visible text %q", h.tt.Texts())
	}
	if !h.tt.HasText(zh.NavPendingDownloads(5)) {
		t.Error("The Downloads sidebar item does not show the chapter count")
	}
	q := apitest.FakeQueue(3)
	q[2].State = "FINISHED"
	h.fake.SetQueue(q)
	h.until("refetch", func() bool { return h.a.downloads.counts()[backend.DownloadFinished] == 1 })
}

func TestDownloadsEnglishQueueBehavior(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("downloads queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	h.tt.SetLocale("en")
	h.a.shell.locale = func() string { return "en" }

	for _, text := range []string{
		"Failed",
		"Queue",
		"1 chapter downloading · 4 chapters queued · 1 chapter failed",
		"Download failed after 3 retries",
	} {
		if !h.tt.HasText(text) {
			t.Errorf("English download queue is missing %q; text %q", text, h.tt.Texts())
		}
	}
	if got := h.a.downloads.listRows(1)[1]; got.state != backend.DownloadFailed || got.count != 1 {
		t.Fatalf("first download group = %+v, want one failed chapter", got)
	}
	h.click("More")
	if !h.tt.HasText("Clear queue (4 chapters)") || !h.tt.HasText("Retry all failed downloads") {
		t.Fatalf("English download menu is incomplete; text %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)

	h.click("Pause all")
	waitDownload(h, "Downloads paused")
	if !h.tt.HasText("Resume all") {
		t.Fatalf("paused English queue has no resume action; text %q", h.tt.Texts())
	}
	h.click("Resume all")
	waitDownload(h, "Downloads resumed")
	if !h.tt.HasText("Pause all") {
		t.Fatalf("resumed English queue has no pause action; text %q", h.tt.Texts())
	}

	h.fake.SetQueue([]apitest.Download{})
	h.until("empty English download queue", func() bool {
		return len(h.a.downloads.queue) == 0 && len(h.a.downloads.books.rows) == 1 &&
			h.tt.HasText("1 title") && h.tt.HasText("2 chapters") && !h.tt.HasText("Pause all") &&
			!h.tt.HasText("Resume all") && !h.tt.HasText("Queue is empty") && !h.tt.HasText("No downloads yet")
	})
	if h.tt.HasText("Select chapters on a manga page") {
		t.Fatalf("empty queue repeats the how-to text; text %q", h.tt.Texts())
	}
}

func joinWords(s []string) string {
	out := ""
	for i, w := range s {
		if i > 0 {
			out += " "
		}
		out += w
	}
	return out
}

// Download commands finishing on pages such as Library must keep polling alive, or download state freezes on Home and Updates.
func TestDownloadsPollingContinuesOutsidePages(t *testing.T) {
	oldPoll, oldIdle := downloadsPoll, downloadsIdlePoll
	downloadsPoll, downloadsIdlePoll = 5*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { downloadsPoll, downloadsIdlePoll = oldPoll, oldIdle })

	h := newHarness(t, "NONE", nil, "")
	h.fake.Queue = []apitest.Download{}
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.click(zh.NavDownloads())
	h.until("Downloads page", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	q := h.a.downloads
	h.click(zh.NavLibrary())
	h.until("Library page", func() bool { return h.a.section == sectionLib })

	// After the command finishes outside Downloads, the app schedules its own next poll. Drive only the app's scheduleDownloads here.
	q.loading, q.command, q.err = false, nil, nil
	before := h.fake.Requests("Downloads")
	h.a.scheduleDownloads(q)
	h.until("next scheduled poll after leaving the Downloads page", func() bool { return h.fake.Requests("Downloads") > before })
}

// Downloads uses the same NSFW cover blur as elsewhere, including marked works and out-of-library works from marked sources. Shift+H temporarily reveals them.
func TestDownloadsCoverBlursNSFW(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	checker := makeTestPNG(t, func(x, y int) color.RGBA {
		if (x/2+y/2)%2 == 0 {
			return color.RGBA{255, 255, 255, 255}
		}
		return color.RGBA{0, 0, 0, 255}
	})
	h.fake.CoverImage = func(int) []byte { return checker }
	// Mark work 1 NSFW manually. Work 2 belongs to source 3, which is marked NSFW as a whole. Work 3 is unmarked.
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)), "1")
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("3")), "1")
	h.fake.SetQueue([]apitest.Download{
		{Manga: 1, Chapter: apitest.ChapterID(1, 1), State: "QUEUED"},
		{Manga: 2, Chapter: apitest.ChapterID(2, 1), State: "QUEUED"},
		{Manga: 3, Chapter: apitest.ChapterID(3, 1), State: "QUEUED"},
	})
	h.connect()
	h.until("library and marks", func() bool { return len(h.a.mangas) == 3 && h.a.marksReady(marks.NSFW) })
	// Remove work 2 from Library so its source can be identified only from the download queue.
	h.a.mangas = slices.DeleteFunc(h.a.mangas, func(m *manga) bool { return m.id == 2 })
	delete(h.a.strays, 2)
	h.a.libraryRev++
	h.click(zh.NavDownloads())
	h.until("cover", func() bool {
		if h.a.downloads == nil || !h.a.downloads.loaded {
			return false
		}
		for _, id := range []int{1, 2, 3} {
			if m := h.a.mangaRef(id, "", ""); m.image == nil {
				return false
			}
		}
		return true
	})
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	// Cover sits to the left of the title: 36x50 with a 14-DIP gap, centered in a 60-DIP row.
	sharp := func(img *image.RGBA, title string) int {
		r, ok := h.tt.Find(title)
		if !ok {
			t.Fatalf("Could not find %q; visible text %q", title, h.tt.Texts())
		}
		s := h.a.scale
		x0, x1 := int((r.X-14-36+4)*s), int((r.X-14-4)*s)
		y0, y1 := int((r.Y)*s), int((r.Y+35)*s)
		sum := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				a, b := img.RGBAAt(x, y), img.RGBAAt(x+1, y)
				sum += max(int(a.R), int(b.R)) - min(int(a.R), int(b.R))
			}
		}
		return sum
	}
	h.settle()
	blurred := h.tt.Image()
	clean := sharp(blurred, "虚构作品 3")
	if clean == 0 {
		t.Fatal("Unmarked cover was not rendered")
	}
	for _, title := range []string{"虚构作品 1", "虚构作品 2"} {
		if got := sharp(blurred, title); got*4 > clean {
			t.Errorf("Download cover for %s was not blurred: sharpness %d, unblurred sharpness %d", title, got, clean)
		}
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	h.settle()
	shown := h.tt.Image()
	for _, title := range []string{"虚构作品 1", "虚构作品 2"} {
		if got := sharp(shown, title); got*2 < clean {
			t.Errorf("Download cover for %s remained blurred after Shift+H: sharpness %d, unblurred sharpness %d", title, got, clean)
		}
	}
}

// Group multiple chapters into one work card and expand it to see them. Move the entire group to the front without reordering it; removing it affects only this work.
// With multiple failures, retry all next to the group heading. Wide windows show two cards side by side.
func TestDownloadGroupActionsAndWideColumns(t *testing.T) {
	h := downloadHarness(t)
	group := func(manga, n int) string { return zh.DownloadsGroupAccessible(apitest.FakeManga(manga).Title, n) }
	sub := downloadRowLabel(apitest.Download{Manga: 3, Chapter: 3002, State: "QUEUED"})
	if _, ok := h.tt.Find(sub); ok {
		t.Fatal("Child rows were visible before the manga group was expanded")
	}
	h.click(group(3, 2))
	h.until("expand", func() bool { _, ok := h.tt.Find(sub); return ok })

	h.tt.Resize(2048, 1000)
	h.settle()
	single, _ := h.tt.Find(downloadRowLabel(apitest.Download{Manga: 1, Chapter: 1001, State: "DOWNLOADING"}))
	beside, _ := h.tt.Find(group(2, 2))
	if beside.X <= single.X+single.W/2 || max(beside.Y-single.Y, single.Y-beside.Y) > 1 {
		t.Errorf("Title 2 was not positioned to the right of title 1 in the wide window: %+v and %+v", beside, single)
	}
	h.tt.Resize(1280, 820)
	h.settle()

	if err := h.tt.RightClick(group(3, 2)); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.DownloadsMoveAllToTop())
	waitDownload(h, zh.DownloadsCommandTopSuccess())
	if got := queueIDs(h.fake.DownloadQueue()); !slices.Equal(got[:2], []int{3001, 3002}) {
		t.Fatalf("Queue after moving the whole title to the top: %v; want 3001 and 3002 first", got)
	}

	if err := h.tt.RightClick(group(2, 2)); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.DownloadsRemoveAllFromQueue())
	waitDownload(h, zh.DownloadsCommandRemoveSuccess())
	if got := queueIDs(h.fake.DownloadQueue()); slices.Contains(got, 2001) || slices.Contains(got, 2002) || !slices.Contains(got, 3001) {
		t.Fatalf("Queue after removing all chapters: %v", got)
	}

	h.fake.SetQueue([]apitest.Download{
		{Manga: 1, Chapter: 1001, State: "ERROR"},
		{Manga: 2, Chapter: 2001, State: "ERROR"},
		{Manga: 3, Chapter: 3001, State: "QUEUED"},
	})
	h.until("two chapters failed", func() bool { return h.tt.HasText(zh.DownloadsRetryAllFailed()) })
	h.click(zh.DownloadsRetryAllFailed())
	waitDownload(h, zh.DownloadsCommandRetrySuccess())
	if h.tt.HasText(zh.CommonSectionGroup(zh.DownloadsGroupFailed())) {
		t.Fatal("Some groups were still failed after retrying all")
	}
}

func TestDownloadGroupExpandedSuppressesSummaryAndAligns(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetQueue([]apitest.Download{
		{Manga: 1, Chapter: 1002, State: "DOWNLOADING"},
		{Manga: 2, Chapter: 2001, State: "QUEUED"},
		{Manga: 2, Chapter: 2002, State: "QUEUED"},
	})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	singleCh, ok := h.tt.Find(h.a.downloads.byChapter(1002).name)
	if !ok {
		t.Fatal("missing single-chapter name")
	}
	groupCh, ok := h.tt.Find(h.a.downloads.byChapter(2001).name)
	if !ok {
		t.Fatal("missing group current-chapter name")
	}
	if max(singleCh.X-groupCh.X, groupCh.X-singleCh.X) > 1 {
		t.Errorf("single-chapter and multi-chapter chapter name X misaligned: %+v vs %+v", singleCh, groupCh)
	}
	group := zh.DownloadsGroupAccessible(apitest.FakeManga(2).Title, 2)
	h.click(group)
	h.until("expanded", func() bool {
		_, ok := h.tt.Find(downloadRowLabel(apitest.Download{Manga: 2, Chapter: 2002, State: "QUEUED"}))
		return ok
	})
	// Expanded group header should suppress the repeated current-chapter summary in the middle column
	// while the child row for ch 2001 appears below the header.
	child2001, ok := h.tt.Find(downloadRowLabel(apitest.Download{Manga: 2, Chapter: 2001, State: "QUEUED"}))
	if !ok {
		t.Fatal("missing expanded child ch 2001")
	}
	header, ok := h.tt.Find(group)
	if !ok {
		t.Fatal("Group title missing after expansion")
	}
	name, ok := h.tt.Find(h.a.downloads.byChapter(2001).name)
	if !ok || name.Y < child2001.Y || name.Y >= child2001.Y+child2001.H {
		t.Fatalf("Chapter names should only appear in child rows when expanded: %+v, child row %+v", name, child2001)
	}
	if child2001.Y <= header.Y+header.H-1 {
		t.Errorf("ch 2001 child row should appear below header, got %+v vs header %+v", child2001, header)
	}
}

func TestDownloadsFinishedRowKeyboardAccessibility(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 4
	finished := apitest.Download{Manga: 2, Chapter: apitest.ChapterID(2, 1), State: "FINISHED"}
	failed := apitest.Download{Manga: 1, Chapter: apitest.ChapterID(1, 2), State: "ERROR", Tries: 3}
	// A legacy queue remains usable when the completed inventory fails.
	h.fake.SetFailOperation("SavedChapters", true)
	h.fake.SetQueue([]apitest.Download{failed, finished})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavDownloads())
	h.until("queue", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })

	finishedLabel := downloadRowLabel(finished)
	failedLabel := downloadRowLabel(failed)

	if _, ok := h.tt.AccessByRole(ui.RoleListItem, finishedLabel); !ok {
		t.Fatalf("finished download row missing RoleListItem with label %q", finishedLabel)
	}

	tabTo := func(role ui.AccessRole, label string) ui.AccessInfo {
		t.Helper()
		for range 80 {
			h.tt.Key(0, ui.KeyTab)
			for _, a := range h.tt.AccessAll() {
				if a.Focused && a.Role == role && a.Name == label {
					return a
				}
			}
		}
		t.Fatalf("Tab never reached %v %q", role, label)
		return ui.AccessInfo{}
	}

	// Tab focuses the finished row and FocusWithin reveals its trailing more-actions button.
	info := tabTo(ui.RoleListItem, finishedLabel)
	if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("focused finished download row has empty bounds: %+v", info.Bounds)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, zh.DownloadsMoreActions()); !ok {
		t.Fatalf("focusing finished row did not reveal %q button", zh.DownloadsMoreActions())
	}

	// Pressing Enter on the nested more-actions button opens the menu instead of being swallowed by the row.
	tabTo(ui.RoleButton, zh.DownloadsMoreActions())
	h.tt.Key(0, ui.KeyEnter)
	if h.a.screen == screenReader {
		t.Fatal("Enter on finished row's more-actions button was swallowed and opened the reader")
	}
	if !h.tt.HasText(zh.DownloadsStartReading()) || !h.tt.HasText(zh.CommonViewDetails()) {
		t.Fatalf("Enter on more-actions button did not open actions menu; texts=%q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	tabTo(ui.RoleListItem, finishedLabel)

	// Context menu shortcuts (Menu and Shift+F10) open the finished row menu.
	h.tt.Key(0, ui.KeyContextMenu)
	if !h.tt.HasText(zh.DownloadsStartReading()) || !h.tt.HasText(zh.CommonViewDetails()) {
		t.Fatalf("ContextMenu on finished row did not open actions menu; texts=%q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Key(ui.Shift, ui.KeyF10)
	if !h.tt.HasText(zh.DownloadsStartReading()) {
		t.Fatalf("Shift+F10 on finished row did not open actions menu; texts=%q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)

	// Enter opens the finished chapter once without double activation.
	pagesBefore := h.fake.Requests("ChapterPages")
	h.tt.Key(0, ui.KeyEnter)
	h.until("reader opened via Enter", func() bool {
		return h.a.screen == screenReader && h.tt.HasText(joinDot(apitest.FakeManga(2).Title, "第 1 话"))
	})
	if got := h.fake.Requests("ChapterPages") - pagesBefore; got != 1 {
		t.Errorf("Enter on finished download row triggered %d ChapterPages requests, want 1", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("returned to Downloads", func() bool { return h.a.screen == screenMain && h.a.section == sectionDownload })

	// Space activates on key release (not press) and opens the chapter once.
	tabTo(ui.RoleListItem, finishedLabel)
	pagesBefore = h.fake.Requests("ChapterPages")
	h.tt.KeyPress(0, ui.KeySpace)
	h.tt.Frame()
	if h.a.screen == screenReader {
		t.Fatal("Space keydown opened the reader before key release")
	}
	h.tt.KeyRelease(0, ui.KeySpace)
	h.tt.Frame()
	h.until("reader opened via Space", func() bool {
		return h.a.screen == screenReader && h.tt.HasText(joinDot(apitest.FakeManga(2).Title, "第 1 话"))
	})
	if got := h.fake.Requests("ChapterPages") - pagesBefore; got != 1 {
		t.Errorf("Space on finished download row triggered %d ChapterPages requests, want 1", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("returned to Downloads", func() bool { return h.a.screen == screenMain && h.a.section == sectionDownload })

	// Failed row keeps Enter-to-retry behavior.
	tabTo(ui.RoleListItem, failedLabel)
	h.tt.Key(0, ui.KeyEnter)
	waitDownload(h, zh.DownloadsCommandRetrySuccess())
}

func TestDownloadsHideBarBeforeInitialLoad(t *testing.T) {
	oldPoll, oldIdle := downloadsPoll, downloadsIdlePoll
	downloadsPoll, downloadsIdlePoll = time.Hour, time.Hour
	t.Cleanup(func() { downloadsPoll, downloadsIdlePoll = oldPoll, oldIdle })

	cases := []struct {
		name   string
		w, h   float32
		dark   bool
		locale string
	}{
		{name: "860x720-light-zh", w: 860, h: 720, dark: false, locale: "zh-Hans"},
		{name: "1100x720-dark-zh", w: 1100, h: 720, dark: true, locale: "zh-Hans"},
		{name: "860x720-light-en", w: 860, h: 720, dark: false, locale: "en"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Mangas = 3
			h.fake.SetQueue([]apitest.Download{})
			h.fake.SetDownloaded(2001, false)
			h.fake.SetDownloaded(2002, false)
			h.tt.Resize(tc.w, tc.h)
			if tc.dark {
				h.tt.SetDark(true)
			}
			h.tt.Frame()
			m := locales.In(tc.locale)

			var once sync.Once
			rawRelease := h.fake.Hold("Downloads")
			releaseInventory := h.fake.Hold("SavedChapters")
			defer releaseInventory()
			release := func() { once.Do(rawRelease) }
			t.Cleanup(release)

			h.connect()
			h.until("library", func() bool { return len(h.a.mangas) == 3 })
			if tc.locale != "zh-Hans" {
				h.tt.SetLocale(tc.locale)
				h.a.shell.locale = func() string { return tc.locale }
				h.tt.Frame()
			}
			h.click(m.NavDownloads())
			h.until("initial loading", func() bool {
				return h.a.section == sectionDownload && h.a.downloads != nil && !h.a.downloads.loaded && h.a.downloads.err == nil
			})
			h.settle()

			// State 1: initial loading (!q.loaded && q.err == nil).
			if h.tt.HasText(m.DownloadsQueueEmpty()) {
				t.Errorf("initial loading should not show %q; texts=%q", m.DownloadsQueueEmpty(), h.tt.Texts())
			}
			if _, ok := h.tt.AccessByRole(ui.RoleButton, m.DownloadsResumeAll()); ok {
				t.Errorf("initial loading should not show %q before any queue is known", m.DownloadsResumeAll())
			}
			if _, ok := h.tt.AccessByRole(ui.RoleButton, m.DownloadsMore()); !ok {
				t.Errorf("initial loading should keep %q button", m.DownloadsMore())
			}
			if h.tt.HasText(m.DownloadsEmptyTitle()) {
				t.Errorf("initial loading should not show empty block %q", m.DownloadsEmptyTitle())
			}

			// State 2: initial load failure (!q.loaded && q.err != nil).
			h.fake.FailDownload("Downloads", 1)
			release()
			h.until("initial load failed", func() bool {
				return h.a.downloads != nil && !h.a.downloads.loaded && !h.a.downloads.loading && h.a.downloads.err != nil
			})
			h.settle()

			if !h.tt.HasText(m.CommonRetry()) {
				t.Errorf("initial load failure should show retry button %q; texts=%q", m.CommonRetry(), h.tt.Texts())
			}
			if h.tt.HasText(m.DownloadsQueueEmpty()) {
				t.Errorf("initial load failure should not show %q; texts=%q", m.DownloadsQueueEmpty(), h.tt.Texts())
			}
			if _, ok := h.tt.AccessByRole(ui.RoleButton, m.DownloadsResumeAll()); ok {
				t.Errorf("initial load failure should not show %q before any queue is known", m.DownloadsResumeAll())
			}
			if _, ok := h.tt.AccessByRole(ui.RoleButton, m.DownloadsMore()); !ok {
				t.Errorf("initial load failure should keep %q button", m.DownloadsMore())
			}
			if h.tt.HasText(m.DownloadsEmptyTitle()) {
				t.Errorf("initial load failure should not show empty block %q", m.DownloadsEmptyTitle())
			}

			// State 3: retry succeeds with an empty queue (q.loaded && len(q.queue) == 0).
			h.click(m.CommonRetry())
			h.until("retry loaded empty queue", func() bool {
				return h.a.downloads != nil && h.a.downloads.loaded && !h.a.downloads.loading && h.a.downloads.err == nil
			})
			// Queue completion does not establish that there are no saved books.
			if h.tt.HasText(m.DownloadsEmptyTitle()) {
				t.Error("announced an empty collection before the inventory arrived")
			}
			releaseInventory()
			h.until("empty inventory confirmed", func() bool {
				c := &h.a.downloads.collection
				return c.byChapter != nil && !c.loading
			})
			h.settle()

			if h.tt.HasText(m.DownloadsQueueEmpty()) || h.hasNamed(m.DownloadsPauseAll()) || h.hasNamed(m.DownloadsResumeAll()) {
				t.Errorf("an empty library needs one empty state and no queue controls; texts=%q", h.tt.Texts())
			}
			if !h.tt.HasText(m.DownloadsEmptyTitle()) {
				t.Errorf("loaded empty queue should show %q; texts=%q", m.DownloadsEmptyTitle(), h.tt.Texts())
			}
			if _, ok := h.tt.AccessByRole(ui.RoleButton, m.DownloadsMore()); !ok {
				t.Errorf("loaded empty queue should keep %q button", m.DownloadsMore())
			}
			if h.tt.HasText(m.CommonRetry()) {
				t.Errorf("loaded empty queue should clear error banner; texts=%q", h.tt.Texts())
			}

			// A refresh failure still leaves the overflow menu and Retry available.
			h.fake.FailDownload("Downloads", 1)
			h.a.loadDownloads()
			h.until("refresh failed after load", func() bool {
				return h.a.downloads != nil && h.a.downloads.loaded && !h.a.downloads.loading && h.a.downloads.err != nil
			})
			h.settle()

			if !h.tt.HasText(m.CommonRetry()) {
				t.Errorf("refresh failure should show retry button %q; texts=%q", m.CommonRetry(), h.tt.Texts())
			}
			if h.tt.HasText(m.DownloadsQueueEmpty()) || h.hasNamed(m.DownloadsPauseAll()) || h.hasNamed(m.DownloadsResumeAll()) {
				t.Errorf("refresh failure should not revive idle queue controls; texts=%q", h.tt.Texts())
			}
			if _, ok := h.tt.AccessByRole(ui.RoleButton, m.DownloadsMore()); !ok {
				t.Errorf("refresh failure after initial load should keep %q button visible", m.DownloadsMore())
			}
		})
	}

	t.Run("downloadsStatus-unloaded-empty-string", func(t *testing.T) {
		a := &app{cfg: &config{}, nsfwRevealed: true}
		q := &downloads{}
		tt := ui.NewTester(func() { a.downloadsStatus(q) }, 400, 60)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()
		if tt.HasText(zh.DownloadsQueueEmpty()) {
			t.Errorf("unloaded downloadsStatus should not fall back to %q; texts=%q", zh.DownloadsQueueEmpty(), tt.Texts())
		}
		q.loaded = true
		touch()
		tt.Frame()
		if !tt.HasText(zh.DownloadsQueueEmpty()) {
			t.Errorf("loaded empty downloadsStatus should show %q; texts=%q", zh.DownloadsQueueEmpty(), tt.Texts())
		}
	})
}

package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// Default fake reading state: work 1 at chapter 2 page 3, work 2 finished its first two chapters, and work 3 at chapter 1 page 3.
func historyHarness(t *testing.T, setup func(f *apitest.Server)) *harness {
	t.Helper()
	// Fake read times are 7, 14, and 21 hours ago. At an early-morning wall-clock start they all fall on Yesterday, so fix the start at noon.
	y, mo, d := time.Now().Date()
	h := newHarnessAt(t, "NONE", nil, "", nil, time.Date(y, mo, d, 12, 0, 0, 0, time.Local))
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 3, 3
	h.a.cfg.Reading = "ltr"
	if setup != nil {
		setup(h.fake)
	}
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavHistory())
	h.until("history list", func() bool { return h.a.history != nil && !h.a.history.loading })
	return h
}

func historyShown(h *harness) []string {
	var out []string
	for _, g := range h.a.history.build(testerNow(h.tt)).days {
		for _, r := range g.entries {
			out = append(out, "m"+itoa(r.r.manga)+":"+itoa(r.r.id))
		}
	}
	return out
}

func TestHistoryOneRowPerMangaPerDay(t *testing.T) {
	h := historyHarness(t, nil)
	want := []string{"m1:1002", "m2:2002", "m3:3001"}
	if got := historyShown(h); !slices.Equal(got, want) {
		t.Errorf("History = %q, want %q", got, want)
	}
	// The second line shows only chapter and progress; the time and other works read that day go on the smaller line.
	for _, s := range []string{joinDot("第 2 话", zh.HistoryReadPage(3)), joinDot("第 2 话", zh.HistoryFinished())} {
		if !h.tt.HasText(s) {
			t.Errorf("Missing %s; UI text: %q", s, h.tt.Texts())
		}
	}
	if !slices.ContainsFunc(h.tt.Texts(), func(x string) bool { return strings.HasSuffix(x, " · "+zh.HistoryReadMore(1)) }) {
		t.Errorf("Secondary text line did not show time followed by a middle dot and %s; UI text: %q", zh.HistoryReadMore(1), h.tt.Texts())
	}
	h.typeInto(zh.HistorySearch(), "作品 3")
	h.tt.Frame()
	if got := historyShown(h); !slices.Equal(got, []string{"m3:3001"}) {
		t.Errorf("Unexpected history after search: %q", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.history.query != "" {
		t.Error("Esc did not clear the search")
	}
}

func TestHistorySearchEmptyKeepsClearAction(t *testing.T) {
	h := historyHarness(t, nil)
	const query = "此处没有这部漫画"
	h.typeInto(zh.HistorySearch(), query)
	h.until("No matching titles", func() bool { return h.tt.HasText(zh.CommonNoSearchResults()) })
	if h.tt.HasText("切回「全部」") {
		t.Fatalf("Offered to switch to All while All was already selected: %q", h.tt.Texts())
	}
	status, ok := h.tt.AccessByRole(ui.RoleStatus, zh.CommonNoSearchResults())
	if !ok {
		t.Fatal("missing empty search status")
	}
	if _, ok := tabToAccessContaining(t, h.tt, 32, func(n ui.AccessInfo) bool {
		return n.Role == ui.RoleButton && n.Name == zh.CommonClearSearch() && n.Bounds.Y >= status.Bounds.Y+status.Bounds.H
	}); !ok {
		t.Fatal("cannot reach the clear action below the search status")
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("history entries restored", func() bool { return h.a.history.query == "" && len(historyShown(h)) == 3 })
}

func TestHistoryRespectsWebHidden(t *testing.T) {
	far := int64(4_000_000_000)
	h := historyHarness(t, func(f *apitest.Server) {
		f.SetHiddenHistory(map[int]int64{apitest.ChapterID(2, 1): far, apitest.ChapterID(2, 2): far})
	})
	if got := historyShown(h); !slices.Equal(got, []string{"m1:1002", "m3:3001"}) {
		t.Errorf("Removed entries are still visible: %q", got)
	}
	h = historyHarness(t, func(f *apitest.Server) {
		f.SetHiddenHistory(map[int]int64{apitest.ChapterID(2, 2): far})
		f.NoUser = true
	})
	if got := historyShown(h); len(got) != 3 {
		t.Errorf("Unexpected history without a known account: %q", got)
	}
}

func TestHistoryContinueAndBack(t *testing.T) {
	h := historyHarness(t, nil)
	h.click("虚构作品 1")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 2 话") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to History", func() bool { return h.a.screen == screenMain && h.a.section == sectionHistory })
}

func TestHistoryMenuOpensDetailAndReturns(t *testing.T) {
	h := historyHarness(t, nil)
	if err := h.tt.RightClick("虚构作品 3"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if !h.tt.HasText(zh.HistoryHide()) {
		t.Fatalf("Menu did not open; UI text: %q", h.tt.Texts())
	}
	h.click(zh.CommonViewDetails())
	h.until("detail page", func() bool {
		return h.a.detail != nil && h.a.detail.m.id == 3 && h.tt.HasText(zh.DetailBackTo(zh.NavHistory()))
	})
	if h.a.menu != nil {
		t.Error("The menu stayed open after an item was selected")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to History", func() bool { return h.a.section == sectionHistory && h.a.detail == nil })
}

func TestHistoryMenuClosesOnEscape(t *testing.T) {
	h := historyHarness(t, nil)
	if err := h.tt.RightClick("虚构作品 1"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.menu != nil {
		t.Error("Esc did not close the menu")
	}
}

func TestHistoryCoverOpensDetailAndFliesBack(t *testing.T) {
	heavyTest(t)
	h := historyHarness(t, nil)
	setPrefs(h.tt, ui.Preferences{TextScale: 1}) // Tests default to reduced motion; enable cover flight here.
	if _, ok := h.tt.Find(zh.HistoryOpenTitle("虚构作品 1")); !ok {
		t.Error("An unfinished title had no Continue Reading button")
	}
	if _, ok := h.tt.Find(zh.HistoryOpenTitle("虚构作品 2")); ok {
		t.Error("A finished title had a Continue Reading button")
	}
	h.click(zh.FeedDetailsFor("虚构作品 3"))
	h.until("detail page", func() bool {
		return h.a.detail != nil && h.a.detail.m.id == 3 && h.tt.HasText(zh.DetailBackTo(zh.NavHistory()))
	})
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if f := h.a.flight; h.a.section != sectionHistory || f == nil || f.section != sectionHistory || f.to.W != feedCoverW {
		t.Fatalf("Cover did not fly back to History: %v %+v", h.a.section, f)
	}
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if h.a.flight != nil {
		t.Error("The cover remained after its flight finished")
	}
}

func TestHistoryHoverRemove(t *testing.T) {
	h := historyHarness(t, nil)
	h.click(zh.HistoryHideTitle("虚构作品 3"))
	h.until("removal", func() bool { return !slices.Contains(historyShown(h), "m3:3001") })
}

// If progress changes elsewhere while History is open, mark it stale and refresh immediately rather than waiting to reopen History.
func TestHistoryReloadsWhileShownAfterChange(t *testing.T) {
	h := historyHarness(t, nil)
	reqs := h.fake.Requests("History")
	c := h.fake.ChapterState(apitest.ChapterID(2, 3))
	c.LastReadAt, c.LastPage = testerNow(h.tt).Add(time.Minute).Unix(), 1
	h.fake.SetChapter(c.ID, c)
	h.post(func() {
		h.a.changes.Change = backend.Change{Manga: []int{2}}
		h.a.applyChanges()
	})
	h.until("history refetched", func() bool {
		return h.fake.Requests("History") > reqs && !h.a.history.loading && slices.Contains(historyShown(h), "m2:2003")
	})
}

// If midnight passes while History is open, Today becomes Yesterday without reopening the page.
func TestHistoryDayLabelsTurnAtMidnight(t *testing.T) {
	h := historyHarness(t, nil)
	h.settle()
	if !h.hasTextLike(zh.FormatToday(), "") {
		t.Fatalf("Today was missing at the start; UI text: %q", h.tt.Texts())
	}
	now := testerNow(h.tt)
	h.tt.Advance(localDay(now).AddDate(0, 0, 1).Sub(now) + time.Minute)
	h.tt.Frame()
	if h.hasTextLike(zh.FormatToday(), "") || !h.hasTextLike(zh.FormatYesterday(), "") {
		t.Fatalf("The date did not change after midnight; UI text: %q", h.tt.Texts())
	}
}

func TestHistoryRowKeyboardAndNestedActions(t *testing.T) {
	// Make work 1's latest history entry its final chapter (chapter 3) so opening it does not prefetch a next chapter.
	h := historyHarness(t, func(f *apitest.Server) {
		c := f.ChapterState(apitest.ChapterID(1, 3))
		c.LastReadAt = f.Now.Add(-time.Minute).Unix()
		c.LastPage = 0
		f.SetChapter(c.ID, c)
	})
	firstRowLabel := func() (string, *read) {
		t.Helper()
		now := testerNow(h.tt)
		b := h.a.history.build(now)
		if len(b.days) == 0 || len(b.days[0].entries) == 0 {
			t.Fatalf("missing history entries: %+v", b.days)
		}
		day := b.days[0].date
		r := b.days[0].entries[0].r
		at := time.Unix(r.at, 0).In(now.Location()).Format("15:04")
		return zh.HistoryEntryLabel(r.title, r.name, readStat(zh, r), feedDayLabel(zh, day, now, true), at), r
	}
	rowLabel, r := firstRowLabel()

	if _, ok := h.tt.AccessByRole(ui.RoleListItem, rowLabel); !ok {
		t.Fatalf("history row missing RoleListItem with label %q", rowLabel)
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

	// Tab reaches the row and Enter opens the chapter once without double activation.
	info := tabTo(ui.RoleListItem, rowLabel)
	if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("focused history row has empty bounds: %+v", info.Bounds)
	}
	pagesBefore := h.fake.Requests("ChapterPages")
	h.tt.Key(0, ui.KeyEnter)
	h.until("reader opened via Enter", func() bool {
		return h.a.screen == screenReader && h.tt.HasText(joinDot(r.title, r.name))
	})
	if got := h.fake.Requests("ChapterPages") - pagesBefore; got != 1 {
		t.Errorf("Enter on history row triggered %d ChapterPages requests, want 1", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("returned to History", func() bool { return h.a.screen == screenMain && h.a.section == sectionHistory && !h.a.history.loading })

	// Space activates on key release and opens the chapter once without double activation.
	rowLabel, r = firstRowLabel()
	tabTo(ui.RoleListItem, rowLabel)
	pagesBefore = h.fake.Requests("ChapterPages")
	h.tt.KeyPress(0, ui.KeySpace)
	h.tt.Frame()
	if h.a.screen == screenReader {
		t.Fatal("Space keydown opened the reader before key release")
	}
	h.tt.KeyRelease(0, ui.KeySpace)
	h.tt.Frame()
	h.until("reader opened via Space", func() bool {
		return h.a.screen == screenReader && h.tt.HasText(joinDot(r.title, r.name))
	})
	if got := h.fake.Requests("ChapterPages") - pagesBefore; got != 1 {
		t.Errorf("Space on history row triggered %d ChapterPages requests, want 1", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("returned to History", func() bool { return h.a.screen == screenMain && h.a.section == sectionHistory && !h.a.history.loading })

	// Nested cover button opens details without triggering the row's primary reader action.
	tabTo(ui.RoleButton, zh.FeedDetailsFor(r.title))
	pagesBefore = h.fake.Requests("ChapterPages")
	h.tt.Key(0, ui.KeySpace)
	h.until("detail opened from nested cover", func() bool { return h.a.detail != nil && h.a.detail.m.id == r.manga })
	if h.a.screen != screenMain || h.a.reader != nil || h.fake.Requests("ChapterPages") != pagesBefore {
		t.Errorf("activating nested cover button also opened the reader: screen=%v reader=%v pages=%d", h.a.screen, h.a.reader, h.fake.Requests("ChapterPages")-pagesBefore)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("returned to History from detail", func() bool { return h.a.detail == nil && h.a.section == sectionHistory })

	// Nested secondary action (hide history entry) must not trigger the row's primary reader action.
	hideLabel := zh.HistoryHideTitle(r.title)
	hideEntry := "m" + itoa(r.manga) + ":" + itoa(r.id)
	tabTo(ui.RoleButton, hideLabel)
	pagesBefore = h.fake.Requests("ChapterPages")
	h.tt.Key(0, ui.KeyEnter)
	h.until("history entry hidden", func() bool { return !slices.Contains(historyShown(h), hideEntry) })
	if h.a.screen != screenMain || h.a.reader != nil || h.fake.Requests("ChapterPages") != pagesBefore {
		t.Errorf("activating nested hide button also triggered primary row action: screen=%v reader=%v pages=%d", h.a.screen, h.a.reader, h.fake.Requests("ChapterPages")-pagesBefore)
	}
}

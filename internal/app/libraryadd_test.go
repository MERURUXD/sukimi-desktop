package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func addHarness(t *testing.T, title string) (*harness, *manga) {
	t.Helper()
	return addHarnessCover(t, title, "")
}

func addHarnessCover(t *testing.T, title, cover string) (*harness, *manga) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	fresh := apitest.FakeManga(602)
	fresh.Title = title
	h.fake.SetManga(602, fresh)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	m := h.a.mangaRef(602, title, cover)
	h.a.openDetailFrom(m, sectionLib)
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	return h, m
}

func TestDetailAddWithoutSameTitleWritesDirectly(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	h.click(zh.LibraryAddToLibrary())
	h.until("add to library completed", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	h.settle()
	if h.tt.HasExactText(zh.LibraryAddToLibrary()) || h.tt.HasText(zh.LibrarySameTitleTitle()) || h.fake.Requests("AddLibraryManga") != 1 {
		t.Fatalf("without a duplicate title, expected one direct write and the In Library state; visible text: %q", h.tt.Texts())
	}
}

func TestDetailAddSameTitleSheetConfirmAndCancel(t *testing.T) {
	h, m := addHarness(t, "虚构作品１")
	h.click(zh.LibraryAddToLibrary())
	h.until("duplicate title panel", func() bool { return h.tt.HasText(zh.LibrarySameTitleTitle()) })
	if h.fake.Requests("AddLibraryManga") != 0 || !h.tt.HasText("虚构作品 1") {
		t.Fatal("the server was written before the duplicate-title sheet opened, or the existing title was not listed")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("panel closed", func() bool { return h.a.libraryAdd == nil && !h.tt.HasText(zh.LibrarySameTitleTitle()) })
	if h.fake.Requests("AddLibraryManga") != 0 || h.a.inLibrary(m) {
		t.Fatal("closing the duplicate-title sheet with Esc still added the title to the library")
	}
	h.click(zh.LibraryAddToLibrary())
	h.until("duplicate-title sheet to reopen", func() bool { return h.tt.HasText(zh.LibraryOnlyAddToLibrary()) })
	h.click(zh.LibraryOnlyAddToLibrary())
	h.until("add to library completed", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	if h.fake.Requests("AddLibraryManga") != 1 || h.a.mangaByID(1) == nil {
		t.Fatal("Add to Library alone should write once and keep the existing version")
	}
}

func TestDetailAddFailureShowsRetryUnderButton(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryAddToLibrary())
	h.until("failed row", func() bool { return h.tt.HasText(zh.LibraryRetry()) && h.tt.HasText(zh.LibraryCancel()) })
	h.fake.SetFailWrites(false)
	h.click(zh.LibraryRetry())
	h.until("retry success", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	if h.tt.HasText(zh.LibraryCancel()) {
		t.Fatal("failure row remained after success")
	}
}

func TestDetailAddFailureCanBeDismissed(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryAddToLibrary())
	h.until("failed row", func() bool { return h.tt.HasText(zh.LibraryCancel()) })
	h.click(zh.LibraryCancel())
	h.until("drop", func() bool { return h.a.libraryAdd == nil && !h.tt.HasText(zh.LibraryCancel()) })
	if h.a.inLibrary(m) {
		t.Fatal("dismissing the failure showed the title as in the library")
	}
}

// Export screenshots for design comparison: SUKIMI_UI_ARTIFACTS=/path/to/output go test ./internal/app -run Visual
func saveShot(t *testing.T, h *harness, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h.settle()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, h.tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestLibraryAddVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h, _ := addHarness(t, "虚构作品１")
	h.click(zh.LibraryAddToLibrary())
	h.until("duplicate title panel", func() bool { return h.tt.HasText(zh.LibraryOnlyAddToLibrary()) })
	saveShot(t, h, "library-add-same-title.png")
	h.tt.Key(0, ui.KeyEscape)
	h.until("panel closed", func() bool { return h.a.libraryAdd == nil })
	h.fake.SetFailWrites(true)
	h.a.detail.m.title = "虚构新作"
	h.fake.SetManga(1, apitest.FakeManga(1))
	h.click(zh.LibraryAddToLibrary())
	h.until("panel or failure notice", func() bool { return h.tt.HasText(zh.LibraryOnlyAddToLibrary()) || h.tt.HasText(zh.LibraryCancel()) })
	if h.tt.HasText(zh.LibraryOnlyAddToLibrary()) {
		h.click(zh.LibraryOnlyAddToLibrary())
		h.until("failure on the panel", func() bool { return h.tt.HasText(zh.LibraryRetry()) })
	}
	saveShot(t, h, "library-add-failed.png")
}

func openSameTitleManyHarness(t *testing.T, count int, works bool) (*harness, *manga, string) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = count + 1
	h.fake.Chapters = 12
	const baseTitle = "虚构同类作品"
	for i := 1; i <= count; i++ {
		id := i + 1
		entry := apitest.FakeManga(id)
		entry.Title = baseTitle
		entry.Source = ((i - 1) % len(apitest.FakeSources)) + 1
		entry.Unread = i % 5
		h.fake.SetManga(id, entry)
	}
	target := apitest.FakeManga(899)
	target.Title = baseTitle
	target.Source = 1
	h.fake.SetManga(899, target)

	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	if works {
		h.a.conn = newMemWorks(h.a.conn)
	}
	m := h.a.mangaRef(899, target.Title, "")
	h.a.openDetailFrom(m, sectionLib)
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.LibraryAddToLibrary())
	if works {
		h.until("same-title link sheet", func() bool { return h.tt.HasText(zh.LibrarySameTitleQuestion()) })
	} else {
		h.until("same-title add sheet", func() bool { return h.tt.HasText(zh.LibrarySameTitleTitle()) })
	}
	act(func() {
		if h.a.libraryAdd != nil {
			h.a.libraryAdd.target.sourceName = "虚构新来源"
			for i, mg := range h.a.libraryAdd.matches {
				mg.sourceName = fmt.Sprintf("虚构图源 %02d", i+1)
			}
		}
	})()
	h.settle()
	return h, m, fmt.Sprintf("虚构图源 %02d", count)
}

func TestDetailAddSameTitleSheetFitsViewportAndScrolls(t *testing.T) {
	modes := []struct {
		name  string
		works bool
	}{
		{"add", false},
		{"link", true},
	}
	cases := []struct {
		name   string
		w, ht  float32
		dark   bool
		locale string
	}{
		{"860x720-light-zh", 860, 720, false, "zh-Hans"},
		{"860x720-dark-zh", 860, 720, true, "zh-Hans"},
		{"860x720-light-en", 860, 720, false, "en"},
		{"860x720-dark-en", 860, 720, true, "en"},
		{"1100x720-light-zh", 1100, 720, false, "zh-Hans"},
		{"1100x720-dark-zh", 1100, 720, true, "zh-Hans"},
		{"1100x720-light-en", 1100, 720, false, "en"},
		{"1100x720-dark-en", 1100, 720, true, "en"},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			h, m, lastSource := openSameTitleManyHarness(t, 12, mode.works)
			defer func() {
				h.a.shell.locale = func() string { return "zh-Hans" }
				h.tt.SetDark(false)
				h.tt.SetLocale("zh-Hans")
			}()

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					h.a.shell.locale = func() string { return tc.locale }
					h.tt.SetDark(tc.dark)
					h.tt.SetLocale(tc.locale)
					h.tt.Resize(tc.w, tc.ht)
					h.settle()

					msg := locales.In(tc.locale)
					title := msg.LibrarySameTitleTitle()
					primaryLabel := msg.LibraryOnlyAddToLibrary()
					if mode.works {
						title = msg.LibrarySameTitleQuestion()
						primaryLabel = msg.LibrarySameTitleLinkPicked()
					}

					panel, ok := h.tt.AccessByRole(ui.RoleDialog, title)
					if !ok {
						t.Fatalf("same-title dialog %q not found", title)
					}
					pr := panel.Bounds
					if pr.Y < 0 || pr.Y+pr.H > tc.ht {
						t.Fatalf("panel %+v overflows %.0fpx viewport", pr, tc.ht)
					}
					if pr.H > tc.ht-96+1 {
						t.Fatalf("panel height %.1f exceeds adaptive cap %.1f", pr.H, tc.ht-96)
					}

					closeBtn, ok := h.tt.AccessByRole(ui.RoleButton, msg.LibraryCloseSheet())
					if !ok {
						t.Fatalf("sheet header close button %q not found", msg.LibraryCloseSheet())
					}
					if closeBtn.Bounds.Y < 0 || closeBtn.Bounds.Y+closeBtn.Bounds.H > tc.ht {
						t.Fatalf("sheet header close button %+v falls outside 0..%.0f viewport", closeBtn.Bounds, tc.ht)
					}

					primaryBtn, ok := h.tt.AccessByRole(ui.RoleButton, primaryLabel)
					if !ok {
						t.Fatalf("primary button %q not found", primaryLabel)
					}
					br := primaryBtn.Bounds
					if br.Y < 0 || br.Y+br.H > tc.ht || br.Y+br.H > pr.Y+pr.H+1 {
						t.Fatalf("primary button %q rect %+v falls outside viewport 0..%.0f or panel %+v", primaryLabel, br, tc.ht, pr)
					}

					// Scroll candidate list to reach the 12th candidate while keeping header and footer fixed.
					firstMeta := joinNonEmpty(" · ", "虚构图源 01", msg.LibraryChapterCount(12))
					lastMeta := joinNonEmpty(" · ", lastSource, msg.LibraryChapterCount(12))
					firstBefore, ok := h.tt.Find(firstMeta)
					if !ok {
						t.Fatalf("first candidate row %q not found", firstMeta)
					}
					scrollAt := ui.Point{X: pr.X + pr.W/2, Y: pr.Y + pr.H/2}
					for range 12 {
						h.tt.Scroll(scrollAt, 0, 120)
						h.tt.Frame()
					}
					lastAfter, ok := h.tt.Find(lastMeta)
					if !ok {
						t.Fatalf("12th candidate %q not found after scrolling", lastMeta)
					}
					if lastAfter.Y < closeBtn.Bounds.Y+closeBtn.Bounds.H || lastAfter.Y+lastAfter.H > br.Y+1 {
						t.Fatalf("12th candidate %q rect %+v not scrolled into visible area between header bottom %.1f and footer top %.1f",
							lastMeta, lastAfter, closeBtn.Bounds.Y+closeBtn.Bounds.H, br.Y)
					}
					if firstAfter, ok := h.tt.Find(firstMeta); ok && firstAfter.Y >= firstBefore.Y {
						t.Fatalf("candidate list did not scroll: first candidate Y before=%.1f after=%.1f", firstBefore.Y, firstAfter.Y)
					}
					for range 12 {
						h.tt.Scroll(scrollAt, 0, -120)
						h.tt.Frame()
					}
				})
			}

			// Verify error state keeps error text and retry button visible within viewport.
			h.a.shell.locale = func() string { return "zh-Hans" }
			h.tt.SetDark(false)
			h.tt.SetLocale("zh-Hans")
			h.tt.Resize(860, 720)
			h.settle()
			act(func() {
				if mode.works {
					h.a.libraryAdd.phase = libraryAddLinkFailed
				} else {
					h.a.libraryAdd.phase = libraryAddFailed
				}
				h.a.libraryAdd.err = func(msg locales.Messages) string {
					return msg.LibraryAddFailed(backend.ErrRejected.Error())
				}
			})()
			h.settle()
			retryLabel := zh.LibraryRetry()
			title := zh.LibrarySameTitleTitle()
			if mode.works {
				retryLabel = zh.LibrarySameTitleRetryLink()
				title = zh.LibrarySameTitleQuestion()
			}
			panel, ok := h.tt.AccessByRole(ui.RoleDialog, title)
			if !ok {
				t.Fatalf("dialog %q not found in error state", title)
			}
			if panel.Bounds.Y < 0 || panel.Bounds.Y+panel.Bounds.H > 720 {
				t.Fatalf("error-state panel %+v overflows 720px viewport", panel.Bounds)
			}
			retryBtn, ok := h.tt.AccessByRole(ui.RoleButton, retryLabel)
			if !ok {
				t.Fatalf("retry button %q not found in error state", retryLabel)
			}
			if retryBtn.Bounds.Y < 0 || retryBtn.Bounds.Y+retryBtn.Bounds.H > 720 {
				t.Fatalf("retry button %q rect %+v falls outside 720px viewport", retryLabel, retryBtn.Bounds)
			}

			// Restore confirm phase and verify primary button is actually clickable within viewport.
			act(func() {
				h.a.libraryAdd.phase = libraryAddConfirm
				h.a.libraryAdd.err = nil
			})()
			h.settle()
			primaryLabel := zh.LibraryOnlyAddToLibrary()
			if mode.works {
				primaryLabel = zh.LibrarySameTitleLinkPicked()
			}
			h.click(primaryLabel)
			h.until("add/link completed", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
		})
	}
}

func TestDetailAddSameTitleSheetCompactWithFewMatches(t *testing.T) {
	for _, tc := range []struct {
		name  string
		works bool
	}{
		{"add", false},
		{"link", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, _ := openSameTitleManyHarness(t, 2, tc.works)
			h.tt.Resize(1100, 720)
			h.settle()
			title := zh.LibrarySameTitleTitle()
			if tc.works {
				title = zh.LibrarySameTitleQuestion()
			}
			panel, ok := h.tt.AccessByRole(ui.RoleDialog, title)
			if !ok {
				t.Fatalf("dialog %q not found", title)
			}
			// With only 2 matches, the sheet should stay naturally compact rather than stretching to max height (624px).
			if panel.Bounds.H >= 560 {
				t.Fatalf("sheet with 2 matches stretched to %.1fpx; expected compact height < 560px", panel.Bounds.H)
			}
		})
	}
}

func TestDetailAddSameTitleSheetOverflowShots(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	tag := os.Getenv("SUKIMI_SHOT_TAG")
	if tag == "" {
		tag = "shot"
	}
	for _, mode := range []struct {
		name  string
		works bool
	}{
		{"add", false},
		{"link", true},
	} {
		h, _, _ := openSameTitleManyHarness(t, 12, mode.works)
		for _, tc := range []struct {
			name   string
			w, ht  float32
			dark   bool
			locale string
		}{
			{"860x720-light-zh", 860, 720, false, "zh-Hans"},
			{"860x720-dark-en", 860, 720, true, "en"},
		} {
			h.a.shell.locale = func() string { return tc.locale }
			h.tt.SetDark(tc.dark)
			h.tt.SetLocale(tc.locale)
			h.tt.Resize(tc.w, tc.ht)
			h.settle()
			saveShot(t, h, fmt.Sprintf("%s-same-title-%s-%s.png", tag, mode.name, tc.name))
		}
		h.a.shell.locale = func() string { return "zh-Hans" }
		h.tt.SetDark(false)
		h.tt.SetLocale("zh-Hans")
	}
}

// Only the buttons stay put in a short window; the rest scrolls with the choices, leaving room for more than one.
func TestSameTitleChoicesKeepRoomInAShortWindow(t *testing.T) {
	h, _, _ := openSameTitleManyHarness(t, 6, true)
	h.tt.Resize(860, 480)
	h.settle()
	// The second row's visible part: the whole 60 DIP row but for its edge.
	second := zh.LibraryListSeparator() + "竹林书屋 · " + zh.LibraryChapterCount(12)
	for _, x := range h.tt.AccessAll() {
		if strings.HasSuffix(x.Name, second) {
			if x.Bounds.H < 50 {
				t.Fatalf("second choice shows %.0f DIP of its row", x.Bounds.H)
			}
			return
		}
	}
	t.Fatal("second choice missing")
}

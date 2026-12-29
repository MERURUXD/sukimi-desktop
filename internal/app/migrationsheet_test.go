package app

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func migrationSheetHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	target := apitest.FakeManga(4)
	target.Source, target.Category = 3, 2
	h.fake.SetManga(4, target)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && h.a.mangaByID(1) != nil })
	return h
}

func openMigrationPreview(t *testing.T, h *harness) *migrationSheet {
	t.Helper()
	h.a.openMigration(h.a.mangaByID(1))
	h.until("find candidates", func() bool {
		s := h.a.migrationSearch
		if s == nil || s.srcState.loading || !h.tt.HasText(zh.MigrationUiIncludeLanguages()) {
			return false
		}
		for _, hit := range s.hits {
			if hit.state == searchWait {
				return false
			}
		}
		return true
	})
	s := h.a.migSheet
	h.a.pickMigrationTarget(s, h.a.mangaRef(4, "虚构作品 4", ""))
	h.until("migration preview", func() bool { return h.tt.HasText(zh.MigrationUiTransfer()) || h.tt.HasText(zh.MigrationUiOriginal()) })
	return s
}

func TestMigrationSheetPreviewAndMigrate(t *testing.T) {
	h := migrationSheetHarness(t)
	s := openMigrationPreview(t, h)
	if s.to == nil || h.a.migration == nil || h.a.migration.phase != migrationReady {
		t.Fatal("preview did not load after choosing a title")
	}
	h.click(zh.MigrationUiKeepBoth())
	if !s.options.keepOld {
		t.Fatal("the option to keep the original was not selected")
	}
	h.click(zh.MigrationUiStart())
	h.until("migration completed", func() bool { return h.a.migration.phase == migrationDone && h.tt.HasText(zh.MigrationUiOpenTarget()) })
	if h.a.mangaByID(1) == nil {
		t.Fatal("the original left the library even though both titles were to be kept")
	}
	h.click(zh.MigrationUiOpenTarget())
	h.until("open the new item", func() bool { return h.a.migSheet == nil && h.a.detail != nil && h.a.detail.m.id == 4 })
}

func TestMigrationSheetCancelDropsPreview(t *testing.T) {
	h := migrationSheetHarness(t)
	openMigrationPreview(t, h)
	h.click(zh.MigrationUiChooseDifferent())
	h.until("return to candidates", func() bool {
		return h.a.migSheet.to == nil && h.a.migration == nil && h.tt.HasText(zh.MigrationUiIncludeLanguages())
	})
	h.click(zh.MigrationUiClosePanel())
	h.until("closed state", func() bool { return h.a.migSheet == nil && h.a.migrationSearch == nil })
}

func TestMigrationSheetFromSameTitle(t *testing.T) {
	h := migrationSheetHarness(t)
	h.a.openMigrationTo(h.a.mangaByID(1), h.a.mangaRef(4, "虚构作品 4", ""))
	h.until("migration preview", func() bool { return h.tt.HasText(zh.MigrationUiOriginal()) })
	if h.tt.HasText(zh.MigrationUiIncludeLanguages()) || hasLabel(h, zh.MigrationUiChooseDifferent()) || h.a.migrationSearch != nil {
		t.Fatal("opening from the duplicate-title prompt should go straight to preview, without choosing another title")
	}
}

func TestMigrationSheetDeleteDownloadsIsCheckbox(t *testing.T) {
	h := migrationSheetHarness(t)
	h.fake.SetDownloaded(1001, true)
	s := openMigrationPreview(t, h)
	label := zh.MigrationUiDeleteDownloads(1)
	h.until("delete downloads option", func() bool { return h.tt.HasText(label) })
	if _, ok := h.tt.AccessByRole(ui.RoleCheckBox, label); !ok {
		t.Fatalf("%s should be a checkbox", label)
	}
	h.click(label)
	if !s.options.deleteDownloads {
		t.Fatal("checking the box did not record that downloads should be deleted")
	}
	if h.fake.Requests("DeleteDownloads") != 0 {
		t.Fatal("downloads were deleted before clicking Migrate")
	}
	saveShot(t, h, "migrate-delete-downloads.png")
	h.click(label)
	if s.options.deleteDownloads {
		t.Fatal("clicking again did not clear the selection")
	}
}

func TestMigrationSheetVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := migrationSheetHarness(t)
	h.tt.SetDark(true)
	h.a.openMigration(h.a.mangaByID(1))
	h.until("find candidates", func() bool { s := h.a.migrationSearch; return s != nil && !s.srcState.loading })
	saveShot(t, h, "migrate-search.png")
	h.a.pickMigrationTarget(h.a.migSheet, h.a.mangaRef(4, "虚构作品 4", ""))
	h.until("migration preview", func() bool { return h.tt.HasText(zh.MigrationUiOriginal()) })
	saveShot(t, h, "migrate-preview.png")
}

func TestMigrationRunningStepFollowsLanguage(t *testing.T) {
	a := &app{}
	state := &migrationState{phase: migrationRunning, step: locales.Messages.MigrationCopyBookmarks}
	sheet := &migrationSheet{from: &manga{}, to: &manga{}}
	tt := newTester(func() { a.migrationFooter(sheet, state) })
	if !tt.HasText(zh.MigrationCopyBookmarks()) {
		t.Fatalf("Chinese migration step was not displayed: %q", tt.Texts())
	}
	tt.SetLocale("en")
	if !tt.HasText("Copy bookmarks") || tt.HasText(zh.MigrationCopyBookmarks()) {
		t.Fatalf("migration step did not refresh after switching languages: %q", tt.Texts())
	}
}

func TestMigrationSheetAdaptiveHeight(t *testing.T) {
	h := migrationSheetHarness(t)
	h.a.openMigration(h.a.mangaByID(1))
	s := h.a.migSheet
	if s == nil {
		t.Fatal("migration sheet did not open")
	}
	h.until("initial migration search settled", func() bool {
		ms := h.a.migrationSearch
		if ms == nil || ms.srcState.loading {
			return false
		}
		for _, hit := range ms.hits {
			if hit.state == searchWait {
				return false
			}
		}
		return true
	})

	// Populate 4 sources × 3 candidates = 12 candidate rows so the list exceeds a 720px viewport.
	act(func() {
		ms := h.a.migrationSearch
		ms.hits = nil
		nextID := 900
		for srcIdx := 1; srcIdx <= 4; srcIdx++ {
			src := source{id: fmt.Sprintf("cand-%d", srcIdx), name: fmt.Sprintf("虚构候选源 %d", srcIdx), lang: "zh"}
			hit := &searchHit{src: src, state: searchOK, inLib: map[int]bool{}}
			for k := 1; k <= 3; k++ {
				m := h.a.mangaRef(nextID, fmt.Sprintf("虚构作品 1 · 候选 %d-%d", srcIdx, k), "")
				hit.items = append(hit.items, m)
				nextID++
			}
			ms.hits = append(ms.hits, hit)
		}
	})()
	h.tt.Frame()

	settle := func() {
		for range 6 {
			h.tt.Advance(80 * time.Millisecond)
			h.tt.Frame()
		}
	}

	cases := []struct {
		name   string
		w, ht  float32
		dark   bool
		locale string
	}{
		{"860x720-light-zh", 860, 720, false, "zh-Hans"},
		{"860x720-dark-en", 860, 720, true, "en"},
		{"1100x720-light-zh", 1100, 720, false, "zh-Hans"},
		{"1100x720-dark-en", 1100, 720, true, "en"},
	}

	for _, tc := range cases {
		t.Run("candidates/"+tc.name, func(t *testing.T) {
			h.a.shell.locale = func() string { return tc.locale }
			h.tt.SetDark(tc.dark)
			h.tt.SetLocale(tc.locale)
			h.tt.Resize(tc.w, tc.ht)
			settle()

			msg := locales.In(tc.locale)
			panel, ok := h.tt.AccessByRole(ui.RoleDialog, msg.MigrationUiTitle())
			if !ok {
				t.Fatalf("migration dialog not found for locale %s", tc.locale)
			}
			pr := panel.Bounds
			if pr.Y < 0 || pr.Y+pr.H > tc.ht {
				t.Fatalf("panelRect %+v overflows %.0fpx viewport", pr, tc.ht)
			}
			if pr.H > tc.ht-96+1 {
				t.Fatalf("panelRect height %.1f exceeds adaptive cap %.1f", pr.H, tc.ht-96)
			}

			// Footer hint text must remain inside the viewport.
			hintRect, ok := h.tt.Find(msg.MigrationUiPreviewHint())
			if !ok {
				t.Fatalf("preview hint %q not found", msg.MigrationUiPreviewHint())
			}
			if hintRect.Y < 0 || hintRect.Y+hintRect.H > tc.ht {
				t.Fatalf("preview hint rect %+v falls outside 0..%.0f viewport", hintRect, tc.ht)
			}

			// Verify candidate list scrolls within the constrained sheet.
			firstTitle := h.a.migrationSearch.hits[0].items[0].title
			beforeRow, ok := h.tt.Find(firstTitle)
			if !ok {
				t.Fatalf("first candidate %q not found", firstTitle)
			}
			scrollAt := ui.Point{X: pr.X + pr.W/2, Y: pr.Y + pr.H/2}
			h.tt.Scroll(scrollAt, 0, 240)
			h.tt.Frame()
			afterRow, ok := h.tt.Find(firstTitle)
			if ok && afterRow.Y >= beforeRow.Y {
				t.Fatalf("candidate list did not scroll: row Y before=%.1f after=%.1f", beforeRow.Y, afterRow.Y)
			}
			h.tt.Scroll(scrollAt, 0, -240)
			h.tt.Frame()
		})
	}

	// Dynamically resizing window height should update the sheet's maximum height cap.
	h.a.shell.locale = func() string { return "zh-Hans" }
	h.tt.SetDark(false)
	h.tt.SetLocale("zh-Hans")
	for _, step := range []struct {
		w, ht   float32
		wantMax float32
	}{
		{860, 540, 444},
		{860, 720, 624},
		{1100, 960, 760},
	} {
		h.tt.Resize(step.w, step.ht)
		settle()
		panel, ok := h.tt.AccessByRole(ui.RoleDialog, zh.MigrationUiTitle())
		if !ok {
			t.Fatalf("dialog missing after resize to %.0fx%.0f", step.w, step.ht)
		}
		pr := panel.Bounds
		if pr.Y < 0 || pr.Y+pr.H > step.ht {
			t.Fatalf("after resize to %.0fx%.0f: panelRect %+v overflows viewport", step.w, step.ht, pr)
		}
		if pr.H > step.wantMax+1 {
			t.Fatalf("after resize to %.0fx%.0f: panel height %.1f exceeds %.1f", step.w, step.ht, pr.H, step.wantMax)
		}
		if step.ht == 960 && pr.H <= 624+1 {
			t.Fatalf("after resize to 1100x960: panel height %.1f did not expand above 720px cap", pr.H)
		}
	}

	// Also verify preview view with all transfer options + delete downloads fits in 720px viewport.
	h.fake.SetDownloaded(1001, true)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	h.fake.SetGlobalMeta("sukimi.favorite.1.1", "1000")
	h.a.pickMigrationTarget(s, h.a.mangaRef(4, "虚构作品 4", ""))
	h.until("migration preview ready", func() bool {
		return h.a.migration != nil && h.a.migration.phase == migrationReady
	})
	for _, tc := range cases {
		t.Run("preview/"+tc.name, func(t *testing.T) {
			h.a.shell.locale = func() string { return tc.locale }
			h.tt.SetDark(tc.dark)
			h.tt.SetLocale(tc.locale)
			h.tt.Resize(tc.w, tc.ht)
			settle()

			msg := locales.In(tc.locale)
			panel, ok := h.tt.AccessByRole(ui.RoleDialog, msg.MigrationUiTitle())
			if !ok {
				t.Fatalf("preview dialog not found for locale %s", tc.locale)
			}
			pr := panel.Bounds
			if pr.Y < 0 || pr.Y+pr.H > tc.ht {
				t.Fatalf("preview panelRect %+v overflows %.0fpx viewport", pr, tc.ht)
			}
			btn, ok := h.tt.AccessByRole(ui.RoleButton, msg.MigrationUiStart())
			if !ok {
				t.Fatalf("preview start button %q not found", msg.MigrationUiStart())
			}
			br := btn.Bounds
			if br.Y < 0 || br.Y+br.H > tc.ht {
				t.Fatalf("preview start button %q rect %+v falls outside 0..%.0f viewport", msg.MigrationUiStart(), br, tc.ht)
			}
		})
	}
}

func TestMigrationSheetHidesMarkTogglesWhenMigratesAll(t *testing.T) {
	a := &app{
		conn: &shikiMigrationStubConn{serverMarks: true},
	}
	from := &manga{id: 101, title: "虚构源作", sourceName: "虚构源甲", total: 3}
	to := &manga{id: 202, title: "虚构目标", sourceName: "虚构源乙", total: 3}
	a.migSheet = &migrationSheet{open: true, from: from, to: to, fixed: true, options: defaultMigrationOptions()}
	a.migration = &migrationState{
		pair:    migrationPair{from: 101, to: 202},
		phase:   migrationReady,
		options: defaultMigrationOptions(),
		preview: migrationPreview{
			from:        backend.MigrationBook{ID: 101, Title: from.title, InLibrary: true, SourceID: "10", SourceName: from.sourceName, SourceInstalled: true},
			to:          backend.MigrationBook{ID: 202, Title: to.title, InLibrary: false, SourceID: "20", SourceName: to.sourceName, SourceInstalled: true},
			later:       true,
			favorite:    true,
			serverMarks: true,
		},
	}
	tt := newTester(a.migrationSheetView)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText(zh.MigrationUiServerTransfersAll()) {
		t.Fatalf("expected server-transfers-all note; texts=%q", tt.Texts())
	}
	if slices.Contains(tt.Texts(), zh.MigrationUiReadLater()) {
		t.Fatalf("MigratesAll sheet should hide Read Later toggle; texts=%q", tt.Texts())
	}
	if slices.Contains(tt.Texts(), zh.MigrationUiFavorite()) {
		t.Fatalf("MigratesAll sheet should hide Favorite toggle; texts=%q", tt.Texts())
	}
}

func TestMigrationSheetShowsMarkTogglesOnOlderShiki(t *testing.T) {
	a := &app{
		conn: &shikiMigrationStubConn{serverMarks: false},
	}
	from := &manga{id: 101, title: "虚构源作", sourceName: "虚构源甲", total: 3}
	to := &manga{id: 202, title: "虚构目标", sourceName: "虚构源乙", total: 3}
	a.migSheet = &migrationSheet{open: true, from: from, to: to, fixed: true, options: defaultMigrationOptions()}
	a.migration = &migrationState{
		pair:    migrationPair{from: 101, to: 202},
		phase:   migrationReady,
		options: defaultMigrationOptions(),
		preview: migrationPreview{
			from:        backend.MigrationBook{ID: 101, Title: from.title, InLibrary: true, SourceID: "10", SourceName: from.sourceName, SourceInstalled: true},
			to:          backend.MigrationBook{ID: 202, Title: to.title, InLibrary: false, SourceID: "20", SourceName: to.sourceName, SourceInstalled: true},
			later:       true,
			favorite:    true,
			serverMarks: false,
		},
	}
	tt := newTester(a.migrationSheetView)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText(zh.MigrationUiServerTransfersCore()) {
		t.Fatalf("expected server-transfers-core note on older Shiki; texts=%q", tt.Texts())
	}
	if !tt.HasText(zh.MigrationUiReadLater()) || !tt.HasText(zh.MigrationUiFavorite()) {
		t.Fatalf("older Shiki sheet should show Read Later and Favorite toggles; texts=%q", tt.Texts())
	}
}

func TestMigrationSheetShowsMarkTogglesWhenNotMigratesAll(t *testing.T) {
	h := migrationSheetHarness(t)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	h.fake.SetGlobalMeta("sukimi.favorite.1.1", "1000")
	s := openMigrationPreview(t, h)
	if !h.tt.HasText(zh.MigrationUiReadLater()) || !h.tt.HasText(zh.MigrationUiFavorite()) {
		t.Fatalf("Suwayomi sheet should show Read Later and Favorite toggles; texts=%q", h.tt.Texts())
	}
	if !s.options.later || !s.options.favorite {
		t.Fatalf("expected later and favorite enabled by default: %+v", s.options)
	}
	h.click(zh.MigrationUiReadLater())
	h.click(zh.MigrationUiFavorite())
	if s.options.later || s.options.favorite {
		t.Fatalf("clicking Read Later and Favorite chips did not toggle options: %+v", s.options)
	}
}

// A finished migration has nothing left to choose, and only one way to close besides the corner.
func TestMigrationSheetDoneLeavesOnlyTheResult(t *testing.T) {
	h := migrationSheetHarness(t)
	openMigrationPreview(t, h)
	h.click(zh.MigrationUiStart())
	h.until("migration completed", func() bool { return h.a.migration.phase == migrationDone && h.tt.HasText(zh.MigrationUiOpenTarget()) })
	for _, gone := range []string{zh.MigrationUiOriginal(), zh.MigrationUiTransfer(), zh.MigrationUiChooseDifferent(), zh.CommonClose()} {
		if _, ok := h.tt.AccessNamed(gone); ok {
			t.Errorf("%q is still in the sheet", gone)
		}
	}
}

func TestMigrationSearchSaysWhenNothingMatches(t *testing.T) {
	h := migrationSheetHarness(t)
	h.a.openMigration(h.a.mangaByID(1))
	h.until("search settled", func() bool { ms := h.a.migrationSearch; return ms != nil && !ms.srcState.loading })
	act(func() {
		h.a.migrationSearch.hits = []*searchHit{{src: source{id: "cand-1", name: "虚构候选源"}, state: searchNone}}
	})()
	h.tt.Frame()
	if !h.tt.HasText(zh.MigrationUiNoMatch()) {
		t.Fatalf("an empty search looks like nothing happened: %q", h.tt.Texts())
	}
}

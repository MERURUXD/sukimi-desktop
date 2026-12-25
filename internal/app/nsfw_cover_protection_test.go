package app

import (
	"image"
	"os"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// assertSplitCoverBlurred checks the center band of a rendered splitColorBitmap cover.
// A sharp red/blue split has almost no red+blue blended pixels, whereas an NSFW Gaussian blur
// blends red and blue across the entire center seam.
func assertSplitCoverBlurred(t *testing.T, img *image.RGBA, r ui.Rect, wantBlurred bool, name string) {
	t.Helper()
	b := img.Bounds()
	cx := int(r.X + r.W/2)
	halfW := min(max(int(r.W/4), 4), 10)
	y0 := max(b.Min.Y, int(r.Y)+4)
	y1 := min(b.Max.Y, int(r.Y+r.H)-4)
	x0 := max(b.Min.X, cx-halfW)
	x1 := min(b.Max.X, cx+halfW)
	if x1 <= x0 || y1 <= y0 {
		t.Fatalf("%s: invalid cover rect %+v in image bounds %v", name, r, b)
	}
	var total, blended, pure int
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			p := img.RGBAAt(x, y)
			total++
			if p.R > 40 && p.B > 40 {
				blended++
			}
			if (p.R > 200 && p.B < 35 && p.G < 45) || (p.B > 200 && p.R < 35 && p.G < 45) {
				pure++
			}
		}
	}
	if total == 0 {
		t.Fatalf("%s: empty sample region for rect %+v", name, r)
	}
	blendedRatio := float64(blended) / float64(total)
	if wantBlurred {
		if blendedRatio < 0.50 {
			t.Fatalf("%s: expected blurred cover (blended>=50%%), got blended=%d/%d (%.1f%%), pure=%d, rect=%+v", name, blended, total, blendedRatio*100, pure, r)
		}
		return
	}
	if blendedRatio > 0.25 || pure < total/2 {
		t.Fatalf("%s: expected clear cover (blended<=25%%, pure>=50%%), got blended=%d/%d (%.1f%%), pure=%d, rect=%+v", name, blended, total, blendedRatio*100, pure, r)
	}
}

func coverRectInRow(row ui.Rect, padX, w, h float32) ui.Rect {
	return ui.Rect{
		X: row.X + padX,
		Y: row.Y + (row.H-h)/2,
		W: w,
		H: h,
	}
}

func coverRectLeftOfText(text ui.Rect, gap, w, h float32) ui.Rect {
	return ui.Rect{
		X: text.X - gap - w,
		Y: text.Y + text.H/2 - h/2,
		W: w,
		H: h,
	}
}

func attachSplitCover(m *manga, w, h int) {
	m.image = splitColorBitmap(w, h)
	m.requested = true
}

func setupMigrationNSFWFixture(t *testing.T) (*harness, *manga, *manga) {
	t.Helper()
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{
		apitest.AccountKey(u, marks.NSFWMangaKey(1)):    "1",
		apitest.AccountKey(u, marks.NSFWSourceKey("3")): "1",
	})
	h.tt.SetLocale("zh-Hans")
	target := apitest.FakeManga(801)
	target.Title = "虚构作品 1（候选）"
	target.Source, target.Category, target.InLibraryAt = 3, 2, 0
	h.fake.SetManga(801, target)

	from := h.a.mangaByID(1)
	if from == nil {
		t.Fatal("missing source manga 1")
	}
	attachSplitCover(from, 120, 160)
	return h, from, h.a.mangaRef(801, target.Title, "")
}

func TestNSFWSingleMigrationCoversRespectBlurPendingRevealAndReset(t *testing.T) {
	h, from, _ := setupMigrationNSFWFixture(t)

	// 1. Single migration search results (migrationHitRow)
	h.a.openMigration(from)
	h.until("migration sheet", func() bool { return h.tt.HasText(zh.MigrationUiIncludeLanguages()) })
	h.click(zh.MigrationUiIncludeLanguages())
	var hitManga *manga
	var hitGroup *searchHit
	h.until("migration search results", func() bool {
		s := h.a.migrationSearch
		if s == nil || s.srcState.loading || !h.a.migSheet.allLang || len(s.hits) == 0 {
			return false
		}
		for _, hit := range s.hits {
			if hit.state == searchWait {
				return false
			}
			for _, item := range hit.items {
				if item.id == 801 {
					hitManga = item
					hitGroup = hit
				}
			}
		}
		return hitManga != nil
	})
	attachSplitCover(hitManga, 120, 160)
	touch()
	h.tt.Advance(time.Second)

	hitMeta := joinNonEmpty(" · ", hitGroup.src.name, detailStatusLabel(zh, hitManga.status))
	hitRowRect, ok := h.tt.Find(zh.MigrationUiPreviewResult(hitManga.title, hitMeta))
	if !ok {
		t.Fatalf("could not find migration hit row %q in %q", zh.MigrationUiPreviewResult(hitManga.title, hitMeta), h.tt.Texts())
	}
	hitCover := coverRectInRow(hitRowRect, rowPadX, 36, 48)
	assertSplitCoverBlurred(t, h.tt.Image(), hitCover, true, "single migration search hit (NSFW blur)")

	// Shift+H temporarily reveals the search hit cover.
	h.tt.Key(ui.Shift, ui.KeyH)
	h.tt.Advance(time.Second)
	assertSplitCoverBlurred(t, h.tt.Image(), hitCover, false, "single migration search hit (Shift+H reveal)")

	// Shift+H again restores blur.
	h.tt.Key(ui.Shift, ui.KeyH)
	h.tt.Advance(time.Second)
	assertSplitCoverBlurred(t, h.tt.Image(), hitCover, true, "single migration search hit (Shift+H restore)")

	// 2. Single migration preview (migrationPreviewView: both source and target covers)
	h.a.pickMigrationTarget(h.a.migSheet, hitManga)
	h.until("migration preview", func() bool { return h.tt.HasText(zh.MigrationUiOriginal()) })
	attachSplitCover(h.a.migSheet.from, 120, 160)
	attachSplitCover(h.a.migSheet.to, 120, 160)
	touch()
	h.tt.Advance(time.Second)

	fromTextRect, ok := h.tt.Find(from.title)
	if !ok {
		t.Fatalf("could not find source title %q in preview", from.title)
	}
	toTextRect, ok := h.tt.Find(hitManga.title)
	if !ok {
		t.Fatalf("could not find target title %q in preview", hitManga.title)
	}
	fromCover := coverRectLeftOfText(fromTextRect, 14, 36, 48)
	toCover := coverRectLeftOfText(toTextRect, 14, 36, 48)
	img := h.tt.Image()
	assertSplitCoverBlurred(t, img, fromCover, true, "single migration preview source (NSFW blur)")
	assertSplitCoverBlurred(t, img, toCover, true, "single migration preview target (NSFW blur)")

	// Turning blur mode off clears both covers.
	act(func() { h.a.cfg.setNSFWBlur(false) })()
	h.tt.Advance(time.Second)
	img = h.tt.Image()
	assertSplitCoverBlurred(t, img, fromCover, false, "single migration preview source (blur off)")
	assertSplitCoverBlurred(t, img, toCover, false, "single migration preview target (blur off)")

	// Re-enabling blur + nsfwPending locks blur even for an unmarked cover.
	act(func() {
		h.a.cfg.setNSFWBlur(true)
		h.a.marks.loads[marks.NSFW].ok = false
	})()
	h.tt.Frame()
	img = h.tt.Image()
	assertSplitCoverBlurred(t, img, fromCover, true, "single migration preview source (nsfwPending)")
	assertSplitCoverBlurred(t, img, toCover, true, "single migration preview target (nsfwPending)")

	// Shift+H reveals while pending, and resetSession clears nsfwRevealed on account switch.
	h.tt.Key(ui.Shift, ui.KeyH)
	h.tt.Advance(time.Second)
	if !h.a.nsfwRevealed {
		t.Fatal("Shift+H did not set nsfwRevealed")
	}
	assertSplitCoverBlurred(t, h.tt.Image(), fromCover, false, "single migration preview source (Shift+H reveal)")

	h.a.resetSession()
	if h.a.nsfwRevealed {
		t.Fatal("resetSession leaked nsfwRevealed to the next account")
	}
}

func TestNSFWBatchMigrationCoversRespectBlurPendingRevealAndReset(t *testing.T) {
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{
		apitest.AccountKey(u, marks.NSFWMangaKey(1)):    "1",
		apitest.AccountKey(u, marks.NSFWSourceKey("3")): "1",
	})
	h.tt.SetLocale("zh-Hans")

	for id, title := range map[int]string{801: "虚构作品 1", 802: "虚构作品 1"} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = title, 3, 0
		h.fake.SetManga(id, m)
	}
	from := h.a.mangaByID(1)
	attachSplitCover(from, 120, 160)

	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 1})
	b := h.a.batchMig
	h.until("batch target sources", func() bool { return b != nil && b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("batch search done", func() bool { return !b.searching() && len(b.items) == 1 && len(b.items[0].hits) == 2 })

	it := b.items[0]
	it.picking = true
	attachSplitCover(it.from, 120, 160)
	for _, cand := range it.hits {
		attachSplitCover(cand, 120, 160)
	}
	touch()
	h.tt.Advance(time.Second)

	srcRowRect, ok := h.tt.Find(it.from.title)
	if !ok {
		t.Fatalf("could not find batch source row %q", it.from.title)
	}
	candLabel := zh.MigrationBatchUse(it.hits[0].title)
	candRowRect, ok := h.tt.Find(candLabel)
	if !ok {
		t.Fatalf("could not find batch candidate row %q", candLabel)
	}
	srcCover := coverRectInRow(srcRowRect, 0, 36, 48)
	candCover := coverRectInRow(candRowRect, rowPadX, 30, 40)

	img := h.tt.Image()
	assertSplitCoverBlurred(t, img, srcCover, true, "batch migration source row (NSFW blur)")
	assertSplitCoverBlurred(t, img, candCover, true, "batch migration candidate row (NSFW blur)")

	// Pending state locks blur immediately even if explicit marks are cleared.
	act(func() {
		h.a.marks.values = map[string]string{}
		h.a.marks.rev++
		h.a.marks.loads[marks.NSFW].ok = false
	})()
	h.tt.Frame()
	img = h.tt.Image()
	assertSplitCoverBlurred(t, img, srcCover, true, "batch migration source row (nsfwPending)")
	assertSplitCoverBlurred(t, img, candCover, true, "batch migration candidate row (nsfwPending)")

	// Shift+H temporarily reveals both source and candidate covers.
	h.tt.Key(ui.Shift, ui.KeyH)
	h.tt.Advance(time.Second)
	img = h.tt.Image()
	assertSplitCoverBlurred(t, img, srcCover, false, "batch migration source row (Shift+H reveal)")
	assertSplitCoverBlurred(t, img, candCover, false, "batch migration candidate row (Shift+H reveal)")

	// Session reset clears nsfwRevealed so the next account cannot inherit temporary reveal.
	h.a.resetSession()
	if h.a.nsfwRevealed {
		t.Fatal("resetSession leaked nsfwRevealed across account switch")
	}
}

func TestNSFWOfflineDetailCoverRespectsPendingRevealBlurOffAndReset(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.SetLocale("zh-Hans")

	st, err := offline.Open(t.TempDir(), suwayomiAccount("https://offline.example"), "https://offline.example")
	if err != nil {
		t.Fatal(err)
	}
	meta := offline.Manga{
		ID:     42,
		Title:  "虚构离线作品",
		Author: "虚构作者",
		Chapters: []offline.Chapter{
			{ID: 4201, Order: 1, Name: "第 1 话", Pages: 4, SavedAt: 1700000000},
		},
	}
	if err := st.PutManga(meta, 1700000000); err != nil {
		t.Fatal(err)
	}

	// Simulate an active account that had Shift+H enabled before switching to offline / resetting session.
	h.a.nsfwRevealed = true
	h.a.showOffline(st, nil)
	if h.a.nsfwRevealed {
		t.Fatal("showOffline (via resetSession) must clear previous account's nsfwRevealed state")
	}
	if !h.a.nsfwPending() {
		t.Fatal("offline mode without loaded marks must be nsfwPending")
	}
	if len(h.a.off.shelf) != 1 {
		t.Fatalf("expected 1 offline work, got %d", len(h.a.off.shelf))
	}
	attachSplitCover(h.a.off.shelf[0].m, 150, 200)
	h.a.openOfflineWork(h.a.off.shelf[0])
	touch()
	h.tt.Advance(time.Second)

	coverRect, ok := h.tt.Find(zh.OfflineCoverLabel(meta.Title))
	if !ok {
		t.Fatalf("could not find offline detail cover %q in %q", zh.OfflineCoverLabel(meta.Title), h.tt.Texts())
	}
	// Offline detail must remain blurred while nsfwPending is true.
	assertSplitCoverBlurred(t, h.tt.Image(), coverRect, true, "offline detail cover (nsfwPending)")

	// Shift+H temporarily reveals the offline detail cover.
	h.tt.Key(ui.Shift, ui.KeyH)
	h.tt.Advance(time.Second)
	if !h.a.nsfwRevealed {
		t.Fatal("Shift+H did not toggle nsfwRevealed in offline view")
	}
	assertSplitCoverBlurred(t, h.tt.Image(), coverRect, false, "offline detail cover (Shift+H reveal)")

	// Pressing Shift+H again restores blur.
	h.tt.Key(ui.Shift, ui.KeyH)
	h.tt.Advance(time.Second)
	assertSplitCoverBlurred(t, h.tt.Image(), coverRect, true, "offline detail cover (Shift+H restore)")

	// Turning blur mode off clears the offline detail cover.
	act(func() { h.a.cfg.setNSFWBlur(false) })()
	h.tt.Advance(time.Second)
	assertSplitCoverBlurred(t, h.tt.Image(), coverRect, false, "offline detail cover (blur off)")

	// Re-enabling blur + reveal, then resetSession (account switch) must restore blur protection.
	act(func() {
		h.a.cfg.setNSFWBlur(true)
		h.a.nsfwRevealed = true
	})()
	h.tt.Advance(time.Second)
	assertSplitCoverBlurred(t, h.tt.Image(), coverRect, false, "offline detail cover (revealed before reset)")

	h.a.showOffline(st, nil)
	attachSplitCover(h.a.off.shelf[0].m, 150, 200)
	h.a.openOfflineWork(h.a.off.shelf[0])
	touch()
	h.tt.Frame()
	if h.a.nsfwRevealed {
		t.Fatal("nsfwRevealed leaked after session reset")
	}
	assertSplitCoverBlurred(t, h.tt.Image(), coverRect, true, "offline detail cover (re-blurred after session reset)")
}

// Export Before / After comparison screenshots for PR Evidence:
// SUKIMI_UI_ARTIFACTS=/tmp/nsfw-before go test ./internal/app -run '^TestNSFWCoverProtectionVisual$' -count=1
func TestNSFWCoverProtectionVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}

	// 1. Single migration search & preview
	{
		h, from, _ := setupMigrationNSFWFixture(t)
		h.tt.SetDark(true)
		h.a.openMigration(from)
		h.until("migration sheet", func() bool { return h.tt.HasText(zh.MigrationUiIncludeLanguages()) })
		h.click(zh.MigrationUiIncludeLanguages())
		var hitManga *manga
		h.until("migration search results", func() bool {
			s := h.a.migrationSearch
			if s == nil || s.srcState.loading || !h.a.migSheet.allLang || len(s.hits) == 0 {
				return false
			}
			for _, hit := range s.hits {
				if hit.state == searchWait {
					return false
				}
				for _, item := range hit.items {
					if item.id == 801 {
						hitManga = item
					}
				}
			}
			return hitManga != nil
		})
		attachSplitCover(hitManga, 120, 160)
		touch()
		saveShot(t, h, "single-migration-search.png")

		h.a.pickMigrationTarget(h.a.migSheet, hitManga)
		h.until("migration preview", func() bool { return h.tt.HasText(zh.MigrationUiOriginal()) })
		attachSplitCover(h.a.migSheet.from, 120, 160)
		attachSplitCover(h.a.migSheet.to, 120, 160)
		touch()
		saveShot(t, h, "single-migration-preview.png")
	}

	// 2. Batch migration source & candidate rows
	{
		u := apitest.UserID
		h := nsfwHarness(t, map[string]string{
			apitest.AccountKey(u, marks.NSFWMangaKey(1)):    "1",
			apitest.AccountKey(u, marks.NSFWSourceKey("3")): "1",
		})
		h.tt.SetLocale("zh-Hans")
		h.tt.SetDark(true)
		for id, title := range map[int]string{801: "虚构作品 1", 802: "虚构作品 1"} {
			m := apitest.FakeManga(id)
			m.Title, m.Source, m.InLibraryAt = title, 3, 0
			h.fake.SetManga(id, m)
		}
		attachSplitCover(h.a.mangaByID(1), 120, 160)
		h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 1})
		b := h.a.batchMig
		h.until("batch target sources", func() bool { return b != nil && b.srcState.loaded })
		h.a.matchBatch("3")
		h.until("batch search done", func() bool { return !b.searching() && len(b.items) == 1 && len(b.items[0].hits) == 2 })
		it := b.items[0]
		it.picking = true
		attachSplitCover(it.from, 120, 160)
		for _, cand := range it.hits {
			attachSplitCover(cand, 120, 160)
		}
		touch()
		saveShot(t, h, "batch-migration.png")
	}

	// 3. Offline work detail
	{
		h := newHarness(t, "NONE", nil, "")
		h.tt.SetLocale("zh-Hans")
		h.tt.SetDark(true)
		st, err := offline.Open(t.TempDir(), suwayomiAccount("https://offline.example"), "https://offline.example")
		if err != nil {
			t.Fatal(err)
		}
		meta := offline.Manga{
			ID:     42,
			Title:  "虚构离线作品",
			Author: "虚构作者",
			Chapters: []offline.Chapter{
				{ID: 4201, Order: 1, Name: "第 1 话", Pages: 4, SavedAt: 1700000000},
			},
		}
		if err := st.PutManga(meta, 1700000000); err != nil {
			t.Fatal(err)
		}
		h.a.showOffline(st, nil)
		attachSplitCover(h.a.off.shelf[0].m, 150, 200)
		h.a.openOfflineWork(h.a.off.shelf[0])
		touch()
		saveShot(t, h, "offline-detail.png")
	}
}

package app

import (
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/style"
)

// Rebuilding the notification dependent switch inside settingsSub when shelfDefs finishes loading
// must preserve the 28 DIP settingsIndent relative to the parent switch.
func TestSettingsNoticeFavoritesKeepsSubIndentAfterRebuild(t *testing.T) {
	h := libraryUIHarness(t)
	h.tt.Resize(1100, 900)
	h.a.shelfDefs.loaded = false
	h.a.shelfDefs.list = nil
	openSettingsTab(h, "general")
	h.until("notification section visible", func() bool {
		return h.tt.HasText(zh.SettingsNewChapterNotice()) && h.tt.HasText(zh.SettingsNoticeFavorites())
	})
	h.tt.Frame()

	parentBefore, ok := h.tt.Find(zh.SettingsNewChapterNotice())
	if !ok {
		t.Fatalf("parent switch %q missing", zh.SettingsNewChapterNotice())
	}
	subBefore, ok := h.tt.Find(zh.SettingsNoticeFavorites())
	if !ok {
		t.Fatalf("dependent switch %q missing before rebuild", zh.SettingsNoticeFavorites())
	}
	if d := subBefore.X - parentBefore.X; math.Abs(float64(d-settingsIndent)) > 1 {
		t.Fatalf("before rebuild: expected indent %.2f DIP, got %.2f DIP (parent.X=%.2f, sub.X=%.2f)",
			float32(settingsIndent), d, parentBefore.X, subBefore.X)
	}

	// Simulate async shelf definitions completing with a synthetic reminder shelf so the DynamicOn key changes and rebuilds.
	h.a.shelfDefs.loaded = true
	h.a.shelfDefs.list = []backend.CategoryDetail{
		{
			Category: backend.Category{ID: 101, Name: "虚构提醒书架"},
			Policy:   map[string]bool{backend.ShelfPolicyUpdateNotification: true},
		},
	}
	touch()
	h.until("dependent switch rebuilt", func() bool {
		return h.tt.HasText(zh.SettingsNoticeShelves()) && h.tt.HasText("虚构提醒书架")
	})
	h.tt.Frame()

	parentAfter, ok := h.tt.Find(zh.SettingsNewChapterNotice())
	if !ok {
		t.Fatalf("parent switch %q missing after rebuild", zh.SettingsNewChapterNotice())
	}
	subAfter, ok := h.tt.Find(zh.SettingsNoticeShelves())
	if !ok {
		t.Fatalf("dependent switch %q missing after rebuild", zh.SettingsNoticeShelves())
	}
	if d := subAfter.X - parentAfter.X; math.Abs(float64(d-settingsIndent)) > 1 {
		t.Fatalf("after rebuild: expected indent %.2f DIP, got %.2f DIP (parent.X=%.2f, sub.X=%.2f)",
			float32(settingsIndent), d, parentAfter.X, subAfter.X)
	}
}

// Rebuilding the target source picker inside settingsBare when target sources finish loading
// must keep batch-target aligned with its bare sibling batch-remove-old and avoid painting an opaque Surface tile on the glass dialog.
func TestBatchMigrationTargetKeepsBareStyleAfterRebuild(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.screen = screenMain
	h.tt.Resize(1100, 900)
	h.tt.SetDark(false)

	three := apitest.FakeManga(3)
	three.Source = 2
	h.fake.SetManga(3, three)
	h.a.loadLibrary()
	h.until("library reload", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })

	b := &batchMigration{
		open:      true,
		fromID:    "2",
		fromName:  "虚构图源",
		removeOld: true,
		srcState:  loadState{loading: true},
		items:     []*batchItem{{from: h.a.mangaByID(1), state: batchReady}},
	}
	h.a.batchMig = b
	touch()
	h.until("batch dialog mounted while loading", func() bool {
		return h.tt.HasText(zh.MigrationBatchRemoveOld()) && !h.tt.HasText(zh.MigrationBatchTarget())
	})
	h.tt.Frame()

	// Complete async target source loading so batchControls rebuilds batch-target.
	b.srcState = loadState{loaded: true}
	b.targets = []source{{id: "3", name: "虚构目标图源"}}
	touch()
	h.until("batch target row rebuilt", func() bool {
		return h.tt.HasText(zh.MigrationBatchTarget()) && h.tt.HasText(zh.MigrationBatchRemoveOld())
	})
	h.tt.Frame()

	targetRect, ok := h.tt.Find(zh.MigrationBatchTarget())
	if !ok {
		t.Fatalf("target row %q missing", zh.MigrationBatchTarget())
	}
	removeRect, ok := h.tt.Find(zh.MigrationBatchRemoveOld())
	if !ok {
		t.Fatalf("sibling row %q missing", zh.MigrationBatchRemoveOld())
	}
	if dx := targetRect.X - removeRect.X; math.Abs(float64(dx)) > 1 {
		t.Fatalf("batch-target left edge X=%.2f misaligned with bare sibling batch-remove-old X=%.2f (delta=%.2f DIP)",
			targetRect.X, removeRect.X, dx)
	}

	// Sample the row background in the empty horizontal band between the label and the right-side control,
	// and verify batch-target does not paint an opaque Surface card over the glass dialog.
	img := h.tt.Image()
	sx := float32(img.Bounds().Dx()) / 1100
	sy := float32(img.Bounds().Dy()) / 900
	sample := func(x, y float32) color.NRGBA {
		return color.NRGBAModel.Convert(img.At(int(x*sx), int(y*sy))).(color.NRGBA)
	}
	sampleX := targetRect.X + targetRect.W/2
	targetBg := sample(sampleX, targetRect.Y+targetRect.H/2)
	siblingBg := sample(sampleX, removeRect.Y+removeRect.H/2)
	surfaceColor := styleColorToNRGBA(kitTokensFor(lightTheme, false).Surface)

	if colorDistance(targetBg, surfaceColor) <= 3 && colorDistance(siblingBg, surfaceColor) > 3 {
		t.Fatalf("batch-target painted opaque Surface card %+v instead of bare overlay background %+v (targetRect=%+v, removeRect=%+v)",
			targetBg, siblingBg, targetRect, removeRect)
	}
	if colorDistance(targetBg, siblingBg) > 6 {
		t.Fatalf("batch-target background %+v diverges from bare sibling %+v (Surface=%+v, sampleX=%.2f, targetRect=%+v, removeRect=%+v)",
			targetBg, siblingBg, surfaceColor, sampleX, targetRect, removeRect)
	}
}

func styleColorToNRGBA(c style.Color) color.NRGBA {
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: c.A}
}

func colorDistance(a, b color.NRGBA) int {
	dr := int(a.R) - int(b.R)
	dg := int(a.G) - int(b.G)
	db := int(a.B) - int(b.B)
	if dr < 0 {
		dr = -dr
	}
	if dg < 0 {
		dg = -dg
	}
	if db < 0 {
		db = -db
	}
	return max(dr, max(dg, db))
}

// Opt-in screenshot generator for PR Before/After evidence.
// Set SUKIMI_DYNAMIC_CTX_SHOTS=/tmp/shots and SUKIMI_DYNAMIC_CTX_PREFIX=before (or after).
func TestSettingsDynamicContextShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_DYNAMIC_CTX_SHOTS")
	if dir == "" {
		t.Skip("run only when exporting dynamic-context screenshots")
	}
	prefix := os.Getenv("SUKIMI_DYNAMIC_CTX_PREFIX")
	if prefix == "" {
		prefix = "shot"
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}

	save := func(h *harness, name string) {
		for range 4 {
			h.tt.Advance(200 * time.Millisecond)
			h.tt.Frame()
		}
		f, err := os.Create(filepath.Join(dir, prefix+"-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}

		// Scenario 1: General Settings notification dependent row after async shelfDefs load.
		h1 := libraryUIHarness(t)
		h1.tt.Resize(1100, 900)
		h1.tt.SetDark(dark)
		h1.a.shelfDefs.loaded = false
		h1.a.shelfDefs.list = nil
		openSettingsTab(h1, "general")
		h1.until("notification section visible", func() bool {
			return h1.tt.HasText(zh.SettingsNewChapterNotice()) && h1.tt.HasText(zh.SettingsNoticeFavorites())
		})
		h1.tt.Frame()
		h1.a.shelfDefs.loaded = true
		h1.a.shelfDefs.list = []backend.CategoryDetail{
			{
				Category: backend.Category{ID: 101, Name: "虚构提醒书架"},
				Policy:   map[string]bool{backend.ShelfPolicyUpdateNotification: true},
			},
		}
		touch()
		h1.until("dependent switch rebuilt", func() bool {
			return h1.tt.HasText(zh.SettingsNoticeShelves()) && h1.tt.HasText("虚构提醒书架")
		})
		save(h1, "general-notice-"+theme)

		// Scenario 2: Batch migration dialog target source row after async sources load.
		h2 := libraryUIHarness(t)
		h2.tt.Resize(1100, 900)
		h2.tt.SetDark(dark)
		b := &batchMigration{
			open:      true,
			fromID:    "2",
			fromName:  "虚构图源",
			removeOld: true,
			srcState:  loadState{loading: true},
			items:     []*batchItem{{from: h2.a.mangaByID(1), state: batchReady}},
		}
		h2.a.batchMig = b
		touch()
		h2.until("batch dialog mounted while loading", func() bool {
			return h2.tt.HasText(zh.MigrationBatchRemoveOld()) && !h2.tt.HasText(zh.MigrationBatchTarget())
		})
		h2.tt.Frame()
		b.srcState = loadState{loaded: true}
		b.targets = []source{{id: "3", name: "虚构目标图源"}}
		touch()
		h2.until("batch target row rebuilt", func() bool {
			return h2.tt.HasText(zh.MigrationBatchTarget()) && h2.tt.HasText(zh.MigrationBatchRemoveOld())
		})
		save(h2, "batch-target-"+theme)
	}
}

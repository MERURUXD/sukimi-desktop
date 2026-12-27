package app

import (
	"strconv"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func ratingChartRadioNodes(t *testing.T, tt *ui.Tester) map[int]ui.AccessInfo {
	t.Helper()
	if _, ok := tt.AccessByRole(ui.RoleRadioGroup, zh.TrackingMyScore()); !ok {
		t.Fatalf("missing RoleRadioGroup %q", zh.TrackingMyScore())
	}
	nodes := make(map[int]ui.AccessInfo, 10)
	for n := 1; n <= 10; n++ {
		label := zh.TrackingScore(strconv.Itoa(n))
		node, ok := tt.AccessByRole(ui.RoleRadio, label)
		if !ok {
			t.Fatalf("missing RoleRadio %q", label)
		}
		nodes[n] = node
	}
	return nodes
}

func assertRatingChartChecked(t *testing.T, tt *ui.Tester, want int) {
	t.Helper()
	nodes := ratingChartRadioNodes(t, tt)
	for n := 1; n <= 10; n++ {
		wantChecked := n == want
		if nodes[n].Checked != wantChecked {
			t.Errorf("score %d RoleRadio Checked = %v, want %v", n, nodes[n].Checked, wantChecked)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
}

func assertRatingChartHeader(t *testing.T, tt *ui.Tester, wantScore int) {
	t.Helper()
	texts := tt.Texts()
	title := zh.TrackingMyScore()
	if wantScore == 0 {
		for i := 0; i+1 < len(texts); i++ {
			if texts[i] == title && texts[i+1] == zh.TrackingUnrated() {
				return
			}
		}
		t.Fatalf("expected header [%q %q]; visible texts %q", title, zh.TrackingUnrated(), texts)
	}
	word := zh.TrackingRatingWord(wantScore)
	digit := strconv.Itoa(wantScore)
	for i := 0; i+2 < len(texts); i++ {
		if texts[i] == title && texts[i+1] == word && texts[i+2] == digit {
			return
		}
	}
	t.Fatalf("expected header [%q %q %q] for score %d; visible texts %q", title, word, digit, wantScore, texts)
}

func TestRatingChartA11yAndKeyboardNavigation(t *testing.T) {
	t.Run("rated score 8", func(t *testing.T) {
		h := trackPanelHarness(t, fakeTrackers)
		h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, TotalChapters: 3, Score: 8, DisplayScore: "8"}})
		h.a.reloadMangaTracks(1)
		h.until("linked rated 8", func() bool {
			return h.tt.HasText(zh.TrackingRatingWord(8)) && h.tt.HasText(zh.TrackingBangumiDetails())
		})
		h.tt.MoveTo(ui.Point{X: 1, Y: 1})
		h.settle()

		// 1. Only score 8 exposes Checked == true.
		assertRatingChartChecked(t, h.tt, 8)
		assertRatingChartHeader(t, h.tt, 8)

		// 2. Tab from preceding control lands directly on checked score 8.
		if err := h.tt.Focus(zh.TrackingBgmEntry()); err != nil {
			t.Fatalf("focus preceding control %q: %v", zh.TrackingBgmEntry(), err)
		}
		h.tt.Frame()
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		cur, ok := focusedAccess(h.tt)
		if !ok || cur.Role != ui.RoleRadio || cur.Name != zh.TrackingScore("8") || !cur.Checked {
			t.Fatalf("Tab entered rating chart on %+v (ok=%v), want checked %q", cur, ok, zh.TrackingScore("8"))
		}

		// 3. Arrow, Home, and End keys roam inside the group without changing the saved score.
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		if cur, ok = focusedAccess(h.tt); !ok || cur.Name != zh.TrackingScore("9") {
			t.Fatalf("KeyRight focused %+v (ok=%v), want %q", cur, ok, zh.TrackingScore("9"))
		}
		assertRatingChartHeader(t, h.tt, 9)

		h.tt.Key(0, ui.KeyEnd)
		h.tt.Frame()
		if cur, ok = focusedAccess(h.tt); !ok || cur.Name != zh.TrackingScore("10") {
			t.Fatalf("KeyEnd focused %+v (ok=%v), want %q", cur, ok, zh.TrackingScore("10"))
		}
		assertRatingChartHeader(t, h.tt, 10)

		h.tt.Key(0, ui.KeyHome)
		h.tt.Frame()
		if cur, ok = focusedAccess(h.tt); !ok || cur.Name != zh.TrackingScore("1") {
			t.Fatalf("KeyHome focused %+v (ok=%v), want %q", cur, ok, zh.TrackingScore("1"))
		}
		assertRatingChartHeader(t, h.tt, 1)

		// Move right 4 times to reach score 5.
		for range 4 {
			h.tt.Key(0, ui.KeyRight)
			h.tt.Frame()
		}
		if cur, ok = focusedAccess(h.tt); !ok || cur.Name != zh.TrackingScore("5") {
			t.Fatalf("roaming to 5 focused %+v (ok=%v), want %q", cur, ok, zh.TrackingScore("5"))
		}
		assertRatingChartHeader(t, h.tt, 5)
		if got := h.a.mangaTracking(1).records[0].Score; got != 8 || len(h.a.mangaTracking(1).queue) != 0 {
			t.Fatalf("arrow navigation changed score: record=%.0f queue=%+v", got, h.a.mangaTracking(1).queue)
		}

		// 4. Pointer entering and leaving the rating chart must not wipe out keyboard focus preview.
		r3, ok := h.tt.Find(zh.TrackingScore("3"))
		if !ok {
			t.Fatalf("missing score 3 bounds")
		}
		h.tt.MoveTo(ui.Point{X: r3.X + r3.W/2, Y: r3.Y + r3.H/2})
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 3)

		h.tt.MoveTo(ui.Point{X: 1, Y: 1})
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 5)

		// 5. A single Tab leaves the entire 10-score radio group to Bangumi details and restores score 8 preview.
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		if cur, ok = focusedAccess(h.tt); !ok || cur.Role == ui.RoleRadio || cur.Name != zh.TrackingBangumiDetails() {
			t.Fatalf("single Tab from rating chart focused %+v (ok=%v), want %q", cur, ok, zh.TrackingBangumiDetails())
		}
		assertRatingChartHeader(t, h.tt, 8)

		// 6. Re-enter, move to 9, press Enter -> commits score 9 and updates Checked.
		h.tt.Key(ui.Shift, ui.KeyTab)
		h.tt.Frame()
		if cur, ok = focusedAccess(h.tt); !ok || cur.Name != zh.TrackingScore("8") {
			t.Fatalf("Shift+Tab re-entered on %+v (ok=%v), want checked %q", cur, ok, zh.TrackingScore("8"))
		}
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyEnter)
		h.until("score 9 committed via Enter", func() bool {
			r := h.a.mangaTracking(1).records
			return len(r) == 1 && r[0].Score == 9 && len(h.a.mangaTracking(1).queue) == 0
		})
		h.tt.Frame()
		assertRatingChartChecked(t, h.tt, 9)

		// 7. Move left to 8, press Space -> commits score 8 and updates Checked.
		h.tt.Key(0, ui.KeyLeft)
		h.tt.Frame()
		h.tt.Key(0, ui.KeySpace)
		h.until("score 8 committed via Space", func() bool {
			r := h.a.mangaTracking(1).records
			return len(r) == 1 && r[0].Score == 8 && len(h.a.mangaTracking(1).queue) == 0
		})
		h.tt.Frame()
		assertRatingChartChecked(t, h.tt, 8)

		// 8. Move to a different score and press Escape -> does not change the saved score or queue an update.
		h.tt.Key(0, ui.KeyLeft)
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 7)
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		if got := h.a.mangaTracking(1).records[0].Score; got != 8 || len(h.a.mangaTracking(1).queue) != 0 {
			t.Fatalf("Escape changed score: record=%.0f queue=%+v", got, h.a.mangaTracking(1).queue)
		}
	})

	t.Run("unrated", func(t *testing.T) {
		h := trackPanelHarness(t, fakeTrackers)
		h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, TotalChapters: 3}})
		h.a.reloadMangaTracks(1)
		h.until("linked unrated", func() bool {
			return h.tt.HasText(zh.TrackingUnrated()) && h.tt.HasText(zh.TrackingBangumiDetails())
		})
		h.tt.MoveTo(ui.Point{X: 1, Y: 1})
		h.settle()

		assertRatingChartChecked(t, h.tt, 0)
		assertRatingChartHeader(t, h.tt, 0)

		// Tab from preceding control enters on score 1 and previews score 1.
		if err := h.tt.Focus(zh.TrackingBgmEntry()); err != nil {
			t.Fatalf("focus preceding control %q: %v", zh.TrackingBgmEntry(), err)
		}
		h.tt.Frame()
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		cur, ok := focusedAccess(h.tt)
		if !ok || cur.Role != ui.RoleRadio || cur.Name != zh.TrackingScore("1") {
			t.Fatalf("Tab entered unrated chart on %+v (ok=%v), want %q", cur, ok, zh.TrackingScore("1"))
		}
		assertRatingChartHeader(t, h.tt, 1)

		// Roam right to score 2; preview updates without submitting.
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 2)

		// Single Tab leaves directly to Bangumi details and restores Unrated.
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		if cur, ok = focusedAccess(h.tt); !ok || cur.Name != zh.TrackingBangumiDetails() {
			t.Fatalf("single Tab from unrated chart focused %+v (ok=%v), want %q", cur, ok, zh.TrackingBangumiDetails())
		}
		assertRatingChartHeader(t, h.tt, 0)
		assertRatingChartChecked(t, h.tt, 0)

		// Re-enter via Shift+Tab and press Escape -> still unrated, nothing queued.
		h.tt.Key(ui.Shift, ui.KeyTab)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		if got := h.a.mangaTracking(1).records[0].Score; got != 0 || len(h.a.mangaTracking(1).queue) != 0 {
			t.Fatalf("Escape changed unrated score: record=%.0f queue=%+v", got, h.a.mangaTracking(1).queue)
		}
	})
}

func TestRatingChartKeyboardOverridesStationaryHover(t *testing.T) {
	setup := func(t *testing.T) *harness {
		t.Helper()
		h := trackPanelHarness(t, fakeTrackers)
		h.fake.SetTracks([]apitest.Track{{ID: 5, TrackerID: 1, MangaID: 1, RemoteID: "7", Title: "中文星海", Status: 1, TotalChapters: 3, Score: 8, DisplayScore: "8"}})
		h.a.reloadMangaTracks(1)
		h.until("linked rated 8", func() bool {
			return h.tt.HasText(zh.TrackingRatingWord(8)) && h.tt.HasText(zh.TrackingBangumiDetails())
		})
		return h
	}
	scoreRect := func(t *testing.T, h *harness, n int) ui.Rect {
		t.Helper()
		r, ok := h.tt.Find(zh.TrackingScore(strconv.Itoa(n)))
		if !ok {
			t.Fatalf("missing score %d bounds", n)
		}
		return r
	}
	assertSavedScore := func(t *testing.T, h *harness, want float64, ctx string) {
		t.Helper()
		tr := h.a.mangaTracking(1)
		if len(tr.records) != 1 || tr.records[0].Score != want || len(tr.queue) != 0 {
			t.Fatalf("%s: record=%+v queue=%+v, want score %.0f with empty queue", ctx, tr.records, tr.queue, want)
		}
	}

	t.Run("before Tab entry", func(t *testing.T) {
		h := setup(t)

		// Leave the pointer stationary over score 3 before Tabbing into the rating chart.
		r3 := scoreRect(t, h, 3)
		h.tt.MoveTo(ui.Point{X: r3.X + r3.W/2, Y: r3.Y + r3.H/2})
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 3)

		if err := h.tt.Focus(zh.TrackingBgmEntry()); err != nil {
			t.Fatalf("focus preceding control %q: %v", zh.TrackingBgmEntry(), err)
		}
		h.tt.Frame()
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		cur, ok := focusedAccess(h.tt)
		if !ok || cur.Role != ui.RoleRadio || cur.Name != zh.TrackingScore("8") || !cur.Checked {
			t.Fatalf("Tab entered rating chart on %+v (ok=%v), want checked %q", cur, ok, zh.TrackingScore("8"))
		}
		// Keyboard focus must override stationary hover on score 3.
		assertRatingChartHeader(t, h.tt, 8)

		// Right/Left/End/Home must follow focus without submitting, even while pointer remains on score 3.
		steps := []struct {
			key  ui.Key
			want int
		}{
			{ui.KeyRight, 9},
			{ui.KeyLeft, 8},
			{ui.KeyLeft, 7},
			{ui.KeyEnd, 10},
			{ui.KeyHome, 1},
		}
		for _, st := range steps {
			h.tt.Key(0, st.key)
			h.tt.Frame()
			cur, ok = focusedAccess(h.tt)
			if !ok || cur.Name != zh.TrackingScore(strconv.Itoa(st.want)) {
				t.Fatalf("key %v focused %+v (ok=%v), want %q", st.key, cur, ok, zh.TrackingScore(strconv.Itoa(st.want)))
			}
			assertRatingChartHeader(t, h.tt, st.want)
		}
		assertSavedScore(t, h, 8, "keyboard navigation with stationary pointer")
		assertRatingChartChecked(t, h.tt, 8)

		// Moving the pointer again (within the same column or into another column) restores hover preview.
		h.tt.MoveTo(ui.Point{X: r3.X + r3.W/2 + 1, Y: r3.Y + r3.H/2})
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 3)

		r4 := scoreRect(t, h, 4)
		h.tt.MoveTo(ui.Point{X: r4.X + r4.W/2, Y: r4.Y + r4.H/2})
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 4)

		// Resuming keyboard navigation overrides the stationary hover on score 4 again.
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 2)

		// Single Tab exit without confirming leaves to Bangumi details and restores saved score 8.
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		if cur, ok = focusedAccess(h.tt); !ok || cur.Role == ui.RoleRadio || cur.Name != zh.TrackingBangumiDetails() {
			t.Fatalf("single Tab from rating chart focused %+v (ok=%v), want %q", cur, ok, zh.TrackingBangumiDetails())
		}
		assertRatingChartHeader(t, h.tt, 8)
		assertRatingChartChecked(t, h.tt, 8)
		assertSavedScore(t, h, 8, "Tab exit without confirming")

		// Re-enter, move focus to score 7, and press Escape -> does not change saved score.
		h.tt.Key(ui.Shift, ui.KeyTab)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyLeft)
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 7)
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		assertSavedScore(t, h, 8, "Escape with stationary pointer")
	})

	t.Run("after mouse click", func(t *testing.T) {
		h := setup(t)

		// Click score 6 so the pointer stays stationary on score 6, then roam with keyboard.
		h.click(zh.TrackingScore("6"))
		h.until("score 6 saved", func() bool {
			tr := h.a.mangaTracking(1)
			return len(tr.records) == 1 && tr.records[0].Score == 6 && len(tr.queue) == 0
		})
		h.tt.Frame()
		assertRatingChartChecked(t, h.tt, 6)
		assertRatingChartHeader(t, h.tt, 6)

		// Clicking the already-selected score 6 again is a no-op.
		h.click(zh.TrackingScore("6"))
		assertSavedScore(t, h, 6, "re-clicking current score 6")

		// Arrow/Home/End after mouse click must immediately override the stationary hover on score 6.
		postClickSteps := []struct {
			key  ui.Key
			want int
		}{
			{ui.KeyLeft, 5},
			{ui.KeyRight, 6},
			{ui.KeyRight, 7},
			{ui.KeyEnd, 10},
			{ui.KeyHome, 1},
		}
		for _, st := range postClickSteps {
			h.tt.Key(0, st.key)
			h.tt.Frame()
			cur, ok := focusedAccess(h.tt)
			if !ok || cur.Name != zh.TrackingScore(strconv.Itoa(st.want)) {
				t.Fatalf("post-click key %v focused %+v (ok=%v), want %q", st.key, cur, ok, zh.TrackingScore(strconv.Itoa(st.want)))
			}
			assertRatingChartHeader(t, h.tt, st.want)
		}
		assertSavedScore(t, h, 6, "post-click keyboard navigation")

		// Moving the pointer to score 9 resumes hover preview, and subsequent keyboard navigation overrides it.
		r9 := scoreRect(t, h, 9)
		h.tt.MoveTo(ui.Point{X: r9.X + r9.W/2, Y: r9.Y + r9.H/2})
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 9)

		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 2)

		// Single Tab exit without confirming leaves to Bangumi details and restores saved score 6.
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		if cur, ok := focusedAccess(h.tt); !ok || cur.Role == ui.RoleRadio || cur.Name != zh.TrackingBangumiDetails() {
			t.Fatalf("post-click single Tab focused %+v (ok=%v), want %q", cur, ok, zh.TrackingBangumiDetails())
		}
		assertRatingChartHeader(t, h.tt, 6)
		assertRatingChartChecked(t, h.tt, 6)
		assertSavedScore(t, h, 6, "post-click Tab exit without confirming")

		// Re-enter, move focus to score 7, and press Escape -> does not change saved score.
		h.tt.Key(ui.Shift, ui.KeyTab)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyRight)
		h.tt.Frame()
		assertRatingChartHeader(t, h.tt, 7)
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		assertSavedScore(t, h, 6, "post-click Escape")
	})
}

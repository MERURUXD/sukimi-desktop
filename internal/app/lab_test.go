package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestComponentLabAllPagesAndInteractions(t *testing.T) {
	heavyTest(t)
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	resetEpoch()
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(960), float32(620))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	// Visit all seven categories and make sure each renders without panicking.
	for _, entry := range labNavEntries {
		title := entry.title(zh)
		// On short windows, the last sidebar entries are outside the visible scrolling area.
		if r, ok := tt.Find(title); ok && r.Y+r.H > 500 {
			tt.Scroll(ui.Point{X: r.X + 10, Y: 300}, 0, 400)
		}
		if err := tt.Click(title); err != nil {
			t.Fatalf("Clicking sidebar category %q failed: %v", title, err)
		}
		tt.Frame()
		if lab.page != entry.id {
			t.Fatalf("After clicking %q, want active page %q, got %q", title, entry.id, lab.page)
		}
	}

	// Exercise material and background switches.
	act(func() {
		lab.materialIdx = int(glassFrost)
		lab.backdropIdx = 2
	})()
	tt.Frame()
	if glassStyleNow != glassFrost {
		t.Fatalf("Selecting Frost should set glassStyleNow=glassFrost; got %v", glassStyleNow)
	}

	// Exercise the debugger inspector popMorph and the accessibility controls.
	act(func() { lab.page = labControls })()
	tt.Frame()
	if err := tt.Click(zh.LabInspector()); err != nil {
		t.Fatalf("Clicking the Inspector button in the top bar failed: %v", err)
	}
	tt.Frame()
	if !lab.inspectorOpen {
		t.Fatal("inspectorOpen should be true after clicking Inspector")
	}
	act(func() {
		lab.a11yHighContrast = true
		lab.a11yReduceTransparency = true
		lab.textModeIdx = int(labTextOverflow)
	})()
	tt.Frame()
	if !kitPrefsPreview.Active || !kitPrefsPreview.HighContrast || !kitPrefsPreview.ReduceTransparency {
		t.Fatal("Accessibility preview override was not applied")
	}

	// Open and close both the Sheet and Dialog in Overlays.
	act(func() {
		lab.inspectorOpen = false
		lab.a11yReduceTransparency = false
		lab.a11yHighContrast = false
		lab.textModeIdx = 0
		lab.page = labOverlays
	})()
	tt.Frame()
	if err := tt.Click(zh.LabOvOpenSheet()); err != nil {
		t.Fatalf("Clicking Open Category Sheet failed: %v", err)
	}
	tt.Frame()
	if !lab.sheetOpen {
		t.Fatal("sheetOpen should be true after clicking")
	}
	if err := tt.Click(zh.CommonDone()); err != nil {
		t.Fatalf("Clicking Done in the sheet failed: %v", err)
	}
	tt.Frame()
	if lab.sheetOpen {
		t.Fatal("Clicking Done should close the sheet")
	}

	if err := tt.Click(zh.LabOvOpenDialog()); err != nil {
		t.Fatalf("Clicking Open Confirmation Dialog failed: %v", err)
	}
	tt.Frame()
	if !lab.dialogOpen {
		t.Fatal("dialogOpen should be true after clicking")
	}
	if err := tt.Click(zh.LabOvConfirm()); err != nil {
		t.Fatalf("Clicking Confirm in the dialog failed: %v", err)
	}
	tt.Frame()
	if lab.dialogOpen {
		t.Fatal("Clicking Confirm should close the dialog")
	}

	// Check that Reset restores every parameter.
	act(func() {
		lab.forceDisabled = true
		lab.forceCompact = true
	})()
	tt.Frame()
	if err := tt.Click(zh.LabReset()); err != nil {
		t.Fatalf("Clicking Reset at the bottom of the sidebar failed: %v", err)
	}
	tt.Frame()
	if lab.forceDisabled || lab.forceCompact || lab.materialIdx != 0 || lab.backdropIdx != 0 {
		t.Fatal("Reset did not restore the default state")
	}
}

func TestComponentLabEnglishLocale(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(960), float32(620))
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	// In English, sidebar navigation, the debugger in the toolbar, and Reset should use the English catalog.
	if err := tt.Click("Controls"); err != nil {
		t.Fatalf("Could not find Controls in the English sidebar: %v", err)
	}
	tt.Frame()
	if lab.page != labControls {
		t.Fatalf("After clicking Controls, want active page %q, got %q", labControls, lab.page)
	}
	if err := tt.Click("Inspector"); err != nil {
		t.Fatalf("Could not find Inspector in the English UI: %v", err)
	}
	tt.Frame()
	if !lab.inspectorOpen {
		t.Fatal("Clicking Inspector in the English UI should open the inspector panel")
	}
	if err := tt.Click("Reset all"); err != nil {
		t.Fatalf("Could not find Reset all in the English UI: %v", err)
	}
}

// TestComponentLabCharts renders the Data and Charts examples and cycles through their card widths.
// Clicking covers on Week and Month Updates does not open Details because Lab has no server.
func TestComponentLabCharts(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(2400))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()
	if err := tt.Click(zh.LabNavCharts()); err != nil {
		t.Fatalf("Clicking Data and Charts in the sidebar failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if lab.page != labCharts {
		t.Fatalf("wanted the page to change to %q; got %q", labCharts, lab.page)
	}
	for _, s := range []string{
		zh.LabChartsRating(),
		homeModuleTitle(zh, "stats"), zh.HomeStatsBasis(),
		homeModuleTitle(zh, "week"), homeModuleTitle(zh, "month"),
	} {
		if !tt.HasText(s) {
			t.Fatalf("Charts page is missing %q", s)
		}
	}
	if !tt.HasExactText("8.4") {
		t.Fatal("Charts page is missing the score")
	}
	if _, ok := tt.Find(zh.TrackingYou()); !ok {
		t.Fatalf("Rating distribution should show %q when the user has rated the title", zh.TrackingYou())
	}
	// The rating More action normally opens the Details info panel. Lab disables pointer interaction for the sample, so the panel does not open.
	if !tt.HasText(zh.LabChartsRatingInertHint()) {
		t.Fatal("Rating distribution should explain that it does not respond to the pointer")
	}
	more, ok := tt.Find(zh.TrackingBangumiDetails())
	if !ok {
		t.Fatalf("Could not find %q in the rating distribution", zh.TrackingBangumiDetails())
	}
	tt.ClickAt(ui.Point{X: more.X + more.W/2, Y: more.Y + more.H/2})
	tt.Frame()
	if lab.host.trackSheet != nil {
		t.Fatal("Clicking More in the Lab rating distribution should not open the tracking panel")
	}

	// Without a personal rating, do not label it as yours. Show a dash when the tracker has no score.
	if err := tt.Click(zh.LabChartsRatingPublic()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find(zh.TrackingYou()); ok {
		t.Fatal("Rating distribution should not say You when there is no personal rating")
	}
	if err := tt.Click(zh.LabChartsRatingNone()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// Match the score whole: the sidebar's page build time can also contain 8.4.
	if _, ok := tt.Find("—"); !ok || tt.HasExactText("8.4") {
		t.Fatal("Expected a dash instead of a score when there are no ratings")
	}

	// Reading Statistics shows Most Read only when wide with a full year; a card with just a few days still renders.
	ch := lab.chartData
	sum := lab.host.homeStatsSum(ch.statsYear)
	if !sum.Any || sum.Streak < 12 || sum.YearDone == 0 || len(sum.Top) == 0 {
		t.Fatalf("Full-year sample data is incomplete: streak=%d year=%d top=%d", sum.Streak, sum.YearDone, len(sum.Top))
	}
	if err := tt.Click(zh.LabChartsWide()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(zh.HomeStatsTop()) {
		t.Fatalf("Wide reading stats layout should show %q", zh.HomeStatsTop())
	}
	if err := tt.Click(zh.LabChartsFresh()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !lab.host.homeStatsSum(ch.statsFresh).Any || !tt.HasText(zh.HomeStatsBasis()) {
		t.Fatal("Reading stats should render the card even with very recent data")
	}

	// Click the middle of Week without opening Details, then switch to the empty sample and check its empty state.
	r, ok := tt.Find(homeModuleTitle(zh, "week"))
	if !ok {
		t.Fatal("Could not find the This Week card")
	}
	tt.ClickAt(ui.Point{X: r.X + 120, Y: r.Y + 180})
	tt.Frame()
	if lab.host.detail != nil {
		t.Fatal("The Lab's This Week card should not open details")
	}
	if err := tt.Click(zh.LabChartsEmpty()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(zh.HomeWeekEmptyTitle()) {
		t.Fatalf("Empty sample should show %q", zh.HomeWeekEmptyTitle())
	}

	// Month Updates renders both at full width and while loading.
	if err := tt.Click(zh.LabChartsLoading()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ch.monthIdx != 2 {
		t.Fatalf("After selecting the loading state, monthIdx should be 2; got %d", ch.monthIdx)
	}
	if lab.host.detail != nil {
		t.Fatal("The Lab should not open details")
	}
}

func TestComponentLabChartsEnglish(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(2400))
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()
	en := locales.In("en")
	if err := tt.Click(en.LabNavCharts()); err != nil {
		t.Fatalf("Could not find %q in the English UI: %v", en.LabNavCharts(), err)
	}
	tt.Frame()
	tt.Frame()
	// Title-row descriptions use a.messages() and must follow the preview's English locale.
	for _, s := range []string{en.LabChartsRating(), en.HomeModuleStats(), en.HomeStatsBasis(), en.TrackingYou()} {
		if !tt.HasText(s) {
			t.Fatalf("English Charts page is missing %q", s)
		}
	}
}

// TestComponentLabHome renders all five Home widgets without opening Details from covers.
// It exercises Continue Reading style and empty state, and the Downloads pause state.
func TestComponentLabHome(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(2700))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()
	if err := tt.Click(zh.LabNavHome()); err != nil {
		t.Fatalf("Clicking Home Widgets in the sidebar failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if lab.page != labHome {
		t.Fatalf("wanted the page to change to %q; got %q", labHome, lab.page)
	}
	for _, id := range []string{"continue", "stale", "later", "random", "downloads"} {
		if !tt.HasText(homeModuleTitle(zh, id)) {
			t.Fatalf("Home Widgets page is missing the %q card", homeModuleTitle(zh, id))
		}
	}
	h := lab.homeData
	if len(h.page.reads) == 0 {
		t.Fatal("Sample recent reads should show a title to continue reading")
	}
	if !tt.HasText(zh.LabChartsInertHint()) {
		t.Fatal("Continue Reading should explain that the card does not respond to the pointer")
	}

	// Click both the cover (on the right at half width) and the text of Continue Reading without opening Details.
	// Without the pointer guard, clicking the cover would attempt a server request.
	first := h.page.reads[0]
	r, ok := tt.Find(first.title)
	if !ok {
		t.Fatalf("Could not find Continue Reading title %q", first.title)
	}
	hint, _ := tt.Find(zh.LabChartsInertHint())
	cardW := home.HalfW(hint.W)
	for _, fx := range []float32{0.1, 0.5, 0.7, 0.8, 0.9} {
		for _, dy := range []float32{0, 40, 100} {
			tt.ClickAt(ui.Point{X: hint.X + cardW*fx, Y: r.Y + dy})
			tt.Frame()
			if lab.host.detail != nil || lab.homeData.contState != 0 {
				t.Fatalf("Clicking the Lab's Continue Reading card (%.0f%%, +%.0f) should do nothing", fx*100, dy)
			}
		}
	}
	// Random Picks and Read Later covers obey the same restriction.
	for _, id := range []string{"random", "later", "stale"} {
		r, ok := tt.Find(homeModuleTitle(zh, id))
		if !ok {
			t.Fatalf("Could not find the %q card", id)
		}
		// The covers sit one row below the heading.
		for _, pt := range [][2]float32{{30, 180}, {30, 220}, {120, 200}, {220, 200}} {
			tt.ClickAt(ui.Point{X: r.X + pt[0], Y: r.Y + pt[1]})
			tt.Frame()
			if lab.host.detail != nil {
				t.Fatalf("Clicking the cover for %q in the Lab should not open details", id)
			}
		}
	}

	// A different title changes only the Continue Reading selection.
	cur := h.page.cur
	if err := tt.Click(zh.LabHomeNextWork()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(h.page.reads) > 1 && h.page.cur == cur {
		t.Fatal("Continue Reading should show a different title after clicking the next-title control")
	}
	// A different batch only advances the batch counter.
	batch := h.page.batch
	if err := tt.Click(zh.HomeRandomNewBatchShort()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if h.page.batch != batch+1 {
		t.Fatalf("Changing the batch should increment its number by one; got %d to %d", batch, h.page.batch)
	}

	// The ticket style is recorded in the Home layout.
	if err := tt.Click(zh.LabHomeStyleTicket()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := lab.host.cfg.Home.Style["continue"]; got != contStyles[1].id {
		t.Fatalf("Continue Reading style after selecting Ticket should be %q; got %q", contStyles[1].id, got)
	}

	// Check the Continue Reading empty state.
	if err := tt.Click(zh.LabHomeNotStarted()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(zh.HomeStartTitle()) {
		t.Fatalf("Expected %q before reading begins", zh.HomeStartTitle())
	}
	if err := tt.Click(zh.LabHomeCaughtUp()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(zh.HomeCaughtUpTitle()) {
		t.Fatalf("Expected %q when all chapters are read", zh.HomeCaughtUpTitle())
	}

	// Pausing Downloads displays 「已暂停」 in the card as well as on the toggle.
	count := func(s string) int {
		n := 0
		for _, x := range tt.Texts() {
			if x == s {
				n++
			}
		}
		return n
	}
	before := count(zh.HomeDownloadPaused())
	if err := tt.Click(zh.LabHomePaused()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lab.host.downloads.running {
		t.Fatal("Selecting Paused should stop the download queue")
	}
	if count(zh.HomeDownloadPaused()) <= before {
		t.Fatalf("Download card should show %q after pausing", zh.HomeDownloadPaused())
	}
	if lab.host.detail != nil {
		t.Fatal("The Lab should not open details")
	}
}

// TestComponentLabTracking renders all four tracking-strip states and four sample panels.
// More must not open a panel; the signed-out setting affects only the strip.
func TestComponentLabTracking(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(1600))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()
	if err := tt.Click(zh.LabNavTracking()); err != nil {
		t.Fatalf("Clicking Tracking and Bangumi in the sidebar failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if lab.page != labTracking {
		t.Fatalf("wanted the page to change to %q; got %q", labTracking, lab.page)
	}
	for _, s := range []string{zh.LabTrackAside(), zh.LabTrackSheets(), zh.LabTrackInertHint(), "8.4"} {
		if !tt.HasText(s) {
			t.Fatalf("Tracking page is missing %q", s)
		}
	}
	td := lab.trackData

	// Pointer interaction is disabled in the tracking strip, so More cannot open a panel.
	more, ok := tt.Find(zh.TrackingBangumiDetails())
	if !ok {
		t.Fatalf("Could not find %q on the tracking bar", zh.TrackingBangumiDetails())
	}
	tt.ClickAt(ui.Point{X: more.X + more.W/2, Y: more.Y + more.H/2})
	tt.Frame()
	if lab.host.trackSheet != nil {
		t.Fatal("Clicking More on the Lab tracking bar should not open the tracking panel")
	}

	for i, tab := range []string{zh.LabTrackGuess(), zh.LabTrackNotFound(), zh.LabTrackSignedOut(), zh.LabTrackBound()} {
		if err := tt.Click(tab); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if want := (i + 1) % 4; td.asideIdx != want {
			t.Fatalf("After clicking %q, asideIdx should be %d; got %d", tab, want, td.asideIdx)
		}
		if tab == zh.LabTrackGuess() && !tt.HasText(td.works[1].title) && !tt.HasText("Hoshikuzu Shokudō") {
			t.Fatal("Possible-match state should show the suggested entry")
		}
		// Swap in the signed-out tracker list only for drawing the strip and restore it afterward.
		for _, tk := range lab.host.trackingData().trackers {
			if tk.ID != labAniListID && !tk.LoggedIn {
				t.Fatalf("Clicking %q should not sign out of the real tracking service %s", tab, tk.Name)
			}
		}
	}

	for i, tab := range []string{zh.LabTrackSheetEdit(), zh.LabTrackSheetSearch(), zh.LabTrackSheetBgm(), zh.LabTrackSheetAll()} {
		if err := tt.Click(tab); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if want := (i + 1) % 4; td.sheetIdx != want {
			t.Fatalf("After clicking %q, sheetIdx should be %d; got %d", tab, want, td.sheetIdx)
		}
		if lab.host.trackSheet != nil {
			t.Fatal("Displaying a sample panel in the Lab should not open the host tracking panel")
		}
		if tab == zh.LabTrackSheetSearch() && !tt.HasText("Sōsō no Context: Gaiden") {
			t.Fatal("The search-and-link panel should list search results")
		}
		if tab == zh.LabTrackSheetBgm() && !tt.HasText("Sōsō no Context") {
			t.Fatal("Bangumi entry panel should show the original entry title")
		}
	}
	if lab.host.detail != nil {
		t.Fatal("The Lab should not open details")
	}
}

// TestComponentLabShots captures representative Component Lab states for design checks and visual regressions.
// Run with SUKIMI_LAB_SHOTS pointing to an output directory.
func TestComponentLabShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_LAB_SHOTS")
	if dir == "" {
		t.Skip("Only exports component showcase screenshots when SUKIMI_LAB_SHOTS is set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(820))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: false, TextScale: 1})

	save := func(name string) {
		t.Helper()
		// Settle animations on the fast path, then use the full glass shader only for the captured frame.
		// The CoverFlow backdrop uses the same formula through compiled paintFlowCPU, avoiding full-screen shader interpretation for every pixel.
		setForTest(t, &glassShaderOnCPU, false)
		setForTest(t, &flowShaderOnCPU, false)
		for range 3 {
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
		}
		setForTest(t, &glassShaderOnCPU, true)
		tt.Frame()
		img := tt.Image()
		setForTest(t, &glassShaderOnCPU, false)
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	// Design foundations: light canvas with liquid glass.
	lab.darkInit, lab.dark = true, false
	lab.page = labFoundations
	lab.materialIdx = 0
	lab.backdropIdx = 0
	save("01-foundations-light")

	// Basic controls on a light canvas.
	lab.page = labControls
	save("02-controls-light")

	// Basic controls in dark mode with the CoverFlow backdrop to expose refraction and the contrast floor.
	lab.dark = true
	lab.backdropIdx = int(labBgFlow)
	save("03-controls-dark-flow")

	// Cards and lists in dark mode with the cover-grid backdrop.
	lab.page = labCards
	lab.backdropIdx = int(labBgCanvas)
	save("04-cards-dark")

	// Navigation and toolbars on a light canvas with color bars.
	lab.dark = false
	lab.page = labNavigation
	lab.backdropIdx = int(labBgStripes)
	save("05-navigation-stripes")

	// Overlays: Modal Sheet in dark mode with the flowing backdrop.
	lab.dark = true
	lab.page = labOverlays
	lab.backdropIdx = int(labBgFlow)
	lab.sheetOpen = true
	save("06-overlays-sheet-dark")
	lab.sheetOpen = false

	// State and loading: light canvas, toast, and shimmer skeleton.
	lab.dark = false
	lab.page = labFeedback
	lab.backdropIdx = int(labBgCanvas)
	lab.host.say("已将 3 部作品加入稍后再看")
	save("07-feedback-light")
	lab.host.toastsReset = true

	// Motion and transitions: dark mode, spring rail, SDF droplet bridge sandbox, and slider lens sandbox.
	lab.dark = true
	lab.page = labMotion
	lab.backdropIdx = int(labBgCanvas)
	lab.morphScrub = 0.45
	lab.lensScrub = 0.42
	save("08-motion-dark")

	// Combinations in both themes; temporarily increase window height for the long page.
	lab.page = labCompose
	tt.Resize(float32(1280), float32(4600))
	lab.dark = false
	save("10-compose-light")
	lab.dark = true
	save("11-compose-dark")
	tt.Resize(float32(1280), float32(820))
	lab.morphScrub, lab.lensScrub = 0, 0

	// Data and Charts in both themes; temporarily increase window height for the long page.
	lab.page = labCharts
	tt.Resize(float32(1280), float32(2000))
	lab.dark = false
	save("12-charts-light")
	// Use full width for the dark shot so the set covers both available widths.
	ch := lab.charts()
	ch.statsIdx, ch.weekIdx, ch.monthIdx = 1, 1, 1
	lab.dark = true
	save("13-charts-dark")
	tt.Resize(float32(1280), float32(820))

	// Home widgets: mostly half-width in light mode; full-width with ticket style in dark mode.
	lab.page = labHome
	tt.Resize(float32(1280), float32(2700))
	lab.dark = false
	save("14-home-light")
	hc := lab.homeCards()
	hc.contStyle, hc.contWidth, hc.staleIdx, hc.laterIdx, hc.randomIdx, hc.dlIdx = 1, 1, 1, 1, 1, 1
	lab.dark = true
	save("15-home-dark")
	tt.Resize(float32(1280), float32(820))

	// Tracking and Bangumi: linked with edit-record panel in light mode, possible match with Bangumi entry in dark mode.
	lab.page = labTracking
	tt.Resize(float32(1280), float32(1400))
	lab.dark = false
	tk := lab.tracks()
	tk.sheetIdx = 1
	save("16-tracking-light")
	tk.asideIdx, tk.sheetIdx = 1, 3
	lab.dark = true
	save("17-tracking-dark")
	tt.Resize(float32(1280), float32(820))

	// Icons in both themes: four Kubai Line variants, stroke weights, and the full icon wall.
	lab.page = labIcons
	lab.dark = false
	lab.backdropIdx = int(labBgCanvas)
	save("18-icons-light")
	lab.dark = true
	lab.iconVariant = 1 // Two-tone line variant.
	save("19-icons-dark-duo")
	lab.iconVariant = 0

	// Accessibility and overflow: light mode, high contrast, reduced transparency, and long copy.
	lab.dark = false
	lab.page = labControls
	lab.a11yHighContrast = true
	lab.a11yReduceTransparency = true
	lab.textModeIdx = int(labTextOverflow)
	save("09-a11y-highcontrast-overflow")
}

func TestComponentLabInspectorReachableNarrowEnglish150(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	lab.textModeIdx = 3
	tt := ui.NewTester(lab.view, float32(900), float32(720))
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1.5})
	en := locales.In("en")
	for _, w := range []int{740, 820, 900} {
		lab.inspectorOpen = false
		tt.Resize(float32(w), float32(720))
		tt.Frame()
		r, ok := tt.Find(en.LabInspector())
		if !ok {
			t.Fatalf("Could not find the Inspector button at %d DIP width", w)
		}
		if r.X+r.W > float32(w)-capsRoom()-12+1 {
			t.Fatalf("At %d DIP width, Inspector extends to %.1f and encroaches on the window buttons (limit %.1f)", w, r.X+r.W, float32(w)-capsRoom()-12)
		}
		if err := tt.Click(en.LabInspector()); err != nil {
			t.Fatalf("Clicking Inspector at %d DIP width failed: %v", w, err)
		}
		tt.Frame()
		if !lab.inspectorOpen {
			t.Fatalf("Clicking Inspector at %d DIP width did not open the overlay", w)
		}
	}
}

func TestComponentLabIcons(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(1400))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	if err := tt.Click(zh.LabNavIcons()); err != nil {
		t.Fatalf("Clicking Icons in the sidebar failed: %v", err)
	}
	tt.Frame()
	if lab.page != labIcons {
		t.Fatalf("wanted the page to change to %q; got %q", labIcons, lab.page)
	}
	for _, s := range []string{zh.LabIconsControls(), zh.LabIconsSpotlight(), zh.LabIconsContexts(), zh.LabIconsGroupNav()} {
		if !tt.HasText(s) {
			t.Fatalf("Icons page is missing %q", s)
		}
	}

	// Switch variant and stroke width, click an icon to select it, then play them all.
	if err := tt.Click(zh.LabIconsVarLineDuo()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lab.iconVariant != 1 {
		t.Fatalf("After switching to the two-tone line variant, iconVariant should be 1; got %d", lab.iconVariant)
	}
	if err := tt.Click(zh.LabIconsPlayAll()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lab.iconPlaySeq == 0 {
		t.Fatal("Clicking Play All should increment iconPlaySeq")
	}
	if err := tt.Click(zh.LabIconsGridGuide()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !lab.iconGridGuide {
		t.Fatal("Clicking the 24-unit grid guide should set iconGridGuide to true")
	}
	if err := tt.Click(zh.LabIconNameSettings() + " settings"); err != nil {
		t.Fatalf("Clicking the Settings icon tile failed: %v", err)
	}
	tt.Frame()
	if lab.iconSelected != "settings" {
		t.Fatalf("Clicking Settings should set iconSelected to settings; got %q", lab.iconSelected)
	}
}

func TestLabIconLabelsLocalized(t *testing.T) {
	en := locales.In("en")
	hasHan := func(s string) bool {
		for _, r := range s {
			if unicode.Is(unicode.Han, r) {
				return true
			}
		}
		return false
	}

	seen := map[string]bool{}
	for _, name := range lineicon.Names() {
		seen[name] = true
		zhLabel := labIconLabel(zh, name)
		enLabel := labIconLabel(en, name)
		if zhLabel == "" || zhLabel == name {
			t.Errorf("Icon %q is missing a Chinese catalog entry; got %q", name, zhLabel)
		}
		if enLabel == "" || enLabel == name {
			t.Errorf("Icon %q is missing an English catalog entry; got %q", name, enLabel)
		}
		if hasHan(enLabel) {
			t.Errorf("English label for icon %q should not contain Chinese: %q", name, enLabel)
		}
	}
	for _, grp := range appIconGroups {
		for _, name := range grp.icons {
			if !seen[name] {
				t.Errorf("Group %q refers to unregistered icon %q", grp.id, name)
			}
		}
	}
}

func TestComponentLabIconsEnglishLocale(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(1400))
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	en := locales.In("en")
	if err := tt.Click(en.LabNavIcons()); err != nil {
		t.Fatalf("Clicking Icons in the English UI failed: %v", err)
	}
	tt.Frame()
	if lab.page != labIcons {
		t.Fatalf("wanted the page to change to %q; got %q", labIcons, lab.page)
	}
	// Spotlight and tiles should show English rather than Chinese names.
	if !tt.HasText(en.LabIconNameHome()) || !tt.HasText(en.LabIconNameSettings()) {
		t.Fatal("Icons page should show English icon names in the English UI")
	}
	if tt.HasText(zh.LabIconNameHome()) || tt.HasText(zh.LabIconNameSettings()) {
		t.Fatal("Icons page should not show Chinese icon names in the English UI")
	}
	// Accessible tile labels must also follow the locale and retain the technical ic.Name identifier.
	if err := tt.Click(en.LabIconNameSettings() + " settings"); err != nil {
		t.Fatalf("Clicking the Settings tile in the English UI failed: %v", err)
	}
	tt.Frame()
	if lab.iconSelected != "settings" {
		t.Fatalf("Clicking the tile should set iconSelected to settings; got %q", lab.iconSelected)
	}
}

func TestComponentLabIconsShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_LAB_ICON_SHOTS")
	if dir == "" {
		t.Skip("Only exports icon page screenshots when SUKIMI_LAB_ICON_SHOTS is set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(1280))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})

	save := func(name string) {
		tt.Frame()
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	lab.page = labIcons
	lab.darkInit, lab.dark = true, false
	lab.iconSelected = "home"
	lab.iconGridGuide = true
	save("icons-light-outline")

	lab.dark = true
	lab.iconVariant = 1
	lab.iconSelected = "book-open"
	save("icons-dark-duo")
}

// The sample chapters in Combinations have no server. Context-click must not open a menu, and a plain click must not enter the reader or start a request.
func TestComponentLabChapterSamplesInert(t *testing.T) {
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	resetEpoch()
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(4600))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { lab.page = labCompose })()
	tt.Frame()
	const row = "公式书 · 角色设定集"
	if _, ok := tt.Find(row); !ok {
		t.Fatalf("Combined scenario is missing the single-source sample: %q", tt.Texts())
	}
	if err := tt.RightClick(row); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lab.host.menu != nil {
		t.Fatalf("Sample row opened a menu: %+v", lab.host.menu.items)
	}
	if err := tt.Click(row); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lab.host.reader != nil || lab.host.screen == screenReader {
		t.Fatal("Clicking the sample row opened the reader")
	}

	// Reading Path gets its candidates from the planner for a conflict segment. Clicking a candidate or a correction item only logs the action.
	for _, text := range []string{zh.ReaderRouteSwitched("青空漫画"), zh.ReaderRouteReturned("竹林书屋"), zh.ReaderRouteAskConflict()} {
		if _, ok := tt.Find(text); !ok {
			t.Fatalf("Reading path sample did not contain %q", text)
		}
	}
	cand := "第27話（上）告别 · 青空漫画 · 雨夜汉化 · " + zh.ReaderStatusAtPage(9)
	if err := tt.Click(cand); err != nil {
		t.Fatalf("Candidates did not contain %q: %v", cand, err)
	}
	if err := tt.Click(zh.ReaderRouteMenu()); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		tt.Frame()
	}
	if err := tt.Click(zh.ReaderRouteSkip()); err != nil {
		t.Fatalf("Correction menu did not open: %v", err)
	}
	tt.Frame()
	if lab.host.reader != nil || lab.host.screen == screenReader {
		t.Fatal("Clicking the reading path sample opened the reader")
	}
}

// Work Sources and Linking samples are outside the host library and Details state. Read, switch, and link do nothing; the ellipsis opens a preview menu.
func TestComponentLabWorkLinkSamplesInert(t *testing.T) {
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	resetEpoch()
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(9000))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { lab.page = labCompose })()
	tt.Frame()
	for _, text := range []string{zh.WorkSourcesCount(3), zh.WorkMaybeSame(), zh.WorkBestMatches(), zh.WorkVariantTitle(),
		zh.WorkLinked(), zh.WorkSearchFailedSources(1, "月見書房"), zh.LibrarySameTitleVariant(), zh.LibrarySameTitleLink()} {
		if _, ok := tt.Find(text); !ok {
			t.Fatalf("Work sources sample did not contain %q", text)
		}
	}
	for _, label := range []string{zh.WorkReadThisSource(), zh.WorkSwitch(), zh.WorkLinkNamed("雨夜郵差 · 竹林书屋"),
		zh.WorkLinkNamed("雨夜邮差 外传 · 竹林书屋"), zh.LibrarySameTitleLink()} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("Clicking %q: %v", label, err)
		}
		tt.Frame()
	}
	// Other samples also say 「重试」. Click the one on the failed-source row.
	line, _ := tt.Find(zh.WorkSearchFailedSources(1, "月見書房"))
	retried := false
	for _, el := range tt.AccessAll() {
		b := el.Bounds
		if el.Name == zh.CommonRetry() && b.H > 0 && b.Y < line.Y+line.H && line.Y < b.Y+b.H {
			tt.ClickAt(b.Center())
			tt.Frame()
			retried = true
		}
	}
	if !retried {
		t.Fatal("The failed source row has no retry button")
	}
	ld := lab.workLinks
	if lab.host.reader != nil || lab.host.screen == screenReader || ld.search.work.linking != 0 || ld.single.work.linking != 0 ||
		ld.multi.work.writing || ld.same.phase != libraryAddConfirm {
		t.Fatal("Clicking a sample button changed the host app")
	}
	for _, h := range ld.search.work.link.hits {
		if h.src.name == "月見書房" && h.state != searchFail {
			t.Fatal("Clicking Retry in the sample triggered a search")
		}
	}
}

// Page Parts render fixture data. Toggles affect only Lab state, and clicking the parts does not act on the sample app.
func TestComponentLabScreenParts(t *testing.T) {
	heavyTest(t)
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	resetEpoch()
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(9000))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { lab.page = labScreens })()
	tt.Frame()
	sd := lab.screenData
	if sd == nil || sd.host == lab.host {
		t.Fatal("Screen components should be built in their own sample app")
	}
	t.Cleanup(func() { sd.host.stop() })
	for _, text := range []string{
		zh.LabScreenHero(), "葬送的上下文", "山野 灯",
		zh.LabScreenUpdates(), "第 52 话 海图", zh.UpdatesDownloading(45), zh.UpdatesDownloadFailed(),
		zh.LabScreenDownloads(), zh.DownloadsGroupQueue(), zh.DownloadsGroupFailed(), zh.DownloadsGroupFinished(),
		zh.LabScreenBrowse(), "MangaHarbor", zh.BrowseLocalSource(), zh.BrowseRatingMixed(), zh.BrowseActionUpdate(), zh.BrowseActionInstall(),
		zh.LabScreenReaderBars(), "8 / 18", zh.ReaderPreviousChapter(), zh.ReaderNextChapter(),
		zh.LabScreenReaderPanels(), zh.ReaderSettings(), zh.ReaderCurrentReading(),
		zh.LabScreensInertHint(),
	} {
		if _, ok := tt.Find(text); !ok {
			t.Fatalf("Screen components did not contain %q", text)
		}
	}
	want := sd.host.cfg.PinnedSources[0]
	// The parts themselves do not accept pointer actions that read, write, or change the reader.
	for _, label := range []string{zh.ReaderPreviousChapter(), zh.ReaderNextChapter(), zh.BrowseActionInstall(), zh.BrowseActionUpdate(), zh.DownloadsGroupQueue()} {
		if r, ok := tt.Find(label); ok {
			tt.ClickAt(r.Center())
			tt.Frame()
		}
	}
	if sd.host.downloads.command != nil || sd.host.reader != sd.readers[0] || sd.readers[0].index != 7 ||
		len(sd.host.cfg.PinnedSources) != 1 || sd.host.cfg.PinnedSources[0] != want || lab.host.reader != nil {
		t.Fatal("Clicking a component changed the sample app")
	}

	// Exercise toggles for paused downloads, a long chapter with slider progress, a two-column header, and switching reading-settings columns.
	for _, label := range []string{zh.LabScreenPaused(), zh.LabScreenReaderLong(), zh.LabScreenHeroStacked(), zh.ReaderTabPicture()} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("Clicking %q: %v", label, err)
		}
		tt.Frame()
	}
	if sd.dl.running || sd.readerIdx != 1 || sd.host.reader != sd.readers[1] || sd.heroStack != 1 || sd.host.readerTab != 1 {
		t.Fatalf("Toggle did not switch: running=%v reader=%d stack=%d tab=%d", sd.dl.running, sd.readerIdx, sd.heroStack, sd.host.readerTab)
	}
	if _, ok := tt.Find("64 / 120"); !ok {
		t.Fatal("Page count was not shown for the long chapter")
	}
	if _, ok := tt.Find(zh.ReaderJumpPage()); !ok {
		t.Fatal("The long chapter should use a progress slider")
	}

	// The full synopsis opens Lab's own panel.
	if err := tt.Click(zh.LabScreenHeroDesc()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !sd.hero.sheet {
		t.Fatal("Full description did not open")
	}
	if err := tt.Click(zh.DetailCloseDescription()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sd.hero.sheet {
		t.Fatal("Description panel did not close")
	}
}

// Check the previews for choosing a new preferred source and dissolving a group. Confirm does not write to the server; Cancel returns to the source list.
func TestComponentLabWorkUnlinkPanel(t *testing.T) {
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	resetEpoch()
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(9000))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { lab.page = labCompose })()
	tt.Frame()
	w := lab.workLinks.unlink.work
	for _, text := range []string{zh.WorkUnlinkNamed("青空漫画"), zh.WorkUnlinkPrimaryHint(), zh.WorkUnlinkKeeps("青空漫画")} {
		if _, ok := tt.Find(text); !ok {
			t.Fatalf("Confirmation for unlinking the preferred source did not contain %q", text)
		}
	}
	if err := tt.Click(zh.WorkUnlinkSource()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if w.writing || len(w.work.MangaIDs) != 3 {
		t.Fatal("Clicking Unlink wrote to the server")
	}
	// The list also contains 「解散作品分组」; click the pill on the same row as 「解除首选来源」.
	var tab ui.Rect
	for _, el := range tt.AccessAll() {
		if el.Name == zh.LabWorkUnlinkPrimary() {
			tab = el.Bounds
		}
	}
	for _, el := range tt.AccessAll() {
		if el.Name == zh.WorkDissolve() && el.Bounds.Y == tab.Y {
			tt.ClickAt(el.Bounds.Center())
			tt.Frame()
		}
	}
	if w.mode != workSheetDissolve {
		t.Fatalf("Expected the disband confirmation after switching to Disband; got %v", w.mode)
	}
	if _, ok := tt.Find(zh.WorkDissolveHint()); !ok {
		t.Fatal("Disband confirmation is missing explanatory text")
	}
	// The pill and confirmation button share a name; click the one below the explanation in the panel.
	hint, _ := tt.Find(zh.WorkDissolveHint())
	clicked := false
	for _, el := range tt.AccessAll() {
		if el.Name == zh.WorkDissolve() && el.Bounds.Y > hint.Y {
			tt.ClickAt(el.Bounds.Center())
			tt.Frame()
			clicked = true
		}
	}
	if !clicked || w.writing {
		t.Fatal("Disband confirmation button was not reached or it wrote to the server")
	}
	if err := tt.Click(zh.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if w.mode != workSheetSources {
		t.Fatalf("Canceling should return to the source list; got %v", w.mode)
	}
}

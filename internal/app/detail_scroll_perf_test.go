package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func seedDetailBackdropCover(d *detail) {
	if d.m.image == nil {
		d.m.image = makeSyntheticThumbBitmap(3)
	}
	d.m.requested = true
	d.m.palette = flowPalette{
		colors: [4][3]float32{
			{0.78, 0.32, 0.28},
			{0.24, 0.52, 0.78},
			{0.68, 0.56, 0.26},
			{0.10, 0.12, 0.18},
		},
		weights: [4]float32{0.35, 0.30, 0.20, 0.15},
		ok:      true,
	}
}

func remakesForFiles(tt *ui.Tester, since int, files ...string) []ui.Remake {
	var out []ui.Remake
	for _, r := range tt.Remakes()[since:] {
		if !r.Remade() {
			continue
		}
		for _, f := range files {
			if strings.Contains(r.At, f) {
				out = append(out, r)
				break
			}
		}
	}
	return out
}

func TestDetailBackdropOffscreenSkipsPaintFlowAndResumes(t *testing.T) {
	h, d, _ := openTestDetail(t, 40)
	h.tt.Resize(1280, 800)
	h.tt.SetDark(true)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	seedDetailBackdropCover(d)
	bumpEpoch()
	h.settle()

	// Verify flow animates while visible at top.
	t0 := d.flowTime
	h.tt.Advance(200 * time.Millisecond)
	h.tt.Frame()
	if d.flowTime <= t0 {
		t.Fatalf("expected flowTime to advance while visible at top: before=%v after=%v", t0, d.flowTime)
	}

	// Scroll well past flowH so the backdrop is completely off-screen.
	scroll := d.list.state()
	scroll.ScrollTo(0, flowH+160)
	h.tt.Advance(40 * time.Millisecond)
	h.tt.Frame()
	h.tt.Advance(40 * time.Millisecond)
	h.tt.Frame()

	// Clear cached flow bitmap and scroll further + trigger unrelated touches while off-screen.
	pausedTime := d.flowTime
	d.flowBmp = nil
	d.flowKey = flowCacheKey{}
	for i := range 10 {
		scroll.ScrollTo(0, flowH+180+float32(i*12))
		if i%2 == 0 {
			bumpEpoch()
		}
		h.tt.Advance(100 * time.Millisecond)
		h.tt.Frame()
	}
	if d.flowBmp != nil {
		t.Fatalf("paintFlow should not run while detailBackdrop is off-screen (scroll.Y=%v >= flowH=%v)", scroll.Y(), flowH)
	}
	if d.flowTime != pausedTime {
		t.Fatalf("flowTime changed while off-screen: got=%v want=%v", d.flowTime, pausedTime)
	}

	// Advance 5 seconds while off-screen, then scroll back into view: resume seamlessly without a time jump.
	h.tt.Advance(5 * time.Second)
	scroll.ScrollTo(0, 0)
	h.tt.Frame()
	h.tt.Frame()
	if d.flowBmp == nil {
		t.Fatalf("paintFlow did not resume after scrolling back into view")
	}
	if d.flowTime != pausedTime {
		t.Fatalf("flowTime jumped on first resume frame: got=%v want=%v", d.flowTime, pausedTime)
	}
	h.tt.Advance(200 * time.Millisecond)
	h.tt.Frame()
	if d.flowTime <= pausedTime {
		t.Fatalf("flowTime did not resume advancing after scrolling back into view: got=%v paused=%v", d.flowTime, pausedTime)
	}

	// Disabling flowBackdrop freezes flowTime while keeping the static backdrop rendered.
	h.a.cfg.setFlowBackdrop(false)
	bumpEpoch()
	h.tt.Frame()
	frozen := d.flowTime
	h.tt.Advance(80 * time.Millisecond)
	h.tt.Frame()
	if d.flowTime != frozen {
		t.Fatalf("flowTime advanced with flowBackdrop disabled: got=%v want=%v", d.flowTime, frozen)
	}
	h.a.cfg.setFlowBackdrop(true)
	bumpEpoch()
	h.tt.Frame()

	// ReduceMotion freezes flowTime and does not schedule animation frames.
	prevPrefs := kitPrefsPreview
	setKitPrefsOverride(kitPrefsOverride{Active: true, ReduceMotion: true})
	t.Cleanup(func() { setKitPrefsOverride(prevPrefs) })
	h2, d2, _ := openTestDetail(t, 20)
	h2.tt.Resize(1280, 800)
	seedDetailBackdropCover(d2)
	bumpEpoch()
	h2.settle()
	rmTime := d2.flowTime
	h2.tt.Advance(100 * time.Millisecond)
	h2.tt.Frame()
	if d2.flowTime != rmTime || !d2.flowAt.IsZero() {
		t.Fatalf("ReduceMotion should freeze flow backdrop: flowTime=%v->%v flowAt=%v", rmTime, d2.flowTime, d2.flowAt)
	}
}

func TestSourceBackCompositeTranslateAndHitbox(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(1280, 800)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })

	act(func() {
		h.a.section = sectionBrowse
		h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
	})()
	h.until("source loaded", func() bool {
		return h.a.browse.open != nil && !h.a.browse.open.loading && len(h.a.browse.open.items) > 0
	})
	h.settle()

	p := h.a.browse.open
	// Ensure enough items to scroll smoothly without triggering stuck island yet.
	for len(p.items) < 40 {
		i := len(p.items) + 1
		p.items = append(p.items, &manga{id: 5000 + i, title: fmt.Sprintf("虚构图源漫画 %d", i), source: "1", sourceName: "虚构图源"})
	}
	bumpEpoch()
	h.settle()

	r0, ok := h.tt.Find(zh.BrowseSourceBack())
	if !ok {
		t.Fatalf("source-back button not found before scroll")
	}

	// Small scroll within unstuck range: source-back should move visually via composite Y without triggering layout.
	scroll := p.list.state()
	stBefore := h.tt.Stats()
	const scrollDelta = float32(24)
	for i := 1; i <= 4; i++ {
		scroll.ScrollTo(0, float32(i)*(scrollDelta/4))
		h.tt.Frame()
	}
	stAfter := h.tt.Stats()
	if stAfter.Measured-stBefore.Measured > 0 || stAfter.Arranged-stBefore.Arranged > 0 {
		t.Errorf("scrolling source page within unstuck range triggered layout: Measured=%d Arranged=%d",
			stAfter.Measured-stBefore.Measured, stAfter.Arranged-stBefore.Arranged)
	}

	r1, ok := h.tt.Find(zh.BrowseSourceBack())
	if !ok {
		t.Fatalf("source-back button not found after scroll")
	}
	actualScroll := scroll.Y()
	if actualScroll <= 0 {
		t.Fatalf("expected positive scroll.Y() after ScrollTo, got %v", actualScroll)
	}
	wantY := r0.Y - actualScroll
	if diff := r1.Y - wantY; diff < -1 || diff > 1 {
		t.Fatalf("source-back visual Y mismatch after scroll: got=%v want=%v (r0.Y=%v scroll.Y=%v)", r1.Y, wantY, r0.Y, actualScroll)
	}

	// Click at the translated center of source-back and confirm it closes the source page.
	h.tt.ClickAt(ui.Point{X: r1.X + r1.W/2, Y: r1.Y + r1.H/2})
	h.settle()
	if h.a.browse.open != nil {
		t.Fatalf("clicking translated source-back at (%v,%v) did not close source page", r1.X+r1.W/2, r1.Y+r1.H/2)
	}
}

func TestDetailAndWorkKeyedDynamicOnIsolatesTouchAndUpdatesOnChange(t *testing.T) {
	h, d, now := openTestDetail(t, 30)
	h.tt.Resize(1280, 800)
	h.tt.SetDark(true)
	seedDetailBackdropCover(d)
	// Reset read state so chapter 0 is deterministically the initial unread target.
	for i := range d.chapters {
		d.chapters[i].read = false
		d.chapters[i].lastPage = 0
		d.chapters[i].lastReadAt = 0
	}
	d.lastRead = 0
	d.genres = []string{"动作", "冒险"}
	bumpEpoch()
	h.settle()

	m := locales.In("zh-Hans")

	// 1. Scroll past backdrop so detailBarPill read button is mounted, and also test hero/tag/chapterHead.
	d.list.state().ScrollTo(0, flowH+120)
	h.settle()

	before := len(h.tt.Remakes())
	for range 10 {
		bumpEpoch()
		h.tt.Frame()
	}
	if rks := remakesForFiles(h.tt, before, "detail.go", "detailrows.go", "detailmore.go"); len(rks) > 0 {
		t.Errorf("unrelated touch() while scrolled triggered remakes in detail views: %v", rks)
	}

	// Scroll back to top so hero read button, tagRow, chapterHead are all mounted and test unrelated touch.
	d.list.state().ScrollTo(0, 0)
	h.settle()
	before = len(h.tt.Remakes())
	for range 10 {
		bumpEpoch()
		h.tt.Frame()
	}
	if rks := remakesForFiles(h.tt, before, "detail.go", "detailrows.go", "detailmore.go"); len(rks) > 0 {
		t.Errorf("unrelated touch() at detail top triggered remakes in detail views: %v", rks)
	}

	// Verify real state changes still update immediately:
	// (a) Mark chapter 0 read -> hero read button chapter title updates to chapter 1.
	ch0Name := d.chapters[0].name
	ch1Name := d.chapters[1].name
	if _, ok := h.tt.Find(detailReadButtonLabel(m, m.DetailReadStart(), ch0Name)); !ok {
		t.Fatalf("expected initial read target %q to be visible", ch0Name)
	}
	act(func() {
		d.chapters[0].read = true
		d.chapters[0].lastReadAt = now.Unix()
		d.lastRead = d.chapters[0].id
	})()
	h.tt.Frame()
	if _, ok := h.tt.Find(detailReadButtonLabel(m, m.CommonContinueReading(), ch1Name)); !ok {
		t.Errorf("hero read button did not update after marking chapter 0 read (want chapter %q)", ch1Name)
	}

	// (b) Tag edit -> tagRow updates immediately.
	act(func() {
		d.genres = append(d.genres, "奇幻")
	})()
	h.tt.Frame()
	if _, ok := h.tt.Find(m.DetailTagSearch("奇幻")); !ok {
		t.Errorf("tagRow did not update when genres changed")
	}

	// (c) Filter to bookmarks (empty) -> chapterHead empty message updates immediately.
	act(func() { d.filter = 3 })()
	h.tt.Frame()
	if !h.tt.HasText(m.DetailNoChapterBookmarks()) {
		t.Errorf("chapterHead empty state did not update when filter changed to bookmarks")
	}
	act(func() { d.filter = 0 })()
	h.tt.Frame()

	// (d) Chapter pick bar: unrelated touch -> 0 remakes; picking a chapter -> updates immediately.
	act(func() { d.togglePicking() })()
	h.settle()
	before = len(h.tt.Remakes())
	for range 10 {
		bumpEpoch()
		h.tt.Frame()
	}
	if rks := remakesForFiles(h.tt, before, "detail.go"); len(rks) > 0 {
		t.Errorf("unrelated touch() while picking chapters triggered remakes: %v", rks)
	}
	act(func() {
		d.picked[d.chapters[0].id] = true
	})()
	h.tt.Frame()
	if !h.tt.HasText(m.DetailPickSelected(1)) {
		t.Errorf("chapterPickBar did not update selected count to 1")
	}
	act(func() { d.togglePicking() })()
	h.settle()

	// 2. Work detail sheet: workSourcesView, workPickView, workActivityView.
	// Remount detailView with d.work non-nil so workDetailSheet mounts its dialog.
	w := &workDetail{
		supported:         true,
		checked:           true,
		activitySupported: true,
		open:              true,
		mode:              workSheetSources,
		work:              backend.Work{ID: 77, PrimaryMangaID: d.m.id, MangaIDs: []int{d.m.id, 902}},
		members: []backend.Manga{
			{ID: d.m.id, Title: d.m.title, SourceID: "1", SourceName: "虚构图源甲", Chapters: 30, Unread: 29},
			{ID: 902, Title: d.m.title, SourceID: "2", SourceName: "虚构图源乙", Chapters: 28, Unread: 28},
		},
	}
	act(func() { h.a.detail = nil })()
	h.tt.Frame()
	act(func() {
		d.work = w
		h.a.detail = d
	})()
	h.settle()

	before = len(h.tt.Remakes())
	for range 10 {
		bumpEpoch()
		h.tt.Frame()
	}
	if rks := remakesForFiles(h.tt, before, "workdetail.go"); len(rks) > 0 {
		t.Errorf("unrelated touch() on workSourcesView triggered remakes: %v", rks)
	}
	// Real update on workSourcesView: add a 3rd member.
	act(func() {
		w.work.MangaIDs = append(w.work.MangaIDs, 903)
		w.members = append(w.members, backend.Manga{ID: 903, Title: d.m.title, SourceID: "3", SourceName: "虚构图源丙", Chapters: 31})
	})()
	h.tt.Frame()
	if !h.tt.HasText(m.WorkSourcesCount(3)) {
		t.Errorf("workSourcesView did not update when a member was added")
	}

	// workPickView: unrelated touch -> 0 remakes; actionErr & member change -> updates.
	act(func() { w.mode = workSheetChooseRead })()
	h.settle()
	before = len(h.tt.Remakes())
	for range 10 {
		bumpEpoch()
		h.tt.Frame()
	}
	if rks := remakesForFiles(h.tt, before, "workdetail.go"); len(rks) > 0 {
		t.Errorf("unrelated touch() on workPickView triggered remakes: %v", rks)
	}
	act(func() { w.actionErr = locales.Messages.WorkSelectedReadUnavailable })()
	h.tt.Frame()
	if !h.tt.HasText(m.WorkSelectedReadUnavailable()) {
		t.Errorf("workPickView did not display actionErr after update")
	}

	// workActivityView: unrelated touch -> 0 remakes; new item -> updates.
	act(func() {
		w.mode = workSheetActivity
		w.activity = &workActivity{
			workID: 77,
			loaded: true,
			stats:  backend.WorkReadingSummary{ChaptersRead: 2, Sessions: 1, Duration: 12 * time.Minute},
			items: []backend.Read{
				{
					Manga:   backend.Manga{ID: d.m.id, Title: d.m.title, SourceID: "1", SourceName: "虚构图源甲"},
					Chapter: backend.Chapter{ID: 101, Name: "第 1 话", LastReadAt: now.Unix()},
				},
			},
		}
	})()
	h.settle()
	before = len(h.tt.Remakes())
	for range 10 {
		bumpEpoch()
		h.tt.Frame()
	}
	if rks := remakesForFiles(h.tt, before, "workdetail.go"); len(rks) > 0 {
		t.Errorf("unrelated touch() on workActivityView triggered remakes: %v", rks)
	}
	act(func() {
		w.activity.items = append(w.activity.items, backend.Read{
			Manga:   backend.Manga{ID: 902, Title: d.m.title, SourceID: "2", SourceName: "虚构图源乙"},
			Chapter: backend.Chapter{ID: 202, Name: "第 2 话", LastReadAt: now.Unix()},
		})
	})()
	h.tt.Frame()
	if !h.tt.HasText("第 2 话") {
		t.Errorf("workActivityView did not update when new activity item arrived")
	}
	_ = marks.TagEdit{}
}

func TestDetailPickBarExtraUnreadsRebuildsAndConfirms(t *testing.T) {
	h, d, now := openTestDetail(t, 4)
	h.tt.Resize(1280, 800)
	h.tt.SetDark(true)

	// Set up a unified multi-source detail where chapter 1 is read on d, and another member initially has no chapters loaded.
	d.chapters = []chapter{
		{id: 101, order: 1, name: "第 1 话", number: 1, read: true, lastReadAt: now.Unix()},
		{id: 102, order: 2, name: "第 2 话", number: 2, read: true, lastReadAt: now.Unix()},
	}
	other := &detail{
		m: &manga{id: 902, title: d.m.title, source: "2", sourceName: "虚构图源乙"},
	}
	w := &workDetail{
		supported: true,
		checked:   true,
		work:      backend.Work{ID: 77, PrimaryMangaID: d.m.id, MangaIDs: []int{d.m.id, 902}},
		members: []backend.Manga{
			{ID: d.m.id, Title: d.m.title, SourceID: "1", SourceName: "虚构图源甲", Chapters: 2},
			{ID: 902, Title: d.m.title, SourceID: "2", SourceName: "虚构图源乙", Chapters: 1},
		},
		others: map[int]*detail{902: other},
	}
	act(func() {
		d.work = w
		d.togglePicking()
		d.picked[101] = true
	})()
	h.settle()

	kBefore := h.a.chapterPickBarKey(d, 1280, "zh-Hans")
	if kBefore.extraUnreads {
		t.Fatalf("expected extraUnreads=false before second member chapter loads")
	}

	// Simulate second member loading a matching read version of chapter 1 while pick bar is open.
	act(func() {
		other.chapters = []chapter{
			{id: 201, order: 1, name: "第 1 话", number: 1, read: true, lastReadAt: now.Unix()},
		}
		d.view = nil
	})()
	h.tt.Frame()

	kAfter := h.a.chapterPickBarKey(d, 1280, "zh-Hans")
	if !kAfter.extraUnreads {
		t.Fatalf("expected extraUnreads=true after second member chapter loads")
	}
	if kAfter == kBefore {
		t.Fatalf("chapterPickBarKey did not change when extraUnreads flipped to true")
	}

	// Clicking mark-unread must trigger the two-step confirmation instead of clearing read flags immediately.
	if err := h.tt.Click(zh.DetailMarkUnread()); err != nil {
		t.Fatalf("click mark-unread: %v", err)
	}
	h.tt.Frame()
	if !d.chapters[0].read || !other.chapters[0].read {
		t.Fatalf("first click on mark-unread skipped confirmation and cleared read state")
	}
	if len(d.unreadArm) != 2 {
		t.Fatalf("expected unreadArm to hold 2 versions after first click, got %v", d.unreadArm)
	}
	if _, ok := h.tt.Find(zh.DetailConfirmMarkUnread()); !ok {
		t.Errorf("expected mark-unread button to switch to confirmation label %q", zh.DetailConfirmMarkUnread())
	}
}

func TestWorkSourcesViewUpdatesOnTitleChange(t *testing.T) {
	h, d, _ := openTestDetail(t, 4)
	h.tt.Resize(1280, 800)
	h.tt.SetDark(true)

	// Candidate shares the same Simplified/Traditional normalized titleKey, but differs in plainTitleKey -> shows variant badge.
	d.m.title = "虚构作品"
	cand := &manga{id: 950, title: "虛構作品", source: "2", sourceName: "虚构图源乙", total: 10}
	w := &workDetail{
		supported: true,
		checked:   true,
		open:      true,
		mode:      workSheetSources,
		work:      backend.Work{ID: 77, PrimaryMangaID: d.m.id, MangaIDs: []int{d.m.id}},
		members: []backend.Manga{
			{ID: d.m.id, Title: "固定成员标题", SourceID: "1", SourceName: "虚构图源甲", Chapters: 4},
		},
	}
	act(func() { h.a.detail = nil })()
	h.tt.Frame()
	act(func() {
		h.a.mangas = append(h.a.mangas, cand)
		d.work = w
		h.a.detail = d
	})()
	h.settle()

	if !h.tt.HasText(zh.WorkVariantTitle()) {
		t.Fatalf("expected %q badge when d.m.title differs from candidate title", zh.WorkVariantTitle())
	}

	// Updating d.m.title to match candidate's exact title must refresh workSourcesView and clear the variant badge.
	act(func() {
		d.m.title = cand.title
	})()
	h.tt.Frame()
	if h.tt.HasText(zh.WorkVariantTitle()) {
		t.Errorf("workSourcesView did not refresh after d.m.title changed to match candidate")
	}
}

func TestTagRowDistinguishesNulAndGrouping(t *testing.T) {
	h, d, _ := openTestDetail(t, 4)
	h.tt.Resize(1280, 800)
	h.tt.SetDark(true)

	act(func() { d.genres = []string{"a\x00b"} })()
	h.settle()
	if _, ok := h.tt.Find(zh.DetailTagSearch("a\x00b")); !ok {
		t.Fatalf("expected initial tag containing NUL byte")
	}

	// ["a", "b"] would collide with ["a\x00b"] under strings.Join(..., "\x00").
	act(func() { d.genres = []string{"a", "b"} })()
	h.tt.Frame()
	if _, ok := h.tt.Find(zh.DetailTagSearch("a")); !ok {
		t.Errorf("tagRow did not rebuild for [\"a\", \"b\"]: missing tag \"a\"")
	}
	if _, ok := h.tt.Find(zh.DetailTagSearch("b")); !ok {
		t.Errorf("tagRow did not rebuild for [\"a\", \"b\"]: missing tag \"b\"")
	}
	if _, ok := h.tt.Find(zh.DetailTagSearch("a\x00b")); ok {
		t.Errorf("tagRow still rendered stale tag \"a\\x00b\"")
	}

	// Same count (2) but different NUL boundary grouping.
	act(func() { d.genres = []string{"a\x00", "b"} })()
	h.tt.Frame()
	if _, ok := h.tt.Find(zh.DetailTagSearch("a\x00")); !ok {
		t.Errorf("tagRow did not rebuild for [\"a\\x00\", \"b\"]")
	}
	act(func() { d.genres = []string{"a", "\x00b"} })()
	h.tt.Frame()
	if _, ok := h.tt.Find(zh.DetailTagSearch("\x00b")); !ok {
		t.Errorf("tagRow did not rebuild for [\"a\", \"\\x00b\"]")
	}
}

func TestDetailAndWorkKeyedDynamicOnUpdatesOnLocaleSwitch(t *testing.T) {
	h, d, _ := openTestDetail(t, 20)
	h.tt.Resize(1280, 800)
	h.tt.SetDark(true)
	seedDetailBackdropCover(d)
	for i := range d.chapters {
		d.chapters[i].read = false
		d.chapters[i].lastPage = 0
		d.chapters[i].lastReadAt = 0
	}
	d.lastRead = 0
	d.genres = []string{"动作"}
	act(func() {
		d.filter = 3 // empty bookmarks state for chapterHeadStatusKey
		d.togglePicking()
		d.picked[d.chapters[0].id] = true
	})()
	h.settle()

	en := locales.In("en")
	ch0Name := d.chapters[0].name

	// Verify initial zh-Hans labels before switching locale in-place.
	if _, ok := h.tt.Find(zh.DetailTagSearch("动作")); !ok {
		t.Fatalf("expected initial zh tag label")
	}
	if !h.tt.HasText(zh.DetailNoChapterBookmarks()) {
		t.Fatalf("expected initial zh chapterHead empty label")
	}
	if !h.tt.HasText(zh.DetailMarkRead()) {
		t.Fatalf("expected initial zh chapterPickBar label")
	}
	if _, ok := h.tt.Find(detailReadButtonLabel(zh, zh.DetailReadStart(), ch0Name)); !ok {
		t.Fatalf("expected initial zh hero read button label")
	}

	// Switch locale to English while detail page, tagRow, chapterHead, and chapterPickBar remain mounted.
	h.tt.SetLocale("en")
	h.tt.Frame()
	if _, ok := h.tt.Find(en.DetailTagSearch("动作")); !ok {
		t.Errorf("tagRow did not update accessible label on locale switch to en")
	}
	if !h.tt.HasText(en.DetailNoChapterBookmarks()) {
		t.Errorf("chapterHead empty state did not update on locale switch to en")
	}
	if !h.tt.HasText(en.DetailMarkRead()) {
		t.Errorf("chapterPickBar did not update on locale switch to en")
	}
	if _, ok := h.tt.Find(detailReadButtonLabel(en, en.DetailReadStart(), ch0Name)); !ok {
		t.Errorf("hero read button did not update on locale switch to en")
	}

	// Scroll past backdrop to verify detailBarPill read button also updates on locale switch back to zh-Hans.
	act(func() {
		d.togglePicking()
		d.filter = 0
	})()
	h.settle()
	d.list.state().ScrollTo(0, flowH+140)
	h.settle()
	if _, ok := h.tt.Find(detailReadButtonLabel(en, en.DetailReadStart(), ch0Name)); !ok {
		t.Fatalf("expected en detailBarPill read button when scrolled")
	}
	h.tt.SetLocale("zh-Hans")
	h.tt.Frame()
	if _, ok := h.tt.Find(detailReadButtonLabel(zh, zh.DetailReadStart(), ch0Name)); !ok {
		t.Errorf("detailBarPill read button did not update on locale switch to zh-Hans")
	}

	// Mount workDetailSheet in zh-Hans and test live locale switching across workSourcesView, workPickView, workActivityView.
	w := &workDetail{
		supported:         true,
		checked:           true,
		activitySupported: true,
		open:              true,
		mode:              workSheetSources,
		work:              backend.Work{ID: 77, PrimaryMangaID: d.m.id, MangaIDs: []int{d.m.id, 902}},
		members: []backend.Manga{
			{ID: d.m.id, Title: d.m.title, SourceID: "1", SourceName: "虚构图源甲", Chapters: 20},
			{ID: 902, Title: "", SourceID: "2", SourceName: "虚构图源乙"},
		},
	}
	act(func() { h.a.detail = nil })()
	h.tt.Frame()
	act(func() {
		d.work = w
		h.a.detail = d
	})()
	h.settle()

	if !h.tt.HasText(zh.WorkSourcesCount(2)) {
		t.Fatalf("expected initial zh workSourcesView count")
	}
	h.tt.SetLocale("en")
	h.tt.Frame()
	if !h.tt.HasText(en.WorkSourcesCount(2)) {
		t.Errorf("workSourcesView did not update on locale switch to en")
	}

	// workPickView: test both actionErr and missing-title member row across locale switch.
	act(func() {
		w.mode = workSheetChooseRead
		w.actionErr = locales.Messages.WorkSelectedReadUnavailable
	})()
	h.settle()
	if !h.tt.HasText(en.WorkSelectedReadUnavailable()) || !h.tt.HasText(en.WorkMissingSource("902")) {
		t.Fatalf("expected en workPickView error and missing source text")
	}
	h.tt.SetLocale("zh-Hans")
	h.tt.Frame()
	if !h.tt.HasText(zh.WorkSelectedReadUnavailable()) {
		t.Errorf("workPickView actionErr did not update on locale switch to zh-Hans")
	}
	if !h.tt.HasText(zh.WorkMissingSource("902")) {
		t.Errorf("workPickView member list did not update on locale switch to zh-Hans")
	}

	// workActivityView: test empty history & stats across locale switch.
	act(func() {
		w.mode = workSheetActivity
		w.activity = &workActivity{
			workID: 77,
			loaded: true,
			stats:  backend.WorkReadingSummary{ChaptersRead: 3, Sessions: 1, Duration: 5 * time.Minute},
		}
	})()
	h.settle()
	if !h.tt.HasText(zh.WorkNoHistory()) {
		t.Fatalf("expected zh WorkNoHistory() before locale switch")
	}
	h.tt.SetLocale("en")
	h.tt.Frame()
	if !h.tt.HasText(en.WorkNoHistory()) {
		t.Errorf("workActivityView did not update WorkNoHistory() on locale switch to en")
	}
	if !h.tt.HasText(en.WorkActivityTime(workDuration(5 * time.Minute))) {
		t.Errorf("workActivityView did not update stats on locale switch to en")
	}
}

func TestDetailScrollOffscreenBench(t *testing.T) {
	heavyTest(t)
	const (
		rounds = 3
		frames = 40
		step   = time.Second / 60
	)

	type benchRes struct {
		name      string
		measPerF  float64
		arrPerF   float64
		paintPerF float64
		remakes   float64
		kibPerF   float64
		allocPerF float64
		avgMs     float64
		maxMs     float64
	}

	runDetail := func(name string, withTouch bool) benchRes {
		var totMeas, totArr, totPaint, totRemakes int
		var totAllocBytes, totAllocObjs uint64
		var totDur, maxDur time.Duration

		for range rounds {
			h, d, _ := openTestDetail(t, 80)
			h.tt.SetScale(2)
			h.tt.Resize(1280, 800)
			h.tt.SetDark(true)
			seedDetailBackdropCover(d)
			bumpEpoch()
			h.settle()

			scroll := d.list.state()
			scroll.ScrollTo(0, flowH+140)
			h.settle()

			runtime.GC()
			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			st0 := h.tt.Stats()
			rk0 := len(h.tt.Remakes())

			for f := range frames {
				t0 := time.Now()
				scroll.ScrollTo(0, flowH+140+float32((f+1)*10))
				if withTouch && f%2 == 0 {
					bumpEpoch()
				}
				h.tt.Advance(step)
				h.tt.Frame()
				dur := time.Since(t0)
				totDur += dur
				if dur > maxDur {
					maxDur = dur
				}
			}

			st1 := h.tt.Stats()
			runtime.ReadMemStats(&m1)
			totMeas += st1.Measured - st0.Measured
			totArr += st1.Arranged - st0.Arranged
			totPaint += st1.Painted - st0.Painted
			totRemakes += len(remakesForFiles(h.tt, rk0, "detail.go", "detailrows.go", "detailmore.go", "workdetail.go"))
			totAllocBytes += m1.TotalAlloc - m0.TotalAlloc
			totAllocObjs += m1.Mallocs - m0.Mallocs
		}

		totalFrames := float64(rounds * frames)
		return benchRes{
			name:      name,
			measPerF:  float64(totMeas) / totalFrames,
			arrPerF:   float64(totArr) / totalFrames,
			paintPerF: float64(totPaint) / totalFrames,
			remakes:   float64(totRemakes) / float64(rounds),
			kibPerF:   float64(totAllocBytes) / 1024.0 / totalFrames,
			allocPerF: float64(totAllocObjs) / totalFrames,
			avgMs:     float64(totDur.Microseconds()) / 1000.0 / totalFrames,
			maxMs:     float64(maxDur.Microseconds()) / 1000.0,
		}
	}

	runSource := func(name string) benchRes {
		var totMeas, totArr, totPaint, totRemakes int
		var totAllocBytes, totAllocObjs uint64
		var totDur, maxDur time.Duration

		for range rounds {
			h := newHarness(t, "NONE", nil, "")
			h.tt.SetScale(2)
			h.tt.Resize(1280, 800)
			h.tt.SetDark(true)
			h.connect()
			h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
			act(func() {
				h.a.section = sectionBrowse
				h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
			})()
			h.until("source", func() bool { return h.a.browse.open != nil && !h.a.browse.open.loading })
			p := h.a.browse.open
			for len(p.items) < 40 {
				i := len(p.items) + 1
				p.items = append(p.items, &manga{id: 6000 + i, title: fmt.Sprintf("虚构图源漫画 %d", i), source: "1", sourceName: "虚构图源"})
			}
			bumpEpoch()
			h.settle()

			scroll := p.list.state()
			runtime.GC()
			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			st0 := h.tt.Stats()
			rk0 := len(h.tt.Remakes())

			for f := range frames {
				t0 := time.Now()
				// Oscillate within unstuck range so source-back stays mounted and translates every frame.
				scroll.ScrollTo(0, float32((f%10)*3))
				h.tt.Advance(step)
				h.tt.Frame()
				dur := time.Since(t0)
				totDur += dur
				if dur > maxDur {
					maxDur = dur
				}
			}

			st1 := h.tt.Stats()
			runtime.ReadMemStats(&m1)
			totMeas += st1.Measured - st0.Measured
			totArr += st1.Arranged - st0.Arranged
			totPaint += st1.Painted - st0.Painted
			totRemakes += len(remakesForFiles(h.tt, rk0, "source.go"))
			totAllocBytes += m1.TotalAlloc - m0.TotalAlloc
			totAllocObjs += m1.Mallocs - m0.Mallocs
		}

		totalFrames := float64(rounds * frames)
		return benchRes{
			name:      name,
			measPerF:  float64(totMeas) / totalFrames,
			arrPerF:   float64(totArr) / totalFrames,
			paintPerF: float64(totPaint) / totalFrames,
			remakes:   float64(totRemakes) / float64(rounds),
			kibPerF:   float64(totAllocBytes) / 1024.0 / totalFrames,
			allocPerF: float64(totAllocObjs) / totalFrames,
			avgMs:     float64(totDur.Microseconds()) / 1000.0 / totalFrames,
			maxMs:     float64(maxDur.Microseconds()) / 1000.0,
		}
	}

	for _, r := range []benchRes{
		runDetail("detail_pastBackdrop_scrollOnly@2x", false),
		runDetail("detail_pastBackdrop_scroll+touch@2x", true),
		runSource("source_unstuck_scrollOnly@2x"),
	} {
		t.Logf("BENCH | %-36s | Meas/f=%5.1f | Arr/f=%5.1f | Paint/f=%6.1f | Remakes=%5.1f | KiB/f=%6.1f | allocs/f=%7.1f | avg=%5.2fms | max=%5.2fms",
			r.name, r.measPerF, r.arrPerF, r.paintPerF, r.remakes, r.kibPerF, r.allocPerF, r.avgMs, r.maxMs)
	}
	_ = slices.Equal[[]int]
}

func TestDetailScrollVisualShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_DETAIL_SCROLL_SHOTS")
	if dir == "" {
		t.Skip("set SUKIMI_DETAIL_SCROLL_SHOTS to write screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(tt *ui.Tester, name string) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	for _, dark := range []bool{true, false} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		h, d, _ := openTestDetail(t, 40)
		h.tt.SetScale(2)
		h.tt.Resize(1280, 800)
		h.tt.SetDark(dark)
		seedDetailBackdropCover(d)
		d.genres = []string{"动作", "冒险"}
		// Freeze flowTime at a deterministic value so Before/After frames match identically.
		h.a.cfg.setFlowBackdrop(false)
		d.flowTime = 1.25
		bumpEpoch()
		h.settle()
		save(h.tt, "detail-top-"+theme+".png")

		d.list.state().ScrollTo(0, flowH+140)
		h.settle()
		save(h.tt, "detail-scrolled-"+theme+".png")
	}

	// Source page with source-back translated by scroll.
	h := newHarness(t, "NONE", nil, "")
	h.tt.SetScale(2)
	h.tt.Resize(1280, 800)
	h.tt.SetDark(true)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	act(func() {
		h.a.section = sectionBrowse
		h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
	})()
	h.until("source", func() bool { return h.a.browse.open != nil && !h.a.browse.open.loading })
	p := h.a.browse.open
	for len(p.items) < 40 {
		i := len(p.items) + 1
		p.items = append(p.items, &manga{id: 7000 + i, title: fmt.Sprintf("虚构图源漫画 %d", i), source: "1", sourceName: "虚构图源"})
	}
	bumpEpoch()
	h.settle()
	p.list.state().ScrollTo(0, 24)
	h.settle()
	save(h.tt, "source-scrolled-dark.png")
}

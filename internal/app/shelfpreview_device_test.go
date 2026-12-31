package app

import (
	"context"
	"slices"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func (w *workShelf) waitShelfPreview() {
	w.t.Helper()
	w.until("the current preview", func() bool {
		e := w.a.shelfEditor
		return e != nil && e.preview.drop == nil && e.preview.key == w.a.shelfPreviewKey(e) && w.a.inflight.Load() == 0
	})
	w.settle()
}

func (w *workShelf) saveShelfChapter(index int) int {
	w.t.Helper()
	id := w.ids[index]
	chapters, err := w.s.Admin().ChaptersOf(w.t.Context(), int64(id))
	if err != nil {
		w.t.Fatal(err)
	}
	for _, ch := range chapters {
		if !ch.State.Read && !ch.Missing {
			saveOfflineChapter(w.t, w.a.offStore(), id, "潮汐书店", int(ch.ID))
			return int(ch.ID)
		}
	}
	w.t.Fatal("missing unread chapter")
	return 0
}

func TestShelfPreviewShowsUnknownAlongsideMatches(t *testing.T) {
	w := manageShelves(t)
	w.click(zh.ShelfEdit("快追平"))
	w.waitShelfPreview()
	p := &w.a.shelfEditor.preview
	if p.count != 1 || p.unknown != 1 || !w.tt.HasText(zh.ShelfPreviewTotal(1)) || !w.tt.HasText(zh.ShelfPreviewUnknown(1)) {
		t.Fatalf("expected one match and one unknown, got %d and %d: %q", p.count, p.unknown, w.tt.Texts())
	}
	w.click(zh.ShelfPreviewShow())
	w.settle()
	if !w.tt.HasText("潮汐之间") || !w.hasNamed("群星之歌") || len(p.covers) != 1 || p.covers[0].id != w.ids[3] {
		t.Fatalf("the unknown work was hidden or counted as a match: %q", w.tt.Texts())
	}
	w.setShelf(w.a.nsfwShelfKey(), true, w.ids[0])
	w.shelvesIdle()
	w.waitShelfPreview()
	if w.tt.HasText("潮汐之间") || !w.tt.HasText(zh.ShelfPreviewUnknown(1)) {
		t.Fatal("a protected title was exposed or the unknown count disappeared")
	}
}

func TestSmartShelfDevicePreviewSaveAndRefresh(t *testing.T) {
	w := libraryShelves(t)
	a := w.a
	second := w.saveShelfChapter(1)
	excluded := a.filterShelf(shelfFilter{dl: triExclude}).rules
	act(func() {
		a.smartShelvesChanged()
		a.saveFilterAsShelf(shelfFilter{dl: triOnly})
	})()
	check := func(matches, unknown []int, saved bool) {
		t.Helper()
		w.waitShelfPreview()
		p := a.shelfEditor.preview
		if !p.known || p.count != len(matches) || p.unknown != len(unknown) ||
			!slices.Equal(mangaIDs(p.covers), matches) || !slices.Equal(mangaIDs(p.undecided), unknown) {
			t.Fatalf("preview matched %v, unknown %v, want %v and %v", mangaIDs(p.covers), mangaIDs(p.undecided), matches, unknown)
		}
		if saved {
			got, ok := a.smartShelfMembership(a.shelf.key.id)
			if !ok || !slices.Equal(got.Matched, matches) || !slices.Equal(got.Unknown, unknown) {
				t.Fatalf("saved membership %+v, want %v and %v", got, matches, unknown)
			}
		}
	}
	work, other := []int{w.ids[0]}, []int{w.ids[3]}
	check(work, nil, false)
	w.tt.Type("随身阅读")
	w.settle()
	w.click(zh.SettingsCategoryCreate())
	w.until("the saved shelf", func() bool {
		return a.shelfEditor == nil && a.shelf.key.kind == shelfSmart && a.inflight.Load() == 0
	})
	id := a.shelf.key.id
	if a.mangaSmartShelfStatus(id, w.ids[1]) != shelves.MatchYes || slices.ContainsFunc(a.autoDownloadSafeShelves(), func(v shelves.ShelfView) bool { return v.ID == id }) {
		t.Fatal("the secondary source must count on this device only, never for automatic downloads")
	}
	stored, err := w.s.Admin().Shelves(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(stored, func(s api.ShelfResult) bool { return s.ID == id })
	if i < 0 || len(stored[i].Matched) != 0 || len(stored[i].Included) != 0 || stored[i].BackgroundBlock != shelves.BlockDownloadDependent {
		t.Fatalf("device membership persisted: %+v", stored)
	}
	w.setShelf(a.shelf.key, false, work...)
	w.shelvesIdle()
	if got, _ := a.storedSmartShelf(id); !slices.Equal(got.Excluded, work) || len(got.Matched) != 0 {
		t.Fatalf("manual exclusion lost: %+v", got)
	}
	w.setShelf(a.shelf.key, true, work...)
	w.shelvesIdle()
	if got, _ := a.storedSmartShelf(id); len(got.Included)+len(got.Excluded) != 0 || !slices.Equal(got.Matched, work) {
		t.Fatalf("undo pinned a device match: %+v", got)
	}
	act(func() { a.editShelfInLibrary(a.shelf.key) })()
	check(work, nil, true)
	if err := a.offStore().Delete(second); err != nil {
		t.Fatal(err)
	}
	act(a.smartShelvesChanged)()
	check(nil, work, true)
	w.saveShelfChapter(3)
	act(a.smartShelvesChanged)()
	check(other, work, true)

	e := a.shelfEditor
	act(func() {
		e.setRules(excluded)
		e.edited()
	})()
	check(nil, work, false)
	act(func() {
		e.match = shelves.MatchAny
		e.setRules([]backend.SmartShelfRule{
			{Field: shelves.FieldDownloadedUnread, Op: shelves.OpGte, Number: 1},
			{Field: shelves.FieldStarted, Op: shelves.OpIsNot},
		})
		e.edited()
	})()
	check(other, work, false)
}

func TestSmartShelfDeviceLimitKeepsUnrelatedRules(t *testing.T) {
	w := libraryShelves(t)
	a := w.a
	w.saveShelfChapter(1)
	w.saveShelfChapter(3)
	act(func() {
		a.smartShelves.deviceLimit = 0
		a.saveFilterAsShelf(shelfFilter{dl: triExclude, read: 2})
		a.shelfEditor.draft.name = "读到一半"
	})()
	for _, tc := range []struct {
		limit int
		text  string
	}{{0, zh.ShelfDeviceUnsupported()}, {1, zh.ShelfDeviceLimit(1)}} {
		act(func() {
			a.smartShelves.deviceLimit = tc.limit
			a.smartShelvesChanged()
		})()
		w.until("the download limitation", func() bool { return a.inflight.Load() == 0 && w.tt.HasText(tc.text) })
		w.settle()
		e := a.shelfEditor
		if n, ok := w.tt.AccessNamed(zh.SettingsCategoryCreate()); !ok || !n.Disabled || e.preview.known {
			t.Fatalf("save %+v, preview %+v", n, e.preview)
		}
		act(a.saveShelfEditor)()
		if e.busy || !e.open || len(e.rules) != 3 {
			t.Fatal("the unavailable download condition was dropped or saved")
		}
	}
	act(func() { a.shelfEditor.removeRule(a.shelfEditor.rules[2]) })()
	w.waitShelfPreview()
	if a.shelfEditorOff() || !a.shelfEditor.preview.known || w.tt.HasText(zh.ShelfDeviceLimit(1)) {
		t.Fatalf("ordinary rules were blocked: %q", w.tt.Texts())
	}
	w.click(zh.SettingsCategoryCreate())
	w.until("saved without a download condition", func() bool {
		return a.shelfEditor == nil && a.shelf.key.kind == shelfSmart && a.inflight.Load() == 0
	})
	got, _ := a.storedSmartShelf(a.shelf.key.id)
	if len(got.Rules) != 2 || got.Rules[0].Field != shelves.FieldStarted || got.Rules[1].Field != shelves.FieldUnread {
		t.Fatalf("lost the unread filter: %+v", got)
	}
}

type unavailableShelfPreview struct{ *shiki.Session }

func (unavailableShelfPreview) PreviewSmartShelfForDevice(context.Context, int64, string, []backend.SmartShelfRule, []int) (backend.SmartShelfPreview, error) {
	return backend.SmartShelfPreview{}, backend.ErrServerBusy
}

func TestSmartShelfDevicePreviewRequiresRetry(t *testing.T) {
	w := libraryShelves(t)
	a := w.a
	w.saveShelfChapter(3)
	session := a.conn.(*shiki.Session)
	act(func() {
		a.conn = unavailableShelfPreview{session}
		a.saveFilterAsShelf(shelfFilter{dl: triOnly})
		a.shelfEditor.draft.name = "随身阅读"
	})()
	w.waitShelfPreview()
	if !w.tt.HasText(zh.ShelfDeviceFailed()) || !a.shelfEditorOff() {
		t.Fatal("a failed device preview did not block saving")
	}
	act(func() { a.conn = session })()
	w.click(zh.CommonRetry())
	w.waitShelfPreview()
	if a.shelfEditorOff() || !w.tt.HasText(zh.ShelfPreviewTotal(1)) || w.tt.HasText(zh.ShelfDeviceFailed()) {
		t.Fatalf("the retry did not restore the preview: %q", w.tt.Texts())
	}
}

func TestSmartShelfDeviceUnavailableDoesNotConfirmExclusions(t *testing.T) {
	w := manageShelves(t)
	a := w.a
	w.saveShelfChapter(3)
	created, err := w.s.Admin().CreateShelf(t.Context(), api.SaveShelf{
		Name: "尚未下载", Match: shelves.MatchAll,
		Rules:  []api.ShelfRule{{Field: shelves.FieldDownloaded, Op: shelves.OpEq}},
		Policy: map[string]bool{backend.ShelfPolicyHideFromHome: true, backend.ShelfPolicyBlurCovers: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	limit := a.smartShelves.deviceLimit
	act(func() {
		a.smartShelves.deviceLimit = 0
		a.smartShelvesChanged()
	})()
	w.managed("device evaluation unavailable")
	other := w.ids[3]
	if a.mangaSmartShelfStatus(created.ID, other) != shelves.MatchUnknown ||
		a.smartShelfEmptyText(zh, created.ID) != zh.ShelfDeviceUnsupported() ||
		!a.shelfDisplayPending() || !a.homeHidden(a.mangaByID(other)) || !a.nsfwBlurred(a.mangaByID(other)) {
		t.Fatal("server-only zero was accepted or private content was exposed")
	}
	if a.mangaSmartShelfStatus(w.shelf("快追平").key.id, other) != shelves.MatchYes {
		t.Fatal("an unrelated shelf lost its matches")
	}
	act(func() {
		a.smartShelves.deviceLimit = limit
		a.smartShelvesChanged()
	})()
	w.managed("device evaluation restored")
	if a.mangaSmartShelfStatus(created.ID, other) != shelves.MatchNo ||
		a.smartShelfEmptyText(zh, created.ID) != zh.ShelfPreviewUnknown(1) || a.shelfDisplayPending() {
		t.Fatal("the actual download or the remaining unknown work was lost on recovery")
	}
}

func TestSmartShelfDeviceCopiesStayWithOwner(t *testing.T) {
	w := libraryShelves(t)
	a := w.a
	w.saveShelfChapter(3)
	owner := a.account
	act(func() {
		a.account.User++
		a.saveFilterAsShelf(shelfFilter{dl: triOnly})
	})()
	w.waitShelfPreview()
	e := a.shelfEditor
	if !e.preview.known || e.preview.count != 0 || e.preview.unknown != 1 {
		t.Fatalf("another account used a private download: %+v", e.preview)
	}
	act(func() {
		a.account = owner
		a.smartShelvesChanged()
	})()
	w.waitShelfPreview()
	if e.preview.count != 1 || e.preview.unknown != 1 {
		t.Fatalf("the owner's device copy did not return: %+v", e.preview)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if slices.Contains(w.requests, "POST /api/v1/shelves/evaluate") {
		t.Error("sent device chapters when no saved shelf needed them")
	}
}

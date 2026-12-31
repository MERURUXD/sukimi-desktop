package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

// pick opens the dropdown of a settings row and takes one of its choices.
func (h *harness) pick(row, from, to string) {
	h.t.Helper()
	label := zh.SettingsPickerAria(row, from)
	// A reload can leave a disabled picker on screen. A different row can
	// already show the requested value even if the menu never opened.
	h.until("enabled "+label, func() bool {
		n, ok := h.tt.AccessNamed(label)
		return ok && !n.Disabled
	})
	h.click(label)
	h.settle()
	item, ok := h.tt.AccessByRole(ui.RoleMenuItemCheckBox, to)
	if !ok || item.Disabled {
		h.t.Fatalf("no enabled menu item %q for %q", to, label)
	}
	h.tt.ClickAt(item.Bounds.Center())
	h.settle()
}

func TestDownloadScopePage(t *testing.T) {
	w := manageShelves(t)
	admin := w.s.Admin()
	if _, err := admin.CreateShelf(t.Context(), api.SaveShelf{Name: "已经下载", Match: "all", Position: 6,
		Rules: []api.ShelfRule{{Field: "downloaded", Op: "gte", Number: 1}}}); err != nil {
		t.Fatal(err)
	}
	openSettingsTab(w.harness, "downloads")
	link := func() string {
		n, _ := w.tt.AccessNamed(zh.SettingsDownloadScope())
		return n.Value
	}
	// Shiki leaves discarded titles out from the start.
	w.until("the scope", func() bool { return link() == zh.SettingsDownloadScopeExcept() })
	w.click(zh.SettingsDownloadScope())
	w.until("the shelves", func() bool {
		return w.a.settingsPage == pageDownloadScope && w.tt.HasText("周更") && w.tt.HasText(zh.SettingsDownloadScopeSmart()) &&
			len(w.a.smartShelves.views) == 3
	})
	w.settle()

	saved := func(what string) {
		t.Helper()
		w.until(what, func() bool { return w.a.dlPolicy.status == dlPolicyReady && w.a.inflight.Load() == 0 })
		w.settle()
	}
	unset, include, exclude := zh.SettingsDownloadScopeUnset(), zh.SettingsDownloadScopeInclude(), zh.SettingsDownloadScopeExclude()
	w.pick("短篇", unset, exclude)
	saved("the excluded shelf")
	if !w.hasNamed(zh.SettingsPickerAria("短篇", exclude)) {
		t.Fatal("the excluded shelf did not retain its selection")
	}
	w.pick("周更", unset, include)
	saved("the included shelf")
	w.pick(zh.SettingsDownloadScopeUnshelved(), unset, exclude)
	saved("titles without a shelf")

	// A shelf that depends on downloads cannot decide what to download.
	w.click(zh.SettingsPickerAria(zh.SettingsDownloadScopeSmart(), zh.SettingsDownloadScopeSmartNone()))
	w.settle()
	if w.tt.HasText("已经下载") || !w.tt.HasText("快追平") {
		t.Fatalf("smart shelves on offer: %q", w.tt.Texts())
	}
	w.click("快追平")
	saved("the smart shelf")

	cats, err := admin.Categories(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range cats {
		got[c.Name] = c.IncludeInDownload
	}
	st := shikiSettings(t, admin)
	if got["周更"] != "include" || got["短篇"] != "exclude" || st.DownloadDefaultCategory != "exclude" || st.AutoDownloadShelfID != w.shelf("快追平").key.id {
		t.Fatalf("server holds %v, default %q, shelf %d", got, st.DownloadDefaultCategory, st.AutoDownloadShelfID)
	}

	// Another client removes the chosen shelf: say that it has no effect.
	id := w.shelf("快追平").key.id
	if err := admin.DeleteShelf(t.Context(), id, w.a.smartShelves.byID[id].Revision); err != nil {
		t.Fatal(err)
	}
	w.until("the notice", func() bool { return w.tt.HasText(zh.SettingsDownloadScopeSmartBlocked()) })
	act(func() { w.a.settingsBackStep() })()
	w.settle()
	if w.a.settingsPage != "" || link() != zh.SettingsDownloadScopeChosen() {
		t.Fatalf("back on page %q with scope %q", w.a.settingsPage, link())
	}
}

func TestDownloadScopeSummary(t *testing.T) {
	for _, tc := range []struct {
		scope backend.DownloadScope
		want  string
	}{
		{backend.DownloadScope{DefaultCategory: backend.InclusionUnset, Categories: map[int]backend.Inclusion{1: backend.InclusionUnset}}, zh.SettingsDownloadScopeAll()},
		{backend.DownloadScope{Categories: map[int]backend.Inclusion{1: backend.InclusionExclude}}, zh.SettingsDownloadScopeExcept()},
		{backend.DownloadScope{DefaultCategory: backend.InclusionExclude}, zh.SettingsDownloadScopeExcept()},
		{backend.DownloadScope{Categories: map[int]backend.Inclusion{1: backend.InclusionExclude, 2: backend.InclusionInclude}}, zh.SettingsDownloadScopeChosen()},
		{backend.DownloadScope{ShelfID: 4}, zh.SettingsDownloadScopeChosen()},
		{backend.DownloadScope{Favorites: true}, zh.SettingsDownloadScopeChosen()},
	} {
		if got := downloadScopeSummary(zh, tc.scope); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.scope, got, tc.want)
		}
	}
}

func TestDownloadScopeFailureOffersReread(t *testing.T) {
	w := manageShelves(t)
	openSettingsTab(w.harness, "downloads")
	act(func() { w.a.openSettingsPage(pageDownloadScope) })()
	w.until("the scope", func() bool {
		return w.a.dlPolicy != nil && w.a.dlPolicy.status == dlPolicyReady && w.tt.HasText("周更")
	})
	act(func() { w.a.dlPolicy.status, w.a.dlPolicy.err = dlPolicyFailed, backend.ErrServerBusy })()
	w.settle()
	if !w.tt.HasText(settingsErrorMessage(zh, backend.ErrServerBusy)) || !w.tt.HasText("周更") {
		t.Fatalf("a failure must keep the rows and explain itself: %q", w.tt.Texts())
	}
	w.click(zh.CommonRetry())
	w.until("the scope again", func() bool { return w.a.dlPolicy.status == dlPolicyReady && w.a.dlPolicy.err == nil })
}

type downloadPolicyInterceptConn struct {
	backend.Conn
	backend.DownloadPolicy
	scopeFn       func(context.Context) (backend.DownloadScope, error)
	setScopeFn    func(context.Context, backend.DownloadScopePatch) (backend.DownloadScope, error)
	setCategoryFn func(context.Context, int, backend.Inclusion) error
}

func (c *downloadPolicyInterceptConn) DownloadScope(ctx context.Context) (backend.DownloadScope, error) {
	if c.scopeFn != nil {
		return c.scopeFn(ctx)
	}
	return c.DownloadPolicy.DownloadScope(ctx)
}

func (c *downloadPolicyInterceptConn) SetDownloadScope(ctx context.Context, patch backend.DownloadScopePatch) (backend.DownloadScope, error) {
	if c.setScopeFn != nil {
		return c.setScopeFn(ctx, patch)
	}
	return c.DownloadPolicy.SetDownloadScope(ctx, patch)
}

func (c *downloadPolicyInterceptConn) SetCategoryDownload(ctx context.Context, categoryID int, include backend.Inclusion) error {
	if c.setCategoryFn != nil {
		return c.setCategoryFn(ctx, categoryID, include)
	}
	return c.DownloadPolicy.SetCategoryDownload(ctx, categoryID, include)
}

func openDownloadScopeForTest(t *testing.T) (*workShelf, *downloadPolicyInterceptConn) {
	t.Helper()
	w := manageShelves(t)
	openSettingsTab(w.harness, "downloads")
	act(func() { w.a.openSettingsPage(pageDownloadScope) })()
	w.until("scope ready", func() bool {
		return w.a.dlPolicy != nil && w.a.dlPolicy.status == dlPolicyReady &&
			w.tt.HasText("周更") && w.tt.HasText(zh.SettingsDownloadScopeSmart()) &&
			w.a.smartShelves != nil && w.a.smartShelves.rev > 0
	})
	w.settle()
	orig := w.a.conn
	ic := &downloadPolicyInterceptConn{Conn: orig, DownloadPolicy: orig.(backend.DownloadPolicy)}
	w.a.conn = ic
	t.Cleanup(func() { w.a.conn = orig })
	return w, ic
}

func assertAlertInSection(t *testing.T, w *workShelf, wantSection, otherSection, msg string) {
	t.Helper()
	alert, ok := w.tt.AccessByRole(ui.RoleAlert, msg)
	if !ok {
		t.Fatalf("missing alert %q; texts=%q", msg, w.tt.Texts())
	}
	wantRegion, ok := w.tt.AccessByRole(ui.RoleRegion, zh.CommonSectionGroup(wantSection))
	if !ok {
		t.Fatalf("missing section %q", wantSection)
	}
	otherRegion, ok := w.tt.AccessByRole(ui.RoleRegion, zh.CommonSectionGroup(otherSection))
	if !ok {
		t.Fatalf("missing section %q", otherSection)
	}
	inRegion := func(a, r ui.Rect) bool {
		return a.Y >= r.Y && a.Y+a.H <= r.Y+r.H+1
	}
	if !inRegion(alert.Bounds, wantRegion.Bounds) {
		t.Fatalf("alert %q bounds %+v not inside %q region %+v", msg, alert.Bounds, wantSection, wantRegion.Bounds)
	}
	if inRegion(alert.Bounds, otherRegion.Bounds) {
		t.Fatalf("alert %q bounds %+v unexpectedly inside %q region %+v", msg, alert.Bounds, otherSection, otherRegion.Bounds)
	}
}

func TestDownloadScopeSmartWriteFailureStaysInteractiveAndLocal(t *testing.T) {
	w, ic := openDownloadScopeForTest(t)
	ic.setScopeFn = func(context.Context, backend.DownloadScopePatch) (backend.DownloadScope, error) {
		return backend.DownloadScope{}, backend.ErrServerBusy
	}

	w.pick(zh.SettingsDownloadScopeSmart(), zh.SettingsDownloadScopeSmartNone(), "快追平")
	w.until("write finished", func() bool { return w.a.inflight.Load() == 0 && w.a.dlPolicy.status != dlPolicySaving })
	w.settle()

	if !w.a.dlPolicy.scopeLoaded || w.a.dlPolicy.status != dlPolicyReady || w.a.dlPolicy.err != nil {
		t.Fatalf("after smart write failure: scopeLoaded=%v status=%v err=%v", w.a.dlPolicy.scopeLoaded, w.a.dlPolicy.status, w.a.dlPolicy.err)
	}
	wantMsg := settingsSaveErrorMessage(zh, backend.ErrServerBusy)
	assertAlertInSection(t, w, zh.ShelfSmart(), zh.ShelfManual(), wantMsg)

	for _, label := range []string{
		zh.SettingsPickerAria("周更", zh.SettingsDownloadScopeUnset()),
		zh.SettingsPickerAria(zh.SettingsDownloadScopeSmart(), zh.SettingsDownloadScopeSmartNone()),
	} {
		node, ok := w.tt.AccessNamed(label)
		if !ok {
			t.Fatalf("missing picker %q", label)
		}
		if node.Disabled {
			t.Fatalf("picker %q must stay enabled after write failure", label)
		}
	}

	w.click(zh.CommonRetry())
	w.until("reread clears save error", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && !w.tt.HasText(wantMsg)
	})
}

func TestDownloadScopeManualWriteFailureStaysInteractiveAndLocal(t *testing.T) {
	w, ic := openDownloadScopeForTest(t)
	ic.setCategoryFn = func(context.Context, int, backend.Inclusion) error {
		return backend.ErrServerBusy
	}

	w.pick("周更", zh.SettingsDownloadScopeUnset(), zh.SettingsDownloadScopeInclude())
	w.until("write finished", func() bool { return w.a.inflight.Load() == 0 && w.a.dlPolicy.status != dlPolicySaving })
	w.settle()

	if !w.a.dlPolicy.scopeLoaded || w.a.dlPolicy.status != dlPolicyReady || w.a.dlPolicy.err != nil {
		t.Fatalf("after manual write failure: scopeLoaded=%v status=%v err=%v", w.a.dlPolicy.scopeLoaded, w.a.dlPolicy.status, w.a.dlPolicy.err)
	}
	wantMsg := settingsSaveErrorMessage(zh, backend.ErrServerBusy)
	assertAlertInSection(t, w, zh.ShelfManual(), zh.ShelfSmart(), wantMsg)

	for _, label := range []string{
		zh.SettingsPickerAria("周更", zh.SettingsDownloadScopeUnset()),
		zh.SettingsPickerAria(zh.SettingsDownloadScopeSmart(), zh.SettingsDownloadScopeSmartNone()),
	} {
		node, ok := w.tt.AccessNamed(label)
		if !ok {
			t.Fatalf("missing picker %q", label)
		}
		if node.Disabled {
			t.Fatalf("picker %q must stay enabled after write failure", label)
		}
	}

	w.click(zh.CommonRetry())
	w.until("reread clears save error", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && !w.tt.HasText(wantMsg)
	})
}

func TestDownloadScopeUnsupportedShowsNote(t *testing.T) {
	w, _ := openDownloadScopeForTest(t)
	act(func() {
		f := false
		w.a.dlPolicy.supported = &f
		w.a.dlPolicy.status = dlPolicyUnsupported
	})()
	w.settle()

	if !w.tt.HasText(zh.ErrorNotSupported()) {
		t.Fatalf("unsupported download scope page must render note %q; texts=%q", zh.ErrorNotSupported(), w.tt.Texts())
	}
}

func TestDownloadScopeReloadFailureDisablesStaleControls(t *testing.T) {
	w, ic := openDownloadScopeForTest(t)
	ic.scopeFn = func(context.Context) (backend.DownloadScope, error) {
		return backend.DownloadScope{}, backend.ErrServerBusy
	}

	act(func() { w.a.invalidateDownloadPolicy(backend.Change{Settings: true}) })()
	w.until("reload failed", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyFailed
	})
	w.settle()

	if !w.a.dlPolicy.scopeLoaded || !w.a.dlPolicy.scopeUnconfirmed || !errors.Is(w.a.dlPolicy.err, backend.ErrServerBusy) {
		t.Fatalf("after reload failure: scopeLoaded=%v scopeUnconfirmed=%v err=%v", w.a.dlPolicy.scopeLoaded, w.a.dlPolicy.scopeUnconfirmed, w.a.dlPolicy.err)
	}
	wantMsg := settingsErrorMessage(zh, backend.ErrServerBusy)
	assertAlertInSection(t, w, zh.ShelfManual(), zh.ShelfSmart(), wantMsg)

	pickers := []string{
		zh.SettingsPickerAria("周更", zh.SettingsDownloadScopeUnset()),
		zh.SettingsPickerAria(zh.SettingsDownloadScopeSmart(), zh.SettingsDownloadScopeSmartNone()),
	}
	for _, label := range pickers {
		node, ok := w.tt.AccessNamed(label)
		if !ok {
			t.Fatalf("missing picker %q", label)
		}
		if !node.Disabled {
			t.Fatalf("picker %q must be disabled on reload failure while scope is stale", label)
		}
	}

	retryStarted := make(chan struct{})
	releaseRetry := make(chan struct{})
	var closeRetryOnce sync.Once
	closeRetry := func() { closeRetryOnce.Do(func() { close(releaseRetry) }) }
	t.Cleanup(closeRetry)
	var setScopeCalls, setCategoryCalls atomic.Int32
	ic.scopeFn = func(ctx context.Context) (backend.DownloadScope, error) {
		close(retryStarted)
		<-releaseRetry
		return ic.DownloadPolicy.DownloadScope(ctx)
	}
	ic.setScopeFn = func(ctx context.Context, patch backend.DownloadScopePatch) (backend.DownloadScope, error) {
		setScopeCalls.Add(1)
		return ic.DownloadPolicy.SetDownloadScope(ctx, patch)
	}
	ic.setCategoryFn = func(ctx context.Context, categoryID int, include backend.Inclusion) error {
		setCategoryCalls.Add(1)
		return ic.DownloadPolicy.SetCategoryDownload(ctx, categoryID, include)
	}

	w.click(zh.CommonRetry())
	<-retryStarted
	w.settle()

	if w.a.dlPolicy.status != dlPolicyLoading || !w.a.dlPolicy.scopeLoaded || !w.a.dlPolicy.scopeUnconfirmed {
		t.Fatalf("while retry is in flight: status=%v scopeLoaded=%v scopeUnconfirmed=%v", w.a.dlPolicy.status, w.a.dlPolicy.scopeLoaded, w.a.dlPolicy.scopeUnconfirmed)
	}
	for _, label := range pickers {
		node, ok := w.tt.AccessNamed(label)
		if !ok {
			t.Fatalf("missing picker %q while retry is in flight", label)
		}
		if !node.Disabled {
			t.Fatalf("picker %q must stay disabled while retry read is in flight", label)
		}
	}
	// Clicking disabled pickers or calling save helpers directly during the delayed retry must not save on stale scope.
	w.click(pickers[0])
	w.click(pickers[1])
	w.settle()
	var manualErr, smartErr error
	act(func() {
		manualErr = w.a.setCategoryDownload(1, backend.InclusionInclude)
		id := w.shelf("快追平").key.id
		smartErr = w.a.setDownloadScope(dlScopeTargetSmart, backend.DownloadScopePatch{ShelfID: &id})
	})()
	if !errors.Is(manualErr, errDownloadPolicyBusy) || !errors.Is(smartErr, errDownloadPolicyBusy) {
		t.Fatalf("writes during unconfirmed retry must return errDownloadPolicyBusy, got manual=%v smart=%v", manualErr, smartErr)
	}
	if setCategoryCalls.Load() != 0 || setScopeCalls.Load() != 0 {
		t.Fatalf("expected 0 writes during delayed retry, got category=%d scope=%d", setCategoryCalls.Load(), setScopeCalls.Load())
	}

	ic.scopeFn = nil
	ic.setScopeFn = nil
	ic.setCategoryFn = nil
	closeRetry()
	w.until("reload recovered", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && !w.a.dlPolicy.scopeUnconfirmed && !w.tt.HasText(wantMsg)
	})
	w.settle()

	for _, label := range pickers {
		node, ok := w.tt.AccessNamed(label)
		if !ok {
			t.Fatalf("missing picker %q after recovery", label)
		}
		if node.Disabled {
			t.Fatalf("picker %q must re-enable after reload succeeds", label)
		}
	}
}

func TestDownloadScopeSaveFailurePreservedAfterReload(t *testing.T) {
	w, ic := openDownloadScopeForTest(t)
	var scopeReads int
	ic.scopeFn = func(ctx context.Context) (backend.DownloadScope, error) {
		scopeReads++
		return ic.DownloadPolicy.DownloadScope(ctx)
	}
	ic.setScopeFn = func(context.Context, backend.DownloadScopePatch) (backend.DownloadScope, error) {
		return backend.DownloadScope{}, backend.ErrIncomplete
	}

	w.pick(zh.SettingsDownloadScopeSmart(), zh.SettingsDownloadScopeSmartNone(), "快追平")
	w.until("save failed and reload completed", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && scopeReads >= 1
	})
	w.settle()

	if !errors.Is(w.a.dlPolicy.smartSaveErr, backend.ErrIncomplete) || w.a.dlPolicy.err != nil {
		t.Fatalf("expected smartSaveErr=ErrIncomplete and err=nil after reload, got smartSaveErr=%v err=%v", w.a.dlPolicy.smartSaveErr, w.a.dlPolicy.err)
	}
	wantMsg := settingsSaveErrorMessage(zh, backend.ErrIncomplete)
	assertAlertInSection(t, w, zh.ShelfSmart(), zh.ShelfManual(), wantMsg)

	for _, label := range []string{
		zh.SettingsPickerAria("周更", zh.SettingsDownloadScopeUnset()),
		zh.SettingsPickerAria(zh.SettingsDownloadScopeSmart(), zh.SettingsDownloadScopeSmartNone()),
	} {
		node, ok := w.tt.AccessNamed(label)
		if !ok {
			t.Fatalf("missing picker %q", label)
		}
		if node.Disabled {
			t.Fatalf("picker %q must stay enabled after save failure + reload", label)
		}
	}

	w.click(zh.CommonRetry())
	w.until("retry clears smart save error", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && w.a.dlPolicy.smartSaveErr == nil && !w.tt.HasText(wantMsg)
	})
}

func TestDownloadScopeGroupErrorsDoNotOverwriteEachOther(t *testing.T) {
	w, ic := openDownloadScopeForTest(t)
	clickRetryInSection := func(section string) {
		t.Helper()
		region, ok := w.tt.AccessByRole(ui.RoleRegion, zh.CommonSectionGroup(section))
		if !ok {
			t.Fatalf("missing section %q", section)
		}
		var found ui.AccessInfo
		var okFound bool
		for _, n := range w.tt.AccessAll() {
			if n.Role == ui.RoleButton && n.Name == zh.CommonRetry() &&
				n.Bounds.Y >= region.Bounds.Y && n.Bounds.Y+n.Bounds.H <= region.Bounds.Y+region.Bounds.H+1 {
				found = n
				okFound = true
				break
			}
		}
		if !okFound {
			t.Fatalf("missing retry button in section %q", section)
		}
		w.tt.ClickAt(found.Bounds.Center())
		w.settle()
	}

	// 1. Manual save fails.
	ic.setCategoryFn = func(context.Context, int, backend.Inclusion) error {
		return backend.ErrServerBusy
	}
	w.pick("周更", zh.SettingsDownloadScopeUnset(), zh.SettingsDownloadScopeInclude())
	w.until("manual write failed", func() bool { return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady })
	w.settle()

	manualMsg := settingsSaveErrorMessage(zh, backend.ErrServerBusy)
	if w.a.dlPolicy.scopeUnconfirmed {
		t.Fatalf("ordinary manual save failure must not mark scopeUnconfirmed")
	}
	assertAlertInSection(t, w, zh.ShelfManual(), zh.ShelfSmart(), manualMsg)

	// 2. Independent smart shelf save succeeds: manual save error must remain visible.
	w.pick(zh.SettingsDownloadScopeSmart(), zh.SettingsDownloadScopeSmartNone(), "快追平")
	w.until("smart write succeeded", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && w.a.dlPolicy.scope.ShelfID == w.shelf("快追平").key.id
	})
	w.settle()
	assertAlertInSection(t, w, zh.ShelfManual(), zh.ShelfSmart(), manualMsg)

	// 3. Smart shelf save fails with a different error: both sections keep their own feedback simultaneously.
	ic.setScopeFn = func(context.Context, backend.DownloadScopePatch) (backend.DownloadScope, error) {
		return backend.DownloadScope{}, backend.ErrRejected
	}
	w.pick(zh.SettingsDownloadScopeSmart(), "快追平", zh.SettingsDownloadScopeSmartNone())
	w.until("smart write failed", func() bool { return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady })
	w.settle()

	smartMsg := settingsSaveErrorMessage(zh, backend.ErrRejected)
	if w.a.dlPolicy.scopeUnconfirmed {
		t.Fatalf("ordinary smart save failure must not mark scopeUnconfirmed")
	}
	assertAlertInSection(t, w, zh.ShelfManual(), zh.ShelfSmart(), manualMsg)
	assertAlertInSection(t, w, zh.ShelfSmart(), zh.ShelfManual(), smartMsg)
	if node, ok := w.tt.AccessNamed(zh.SettingsPickerAria("周更", zh.SettingsDownloadScopeUnset())); !ok || node.Disabled {
		t.Fatalf("manual picker must remain enabled after ordinary smart save failure: ok=%v disabled=%v", ok, node.Disabled)
	}

	// 4. Retrying manual save clears only manual error; smart error remains.
	clickRetryInSection(zh.ShelfManual())
	w.until("manual retry cleared manual error", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && w.a.dlPolicy.manualSaveErr == nil
	})
	w.settle()
	if w.tt.HasText(manualMsg) {
		t.Fatalf("manual save error %q should have cleared", manualMsg)
	}
	assertAlertInSection(t, w, zh.ShelfSmart(), zh.ShelfManual(), smartMsg)

	// 5. Reload fails while smart save error is active: retrying load error must NOT clear smart save error.
	ic.scopeFn = func(context.Context) (backend.DownloadScope, error) {
		return backend.DownloadScope{}, context.DeadlineExceeded
	}
	act(func() { w.a.invalidateDownloadPolicy(backend.Change{Settings: true}) })()
	w.until("reload failed", func() bool { return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyFailed })
	w.settle()

	loadMsg := settingsErrorMessage(zh, context.DeadlineExceeded)
	assertAlertInSection(t, w, zh.ShelfManual(), zh.ShelfSmart(), loadMsg)
	assertAlertInSection(t, w, zh.ShelfSmart(), zh.ShelfManual(), smartMsg)

	ic.scopeFn = nil
	clickRetryInSection(zh.ShelfManual())
	w.until("load retry recovered", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && w.a.dlPolicy.err == nil
	})
	w.settle()
	if w.tt.HasText(loadMsg) {
		t.Fatalf("load error %q should have cleared", loadMsg)
	}
	assertAlertInSection(t, w, zh.ShelfSmart(), zh.ShelfManual(), smartMsg)

	// 6. Retrying smart section finally clears smart save error.
	clickRetryInSection(zh.ShelfSmart())
	w.until("smart retry cleared smart error", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && w.a.dlPolicy.smartSaveErr == nil && !w.tt.HasText(smartMsg)
	})
}

func TestDownloadScopeNormalReloadBlocksWritesAndShowsRemoteChange(t *testing.T) {
	w, ic := openDownloadScopeForTest(t)

	var weeklyCatID, shortCatID int
	for _, s := range w.a.scopeShelves(zh) {
		switch s.name {
		case "周更":
			weeklyCatID = s.category
		case "短篇":
			shortCatID = s.category
		}
	}
	if weeklyCatID == 0 || shortCatID == 0 {
		t.Fatalf("missing expected categories: weekly=%d short=%d", weeklyCatID, shortCatID)
	}

	// 1. Trigger an ordinary smart shelf save failure so the Retry ("重新读取") action appears.
	ic.setScopeFn = func(context.Context, backend.DownloadScopePatch) (backend.DownloadScope, error) {
		return backend.DownloadScope{}, backend.ErrServerBusy
	}
	w.pick(zh.SettingsDownloadScopeSmart(), zh.SettingsDownloadScopeSmartNone(), "快追平")
	w.until("smart write failed", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && errors.Is(w.a.dlPolicy.smartSaveErr, backend.ErrServerBusy)
	})
	w.settle()
	if w.a.dlPolicy.scopeUnconfirmed {
		t.Fatalf("ordinary smart save failure must not set scopeUnconfirmed")
	}
	if node, ok := w.tt.AccessNamed(zh.SettingsPickerAria("周更", zh.SettingsDownloadScopeUnset())); !ok || node.Disabled {
		t.Fatalf("other group picker must remain usable after ordinary save failure: ok=%v disabled=%v", ok, node.Disabled)
	}

	// 2. Prepare a delayed authoritative DownloadScope reload carrying a remote change to another category ("短篇").
	reloadStarted := make(chan struct{})
	releaseReload := make(chan struct{})
	var closeReloadOnce sync.Once
	closeReload := func() { closeReloadOnce.Do(func() { close(releaseReload) }) }
	t.Cleanup(closeReload)

	var setScopeCalls, setCategoryCalls atomic.Int32
	ic.scopeFn = func(ctx context.Context) (backend.DownloadScope, error) {
		close(reloadStarted)
		<-releaseReload
		scope, err := ic.DownloadPolicy.DownloadScope(ctx)
		if err != nil {
			return scope, err
		}
		if scope.Categories == nil {
			scope.Categories = map[int]backend.Inclusion{}
		}
		scope.Categories[shortCatID] = backend.InclusionExclude
		return scope, nil
	}
	ic.setScopeFn = func(ctx context.Context, patch backend.DownloadScopePatch) (backend.DownloadScope, error) {
		setScopeCalls.Add(1)
		return ic.DownloadPolicy.SetDownloadScope(ctx, patch)
	}
	ic.setCategoryFn = func(ctx context.Context, categoryID int, include backend.Inclusion) error {
		setCategoryCalls.Add(1)
		return ic.DownloadPolicy.SetCategoryDownload(ctx, categoryID, include)
	}

	// 3. Click Retry on the smart save error; while the normal reload is in flight, controls must disable and writes must be rejected.
	w.click(zh.CommonRetry())
	<-reloadStarted
	w.settle()

	if w.a.dlPolicy.status != dlPolicyLoading || !w.a.dlPolicy.scopeLoaded || w.a.dlPolicy.scopeUnconfirmed {
		t.Fatalf("during normal reload: status=%v scopeLoaded=%v scopeUnconfirmed=%v", w.a.dlPolicy.status, w.a.dlPolicy.scopeLoaded, w.a.dlPolicy.scopeUnconfirmed)
	}
	pickers := []string{
		zh.SettingsPickerAria("周更", zh.SettingsDownloadScopeUnset()),
		zh.SettingsPickerAria("短篇", zh.SettingsDownloadScopeUnset()),
		zh.SettingsPickerAria(zh.SettingsDownloadScopeSmart(), zh.SettingsDownloadScopeSmartNone()),
	}
	for _, label := range pickers {
		node, ok := w.tt.AccessNamed(label)
		if !ok {
			t.Fatalf("missing picker %q during normal reload", label)
		}
		if !node.Disabled {
			t.Fatalf("picker %q must be disabled while normal reload is in flight", label)
		}
	}

	var manualErr, smartErr error
	act(func() {
		manualErr = w.a.setCategoryDownload(weeklyCatID, backend.InclusionInclude)
		id := w.shelf("快追平").key.id
		smartErr = w.a.setDownloadScope(dlScopeTargetSmart, backend.DownloadScopePatch{ShelfID: &id})
	})()
	if !errors.Is(manualErr, errDownloadPolicyBusy) || !errors.Is(smartErr, errDownloadPolicyBusy) {
		t.Fatalf("writes during normal reload must return errDownloadPolicyBusy, got manual=%v smart=%v", manualErr, smartErr)
	}
	if setCategoryCalls.Load() != 0 || setScopeCalls.Load() != 0 {
		t.Fatalf("expected 0 writes during normal reload, got category=%d scope=%d", setCategoryCalls.Load(), setScopeCalls.Load())
	}

	// 4. Release the delayed reload and verify the remote change on "短篇" is reflected in both state and UI.
	ic.scopeFn = nil
	ic.setScopeFn = nil
	ic.setCategoryFn = nil
	closeReload()
	w.until("normal reload completed", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady
	})
	w.settle()

	if got := w.a.dlPolicy.scope.Categories[shortCatID]; got != backend.InclusionExclude {
		t.Fatalf("remote change on 短篇 lost: got %q, want %q", got, backend.InclusionExclude)
	}
	shortPicker, ok := w.tt.AccessNamed(zh.SettingsPickerAria("短篇", zh.SettingsDownloadScopeExclude()))
	if !ok {
		t.Fatalf("UI did not reflect remote change on 短篇; texts=%q", w.tt.Texts())
	}
	if shortPicker.Disabled {
		t.Fatalf("picker for 短篇 must re-enable after reload completes")
	}
}

func TestDownloadScopeUnloadedWriteFailureIsRecoverable(t *testing.T) {
	w, ic := openDownloadScopeForTest(t)
	ic.setScopeFn = func(context.Context, backend.DownloadScopePatch) (backend.DownloadScope, error) {
		return backend.DownloadScope{}, backend.ErrServerBusy
	}

	// Direct smart write while scope is unloaded (!scopeLoaded) fails with a non-ErrIncomplete error.
	act(func() {
		w.a.resetDownloadPolicy()
		id := w.shelf("快追平").key.id
		if err := w.a.setDownloadScope(dlScopeTargetSmart, backend.DownloadScopePatch{ShelfID: &id}); err != nil {
			t.Errorf("unloaded direct write should be allowed, got %v", err)
		}
	})()
	w.until("unloaded write failed", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy != nil && w.a.dlPolicy.status != dlPolicySaving
	})
	w.settle()

	st := w.a.dlPolicy
	if st.scopeLoaded || st.status != dlPolicyFailed || !st.scopeUnconfirmed || !errors.Is(st.err, backend.ErrServerBusy) || !errors.Is(st.smartSaveErr, backend.ErrServerBusy) {
		t.Fatalf("unexpected unloaded write failure state: loaded=%v status=%v unconfirmed=%v err=%v smartSaveErr=%v",
			st.scopeLoaded, st.status, st.scopeUnconfirmed, st.err, st.smartSaveErr)
	}

	wantErrMsg := settingsErrorMessage(zh, backend.ErrServerBusy)
	if !w.tt.HasText(wantErrMsg) {
		t.Fatalf("unloaded write failure must display recoverable error %q instead of spinning; texts=%q", wantErrMsg, w.tt.Texts())
	}

	// Clicking Retry recovers by loading the scope cleanly.
	ic.setScopeFn = nil
	w.click(zh.CommonRetry())
	w.until("recovered after retry", func() bool {
		return w.a.inflight.Load() == 0 && w.a.dlPolicy.status == dlPolicyReady && w.a.dlPolicy.scopeLoaded && !w.a.dlPolicy.scopeUnconfirmed && w.a.dlPolicy.err == nil
	})
	w.settle()

	if node, ok := w.tt.AccessNamed(zh.SettingsPickerAria("周更", zh.SettingsDownloadScopeUnset())); !ok || node.Disabled {
		t.Fatalf("manual picker must be enabled after recovery: ok=%v disabled=%v", ok, node.Disabled)
	}
}

// The count outlives the session and drives the window: with 3 ahead, chapter
// 10 asks for 11 to 13 and chapter 11 for 12 to 14, of which only 14 is new.
func TestDownloadAheadFollowsSavedCount(t *testing.T) {
	conn := &fakeDownloadPolicyConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.cfg.DownloadAhead = 3
	e.a.startReadAhead()
	r := e.newSingleReader(1, []int{10, 11, 12, 13, 14, 15}, 0)
	for i, want := range []aheadCall{{10, []int{11, 12, 13}}, {11, []int{12, 13, 14}}} {
		r.cur = step{d: r.d, id: want.anchor}
		e.a.scheduleReadAhead()
		e.fireLatestTimer()
		e.waitUntil("window", func() bool { return e.a.dlPolicy.readAhead.status == raActive && len(conn.getAheadCalls()) == i+1 })
		if got := conn.getAheadCalls()[i]; got.anchor != want.anchor || !slices.Equal(got.chapters, want.chapters) {
			t.Fatalf("window %d = %+v, want %+v", i, got, want)
		}
	}
}

func TestDownloadAheadOffByDefault(t *testing.T) {
	conn := &fakeDownloadPolicyConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.startReadAhead()
	e.newSingleReader(1, []int{10, 11}, 0)
	e.a.scheduleReadAhead()
	e.drain()
	if n := len(conn.getAheadCalls()); n != 0 || len(e.timers) != 0 {
		t.Fatalf("sent %d windows, armed %d timers", n, len(e.timers))
	}
}

// Turning it off after a restart releases the window an earlier run left on
// the server, which this session has not seen.
func TestDownloadAheadOffReleasesEarlierWindow(t *testing.T) {
	conn := &fakeDownloadPolicyConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.cfg.DownloadAhead = 1
	e.a.startReadAhead()
	e.a.setDownloadAhead(0)
	e.waitUntil("release", func() bool { return len(conn.getAheadCalls()) == 1 && !e.a.dlPolicy.readAhead.inflight })
	if got := conn.getAheadCalls()[0]; got.anchor != 0 || len(got.chapters) != 0 {
		t.Fatalf("release sent %+v", got)
	}
	e.a.setDownloadAhead(0)
	e.drain()
	if n := len(conn.getAheadCalls()); n != 1 {
		t.Fatalf("sent %d releases", n)
	}
}

func TestAutomaticDownloadAndSmartUpdateSettings(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(2400))
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("live updates connected", func() bool { return h.a.live })

	openSettingsTab(h, "downloads")
	h.until("read-ahead", func() bool { return h.tt.HasText(zh.SettingsDownloadAhead()) })
	for range 3 {
		h.click(zh.SettingsStepUp(zh.SettingsDownloadAhead()))
	}
	h.settle()
	if n := loadConfig(filepath.Dir(h.a.cfg.path)).downloadAhead(); n != 3 || h.a.dlPolicy.readAhead.count != 3 {
		t.Fatalf("saved %s ahead, session uses %d", strconv.Itoa(n), h.a.dlPolicy.readAhead.count)
	}

	openSettingsTab(h, "library")
	h.until("smart updates", func() bool { return h.tt.HasText(zh.SettingsSmartUpdates()) })
	h.clickSettingControl(zh.SettingsSmartUpdates())
	h.until("saved on the server", func() bool { return shikiSettings(t, admin).SmartUpdates && !h.a.smartUpdatesSaving() })
	off := false
	if _, err := admin.UpdateSettings(context.Background(), api.UserSettingsPatch{SmartUpdates: &off}); err != nil {
		t.Fatal(err)
	}
	h.until("a change on another device", func() bool { return h.a.updateForecasts.smart.value == smartUpdatesDisabled })

	act(func() { h.a.updateForecasts.smart.saveErr = errors.New("busy") })()
	h.settle()
	h.click(zh.CommonRetry())
	h.until("reread", func() bool {
		return h.a.updateForecasts.smart.saveErr == nil && h.a.updateForecasts.smart.status == forecastsReady
	})
}

// Suwayomi has neither: its settings must not offer them.
func TestAutomaticDownloadSettingsNeedServerSupport(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(2400))
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	for _, tab := range []string{"downloads", "library"} {
		openSettingsTab(h, tab)
		h.settle()
		for _, text := range []string{zh.SettingsDownloadAhead(), zh.SettingsDownloadScope(), zh.SettingsSmartUpdates()} {
			if h.tt.HasText(text) {
				t.Errorf("%s shows %q", tab, text)
			}
		}
	}
}

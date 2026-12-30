package app

import (
	"io"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func tagsKey(id int) string { return apitest.AccountKey(apitest.UserID, marks.Key(marks.Tags, id)) }

func tagsHarness(t *testing.T, metas map[string]string) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	for k, v := range metas {
		h.fake.SetGlobalMeta(k, v)
	}
	h.connect()
	h.until("library and tags", func() bool { return len(h.a.mangas) == 3 && h.a.marksReady(marks.Tags) })
	return h
}

func TestTagsFromWebShowInDetailAndSearch(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["热血"],"hide":["日常"]}`})
	if got := h.a.shownTags(1, h.a.mangaByID(1).genre); !slices.Equal(got, []string{"奇幻", "热血"}) {
		t.Fatalf("unexpected merged tags: %v", got)
	}
	act(func() { h.a.shelf.query = "热血" })()
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{1}) {
		t.Fatalf("unexpected results when searching by a custom tag: %v", got)
	}
	act(func() { h.a.shelf.query = "日常" })()
	h.tt.Frame()
	if got := visibleIDs(h); slices.Contains(got, 1) || len(got) != 2 {
		t.Fatalf("hidden source tags still matched search results: %v", got)
	}
	act(func() { h.a.shelf.query = "" })()
	h.tt.Frame()
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	if !h.tt.HasText("热血") || h.tt.HasText("日常") {
		t.Fatalf("unexpected tag row on the details page: %q", h.tt.Texts())
	}
}

func TestTagSheetEditsAndSaves(t *testing.T) {
	heavyTest(t)
	h := tagsHarness(t, nil)
	h.click("虚构作品 2")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.DetailEditTags())
	h.until("panel", func() bool { return h.tt.HasText(zh.LibraryMyTags()) })
	act(func() { h.a.detail.tags.input = "  治愈  系 " })()
	h.tt.Frame()
	h.click(zh.LibraryAdd())
	h.until("added", func() bool { v, _ := h.fake.GlobalMeta(tagsKey(2)); return v == `{"add":["治愈 系"],"hide":[]}` })
	h.click(zh.LibraryHideSourceTag("奇幻"))
	h.until("hide", func() bool {
		v, _ := h.fake.GlobalMeta(tagsKey(2))
		return v == `{"add":["治愈 系"],"hide":["奇幻"]}`
	})
	h.click(zh.LibraryRemoveTag("治愈 系"))
	h.click(zh.LibraryRestoreSourceTag("奇幻"))
	h.until("delete key", func() bool {
		_, ok := h.fake.GlobalMeta(tagsKey(2))
		return !ok && !h.a.tagBusy && len(h.a.tagQueue) == 0
	})
	if len(h.a.tagEdit(2).Add) != 0 {
		t.Fatalf("local tag state still contains %+v", h.a.tagEdit(2))
	}
}

func TestTagFilterIncludeExclude(t *testing.T) {
	h := tagsHarness(t, map[string]string{
		tagsKey(1): `{"add":["Romance"]}`,
		tagsKey(2): `{"add":["恋爱","后宫"]}`,
	})
	var f shelfFilter
	f.cycleTag("恋爱")
	act(func() { h.a.shelf.filter = f })()
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(sortedInts(got), []int{1, 2}) {
		t.Fatalf("unexpected result with the Romance tag included: %v", got)
	}
	f.cycleTag("后宫")
	f.cycleTag("后宫")
	act(func() { h.a.shelf.filter = f })()
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{1}) {
		t.Fatalf("unexpected result with the Harem tag excluded: %v", got)
	}
	if n := f.active(); n != 1 {
		t.Fatalf("unexpected badge count: %d", n)
	}
	if tags := h.a.shelfFilterMeta().tags; len(tags) == 0 || tags[0].Name != "奇幻" {
		t.Fatalf("unexpected tag list: %v", tags)
	}
}

func sortedInts(s []int) []int { s = slices.Clone(s); slices.Sort(s); return s }

func TestTagManagerRenameMergeDelete(t *testing.T) {
	h := tagsHarness(t, map[string]string{
		tagsKey(1): `{"add":["甲","乙"]}`,
		tagsKey(2): `{"add":["甲"],"hide":["日常"]}`,
		tagsKey(3): `{"add":["乙"]}`,
	})
	h.a.saveTags(marks.ChangedTags(h.a.tagEdits(), func(e marks.TagEdit) marks.TagEdit { return marks.RenameTag(e, "甲", "乙") }))
	h.until("merge", func() bool { return !h.a.tagBusy && len(h.a.tagQueue) == 0 })
	if v, _ := h.fake.GlobalMeta(tagsKey(1)); v != `{"add":["乙"],"hide":[]}` {
		t.Fatalf("unexpected tags for work 1: %s", v)
	}
	if v, _ := h.fake.GlobalMeta(tagsKey(2)); v != `{"add":["乙"],"hide":["日常"]}` {
		t.Fatalf("unexpected tags for work 2: %s", v)
	}
	h.a.saveTags(marks.ChangedTags(h.a.tagEdits(), func(e marks.TagEdit) marks.TagEdit { return marks.RemoveTag(e, "乙") }))
	h.until("delete", func() bool { return !h.a.tagBusy && len(h.a.tagQueue) == 0 })
	for id, want := range map[int]string{1: "", 2: `{"add":[],"hide":["日常"]}`, 3: ""} {
		if v, _ := h.fake.GlobalMeta(tagsKey(id)); v != want {
			t.Fatalf("unexpected tags for work %d after deletion: %q", id, v)
		}
	}
	h.openSettings(zh.SettingsTabLibrary())
	h.until("Tags section", func() bool {
		return h.tt.HasText(zh.LibraryTagsEmpty())
	})
}

// After a partial write failure, refetch only keys from the failed batch. The three edits mask one another in the final UI,
// so inspect which keys the refetch actually carries. If deleting B fails but writing A succeeds, refetching A would overwrite
// the locally confirmed value with the server's old value.
func TestTagSavePartialFailureRereadsOnlyFailedKeys(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["甲"]}`})
	h.fake.SetFailOperation("DeleteGlobalMetas", true)
	h.a.saveTags(map[int]string{
		1: `{"add":["甲","乙"]}`, // Write succeeds.
		2: ``,                  // Delete fails.
	})
	h.until("reload after failure", func() bool {
		return !h.a.tagBusy && len(h.a.tagQueue) == 0 && h.fake.Requests("GlobalMetasByKeys") > 0
	})
	if got := h.fake.LastMetaKeys(); !slices.Equal(got, []string{tagsKey(2)}) {
		t.Fatalf("only failed keys %v should be reread; got %v", []string{tagsKey(2)}, got)
	}
}

func TestTagSaveFailureRollsBack(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["甲"]}`})
	h.fake.SetFailWrites(true)
	h.a.editTags(1, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "乙") })
	if !slices.Equal(h.a.tagEdit(1).Add, []string{"甲", "乙"}) {
		t.Fatal("local state did not update first")
	}
	h.until("failure", func() bool { return h.failures() == 1 && !h.a.tagBusy })
	h.fake.SetFailWrites(false)
	h.until("correction applied", func() bool { return slices.Equal(h.a.tagEdit(1).Add, []string{"甲"}) })
}

func TestTagSaveUnconfirmedNotice(t *testing.T) {
	for _, tc := range []struct {
		lang, prefix, want string
	}{
		{"en", "Could not save tags:", "Could not save tags: The server did not confirm the change."},
		{"zh-Hans", "保存标签失败：", "保存标签失败：服务端没有确认这次更改"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			key := tagsKey(2)
			const saved = `{"add":["Existing"]}`
			h := tagsHarness(t, map[string]string{key: saved})
			var writes atomic.Int32
			extensionProxy(h, func(op string, vars map[string]any, w http.ResponseWriter) bool {
				if op != "SetGlobalMeta" || vars["key"] != key {
					return false
				}
				writes.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"data":{"setGlobalMeta":null}}`)
				return true
			})
			h.a.shell.locale = func() string { return tc.lang }
			h.tt.SetLocale(tc.lang)
			m := locales.In(tc.lang)
			h.click("虚构作品 2")
			h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
			h.settle()
			h.click(m.DetailMoreActions())
			h.click(m.DetailEditTags())
			h.until("tag editor", func() bool { return h.tt.HasText(m.LibraryMyTags()) })
			reads := h.fake.Requests("GlobalMetasByKeys")
			h.typeInto(m.LibraryAddTag(), "Unconfirmed")
			h.click(m.LibraryAdd())
			h.until("unconfirmed tag save notice", func() bool { return h.shownText(tc.prefix) != "" })
			if got := h.shownText(tc.prefix); got != tc.want {
				t.Errorf("Tag save notice = %q; want %q", got, tc.want)
			}
			h.until("tag state reconciled by rereading", func() bool {
				return !h.a.tagBusy && h.fake.Requests("GlobalMetasByKeys") > reads &&
					slices.Equal(h.a.tagEdit(2).Add, []string{"Existing"})
			})
			if got := h.fake.LastMetaKeys(); !slices.Equal(got, []string{key}) {
				t.Errorf("Reread tag keys = %v; want only %q", got, key)
			}
			if got := writes.Load(); got != 1 {
				t.Errorf("Tag save requests = %d; want 1", got)
			}
		})
	}
}

func TestTagEditSurvivesRefreshDuringWrite(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["甲"]}`})
	h.fake.MetaDelay = 60 * time.Millisecond
	h.a.editTags(1, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "乙") })
	h.a.loadMarks(marks.Tags)
	h.until("reload finished", func() bool { return !h.a.marks.loads[marks.Tags].busy })
	if !slices.Equal(h.a.tagEdit(1).Add, []string{"甲", "乙"}) {
		t.Fatalf("reload overwrote the in-flight edit: %v", h.a.tagEdit(1).Add)
	}
	h.until("write completion", func() bool { return !h.a.tagBusy })
	h.fake.MetaDelay = 0
	h.a.loadMarks(marks.Tags)
	h.until("reload again", func() bool { return !h.a.marks.loads[marks.Tags].busy })
	if v, _ := h.fake.GlobalMeta(tagsKey(1)); v != `{"add":["甲","乙"],"hide":[]}` || !slices.Equal(h.a.tagEdit(1).Add, []string{"甲", "乙"}) {
		t.Fatalf("unexpected state after saving: server %s, local %v", v, h.a.tagEdit(1).Add)
	}
}

func TestTagSheetRetriesFailedLoad(t *testing.T) {
	h := tagsHarness(t, nil)
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	l := h.a.marks.loads[marks.Tags]
	l.ok, l.err = false, func(locales.Messages) string { return "断网（测试）" }
	h.click(zh.DetailMoreActions())
	h.click(zh.DetailEditTags())
	h.until("reload succeeded", func() bool { return h.a.marksReady(marks.Tags) && h.tt.HasText(zh.LibraryMyTags()) })
}

func TestTagsIndexLaterStrays(t *testing.T) {
	h := tagsHarness(t, map[string]string{laterKey(9): "1800000001", tagsKey(9): `{"add":["热血"]}`})
	act(func() { h.a.loadMarks(marks.Later) })()
	h.until("Read Later", func() bool { return h.hasNamed(zh.LibraryLaterTab(1)) })
	h.click(zh.LibraryLaterTab(1))
	h.until("items listed", func() bool { return len(h.a.visible) == 1 })
	act(func() { h.a.shelf.query = "热血" })()
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{9}) {
		t.Fatalf("search did not find titles outside the library: %v", got)
	}
	act(func() { h.a.shelf.query = "" })()
	var f shelfFilter
	f.cycleTag("热血")
	f.cycleTag("热血")
	act(func() { h.a.shelf.filter = f })()
	h.tt.Frame()
	if got := visibleIDs(h); len(got) != 0 {
		t.Fatalf("excluding the Hot-Blooded tag still left %v", got)
	}
}

// If a single save has a successful write and a failed delete, keep the successful change and refetch the server value only for the failed deletion.
func TestTagSaveMixedOutcomeKeepsWrittenHalf(t *testing.T) {
	h := isolatedLibraryHarness(t)
	d := h.a.openDetail(h.a.mangas[0])
	h.until("details loaded", func() bool { return !d.loading })
	if !h.a.marksReady(marks.Tags) {
		t.Skip("tag marks did not load")
	}

	const user = 1
	// openDetail opens the first library work; use d.m.id for its ID. Choose a library work with a different ID for the other one.
	first := d.m.id
	second := first
	for _, m := range h.a.mangas {
		if m.id != first {
			second = m.id
			break
		}
	}
	if second == first {
		t.Skip("the library contains only one work; the test needs two")
	}

	firstKey := apitest.AccountKey(user, marks.Key(marks.Tags, first))
	secondKey := apitest.AccountKey(user, marks.Key(marks.Tags, second))
	// Both works originally have tags on the server.
	h.fake.SetGlobalMeta(firstKey, marks.SerializeTags(marks.TagEdit{Add: []string{"原甲"}}))
	h.fake.SetGlobalMeta(secondKey, marks.SerializeTags(marks.TagEdit{Add: []string{"原乙"}}))
	h.a.loadMarks(marks.Tags)
	h.until("tags reloaded", func() bool { return !h.a.marks.loads[marks.Tags].busy })

	// Fail only deletion; writes still succeed.
	h.fake.SetFailOperation("DeleteGlobalMetas", true)

	// In one call, set work 1's tag to 「新甲」 and delete work 2's tag (represented by an empty string).
	h.a.saveTags(map[int]string{
		first:  marks.SerializeTags(marks.TagEdit{Add: []string{"新甲"}}),
		second: "",
	})
	h.until("write completed", func() bool { return !h.a.tagBusy && len(h.a.tagQueue) == 0 })
	h.fake.SetFailOperation("DeleteGlobalMetas", false)

	// The failed batch must not revert the half that saved successfully.
	if got := h.a.tagEdit(first).Add; !slices.Contains(got, "新甲") {
		t.Fatalf("failure of the other batch rolled back successful writes: %v", got)
	}
	// Refetch the failed deletion to restore the server's 「原乙」 value.
	h.until("failed keys corrected by rereading", func() bool {
		return slices.Contains(h.a.tagEdit(second).Add, "原乙")
	})
}

// While a full reload is still in flight, save successfully, then fail another save. Refetch only failed keys without clearing the write marker,
// or the older full reload could arrive late and replace the newly saved tags with pre-save values.
func TestTagSaveFailureKeepsOrderAgainstEarlierRefresh(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["甲"]}`})
	before := h.fake.Requests("GlobalMetas")
	h.a.loadMarks(marks.Tags)
	// Hold the full reload result before letting the UI apply it.
	var stale []func()
	deadline := time.Now().Add(5 * time.Second)
	for len(stale) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the full reload")
		}
		h.mu.Lock()
		if h.fake.Requests("GlobalMetas") > before && len(h.pending) > 0 {
			stale, h.pending = h.pending, nil
		}
		h.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	h.a.saveTags(map[int]string{1: `{"add":["甲","乙"]}`})
	h.until("save succeeded", func() bool { return !h.a.tagBusy && len(h.a.tagQueue) == 0 })
	h.fake.SetFailWrites(true)
	h.a.saveTags(map[int]string{1: `{"add":["甲","乙","丙"]}`})
	h.until("reload after save failure", func() bool {
		return !h.a.tagBusy && len(h.a.tagQueue) == 0 && h.fake.Requests("GlobalMetasByKeys") > 0 &&
			!slices.Contains(h.a.tagEdit(1).Add, "丙")
	})
	for _, fn := range stale {
		fn()
	}
	h.settle()
	if got := h.a.tagEdit(1).Add; !slices.Equal(got, []string{"甲", "乙"}) {
		t.Fatalf("an earlier full reload arrived late and restored stale tag values: %v", got)
	}
}

// If exit is requested while the first tag write is in flight, wait for the queued write too rather than losing it on process exit.
func TestQuitWaitsForQueuedTagWrite(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.SetGlobalMeta(tagsKey(1), `{"add":["甲"]}`)
	h.connect()
	h.until("library and tags", func() bool { return len(h.a.mangas) == 3 && h.a.marksReady(marks.Tags) })
	g.arm("SetGlobalMeta")
	h.a.editTags(1, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "乙") })
	g.wait(t, "SetGlobalMeta")
	h.a.editTags(1, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "丙") })
	quits := 0
	h.a.shell.quit = func() { quits++ }
	if h.a.readyToQuit() {
		t.Fatal("app quit before tag writes finished")
	}
	g.release("SetGlobalMeta")
	h.until("quit after the write", func() bool { return quits == 1 })
	if v, _ := h.fake.GlobalMeta(tagsKey(1)); v != `{"add":["甲","乙","丙"],"hide":[]}` {
		t.Fatalf("unexpected server state before quit: %s", v)
	}
}

// Typing continuously in the tags panel while external touch calls occur must not rebuild the field or steal focus.
func TestTagSheetTypingKeepsFocus(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["热血"]}`})
	h.click("虚构作品 2")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.DetailEditTags())
	h.until("panel", func() bool { return h.tt.HasText(zh.LibraryMyTags()) })
	if err := h.tt.Click(zh.LibraryAddTag()); err != nil {
		t.Fatalf("could not focus the Add Tag field: %v", err)
	}
	typeKeys(h.tt, "热")
	touch()
	h.tt.Frame()
	typeKeys(h.tt, "血")
	h.tt.Frame()
	if got := h.a.detail.tags.input; got != "热血" {
		t.Fatalf("external refresh interrupted tag entry: got %q, want %q", got, "热血")
	}
}

func hasProgressNode(tt *ui.Tester) bool {
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleProgress {
			return true
		}
	}
	return false
}

// Tag settings must show settingsNote when noUser, settingsLoading while loading, settingsProblem with Retry on failure,
// and pressing Esc during inline rename must cancel only the inline edit without closing Settings.
func TestTagRowsStatesAndInlineEsc(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(tagsKey(1), `{"add":["热血"]}`)
	h.fake.FailDownload("GlobalMetas", 1000)
	h.connect()
	h.until("tags load failed", func() bool {
		l := h.a.marks.loads[marks.Tags]
		return len(h.a.mangas) == 3 && l != nil && l.err != nil && !l.busy
	})
	openSettingsTab(h, "library")
	h.until("tags section", func() bool { return h.tt.HasText(zh.LibraryTags()) })

	// 1. No-user state shows settingsNote.
	act(func() { h.a.marks.noUser = true })()
	h.tt.Frame()
	if !h.tt.HasText(zh.LibraryTagsNoUser()) {
		t.Fatalf("expected no-user note %q, got %v", zh.LibraryTagsNoUser(), h.tt.Texts())
	}

	// 2. Loading state shows settingsLoading (progress spinner), not the old muted text note.
	act(func() {
		h.a.marks.noUser = false
		h.a.marks.loads[marks.Tags].busy = true
	})()
	h.tt.Frame()
	if h.tt.HasText(zh.LibraryLoadingTags()) {
		t.Fatalf("tagRows still shows muted loading text %q instead of settingsLoading", zh.LibraryLoadingTags())
	}
	if !hasProgressNode(h.tt) {
		t.Fatal("expected settingsLoading progress indicator while loading tags")
	}

	// 3. Failure state shows settingsProblem with Retry button; clicking Retry triggers loadMarks(marks.Tags).
	act(func() { h.a.marks.loads[marks.Tags].busy = false })()
	h.tt.Frame()
	if !h.hasTextLike(zh.SettingsTagsLoadFailed(""), "") {
		t.Fatalf("expected tag load failure problem, got %v", h.tt.Texts())
	}
	h.fake.FailDownload("GlobalMetas", 0)
	// Click the Retry button inside the tags section (last Retry button on the Library tab).
	var retryBtn *ui.AccessInfo
	for _, n := range h.tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == zh.CommonRetry() {
			n := n
			retryBtn = &n
		}
	}
	if retryBtn == nil {
		t.Fatalf("expected Retry button for tags load failure, got %v", h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: retryBtn.Bounds.X + retryBtn.Bounds.W/2, Y: retryBtn.Bounds.Y + retryBtn.Bounds.H/2})
	h.until("tags loaded after retry", func() bool {
		return h.a.marksReady(marks.Tags) && h.tt.HasText("热血")
	})

	// 4. Inline rename: pressing Esc clears tagManage.editing without leaving Settings.
	// A row's actions take clicks only while it is hovered or focused. Hover it: the Retry click above does not reliably leave it so.
	hoverRow(h, "热血")
	h.click(zh.LibraryRenameTag("热血"))
	h.until("rename input shown", func() bool { return h.a.tagManage.editing == "热血" })
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.tagManage.editing != "" {
		t.Fatalf("expected Esc to clear inline rename editing state, got %q", h.a.tagManage.editing)
	}
	if h.a.section != sectionSettings {
		t.Fatalf("expected Esc during inline rename to keep Settings open, got section %v", h.a.section)
	}
}

func TestTagSheetLoadFailureRetryAndNoUser(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(tagsKey(1), `{"add":["热血"]}`)
	h.fake.FailDownload("GlobalMetas", 1000)
	h.connect()
	h.until("tags load failed", func() bool {
		l := h.a.marks.loads[marks.Tags]
		return len(h.a.mangas) == 3 && l != nil && l.err != nil && !l.busy
	})

	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.DetailEditTags())
	h.until("tag sheet failed state", func() bool {
		l := h.a.marks.loads[marks.Tags]
		return h.a.detail != nil && h.a.detail.tags.open && l != nil && l.err != nil && !l.busy
	})
	h.settle()

	// 1. Load failure must display concrete error detail and an in-place Retry button.
	if !h.hasTextLike(zh.SettingsTagsLoadFailed(""), "") {
		t.Fatalf("expected detailed tag load failure in tagSheet, got %v", h.tt.Texts())
	}
	retryBtn, ok := h.tt.AccessByRole(ui.RoleButton, zh.CommonRetry())
	if !ok {
		t.Fatalf("expected Retry button in tagSheet on load failure, got %v", h.tt.Texts())
	}

	// 2. Clicking Retry while still failing refreshes cleanly with updated error detail.
	act(func() {
		h.a.marks.loads[marks.Tags].err = func(locales.Messages) string { return "旧错误（测试）" }
	})()
	h.tt.Frame()
	if !h.tt.HasText(zh.SettingsTagsLoadFailed("旧错误（测试）")) {
		t.Fatalf("expected updated error text in tagSheet, got %v", h.tt.Texts())
	}
	beforeReqs := h.fake.Requests("GlobalMetas")
	retryBtn, ok = h.tt.AccessByRole(ui.RoleButton, zh.CommonRetry())
	if !ok {
		t.Fatalf("expected Retry button after error update, got %v", h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: retryBtn.Bounds.X + retryBtn.Bounds.W/2, Y: retryBtn.Bounds.Y + retryBtn.Bounds.H/2})
	h.until("second load failure after retry", func() bool {
		l := h.a.marks.loads[marks.Tags]
		return h.fake.Requests("GlobalMetas") > beforeReqs && l != nil && l.err != nil && !l.busy
	})
	h.tt.Frame()
	if h.tt.HasText(zh.SettingsTagsLoadFailed("旧错误（测试）")) || !h.hasTextLike(zh.SettingsTagsLoadFailed(""), "") {
		t.Fatalf("expected refreshed error detail after failed retry, got %v", h.tt.Texts())
	}

	// 3. No-user state must show LibraryTagsNoUser instead of a load failure or Retry button.
	act(func() { h.a.marks.noUser = true })()
	h.tt.Frame()
	if !h.tt.HasText(zh.LibraryTagsNoUser()) {
		t.Fatalf("expected no-user message %q in tagSheet, got %v", zh.LibraryTagsNoUser(), h.tt.Texts())
	}
	if h.hasTextLike(zh.SettingsTagsLoadFailed(""), "") {
		t.Fatalf("unexpected load failure text when noUser=true, got %v", h.tt.Texts())
	}
	if _, hasRetry := h.tt.AccessByRole(ui.RoleButton, zh.CommonRetry()); hasRetry {
		t.Fatalf("unexpected Retry button when noUser=true")
	}

	// 4. Clearing noUser and allowing GlobalMetas to succeed recovers via Retry.
	act(func() { h.a.marks.noUser = false })()
	h.tt.Frame()
	h.fake.FailDownload("GlobalMetas", 0)
	retryBtn, ok = h.tt.AccessByRole(ui.RoleButton, zh.CommonRetry())
	if !ok {
		t.Fatalf("expected Retry button after clearing noUser, got %v", h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: retryBtn.Bounds.X + retryBtn.Bounds.W/2, Y: retryBtn.Bounds.Y + retryBtn.Bounds.H/2})
	h.until("tags loaded after retry in tagSheet", func() bool {
		return h.a.marksReady(marks.Tags) && h.tt.HasText(zh.LibraryMyTags()) && h.tt.HasText("热血")
	})
}

func TestFailedTagReadCannotUndoNewerRefresh(t *testing.T) {
	for _, original := range []string{"", "old"} {
		t.Run("previous="+original, func(t *testing.T) {
			key := tagsKey(1)
			seed := map[string]string{}
			if original != "" {
				seed[key] = `{"add":["old"]}`
			}
			h := tagsHarness(t, seed)
			h.until("initial reads", func() bool { return h.a.inflight.Load() == 0 })
			ready, release := gateDownloadResponse(t, h, "GlobalMetasByKeys")
			h.fake.SetFailOperation("SetGlobalMeta", true)
			h.a.saveTags(map[int]string{1: `{"add":["failed"]}`})
			h.until("failed edit", func() bool { return !h.a.tagBusy })
			waitGatedResponse(t, ready)
			h.fake.SetFailOperation("SetGlobalMeta", false)
			h.fake.SetGlobalMeta(key, `{"add":["remote"]}`)
			h.a.loadMarks(marks.Tags)
			h.until("newer full refresh", func() bool {
				return !h.a.marks.loads[marks.Tags].busy && slices.Equal(h.a.tagEdit(1).Add, []string{"remote"})
			})
			close(release)
			h.until("late reconciliation applied", func() bool { return h.a.inflight.Load() == 0 })
			h.a.editTags(1, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "local") })
			h.until("next edit saved", func() bool { return !h.a.tagBusy })
			if got, _ := h.fake.GlobalMeta(key); got != `{"add":["remote","local"],"hide":[]}` {
				t.Fatalf("next edit overwrote another device's tags: %s", got)
			}
		})
	}
}

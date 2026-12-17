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
	if tags := h.a.shelfTags(); len(tags) == 0 || tags[0].Name != "奇幻" {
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

// 写入部分失败时只重读失败那一批的键。三处改动互为兜底，界面上的最终值看不出差别，
// 只能看重读请求实际带了哪些键：删除 B 失败、写 A 成功时，A 的键一旦被重读就会把
// 本机确认的新值盖回服务端的旧值。
func TestTagSavePartialFailureRereadsOnlyFailedKeys(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["甲"]}`})
	h.fake.SetFailOperation("DeleteGlobalMetas", true)
	h.a.saveTags(map[int]string{
		1: `{"add":["甲","乙"]}`, // 写：成功
		2: ``,                  // 删：失败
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
	h.click(zh.DetailEditTags())
	h.until("reload succeeded", func() bool { return h.a.marksReady(marks.Tags) && h.tt.HasText(zh.LibraryMyTags()) })
}

func TestTagsIndexLaterStrays(t *testing.T) {
	h := tagsHarness(t, map[string]string{laterKey(9): "1800000001", tagsKey(9): `{"add":["热血"]}`})
	act(func() { h.a.loadMarks(marks.Later) })()
	h.until("Read Later", func() bool { return h.tt.HasText(zh.LibraryLaterTab(1)) })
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

// 同一次保存里写成功、删失败：写成功的那部不被连带退回，删失败的那部重读回服务端的值。
func TestTagSaveMixedOutcomeKeepsWrittenHalf(t *testing.T) {
	h := isolatedLibraryHarness(t)
	d := h.a.openDetail(h.a.mangas[0])
	h.until("details loaded", func() bool { return !d.loading })
	if !h.a.marksReady(marks.Tags) {
		t.Skip("tag marks did not load")
	}

	const user = 1
	// openDetail 打开的是书库第一部，其 id 要用 d.m.id；另一部取书库里 id 不同的那部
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
	// 两部作品在服务端原本各有标签
	h.fake.SetGlobalMeta(firstKey, marks.SerializeTags(marks.TagEdit{Add: []string{"原甲"}}))
	h.fake.SetGlobalMeta(secondKey, marks.SerializeTags(marks.TagEdit{Add: []string{"原乙"}}))
	h.a.loadMarks(marks.Tags)
	h.until("tags reloaded", func() bool { return !h.a.marks.loads[marks.Tags].busy })

	// 只让删除失败，写入照常成功
	h.fake.SetFailOperation("DeleteGlobalMetas", true)

	// 一次调用：把作品 1 的标签改成「新甲」，把作品 2 的标签删掉（空串表示删）
	h.a.saveTags(map[int]string{
		first:  marks.SerializeTags(marks.TagEdit{Add: []string{"新甲"}}),
		second: "",
	})
	h.until("write completed", func() bool { return !h.a.tagBusy && len(h.a.tagQueue) == 0 })
	h.fake.SetFailOperation("DeleteGlobalMetas", false)

	// 写入成功的那半：界面不该被另一批的失败连带退回旧值
	if got := h.a.tagEdit(first).Add; !slices.Contains(got, "新甲") {
		t.Fatalf("failure of the other batch rolled back successful writes: %v", got)
	}
	// 删除失败的那半：应被重读纠正回服务端的「原乙」
	h.until("failed keys corrected by rereading", func() bool {
		return slices.Contains(h.a.tagEdit(second).Add, "原乙")
	})
}

// 整段重读还在路上时先存成功、再存失败：失败只重读失败的键，不能撤掉写入记号，
// 否则那次更早发出的整段重读晚到时会把标签盖回存之前的旧值。
func TestTagSaveFailureKeepsOrderAgainstEarlierRefresh(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["甲"]}`})
	before := h.fake.Requests("GlobalMetas")
	h.a.loadMarks(marks.Tags)
	// 截下整段重读的结果，先不让它落地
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

// 第一笔标签写入还在路上时退出：排在后面的那笔也要等写完再走，不能随进程丢掉。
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

// 标签面板里连续输入并夹杂外部 touch 时，输入框不重建也不丢焦点。
func TestTagSheetTypingKeepsFocus(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["热血"]}`})
	h.click("虚构作品 2")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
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

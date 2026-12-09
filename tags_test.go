package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func tagsKey(id int) string { return apitest.AccountKey(apitest.UserID, marks.Key(marks.Tags, id)) }

func tagsHarness(t *testing.T, metas map[string]string) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	for k, v := range metas {
		h.fake.SetGlobalMeta(k, v)
	}
	h.connect()
	h.until("书库和标签", func() bool { return len(h.a.mangas) == 3 && h.a.marksReady(marks.Tags) })
	return h
}

func TestTagsFromWebShowInDetailAndSearch(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["热血"],"hide":["日常"]}`})
	if got := h.a.shownTags(1, h.a.mangaByID(1).genre); !slices.Equal(got, []string{"奇幻", "热血"}) {
		t.Fatalf("合并后的标签 %v", got)
	}
	act(func() { h.a.shelf.query = "热血" })()
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{1}) {
		t.Fatalf("按自建标签搜 %v", got)
	}
	act(func() { h.a.shelf.query = "日常" })()
	h.tt.Frame()
	if got := visibleIDs(h); slices.Contains(got, 1) || len(got) != 2 {
		t.Fatalf("隐藏的来源标签还能搜到 %v", got)
	}
	act(func() { h.a.shelf.query = "" })()
	h.tt.Frame()
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	if !h.tt.HasText("热血") || h.tt.HasText("日常") {
		t.Fatalf("详情页标签行 %q", h.tt.Texts())
	}
}

func TestTagSheetEditsAndSaves(t *testing.T) {
	heavyTest(t)
	h := tagsHarness(t, nil)
	h.click("虚构作品 2")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailEditTags())
	h.until("面板", func() bool { return h.tt.HasText(zh.LibraryMyTags()) })
	act(func() { h.a.detail.tags.input = "  治愈  系 " })()
	h.tt.Frame()
	h.click(zh.LibraryAdd())
	h.until("加上", func() bool { v, _ := h.fake.GlobalMeta(tagsKey(2)); return v == `{"add":["治愈 系"],"hide":[]}` })
	h.click(zh.LibraryHideSourceTag("奇幻"))
	h.until("隐藏", func() bool {
		v, _ := h.fake.GlobalMeta(tagsKey(2))
		return v == `{"add":["治愈 系"],"hide":["奇幻"]}`
	})
	h.click(zh.LibraryRemoveTag("治愈 系"))
	h.click(zh.LibraryRestoreSourceTag("奇幻"))
	h.until("删键", func() bool {
		_, ok := h.fake.GlobalMeta(tagsKey(2))
		return !ok && !h.a.tagBusy && len(h.a.tagQueue) == 0
	})
	if len(h.a.tagEdit(2).Add) != 0 {
		t.Fatalf("本机还留着 %+v", h.a.tagEdit(2))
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
		t.Fatalf("包含恋爱 %v", got)
	}
	f.cycleTag("后宫")
	f.cycleTag("后宫")
	act(func() { h.a.shelf.filter = f })()
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{1}) {
		t.Fatalf("排除后宫 %v", got)
	}
	if n := f.active(); n != 1 {
		t.Fatalf("角标 %d", n)
	}
	if tags := h.a.shelfTags(); len(tags) == 0 || tags[0].Name != "奇幻" {
		t.Fatalf("标签列表 %v", tags)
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
	h.until("合并", func() bool { return !h.a.tagBusy && len(h.a.tagQueue) == 0 })
	if v, _ := h.fake.GlobalMeta(tagsKey(1)); v != `{"add":["乙"],"hide":[]}` {
		t.Fatalf("作品 1 %s", v)
	}
	if v, _ := h.fake.GlobalMeta(tagsKey(2)); v != `{"add":["乙"],"hide":["日常"]}` {
		t.Fatalf("作品 2 %s", v)
	}
	h.a.saveTags(marks.ChangedTags(h.a.tagEdits(), func(e marks.TagEdit) marks.TagEdit { return marks.RemoveTag(e, "乙") }))
	h.until("删除", func() bool { return !h.a.tagBusy && len(h.a.tagQueue) == 0 })
	for id, want := range map[int]string{1: "", 2: `{"add":[],"hide":["日常"]}`, 3: ""} {
		if v, _ := h.fake.GlobalMeta(tagsKey(id)); v != want {
			t.Fatalf("作品 %d 删除后 %q", id, v)
		}
	}
	h.openSettings(zh.SettingsTabLibrary())
	h.until("标签一节", func() bool {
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
	h.until("失败后重读", func() bool {
		return !h.a.tagBusy && len(h.a.tagQueue) == 0 && h.fake.Requests("GlobalMetasByKeys") > 0
	})
	if got := h.fake.LastMetaKeys(); !slices.Equal(got, []string{tagsKey(2)}) {
		t.Fatalf("重读的键应只有失败的那一批 %v，实际 %v", []string{tagsKey(2)}, got)
	}
}

func TestTagSaveFailureRollsBack(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["甲"]}`})
	h.fake.SetFailWrites(true)
	h.a.editTags(1, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "乙") })
	if !slices.Equal(h.a.tagEdit(1).Add, []string{"甲", "乙"}) {
		t.Fatal("没先改本机")
	}
	h.until("失败", func() bool { return h.failures() == 1 && !h.a.tagBusy })
	h.fake.SetFailWrites(false)
	h.until("纠正", func() bool { return slices.Equal(h.a.tagEdit(1).Add, []string{"甲"}) })
}

func TestTagEditSurvivesRefreshDuringWrite(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["甲"]}`})
	h.fake.MetaDelay = 60 * time.Millisecond
	h.a.editTags(1, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "乙") })
	h.a.loadMarks(marks.Tags)
	h.until("重读回来", func() bool { return !h.a.marks.loads[marks.Tags].busy })
	if !slices.Equal(h.a.tagEdit(1).Add, []string{"甲", "乙"}) {
		t.Fatalf("重读盖掉了正在写的 %v", h.a.tagEdit(1).Add)
	}
	h.until("写完", func() bool { return !h.a.tagBusy })
	h.fake.MetaDelay = 0
	h.a.loadMarks(marks.Tags)
	h.until("再读", func() bool { return !h.a.marks.loads[marks.Tags].busy })
	if v, _ := h.fake.GlobalMeta(tagsKey(1)); v != `{"add":["甲","乙"],"hide":[]}` || !slices.Equal(h.a.tagEdit(1).Add, []string{"甲", "乙"}) {
		t.Fatalf("写完后 服务端 %s 本机 %v", v, h.a.tagEdit(1).Add)
	}
}

func TestTagSheetRetriesFailedLoad(t *testing.T) {
	h := tagsHarness(t, nil)
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	l := h.a.marks.loads[marks.Tags]
	l.ok, l.err = false, func(locales.Messages) string { return "断网（测试）" }
	h.click(zh.DetailEditTags())
	h.until("重读成功", func() bool { return h.a.marksReady(marks.Tags) && h.tt.HasText(zh.LibraryMyTags()) })
}

func TestTagsIndexLaterStrays(t *testing.T) {
	h := tagsHarness(t, map[string]string{laterKey(9): "1800000001", tagsKey(9): `{"add":["热血"]}`})
	act(func() { h.a.loadMarks(marks.Later) })()
	h.until("稍后再看", func() bool { return h.tt.HasText(zh.LibraryLaterTab(1)) })
	h.click(zh.LibraryLaterTab(1))
	h.until("列出", func() bool { return len(h.a.visible) == 1 })
	act(func() { h.a.shelf.query = "热血" })()
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{9}) {
		t.Fatalf("搜不到不在书库的 %v", got)
	}
	act(func() { h.a.shelf.query = "" })()
	var f shelfFilter
	f.cycleTag("热血")
	f.cycleTag("热血")
	act(func() { h.a.shelf.filter = f })()
	h.tt.Frame()
	if got := visibleIDs(h); len(got) != 0 {
		t.Fatalf("排除热血还留着 %v", got)
	}
}

// 同一次保存里写成功、删失败：写成功的那部不被连带退回，删失败的那部重读回服务端的值。
func TestTagSaveMixedOutcomeKeepsWrittenHalf(t *testing.T) {
	h := isolatedLibraryHarness(t)
	d := h.a.openDetail(h.a.mangas[0])
	h.until("详情载入", func() bool { return !d.loading })
	if !h.a.marksReady(marks.Tags) {
		t.Skip("标签标记没载入")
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
		t.Skip("书库里只有一部作品，构造不出两部")
	}

	firstKey := apitest.AccountKey(user, marks.Key(marks.Tags, first))
	secondKey := apitest.AccountKey(user, marks.Key(marks.Tags, second))
	// 两部作品在服务端原本各有标签
	h.fake.SetGlobalMeta(firstKey, marks.SerializeTags(marks.TagEdit{Add: []string{"原甲"}}))
	h.fake.SetGlobalMeta(secondKey, marks.SerializeTags(marks.TagEdit{Add: []string{"原乙"}}))
	h.a.loadMarks(marks.Tags)
	h.until("标签重读", func() bool { return !h.a.marks.loads[marks.Tags].busy })

	// 只让删除失败，写入照常成功
	h.fake.SetFailOperation("DeleteGlobalMetas", true)

	// 一次调用：把作品 1 的标签改成「新甲」，把作品 2 的标签删掉（空串表示删）
	h.a.saveTags(map[int]string{
		first:  marks.SerializeTags(marks.TagEdit{Add: []string{"新甲"}}),
		second: "",
	})
	h.until("写入结束", func() bool { return !h.a.tagBusy && len(h.a.tagQueue) == 0 })
	h.fake.SetFailOperation("DeleteGlobalMetas", false)

	// 写入成功的那半：界面不该被另一批的失败连带退回旧值
	if got := h.a.tagEdit(first).Add; !slices.Contains(got, "新甲") {
		t.Fatalf("写入成功的那半被另一批失败连带撤掉了：%v", got)
	}
	// 删除失败的那半：应被重读纠正回服务端的「原乙」
	h.until("失败键重读纠正", func() bool {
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
			t.Fatal("等不到整段重读的结果")
		}
		h.mu.Lock()
		if h.fake.Requests("GlobalMetas") > before && len(h.pending) > 0 {
			stale, h.pending = h.pending, nil
		}
		h.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	h.a.saveTags(map[int]string{1: `{"add":["甲","乙"]}`})
	h.until("存成功", func() bool { return !h.a.tagBusy && len(h.a.tagQueue) == 0 })
	h.fake.SetFailWrites(true)
	h.a.saveTags(map[int]string{1: `{"add":["甲","乙","丙"]}`})
	h.until("存失败后重读", func() bool {
		return !h.a.tagBusy && len(h.a.tagQueue) == 0 && h.fake.Requests("GlobalMetasByKeys") > 0 &&
			!slices.Contains(h.a.tagEdit(1).Add, "丙")
	})
	for _, fn := range stale {
		fn()
	}
	h.settle()
	if got := h.a.tagEdit(1).Add; !slices.Equal(got, []string{"甲", "乙"}) {
		t.Fatalf("更早发出的整段重读晚到后把标签盖回了旧值：%v", got)
	}
}

// 第一笔标签写入还在路上时退出：排在后面的那笔也要等写完再走，不能随进程丢掉。
func TestQuitWaitsForQueuedTagWrite(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.SetGlobalMeta(tagsKey(1), `{"add":["甲"]}`)
	h.connect()
	h.until("书库和标签", func() bool { return len(h.a.mangas) == 3 && h.a.marksReady(marks.Tags) })
	g.arm("SetGlobalMeta")
	h.a.editTags(1, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "乙") })
	g.wait(t, "SetGlobalMeta")
	h.a.editTags(1, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "丙") })
	quits := 0
	h.a.shell.quit = func() { quits++ }
	if h.a.readyToQuit() {
		t.Fatal("标签还没写完就退出")
	}
	g.release("SetGlobalMeta")
	h.until("写完后退出", func() bool { return quits == 1 })
	if v, _ := h.fake.GlobalMeta(tagsKey(1)); v != `{"add":["甲","乙","丙"],"hide":[]}` {
		t.Fatalf("退出前服务端是 %s", v)
	}
}

// 标签面板里连续输入并夹杂外部 touch 时，输入框不重建也不丢焦点。
func TestTagSheetTypingKeepsFocus(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["热血"]}`})
	h.click("虚构作品 2")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailEditTags())
	h.until("面板", func() bool { return h.tt.HasText(zh.LibraryMyTags()) })
	if err := h.tt.Click(zh.LibraryAddTag()); err != nil {
		t.Fatalf("聚焦添加标签输入框: %v", err)
	}
	typeKeys(h.tt, "热")
	touch()
	h.tt.Frame()
	typeKeys(h.tt, "血")
	h.tt.Frame()
	if got := h.a.detail.tags.input; got != "热血" {
		t.Fatalf("外部刷新打断了标签输入：got %q, want %q", got, "热血")
	}
}

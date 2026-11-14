package main

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

func tagsKey(id int) string { return marks.Key(marks.Tags, apitest.UserID, id) }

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

// 网页版加的标签：详情页显示合并后的（隐藏的来源标签不显示），书库按它搜得到。
func TestTagsFromWebShowInDetailAndSearch(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["热血"],"hide":["日常"]}`})
	if got := h.a.shownTags(1, h.a.mangaByID(1).genre); !slices.Equal(got, []string{"奇幻", "热血"}) {
		t.Fatalf("合并后的标签 %v", got)
	}
	h.a.shelf.query = "热血"
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{1}) {
		t.Fatalf("按自建标签搜 %v", got)
	}
	h.a.shelf.query = "日常" // 1 隐藏了，2、3 还有
	h.tt.Frame()
	if got := visibleIDs(h); slices.Contains(got, 1) || len(got) != 2 {
		t.Fatalf("隐藏的来源标签还能搜到 %v", got)
	}
	h.a.shelf.query = ""
	h.tt.Frame()
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	if !h.tt.HasText("热血") || h.tt.HasText("日常") {
		t.Fatalf("详情页标签行 %q", h.tt.Texts())
	}
}

// 详情页编辑：加自己的标签、隐藏来源标签、移除，每次立即存；全删光时删键。
func TestTagSheetEditsAndSaves(t *testing.T) {
	h := tagsHarness(t, nil)
	h.click("虚构作品 2")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click("编辑标签")
	h.until("面板", func() bool { return h.tt.HasText("我的标签") })
	h.a.detail.tags.input = "  治愈  系 "
	h.tt.Frame()
	h.click("添加")
	h.until("加上", func() bool { v, _ := h.fake.GlobalMeta(tagsKey(2)); return v == `{"add":["治愈 系"],"hide":[]}` })
	h.click("隐藏来源标签「奇幻」")
	h.until("隐藏", func() bool {
		v, _ := h.fake.GlobalMeta(tagsKey(2))
		return v == `{"add":["治愈 系"],"hide":["奇幻"]}`
	})
	h.click("移除标签「治愈 系」")
	h.click("恢复来源标签「奇幻」")
	h.until("删键", func() bool {
		_, ok := h.fake.GlobalMeta(tagsKey(2))
		return !ok && !h.a.tagBusy && len(h.a.tagQueue) == 0
	})
	if len(h.a.tagEdit(2).Add) != 0 {
		t.Fatalf("本机还留着 %+v", h.a.tagEdit(2))
	}
}

// 书库筛选：包含满足任一，排除的一个都不能有；用的是归一后的名字（Romance → 恋爱）。
func TestTagFilterIncludeExclude(t *testing.T) {
	h := tagsHarness(t, map[string]string{
		tagsKey(1): `{"add":["Romance"]}`,
		tagsKey(2): `{"add":["恋爱","后宫"]}`,
	})
	var f shelfFilter
	f.cycleTag("恋爱")
	h.a.shelf.filter = f
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(sortedInts(got), []int{1, 2}) {
		t.Fatalf("包含恋爱 %v", got)
	}
	f.cycleTag("后宫")
	f.cycleTag("后宫") // 第二下是排除
	h.a.shelf.filter = f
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

// 设置里改名成已有的就合并，删除从所有作品去掉；一次写完。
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
	h.openSettings("书库")
	h.until("标签一节", func() bool {
		return h.tt.HasText("还没有自己加的标签。在作品详情页的标签行可以添加。")
	})
}

// 写失败时提示并重读，本机先改的回到服务端的值。
func TestTagSaveFailureRollsBack(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["甲"]}`})
	h.fake.SetFailWrites(true)
	h.a.editTags(1, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "乙") })
	if !slices.Equal(h.a.tagEdit(1).Add, []string{"甲", "乙"}) {
		t.Fatal("没先改本机")
	}
	h.until("失败", func() bool { return h.a.message != "" && !h.a.tagBusy })
	h.fake.SetFailWrites(false)
	h.until("纠正", func() bool { return slices.Equal(h.a.tagEdit(1).Add, []string{"甲"}) })
}

// 写的途中重读（比如改完标签马上进设置）：服务端还是旧值，本机先改的不能被盖回去，写完也还在（Codex 审核指出）。
func TestTagEditSurvivesRefreshDuringWrite(t *testing.T) {
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["甲"]}`})
	h.fake.MetaDelay = 300 * time.Millisecond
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

// 标签没读到时打开「编辑标签」会再读一次（Codex 审核指出）。
func TestTagSheetRetriesFailedLoad(t *testing.T) {
	h := tagsHarness(t, nil)
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	l := h.a.marks.loads[marks.Tags]
	l.ok, l.err = false, "断网（测试）"
	h.click("编辑标签")
	h.until("重读成功", func() bool { return h.a.marksReady(marks.Tags) && h.tt.HasText("我的标签") })
}

// 稍后再看里不在书库的作品也能按标签搜、筛（Codex 审核指出）。
func TestTagsIndexLaterStrays(t *testing.T) {
	h := tagsHarness(t, map[string]string{laterKey(9): "1800000001", tagsKey(9): `{"add":["热血"]}`})
	h.a.loadMarks(marks.Later)
	h.until("稍后再看", func() bool { return h.tt.HasText("稍后再看 1") })
	h.click("稍后再看 1")
	h.until("列出", func() bool { return len(h.a.visible) == 1 })
	h.a.shelf.query = "热血"
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{9}) {
		t.Fatalf("搜不到不在书库的 %v", got)
	}
	h.a.shelf.query = ""
	var f shelfFilter
	f.cycleTag("热血")
	f.cycleTag("热血")
	h.a.shelf.filter = f
	h.tt.Frame()
	if got := visibleIDs(h); len(got) != 0 {
		t.Fatalf("排除热血还留着 %v", got)
	}
}

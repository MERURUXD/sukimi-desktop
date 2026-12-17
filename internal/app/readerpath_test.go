package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// 单来源时阅读路径就是按来源顺序相邻的一话，同原来按章节下标 ±1：末页预取接上后一话、
// 首页往回接上前一话、第一话与最后一话两头停住、从换话菜单跳过去后接着往后读。
// 读的途中详情换上了新的章节列表、下标挪了，也照章节 ID 认这一话和它的前后。
func TestReaderPathFollowsSourceOrder(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	r := h.a.reader
	ch := func(k int) int { return apitest.ChapterID(2, k) }
	path := func() []int {
		var ids []int
		for _, s := range r.path {
			ids = append(ids, s.id)
		}
		return ids
	}
	idle := func() bool { return len(r.fetching) == 0 }
	turn := func(key ui.Key, n int) {
		for range n {
			h.tt.Key(0, key)
		}
	}

	h.until("chapter 2 open with chapter 3 prefetched", func() bool {
		return h.at("第 2 话", "1 / 3") && idle() && slices.Equal(path(), []int{ch(2), ch(3)}) && len(r.pages) == 6
	})
	turn(ui.KeyPageUp, 1)
	h.until("back from the first page onto the last page of chapter 1", func() bool {
		return h.at("第 1 话", "3 / 3") && slices.Equal(path(), []int{ch(1), ch(2), ch(3)}) && len(r.pages) == 9
	})
	turn(ui.KeyPageUp, 2)
	h.until("chapter 1, page 1", func() bool { return h.at("第 1 话", "1 / 3") })
	turn(ui.KeyPageUp, 1)
	h.click(zh.ReaderPreviousChapter())
	h.tt.Frame()
	if !h.at("第 1 话", "1 / 3") || !idle() || len(r.pages) != 9 {
		t.Fatalf("Going back from the first chapter still changed chapters: path %v", path())
	}

	// 新取的章节列表在最前面多了一话，各话下标都后移一位
	r.d.chapters = slices.Insert(slices.Clone(r.d.chapters), 0, chapter{id: ch(99), name: "番外"})
	turn(ui.KeyPageDown, 1)
	h.until("still on chapter 1", func() bool { return h.at("第 1 话", "2 / 3") })
	turn(ui.KeyPageDown, 2)
	h.until("forward into the linked chapter 2", func() bool { return h.at("第 2 话", "1 / 3") })

	h.tt.Advance(time.Second)
	h.click(zh.ReaderChapters())
	h.tt.Advance(time.Second)
	h.click("第 1 话 · " + zh.ReaderStatusRead())
	h.until("jump back to chapter 1 with the path restarted and chapter 2 prefetched", func() bool {
		return h.at("第 1 话", "1 / 3") && idle() && slices.Equal(path(), []int{ch(1), ch(2)})
	})
	turn(ui.KeyPageDown, 3)
	h.until("forward into chapter 2 after jumping", func() bool { return h.at("第 2 话", "1 / 3") })

	h.click(zh.ReaderNextChapter())
	h.until("chapter 3 as the next chapter", func() bool { return h.at("第 3 话", "1 / 3") && idle() && slices.Equal(path(), []int{ch(3)}) })
	turn(ui.KeyPageDown, 3)
	h.until("completion screen after advancing past the last chapter", func() bool { return r.end != nil && h.reading("第 3 话", 3) })
	turn(ui.KeyPageUp, 1)
	h.until("return to the last page", func() bool { return r.end == nil && h.at("第 3 话", "3 / 3") })
	h.click(zh.ReaderNextChapter())
	h.tt.Frame()
	if !h.at("第 3 话", "3 / 3") || !idle() || len(r.path) != 1 {
		t.Fatalf("Advancing past the last chapter still changed chapters: path %v", path())
	}
}

// 换话的先后同来源顺序：往回翻进前一话，离开的这一话不记成读完，翻进的前一话停在末页也不标已读。
func TestReaderPathTurningBackWritesNothing(t *testing.T) {
	h := progressHarness(t, 6)
	h.read("第 2 话")
	h.tt.Key(0, ui.KeyPageUp)
	h.until("return to the last page of chapter 1", func() bool { return h.tt.HasText("虚构作品 6 · 第 1 话") && h.tt.HasText("3 / 3") })
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	if s := h.saves(); len(s) != 0 {
		t.Errorf("Going back into the previous chapter wrote progress: %q", s)
	}
}

package main

import (
	"strings"
	"testing"
)

func TestNextToRead(t *testing.T) {
	ch := func(id int, read bool, lastPage int, at int64) chapter {
		return chapter{id: id, read: read, lastPage: lastPage, lastReadAt: at}
	}
	cases := []struct {
		name     string
		chapters []chapter
		lastRead int
		want     int
		verb     string
	}{
		{"没有章节", nil, 0, -1, ""},
		{"从没读过", []chapter{ch(1, false, 0, 0), ch(2, false, 0, 0)}, 1, 0, "开始阅读"},
		{"服务端给了最近阅读但没读过", []chapter{ch(1, false, 0, 0), ch(2, false, 0, 0)}, 2, 0, "开始阅读"},
		{"读到一半", []chapter{ch(1, true, 0, 5), ch(2, false, 3, 9)}, 2, 1, "继续阅读"},
		{"读完一话接下一话", []chapter{ch(1, true, 0, 5), ch(2, false, 0, 0), ch(3, false, 0, 0)}, 1, 1, "继续阅读"},
		{"上次读的后面都读完了，回到第一话未读", []chapter{ch(1, false, 0, 0), ch(2, true, 0, 5)}, 2, 0, "继续阅读"},
		{"手动标过已读", []chapter{ch(1, true, 0, 0), ch(2, false, 0, 0)}, 0, 1, "继续阅读"},
		{"全读完", []chapter{ch(1, true, 0, 5), ch(2, true, 0, 6)}, 2, 0, "重新阅读"},
	}
	for _, c := range cases {
		if i, verb := nextToRead(c.chapters, c.lastRead); i != c.want || verb != c.verb {
			t.Errorf("%s：得到 %d %q，应为 %d %q", c.name, i, verb, c.want, c.verb)
		}
	}
}

// 头部高度固定：书名、简介长短不同，按钮和章节标题的位置都不变。
func TestDetailHeaderHeightIsFixed(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	where := func() (button, head float32) {
		h.tt.Frame()
		h.tt.Frame()
		b, ok1 := h.tt.Find("全部标为已读")
		c, ok2 := h.tt.Find("筛选章节")
		if !ok1 || !ok2 {
			t.Fatalf("找不到按钮或章节标题；界面文字 %q", h.tt.Texts())
		}
		return b.Y, c.Y
	}
	b0, c0 := where()
	d := h.a.detail
	d.m.title = "短"
	d.desc = "一句话。"
	b1, c1 := where()
	d.m.title = strings.Repeat("很长很长的书名", 12)
	d.desc = strings.Repeat("很长的简介，", 200)
	b2, c2 := where()
	if b0 != b1 || b1 != b2 || c0 != c1 || c1 != c2 {
		t.Errorf("头部高度跟着内容变了：按钮 %v %v %v，章节标题 %v %v %v", b0, b1, b2, c0, c1, c2)
	}
}

// 书库底部「最近在读」条上的继续阅读：不停在详情页，章节一到就打开该读的那话
func TestNowReadingResumes(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	var m *manga
	for _, x := range h.a.mangas {
		if x.read > 0 && (m == nil || x.read > m.read) {
			m = x
		}
	}
	if m == nil {
		t.Fatal("假书库里没有读过的作品")
	}
	h.click("继续阅读 " + m.title)
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	if h.a.detail == nil || h.a.detail.m != m {
		t.Errorf("打开的不是最近在读的那部")
	}
}

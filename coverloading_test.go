package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// openSourceWithCovers 打开图源第一页并等封面都到齐，返回该页。
func openSourceWithCovers(t *testing.T, h *harness) *sourcePage {
	t.Helper()
	h.click(zh.BrowseOpenSource("青空漫画"))
	var p *sourcePage
	h.until("封面到齐", func() bool {
		p = h.a.browse.open
		if p == nil || p.loading || len(p.items) == 0 {
			return false
		}
		for _, m := range p.items[:6] {
			if m.image == nil && !m.coverFailed {
				return false
			}
		}
		return true
	})
	return p
}

// settled 让过渡走完后报告是否还在请求动画帧。
func settled(h *harness) bool {
	h.tt.Advance(2 * time.Second)
	h.tt.Frame()
	return h.tt.FramePending()
}

func TestCoverFailureStopsLoading(t *testing.T) {
	h := browseHarness(t)
	h.fake.CoverImage = func(id int) []byte {
		if id == 602 {
			return []byte("这不是图片")
		}
		return nil
	}
	p := openSourceWithCovers(t, h)
	var bad, good *manga
	for _, m := range p.items {
		switch m.id {
		case 602:
			bad = m
		case 601:
			good = m
		}
	}
	if bad == nil || good == nil {
		t.Fatal("图源第一页没有 601、602")
	}
	if !bad.coverFailed || h.a.coverLoading(bad) {
		t.Errorf("解不开的封面应记为失败、不再显示载入：failed=%v", bad.coverFailed)
	}
	if good.coverFailed || good.image == nil {
		t.Error("正常封面不该记为失败")
	}
}

func TestCoverShimmerOnlyWhileLoading(t *testing.T) {
	h := browseHarness(t)
	p := openSourceWithCovers(t, h)
	m := p.items[0]
	img := m.image
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	if settled(h) {
		t.Fatal("封面都到了，页面仍在请求动画帧")
	}

	m.image = nil // 模拟还在路上：已请求、未到、未失败
	if !h.a.coverLoading(m) {
		t.Fatal("没图、没失败时应算载入中")
	}
	settled(h) // 先让不透明度通道回到 0，下面只看流光
	if !settled(h) {
		t.Error("载入中的封面没有流光动画")
	}

	h.tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	if settled(h) {
		t.Error("减少动画时载入占位仍在动")
	}
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})

	m.coverFailed = true
	if settled(h) {
		t.Error("取失败的封面仍在播载入动画")
	}
	m.coverFailed = false

	h.tt.Frame()
	m.image = img
	h.tt.Frame()
	if !h.tt.FramePending() {
		t.Error("等到的封面没有渐显")
	}
	if settled(h) {
		t.Error("渐显走完后仍在请求动画帧")
	}
}

func TestCoverAlreadyLoadedDoesNotFade(t *testing.T) {
	h := browseHarness(t)
	openSourceWithCovers(t, h)
	h.tt.Key(ui.Alt, ui.KeyLeft) // 回到浏览，图源页的卡片全部卸掉
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	if settled(h) {
		t.Fatal("浏览页静止时仍在请求动画帧")
	}
	// 图源作品按 id 复用，再开时封面已在内存里。
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.until("图源", func() bool { p := h.a.browse.open; return p != nil && !p.loading && len(p.items) > 0 })
	if h.a.browse.open.items[0].image == nil {
		t.Fatal("再开图源时封面不在内存里")
	}
	h.tt.Frame()
	if h.tt.FramePending() {
		t.Error("进页时已有的封面不该渐显")
	}
}

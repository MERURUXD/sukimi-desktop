package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// 设置放在侧栏最底下，方向键也要能从上面几项走到它，再走回来
func TestNavArrowsReachSettings(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.click("书库")
	for _, step := range []struct {
		key  ui.Key
		want string
	}{{ui.KeyDown, sectionUpdate}, {ui.KeyDown, sectionSettings}, {ui.KeyUp, sectionUpdate}, {ui.KeyHome, sectionLib}, {ui.KeyEnd, sectionSettings}} {
		h.tt.Key(0, step.key)
		h.until("换到 "+step.want, func() bool { return h.a.section == step.want })
	}
	h.until("设置页", func() bool { return h.tt.HasText("开机时启动") })
}

// 没进过更新页，侧栏也显示有几话更新没读；读掉一话就少一
func TestNavUnreadUpdatesBadge(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 5, 3
	h.fake.Now = h.tt.Now()
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("角标", func() bool { return h.tt.HasText("11 话更新没读") }) // 每部第 2～5 话是更新，假书库里有一话读过
	h.click("更新")
	h.click("● 虚构作品 1")
	h.click("● 第 5 话")
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("少一话", func() bool { return h.a.screen == screenMain && h.tt.HasText("10 话更新没读") })
}

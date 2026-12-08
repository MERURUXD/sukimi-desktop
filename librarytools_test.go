package main

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

// 「特别关心」「稍后再看」两个标签都在时，分类栏让出宽度横向滚动，右侧控件不能被挤出窗口。
func TestLibraryToolsStayInWindow(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "en"} {
		t.Run(lang, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.SetGlobalMeta(favoriteKey(1), "1800000000")
			h.fake.SetGlobalMeta(laterKey(2), "1800000000")
			h.connect()
			h.until("两个标记标签", func() bool {
				return h.tt.HasText(zh.LibraryFavoriteTab(1)) && h.tt.HasText(zh.LibraryLaterTab(1))
			})
			h.tt.SetLocale(lang)
			m := locales.In(lang)
			for _, w := range []int{1000, 860} {
				h.tt.SetSize(w, 700)
				right := float32(w - shelfRight)
				h.tt.Advance(time.Second)
				for _, label := range []string{m.LibrarySearch(), m.LibrarySort(), m.LibraryFilter(), m.LibraryMultiSelect(), m.LibraryCheckUpdates()} {
					r, ok := h.tt.Find(label)
					if !ok || r.X < 0 || r.X+r.W > right {
						t.Errorf("窗口宽 %v：%q 应整个落在页面内（右缘不超过 %v），实际 %+v（找到=%v）", w, label, right, r, ok)
					}
				}
			}
		})
	}
}

package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

// With both favorites and Read Later visible, let the category strip shrink and scroll without pushing right-side controls outside the window.
func TestLibraryToolsStayInWindow(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "en"} {
		t.Run(lang, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.SetGlobalMeta(favoriteKey(1), "1800000000")
			h.fake.SetGlobalMeta(laterKey(2), "1800000000")
			h.connect()
			h.until("both mark tabs visible", func() bool {
				return h.tt.HasText(zh.LibraryFavoriteTab(1)) && h.tt.HasText(zh.LibraryLaterTab(1))
			})
			h.tt.SetLocale(lang)
			m := locales.In(lang)
			for _, w := range []int{1000, 860} {
				h.tt.Resize(float32(w), 700)
				right := float32(w - shelfRight)
				h.tt.Advance(time.Second)
				for _, label := range []string{m.LibrarySearch(), m.LibrarySort(), m.LibraryFilter(), m.LibraryMultiSelect(), m.LibraryCheckUpdates()} {
					r, ok := h.tt.Find(label)
					if !ok || r.X < 0 || r.X+r.W > right {
						t.Errorf("At window width %v, %q should fit entirely on the page (right edge at most %v); got %+v (found=%v)", w, label, right, r, ok)
					}
				}
			}
			// At minimum width, shrink search first to give room to categories (the loop stops at 860).
			search, _ := h.tt.Find(m.LibrarySearch())
			sort, _ := h.tt.Find(m.LibrarySort())
			if got := sort.X - search.X; got > searchMinW {
				t.Errorf("At window width 860, gap from search to sort is %v; search field should have shrunk to width %v", got, searchMinW)
			}
			// With room available, the search field uses the full searchW.
			h.tt.Resize(1280, 700)
			h.tt.Advance(time.Second)
			search, _ = h.tt.Find(m.LibrarySearch())
			sort, _ = h.tt.Find(m.LibrarySort())
			if got := sort.X - search.X; got < searchW-40 {
				t.Errorf("At window width 1280, gap from search to sort is only %v; search should remain about %v wide", got, searchW)
			}
		})
	}
}

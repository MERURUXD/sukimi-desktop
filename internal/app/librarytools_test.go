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
				return h.hasNamed(zh.LibraryFavoriteTab(1)) && h.hasNamed(zh.LibraryLaterTab(1))
			})
			h.tt.SetLocale(lang)
			m := locales.In(lang)
			for _, w := range []int{1000, 860} {
				h.tt.Resize(float32(w), 700)
				right := float32(w - shelfRight)
				h.tt.Advance(time.Second)
				for _, label := range []string{m.LibrarySearch(), h.a.librarySortAria(m), m.LibraryFilter(), m.LibraryMultiSelect(), m.LibraryCheckUpdates()} {
					r, ok := h.tt.Find(label)
					if !ok || r.X < 0 || r.X+r.W > right {
						t.Errorf("At window width %v, %q should fit entirely on the page (right edge at most %v); got %+v (found=%v)", w, label, right, r, ok)
					}
				}
			}
		})
	}
}

package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// SUKIMI_BOOKMARK_LEAD names a directory for videos at normal speed of reading from an enlarged bookmark, whose page
// takes a moment to load, and returning.
func TestBookmarkLeadVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_BOOKMARK_LEAD")
	if dir == "" {
		t.Skip("set SUKIMI_BOOKMARK_LEAD to a directory")
	}
	for name, double := range map[string]bool{"single": false, "double": true} {
		t.Run(name, func(t *testing.T) {
			b := demoBookmarks(t)
			b.a.cfg.Reading, b.a.cfg.ReaderDouble = "rtl", double
			b.tt.Resize(1280, 820)
			b.tt.SetDark(true)
			b.openBookmarks()
			it := b.a.buildBookmarkPage(b.a.history).groups[0].items[0]
			away := ui.Point{X: 1279, Y: 819}
			b.motionOn()
			b.click(zh.GalleryItemLabel(it.Title, bookmarkPlace(zh, it)))
			b.until("original", func() bool { return b.a.history.marks.zoom.full != nil })
			b.settle()
			v := newBookmarkVideo(b)
			hold := make(chan struct{})
			b.mu.Lock()
			b.hold = hold
			b.mu.Unlock()
			v.record(300 * time.Millisecond)
			b.click(zh.GalleryReadHere())
			b.tt.MoveTo(away)
			v.record(900 * time.Millisecond)
			close(hold)
			v.record(1200 * time.Millisecond)
			b.tt.Key(0, ui.KeyEscape)
			v.record(800 * time.Millisecond)
			v.save(filepath.Join(dir, name+".mp4"))
		})
	}
}

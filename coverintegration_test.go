//go:build mygo1pending

package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
)

func TestCoverAndBrowserExistingEntrypoints(t *testing.T) {
	h := detailHarness(t, 3)
	h.until("详情封面", func() bool { return h.a.detail.m.image != nil })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.DetailOpenInBrowser())
	if urls := h.tt.OpenedURLs(); len(urls) != 1 || urls[0] != "https://example.test/manga/1" {
		t.Fatalf("没有打开作品真实网页 %q", urls)
	}
	selected := filepath.Join(t.TempDir(), "封面.png")
	h.a.shell.saveCover = func(mygo.SaveDialogOptions) (string, error) { return selected, nil }
	h.click(zh.DetailZoomCover())
	h.click(zh.DetailSaveImage())
	h.until("存图提示", func() bool { return h.tt.HasText(zh.LibraryCoverSaved()) })
	data, err := os.ReadFile(selected)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	h.click(zh.DetailCopyImage())
	h.until("复制提示", func() bool { return h.tt.HasText(zh.LibraryCopiedImage()) })
	copied, err := h.tt.ClipboardData().Read(transfer.PNG)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(copied)); err != nil {
		t.Fatal(err)
	}
}

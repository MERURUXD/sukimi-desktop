package app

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
	h.until("manga detail cover", func() bool { return h.a.detail.m.image != nil })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.DetailOpenInBrowser())
	if urls := h.tt.OpenedURLs(); len(urls) != 1 || urls[0] != "https://example.test/manga/1" {
		t.Fatalf("Did not open the work's actual web page %q", urls)
	}
	selected := filepath.Join(t.TempDir(), "封面.png")
	h.a.shell.saveCover = func(mygo.SaveDialogOptions) (string, error) { return selected, nil }
	h.click(zh.DetailZoomCover())
	h.click(zh.DetailSaveImage())
	h.until("save-image notice", func() bool { return h.tt.HasText(zh.LibraryCoverSaved()) })
	data, err := os.ReadFile(selected)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	h.click(zh.DetailCopyImage())
	h.until("copy notice", func() bool { return h.tt.HasText(zh.LibraryCopiedImage()) })
	copied, err := h.tt.ClipboardData().Read(transfer.PNG)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(copied)); err != nil {
		t.Fatal(err)
	}
}

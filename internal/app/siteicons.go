package app

import (
	"embed"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed siteicons/*.png
var siteIconFiles embed.FS

func siteIcons(ids ...string) func() map[string]*ui.Bitmap {
	return sync.OnceValue(func() map[string]*ui.Bitmap {
		icons := make(map[string]*ui.Bitmap, len(ids))
		for _, id := range ids {
			data, err := siteIconFiles.ReadFile("siteicons/" + id + ".png")
			if err != nil {
				continue
			}
			if bmp, err := decodePage(data); err == nil {
				icons[id] = bmp
			}
		}
		return icons
	})
}

var (
	sourceIcons  = siteIcons("copymanga", "zaimanhua")
	trackerIcons = siteIcons(siteBangumi, siteAniList, siteMAL, "kitsu", "mangaupdates", "shikimori", "mangabaka")
)

// Shiki supplies the plugin ID. Suwayomi sources carry the extension's display name.
func sourceSiteIcon(extension, name string) *ui.Bitmap {
	icons := sourceIcons()
	if icon := icons[extension]; icon != nil {
		return icon
	}
	switch strings.TrimSpace(name) {
	case "拷贝漫画", "拷貝漫畫":
		return icons["copymanga"]
	case "再漫画", "再漫畫":
		return icons["zaimanhua"]
	}
	return nil
}

func siteIconTile(bmp *ui.Bitmap, size, radius float32) ui.Element {
	return ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true),
		style.Radius(radius), style.Overflow(style.Clip)).Children(func() {
		ui.Image(bmp).Fit(ui.Contain).AccessHidden(true).Style(style.Width(style.Fill), style.Height(style.Fill))
	})
}

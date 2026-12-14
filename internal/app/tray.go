package app

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"sync"

	"golang.org/x/image/draw"

	"github.com/MERURUXD/sukimi-desktop/resources"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// 滚动构建用 MYGO_LDFLAGS 注入，mygo dev 自行选取 icon-dev.png。
var buildIcon = appIconCoral

func init() {
	if mygo.IsDev() {
		buildIcon = appIconDev
	}
}

func appIconRaw(id string) []byte {
	if id == appIconDev {
		return resources.IconDev
	}
	return resources.Icon
}

func trayOptions(id string) mygo.TrayOptions {
	opt := mygo.TrayOptions{ID: "main", ToolTip: "Sukimi", Icon: resources.Tray}
	if macUI {
		opt.Icon, opt.IconIsTemplate = resources.MenuTemplate, true
	} else if id == appIconDev {
		opt.Icon = resources.TrayDev
	}
	return opt
}

// nil 恢复包内的分层图标或 EXE 多尺寸资源。
func windowIconFor(id string) []byte {
	if id == "" || id == buildIcon {
		return nil
	}
	return appIconRaw(id)
}

var appIconPreviews = sync.OnceValue(func() map[string]*ui.Bitmap {
	out := make(map[string]*ui.Bitmap, len(appIcons))
	for _, opt := range appIcons {
		src, err := png.Decode(bytes.NewReader(appIconRaw(opt.value)))
		if err != nil {
			continue
		}
		preview := image.NewRGBA(image.Rect(0, 0, 128, 128))
		draw.ApproxBiLinear.Scale(preview, preview.Bounds(), src, src.Bounds(), draw.Src, nil)
		out[opt.value] = ui.NewBitmap(preview)
	}
	return out
})

func appIconPreview(id string) *ui.Bitmap {
	m := appIconPreviews()
	if bmp := m[id]; bmp != nil {
		return bmp
	}
	return m[buildIcon]
}

// setWindowIcon 换运行时图标：macOS 的窗口没有图标，换的是 Dock 里的。
func setWindowIcon(win *mygo.Window, id string) error {
	if macUI {
		return mygo.App.Dock.SetIcon(windowIconFor(id))
	}
	return win.SetIcon(windowIconFor(id))
}

func applyWindowAndTrayIcon(win *mygo.Window, tray *mygo.Tray, id string) error {
	var errs []error
	if win != nil {
		if err := setWindowIcon(win, id); err != nil {
			errs = append(errs, err)
		}
	}
	if tray != nil && !macUI {
		if err := tray.SetIcon(trayOptions(id).Icon, false); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

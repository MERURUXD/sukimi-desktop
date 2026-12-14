package app

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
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
		opt.Icon, opt.IconIsTemplate, opt.Removable = resources.MenuTemplate, true, true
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

// menuBarToggle 给菜单栏图标的左键：面板开着就收起，否则在图标下弹出系统 Popover（mygo 的托盘浮层）。
// 面板每次新建、收起即销毁，状态都在 app 里，不必留着窗口。
func menuBarToggle(a *app, win *mygo.Window, tray *mygo.Tray) (toggle, hide func()) {
	var panel *mygo.Window
	hide = func() {
		if panel != nil {
			panel.Close()
		}
	}
	toggle = func() {
		if panel != nil {
			panel.Close()
			return
		}
		p := mygo.NewFlyout(mygo.FlyoutOptions{
			Tray:       tray,
			Placement:  mygo.PlacementBottom,
			Width:      mbW,
			Height:     240,
			FitContent: true,
			MinWidth:   mbW,
			MaxWidth:   mbW,
			MaxHeight:  mbMaxH,
			Focusable:  true,
			Popover:    true,
			Content:    ui.View(func() { a.menuBarView(hide) }),
		})
		panel = p
		p.OnClosed(func() {
			if panel == p {
				panel = nil
			}
			win.Update(act(a.mbClosed))
		})
		win.Update(act(a.mbOpened))
	}
	return toggle, hide
}

// menuIconBusy 是下载中的菜单栏图标：单色模板图右下角加一个实心点，点外抠出一圈透明，跟图标本体分开。
var menuIconBusy = sync.OnceValue(func() []byte {
	src, err := png.Decode(bytes.NewReader(resources.MenuTemplate))
	if err != nil {
		return resources.MenuTemplate
	}
	b := src.Bounds()
	img := image.NewNRGBA(b)
	draw.Copy(img, b.Min, src, b, draw.Src, nil)
	side := float64(min(b.Dx(), b.Dy()))
	r, ring := side*0.17, side*0.26
	cx, cy := float64(b.Max.X)-r-0.5, float64(b.Max.Y)-r-0.5
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d := math.Sqrt(dx*dx + dy*dy)
			switch {
			case d <= r:
				img.SetNRGBA(x, y, color.NRGBA{A: uint8(255 * min(1, r-d+0.5))})
			case d < ring:
				img.SetNRGBA(x, y, color.NRGBA{})
			}
		}
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil {
		return resources.MenuTemplate
	}
	return out.Bytes()
})

func menuBarIcon(busy bool) []byte {
	if busy {
		return menuIconBusy()
	}
	return resources.MenuTemplate
}

func dockMenu(entries []dockEntry, win *mygo.Window, open func(deepLink)) *mygo.Menu {
	items := make([]*mygo.MenuItem, 0, len(entries))
	for _, e := range entries {
		if e.label == "" {
			items = append(items, mygo.Separator())
			continue
		}
		l := e.link
		items = append(items, &mygo.MenuItem{Label: e.label, Click: func(*mygo.MenuItem, *mygo.Window) {
			win.Update(act(func() { open(l) }))
		}})
	}
	return mygo.NewMenu(items)
}

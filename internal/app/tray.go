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

// Rolling builds inject the icon selection via MYGO_LDFLAGS. MyGo dev chooses icon-dev.png itself.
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

// Nil restores the bundled layered icon or the multi-size EXE resource.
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

// setWindowIcon updates the runtime icon. macOS has no window icon; update the Dock icon instead.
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

// menuBarToggle handles a click on the macOS icon: close an open panel or show the MyGo native popover beneath the icon.
// Recreate the panel each time and destroy it on close. State lives in app, not in a hidden window.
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
		if a.quitting != quitRunning {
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

// menuIconBusy marks downloads with a solid dot on the lower right of the monochrome template, separated from the base icon by a transparent ring.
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

func shortcutItems(entries []shortcut, win *mygo.Window, open func(deepLink)) []*mygo.MenuItem {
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
	return items
}

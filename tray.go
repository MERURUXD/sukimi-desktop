package main

import (
	"bytes"
	_ "embed"
	"errors"
	"image"
	"image/png"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

//go:embed resources/icon.png
var appIcon []byte

//go:embed resources/icons/ink.png
var appIconInkPNG []byte

//go:embed resources/icons/paper.png
var appIconPaperPNG []byte

func appIconRaw(id string) []byte {
	switch id {
	case appIconInk:
		return appIconInkPNG
	case appIconPaper:
		return appIconPaperPNG
	default:
		return appIcon
	}
}

// downscaleImage 将图标箱式平均缩为 size×size（避免系统缩大图发糊，且按预乘 RGBA 求均值避免边缘发黑）。
func downscaleImage(src image.Image, size int) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		y0, y1 := b.Min.Y+y*b.Dy()/size, b.Min.Y+(y+1)*b.Dy()/size
		for x := range size {
			x0, x1 := b.Min.X+x*b.Dx()/size, b.Min.X+(x+1)*b.Dx()/size
			var r, g, bl, al, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := src.At(sx, sy).RGBA()
					r, g, bl, al, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), al+uint64(ca), n+1
				}
			}
			if n == 0 {
				continue
			}
			i := dst.PixOffset(x, y)
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = uint8(r/n>>8), uint8(g/n>>8), uint8(bl/n>>8), uint8(al/n>>8)
		}
	}
	return dst
}

func downscaleIconPNG(raw []byte, size int) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := png.Encode(&out, downscaleImage(src, size)); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func trayIcon() ([]byte, error) {
	return trayIconFor(appIconSakura)
}

func trayIconFor(id string) ([]byte, error) {
	return downscaleIconPNG(appIconRaw(id), 32)
}

// 默认图标传 nil 以恢复应用 exe 内置的多尺寸 .ico，其余传嵌入的 256×256 PNG。
func windowIconFor(id string) []byte {
	if id == "" || id == appIconSakura {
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
		out[opt.value] = ui.NewBitmap(downscaleImage(src, 128))
	}
	return out
})

func appIconPreview(id string) *ui.Bitmap {
	m := appIconPreviews()
	if bmp := m[id]; bmp != nil {
		return bmp
	}
	return m[appIconSakura]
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
	if tray != nil {
		if png, err := trayIconFor(id); err != nil {
			errs = append(errs, err)
		} else if err := tray.SetIcon(png, false); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

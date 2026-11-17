package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// coverActions 在点击时取得会话快照；later 由 app.later 提供，report 在界面线程执行。
// saveDialog 为空时用原生保存对话框，测试注入选择结果，不打开真窗口。
type coverActions struct {
	ctx        context.Context
	fetch      func(context.Context, string) ([]byte, error)
	later      func(func() func())
	report     func(string)
	saveDialog func(mygo.SaveDialogOptions) (string, error)
}

func (a coverActions) save(title, path string) {
	a.later(func() func() {
		if a.ctx.Err() != nil {
			return nil
		}
		dialog := a.saveDialog
		if dialog == nil {
			dialog = mygo.Dialog.Save
		}
		selected, err := dialog(mygo.SaveDialogOptions{
			Title: "封面存到电脑", ButtonLabel: "保存", DefaultPath: coverFileName(title),
			Filters: []mygo.FileFilter{
				{Name: "PNG 图片", Extensions: []string{"png"}},
				{Name: "JPEG 图片", Extensions: []string{"jpg", "jpeg"}},
			},
		})
		if a.ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return a.notice("保存对话框打开失败，请重试")
		}
		if selected == "" {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(selected))
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
			return a.notice("请选择以 .png、.jpg 或 .jpeg 结尾的文件名")
		}
		img, err := a.load(path)
		if a.ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return a.notice(err.Error())
		}
		var out bytes.Buffer
		if ext == ".png" {
			err = png.Encode(&out, img)
		} else {
			err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 95})
		}
		if a.ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return a.notice("封面编码失败，请重试")
		}
		// 不补扩展名、不另选目录，只写保存对话框确认过的路径。
		if err := os.WriteFile(selected, out.Bytes(), 0o666); err != nil {
			return a.notice("封面保存失败，请检查文件是否可写")
		}
		return a.notice("封面已保存")
	})
}

func (a coverActions) copy(services ui.Services, path string) {
	a.later(func() func() {
		img, err := a.load(path)
		if a.ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return a.notice(err.Error())
		}
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			return a.notice("封面编码失败，请重试")
		}
		data := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, out.Bytes())))
		return func() {
			if a.ctx.Err() == nil {
				services.WriteClipboardData(data)
				a.report("图片已复制")
			}
		}
	})
}

func (a coverActions) notice(text string) func() {
	return func() {
		if a.ctx.Err() == nil {
			a.report(text)
		}
	}
}

func (a coverActions) load(path string) (image.Image, error) {
	if err := a.ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("这部作品没有可用的封面")
	}
	if a.fetch == nil {
		return nil, errors.New("尚未连接服务端，无法获取封面")
	}
	// 内存缓存为缩略图（且可能已释放），保存或复制时始终从当前会话重新获取原图。
	data, err := a.fetch(a.ctx, path)
	if err != nil {
		return nil, errors.New("封面下载失败，请稍后重试")
	}
	if err := a.ctx.Err(); err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("封面不是可识别的图片")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 64_000_000 {
		return nil, errors.New("封面尺寸过大，无法处理")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("封面图片不完整或已损坏")
	}
	return img, nil
}

func coverFileName(title string) string {
	if name := safeFileName(title, ""); name != "" {
		return "封面-" + name + ".png"
	}
	return "封面.png"
}

// 换掉 Windows 文件名里不能用的字符，限 80 字；为空时给 fallback。
func safeFileName(s, fallback string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	name = strings.Trim(name, " .\t\r\n")
	if runes := []rune(name); len(runes) > 80 {
		name = string(runes[:80])
	}
	if name == "" {
		return fallback
	}
	return name
}

func openMangaURL(realURL string, openURL func(string)) error {
	if strings.TrimSpace(realURL) == "" {
		return errors.New("这部作品没有可用的网页地址")
	}
	u, err := url.Parse(realURL)
	if err != nil || !ui.SafeToOpen(realURL) || strings.ContainsFunc(realURL, unicode.IsSpace) ||
		u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		(!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) {
		return errors.New("作品网页地址无效，只能打开 http 或 https 网页")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return errors.New("作品网页地址的端口无效")
		}
	}
	openURL(realURL)
	return nil
}

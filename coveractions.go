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

	"github.com/MERURUXD/sukimi-desktop/locales"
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
	messages   locales.Messages
}

func (a coverActions) save(title, path string) {
	m := a.messages
	a.later(func() func() {
		if a.ctx.Err() != nil {
			return nil
		}
		dialog := a.saveDialog
		if dialog == nil {
			dialog = mygo.Dialog.Save
		}
		selected, err := dialog(mygo.SaveDialogOptions{
			Title: m.LibraryCoverSaveTitle(), ButtonLabel: m.LibraryCoverSaveButton(), DefaultPath: coverFileNameIn(m, title),
			Filters: []mygo.FileFilter{
				{Name: m.LibraryCoverFilterPNG(), Extensions: []string{"png"}},
				{Name: m.LibraryCoverFilterJPEG(), Extensions: []string{"jpg", "jpeg"}},
			},
		})
		if a.ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return a.notice(m.LibraryCoverDialogFailed())
		}
		if selected == "" {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(selected))
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
			return a.notice(m.LibraryCoverExtensionRequired())
		}
		img, err := a.load(path)
		if a.ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return a.notice(errorDetail(m, err))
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
			return a.notice(m.LibraryCoverEncodeFailed())
		}
		// 不补扩展名、不另选目录，只写保存对话框确认过的路径。
		if err := os.WriteFile(selected, out.Bytes(), 0o666); err != nil {
			return a.notice(m.LibraryCoverSaveFailed())
		}
		return a.notice(m.LibraryCoverSaved())
	})
}

// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
func (a coverActions) copy(services ui.Services, path string) {
	m := a.messages
	a.later(func() func() {
		img, err := a.load(path)
		if a.ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return a.notice(errorDetail(m, err))
		}
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			return a.notice(m.LibraryCoverEncodeFailed())
		}
		data := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, out.Bytes())))
		return func() {
			if a.ctx.Err() == nil {
				services.WriteClipboardData(data)
				a.report(m.LibraryCopiedImage())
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
		return nil, catalogError(locales.Messages.LibraryCoverNoURL)
	}
	if a.fetch == nil {
		return nil, catalogError(locales.Messages.LibraryCoverNoSource)
	}
	// 内存缓存为缩略图（且可能已释放），保存或复制时始终从当前会话重新获取原图。
	data, err := a.fetch(a.ctx, path)
	if err != nil {
		return nil, catalogError(locales.Messages.LibraryCoverDownloadFailed)
	}
	if err := a.ctx.Err(); err != nil {
		return nil, err
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
		return nil, catalogError(locales.Messages.LibraryCoverDecodeFailed)
	}
	img, err := decodeImage(data)
	if errors.Is(err, errImageTooLarge) {
		return nil, catalogError(locales.Messages.LibraryCoverTooLarge)
	}
	if err != nil {
		return nil, catalogError(locales.Messages.LibraryCorruptCover)
	}
	return img, nil
}

func coverFileName(title string) string {
	return coverFileNameIn(locales.In(""), title)
}

func coverFileNameIn(m locales.Messages, title string) string {
	if name := safeFileName(title, ""); name != "" {
		return m.LibraryCoverFilename(name)
	}
	return m.LibraryCoverFilenameDefault()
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
		return catalogError(locales.Messages.LibraryInvalidCoverURL)
	}
	u, err := url.Parse(realURL)
	if err != nil || !ui.SafeToOpen(realURL) || strings.ContainsFunc(realURL, unicode.IsSpace) ||
		u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		(!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) {
		return catalogError(locales.Messages.LibraryCoverURLInvalid)
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return catalogError(locales.Messages.LibraryCoverURLPortInvalid)
		}
	}
	openURL(realURL)
	return nil
}

package app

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
	"unicode/utf8"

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

func (a coverActions) copy(services *ui.Context, path string) {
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
				services.Clipboard().SetData(data)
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
	// 按接上前缀与扩展名后的整个名字截：先按 safeNameBytes 截书名的话，
	// 前缀和扩展名本来还放得下的那几个字会被截掉，只在末尾不同的两个长书名得到同一个名字。
	name := cleanFileChars(title)
	for name != "" {
		// 设备名按接上前缀后的整个名字认：“封面-NUL.png”本来就能存，不必再加下划线
		if full := avoidDeviceName(m.LibraryCoverFilename(name)); len(full) <= nameMaxBytes {
			return full
		}
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return m.LibraryCoverFilenameDefault()
}

// 换掉 Windows 文件名里不能用的字符，限 80 字、safeNameBytes 字节，是设备名时前面加下划线；为空时给 fallback。
// 结果在调用方接上以点开头的扩展名后用作保存对话框的建议文件名；要在前面接前缀的改用 cleanFileName。
func safeFileName(s, fallback string) string {
	if name := cleanFileName(s); name != "" {
		return avoidDeviceName(name)
	}
	return fallback
}

// avoidDeviceName 在 name 整个是 Windows 设备名时前面加下划线，name 要是拼好的完整文件名（或只差扩展名）。
func avoidDeviceName(name string) string {
	if windowsReservedStem(name) {
		return "_" + name
	}
	return name
}

// cleanFileName 是 safeFileName 不查设备名的部分：换掉不能用的字符、截到上限，可能为空。
func cleanFileName(s string) string {
	name := cleanFileChars(s)
	// macOS 的文件名上限按 UTF-8 算 255 字节，80 个四字节的字（表情等）就超了；按字边界截
	for len(name) > safeNameBytes {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}

// cleanFileChars 换掉文件名里不能用的字符、去掉首尾的空白和点，限 80 字，不按字节截。
func cleanFileChars(s string) string {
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
	return name
}

// savePageName 是存页的建议文件名。太长时每次从书名、话名里较长的那段末尾去掉一个字，页码留在名字里：
// 整个名字一起截的话，同一话的几页会截成同一个名字；先把书名整个截掉的话，
// 话名很长的两部漫画会得到同一个名字。
func savePageName(m locales.Messages, title, chapter string, page int) string {
	fits := func(name string) bool {
		return utf8.RuneCountInString(name) <= 80 && len(name) <= safeNameBytes
	}
	// 先把各段截到整个名字的上限以内：比上限还长的段怎么都放不下，
	// 这样下面逐字回退最多几百轮，不随服务端给的标题长度变成平方级。
	title, chapter = clipName(title), clipName(chapter)
	name := m.ReaderSaveName(title, chapter, page)
	for !fits(name) && (title != "" || chapter != "") {
		part := &title
		if len(chapter) > len(title) {
			part = &chapter
		}
		_, size := utf8.DecodeLastRuneInString(*part)
		*part = (*part)[:len(*part)-size]
		name = m.ReaderSaveName(title, chapter, page)
	}
	return name
}

// clipName 把 s 截到 80 个字、safeNameBytes 字节以内，不切开多字节字符。
func clipName(s string) string {
	n, runes := 0, 0
	for i, r := range s {
		size := utf8.RuneLen(r)
		if size < 0 {
			size = 1
		}
		if runes == 80 || i+size > safeNameBytes {
			return s[:i]
		}
		n, runes = i+size, runes+1
	}
	return s[:n]
}

// safeNameBytes 正好容下 80 个汉字，接上“封面-”之类的前缀和扩展名后仍不到 255 字节。
const safeNameBytes = 240

// nameMaxBytes 是 macOS 按 UTF-8 计的文件名上限。NTFS 限 255 个 UTF-16 单位，
// 同一个名字的 UTF-8 字节数不会少于 UTF-16 单位数，按字节截两边都放得下。
const nameMaxBytes = 255

// windowsReservedStem 判断 name 第一个点之前（去掉末尾空格）是不是 Windows 的设备名：
// “NUL.作品 第1页.png”在 Windows 上和 NUL 是同一个设备，存不成文件。
func windowsReservedStem(name string) bool {
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if r := []rune(stem); len(r) == 4 && (string(r[:3]) == "COM" || string(r[:3]) == "LPT") {
		return r[3] >= '0' && r[3] <= '9' || r[3] == '¹' || r[3] == '²' || r[3] == '³'
	}
	return false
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

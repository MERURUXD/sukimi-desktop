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

// coverActions captures the session at click time. app.later supplies the work scheduler and report runs on the UI thread.
// A nil saveDialog uses the native dialog; tests can supply a selection without opening a real window.
type coverActions struct {
	ctx        context.Context
	fetch      func(context.Context, string) ([]byte, error)
	later      func(func() func())
	report     func(actionMessage)
	saveDialog func(mygo.SaveDialogOptions) (string, error)
	messages   locales.Messages
}

func (a coverActions) save(title, path string) {
	m := a.messages
	saveOpts := mygo.SaveDialogOptions{
		Title: m.LibraryCoverSaveTitle(), ButtonLabel: m.LibraryCoverSaveButton(), DefaultPath: coverFileNameIn(m, title),
		CreateDirectories: true,
		Filters: []mygo.FileFilter{
			{Name: m.LibraryCoverFilterPNG(), Extensions: []string{"png"}},
			{Name: m.LibraryCoverFilterJPEG(), Extensions: []string{"jpg", "jpeg"}},
		},
	}
	a.later(func() func() {
		if a.ctx.Err() != nil {
			return nil
		}
		dialog := a.saveDialog
		if dialog == nil {
			dialog = mygo.Dialog.Save
		}
		selected, err := dialog(saveOpts)
		if a.ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, errFileDialogBusy) {
			return a.notice(locales.Messages.CommonFileDialogBusy)
		}
		if err != nil {
			return a.notice(locales.Messages.LibraryCoverDialogFailed)
		}
		if selected == "" {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(selected))
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
			return a.notice(locales.Messages.LibraryCoverExtensionRequired)
		}
		img, err := a.load(path)
		if a.ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return a.notice(actionMessage(detailOf(err)))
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
			return a.notice(locales.Messages.LibraryCoverEncodeFailed)
		}
		// Write only the path confirmed in the save dialog; do not append an extension or pick a different directory.
		if err := os.WriteFile(selected, out.Bytes(), 0o666); err != nil {
			return a.notice(locales.Messages.LibraryCoverSaveFailed)
		}
		return a.notice(locales.Messages.LibraryCoverSaved)
	})
}

func (a coverActions) copy(services *ui.Context, path string) {
	a.later(func() func() {
		img, err := a.load(path)
		if a.ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return a.notice(actionMessage(detailOf(err)))
		}
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			return a.notice(locales.Messages.LibraryCoverEncodeFailed)
		}
		data := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, out.Bytes())))
		return func() {
			if a.ctx.Err() == nil {
				services.Clipboard().SetData(data)
				a.report(locales.Messages.LibraryCopiedImage)
			}
		}
	})
}

func (a coverActions) notice(msg actionMessage) func() {
	return func() {
		if a.ctx.Err() == nil {
			a.report(msg)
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
	// The memory cache holds thumbnails and may already have evicted this one. Save and copy must fetch the original through the captured session.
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
	// Apply the byte cap to the complete name including its localized prefix and extension, not to the bare title first.
	// Otherwise, a needless early trim can remove the suffix that distinguishes two long titles.
	name := cleanFileChars(title)
	for name != "" {
		// Check for device names after adding the prefix: “封面-NUL.png” is not reserved and needs no leading underscore.
		if full := avoidDeviceName(m.LibraryCoverFilename(name)); len(full) <= nameMaxBytes {
			return full
		}
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return m.LibraryCoverFilenameDefault()
}

// safeFileName replaces invalid Windows filename characters, caps the result at 80 runes and safeNameBytes bytes, and prefixes reserved device names with an underscore.
// It returns fallback if empty. The caller appends a dotted extension; use cleanFileName instead if it also adds a prefix.
func safeFileName(s, fallback string) string {
	if name := cleanFileName(s); name != "" {
		return avoidDeviceName(name)
	}
	return fallback
}

// avoidDeviceName prefixes an underscore for a reserved Windows stem. Pass the assembled filename, with or without its extension.
func avoidDeviceName(name string) string {
	if windowsReservedStem(name) {
		return "_" + name
	}
	return name
}

// cleanFileName replaces invalid characters and applies both length limits without checking device names. The result may be empty.
func cleanFileName(s string) string {
	name := cleanFileChars(s)
	// Fit the byte cap at a rune boundary: 80 four-byte characters, such as emoji, can exceed the 255-byte macOS filename limit.
	for len(name) > safeNameBytes {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}

// cleanFileChars replaces invalid characters, trims edge spaces and dots, and caps the result at 80 runes without applying a byte limit.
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

func savePageName(m locales.Messages, title, chapter string, page int) string {
	return fitPageName(title, chapter, func(title, chapter string) string { return m.ReaderSaveName(title, chapter, page) })
}

func saveSpreadName(m locales.Messages, title, chapter string, first, last int) string {
	return fitPageName(title, chapter, func(title, chapter string) string { return m.GallerySpreadName(title, chapter, first, last) })
}

// fitPageName keeps the page number by trimming one rune from whichever of the title or chapter name occupies more bytes.
// Trimming the finished name from the end can collapse different pages within a chapter into one filename.
// Cutting away the whole title first can instead make two titles with the same long chapter name collide.
func fitPageName(title, chapter string, join func(title, chapter string) string) string {
	fits := func(name string) bool {
		return utf8.RuneCountInString(name) <= 80 && len(name) <= safeNameBytes
	}
	// Cap the inputs before shortening the combined name. A piece longer than the whole filename budget cannot fit,
	// and bounding each input keeps the rune-by-rune loop from growing quadratically with arbitrarily long server titles.
	title, chapter = clipName(title), clipName(chapter)
	name := join(title, chapter)
	for !fits(name) && (title != "" || chapter != "") {
		part := &title
		if len(chapter) > len(title) {
			part = &chapter
		}
		_, size := utf8.DecodeLastRuneInString(*part)
		*part = (*part)[:len(*part)-size]
		name = join(title, chapter)
	}
	return name
}

// clipName keeps up to 80 runes and safeNameBytes bytes without splitting a multibyte character.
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

// safeNameBytes fits 80 three-byte Han characters, leaving room below 255 bytes for a prefix such as “封面-” and an extension.
const safeNameBytes = 240

// nameMaxBytes is the 255-byte UTF-8 filename cap used for macOS. NTFS allows 255 UTF-16 code units.
// UTF-8 uses at least as many bytes as UTF-16 code units for the same name, so the UTF-8 cap also fits NTFS.
const nameMaxBytes = 255

// windowsReservedStem checks the portion before the first dot, ignoring trailing spaces, for a Windows device name.
// For example, “NUL.作品 第1页.png” is reserved just like NUL, despite the extension.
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

package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/bmp"
)

type coverActionHarness struct {
	a       coverActions
	tt      *ui.Tester
	pending chan func()
	message string
	notices int
	cancel  context.CancelFunc
	ui      *ui.Context
	msg     *ui.Signal[string]
}

func newCoverActionHarness(t *testing.T, data []byte) *coverActionHarness {
	t.Helper()
	h := &coverActionHarness{pending: make(chan func(), 1), msg: ui.NewSignal("")}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	t.Cleanup(cancel)
	h.a = coverActions{
		ctx: ctx,
		fetch: func(context.Context, string) ([]byte, error) {
			return data, nil
		},
		later: func(work func() func()) {
			go func() { h.pending <- work() }()
		},
		report: func(msg actionMessage) {
			message := msg.text(h.a.messages)
			h.message, h.notices = message, h.notices+1
			h.msg.Set(message)
		},
		messages: locales.In("zh-Hans"),
		saveDialog: func(mygo.SaveDialogOptions) (string, error) {
			return "", errors.New("测试没有设置保存位置")
		},
	}
	h.tt = ui.NewTester(func() {
		c := ui.Current()
		h.ui = c
		ui.Column().Children(func() {
			ui.Button("保存封面").OnClick(func() {
				h.a.save("虚构作品", "/cover")
			})
			ui.Button("复制图片").OnClick(func() {
				h.a.copy(c, "/cover")
			})
			// In 1.0, Text follows signals; a string argument is read only at construction.
			ui.Text(h.msg.Get)
		})
	}, float32(360), float32(180))
	h.tt.Frame()
	return h
}

func (h *coverActionHarness) workResult(t *testing.T) func() {
	t.Helper()
	select {
	case apply := <-h.pending:
		return apply
	case <-time.After(5 * time.Second):
		t.Fatal("Cover operation did not finish")
		return nil
	}
}

func (h *coverActionHarness) complete(t *testing.T) {
	t.Helper()
	if apply := h.workResult(t); apply != nil {
		apply()
	}
	h.tt.Frame()
}

func (h *coverActionHarness) click(t *testing.T, label string) {
	t.Helper()
	if err := h.tt.Click(label); err != nil {
		t.Fatal(err)
	}
}

func coverTestImage(t *testing.T, format string) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 3, 4))
	for y := range 4 {
		for x := range 3 {
			img.SetNRGBA(x, y, color.NRGBA{R: 210, G: 90, B: 45, A: 255})
		}
	}
	var out bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&out, img)
	case "jpeg":
		err = jpeg.Encode(&out, img, nil)
	case "gif":
		err = gif.Encode(&out, img, nil)
	case "bmp":
		err = bmp.Encode(&out, img)
	default:
		t.Fatalf("Unknown test image format %q", format)
	}
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestCoverActionsSaveSelectedPathAndFormat(t *testing.T) {
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".PNG", ".JPEG"} {
		t.Run(ext, func(t *testing.T) {
			h := newCoverActionHarness(t, coverTestImage(t, "png"))
			dir := t.TempDir()
			selected := filepath.Join(dir, "用户选定"+ext)
			h.a.saveDialog = func(opts mygo.SaveDialogOptions) (string, error) {
				if opts.DefaultPath != "封面-虚构作品.png" || opts.Title == "" || len(opts.Filters) != 2 {
					t.Errorf("Save dialog is missing the suggested filename or format: %v", opts)
				}
				return selected, nil
			}
			h.click(t, "保存封面")
			h.complete(t)
			data, err := os.ReadFile(selected)
			if err != nil {
				t.Fatal(err)
			}
			img, format, err := image.Decode(bytes.NewReader(data))
			wantFormat := "jpeg"
			if strings.EqualFold(ext, ".png") {
				wantFormat = "png"
			}
			if err != nil || format != wantFormat || img.Bounds() != image.Rect(0, 0, 3, 4) {
				t.Fatalf("Saved file is not a complete %s image: format %q, error %v", wantFormat, format, err)
			}
			if !h.tt.HasText(zh.LibraryCoverSaved()) || h.notices != 1 {
				t.Fatalf("Save success notice %q was not shown; got %d notices", h.message, h.notices)
			}
			files, err := os.ReadDir(dir)
			if err != nil || len(files) != 1 || files[0].Name() != filepath.Base(selected) {
				t.Fatalf("Wrote files outside the user-selected path: %v, error %v", files, err)
			}
		})
	}
}

func TestCoverActionsCancelSaveDoesNotFetchOrWrite(t *testing.T) {
	h := newCoverActionHarness(t, nil)
	var fetches atomic.Int32
	h.a.fetch = func(context.Context, string) ([]byte, error) {
		fetches.Add(1)
		return nil, errors.New("不该下载")
	}
	h.a.saveDialog = func(mygo.SaveDialogOptions) (string, error) { return "", nil }
	h.click(t, "保存封面")
	h.complete(t)
	if fetches.Load() != 0 || h.notices != 0 {
		t.Fatalf("Canceling still downloaded the cover or showed a notice: %d downloads, notices %q", fetches.Load(), h.message)
	}
}

func TestCoverActionsWaitsForSaveSelection(t *testing.T) {
	h := newCoverActionHarness(t, coverTestImage(t, "png"))
	selected := filepath.Join(t.TempDir(), "选择后才写.png")
	opened, selectedPath := make(chan struct{}), make(chan string, 1)
	defer close(selectedPath)
	var fetches atomic.Int32
	fetch := h.a.fetch
	h.a.fetch = func(ctx context.Context, path string) ([]byte, error) {
		fetches.Add(1)
		return fetch(ctx, path)
	}
	h.a.saveDialog = func(mygo.SaveDialogOptions) (string, error) {
		close(opened)
		return <-selectedPath, nil
	}
	h.click(t, "保存封面")
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("Save dialog did not open")
	}
	h.tt.Frame()
	if _, err := os.Stat(selected); !errors.Is(err, os.ErrNotExist) || fetches.Load() != 0 {
		t.Fatal("The image was downloaded or written before the user selected a path")
	}
	selectedPath <- selected
	h.complete(t)
	if _, err := os.Stat(selected); err != nil || !h.tt.HasText(zh.LibraryCoverSaved()) {
		t.Fatalf("The file was not saved after the user selected a path: error %v, notices %q", err, h.message)
	}
}

func TestCoverActionsSaveFailuresPreserveExistingFile(t *testing.T) {
	for _, tc := range []struct {
		name, ext, message  string
		data                []byte
		dialogErr, fetchErr error
	}{
		{name: "对话框错误", ext: ".png", dialogErr: errors.New("系统错误"), message: zh.LibraryCoverDialogFailed()},
		{name: "未知扩展名", ext: ".exe", message: zh.LibraryCoverExtensionRequired()},
		{name: "没有扩展名", ext: "", message: zh.LibraryCoverExtensionRequired()},
		{name: "下载错误", ext: ".png", fetchErr: errors.New("不得显示的内部请求信息"), message: zh.LibraryCoverDownloadFailed()},
		{name: "错误页", ext: ".png", data: []byte("<html>错误</html>"), message: zh.LibraryCoverDecodeFailed()},
		{name: "损坏图片", ext: ".png", data: coverTestImage(t, "png")[:40], message: zh.LibraryCorruptCover()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCoverActionHarness(t, tc.data)
			selected := filepath.Join(t.TempDir(), "已有文件"+tc.ext)
			if err := os.WriteFile(selected, []byte("原来的内容"), 0o600); err != nil {
				t.Fatal(err)
			}
			h.a.saveDialog = func(mygo.SaveDialogOptions) (string, error) { return selected, tc.dialogErr }
			h.a.fetch = func(context.Context, string) ([]byte, error) { return tc.data, tc.fetchErr }
			h.click(t, "保存封面")
			h.complete(t)
			data, err := os.ReadFile(selected)
			if err != nil || string(data) != "原来的内容" {
				t.Fatalf("A failed operation overwrote an existing file: %q, error %v", data, err)
			}
			if !strings.Contains(h.message, tc.message) || strings.Contains(h.message, "内部请求信息") {
				t.Fatalf("Failure notice %q should contain %q", h.message, tc.message)
			}
		})
	}
}

func TestCoverActionsWriteFailure(t *testing.T) {
	h := newCoverActionHarness(t, coverTestImage(t, "png"))
	selected := filepath.Join(t.TempDir(), "目录.png")
	if err := os.Mkdir(selected, 0o700); err != nil {
		t.Fatal(err)
	}
	h.a.saveDialog = func(mygo.SaveDialogOptions) (string, error) { return selected, nil }
	h.click(t, "保存封面")
	h.complete(t)
	if !strings.Contains(h.message, zh.LibraryCoverSaveFailed()) {
		t.Fatalf("File write failure was not reported: %q", h.message)
	}
}

func TestCoverActionsCopyImageRepresentations(t *testing.T) {
	for _, format := range []string{"png", "jpeg", "gif", "bmp"} {
		t.Run(format, func(t *testing.T) {
			h := newCoverActionHarness(t, coverTestImage(t, format))
			var fetches atomic.Int32
			fetch := h.a.fetch
			h.a.fetch = func(ctx context.Context, path string) ([]byte, error) {
				fetches.Add(1)
				if path != "/cover" {
					t.Errorf("Original cover was not fetched again: %q", path)
				}
				return fetch(ctx, path)
			}
			h.tt.SetClipboard("原来的文字")
			h.click(t, "复制图片")
			apply := h.workResult(t)
			if h.tt.Clipboard() != "原来的文字" {
				t.Fatal("Background job wrote directly to the clipboard")
			}
			apply()
			h.tt.Frame()
			data := h.tt.ClipboardData()
			if !slices.Equal(data.Formats(), []transfer.Format{transfer.PNG}) {
				t.Fatalf("Clipboard does not contain just an image representation: %v", data.Formats())
			}
			encoded, err := data.Read(transfer.PNG)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(encoded))
			if err != nil || img.Bounds() != image.Rect(0, 0, 3, 4) {
				t.Fatalf("Copied image did not retain its original dimensions: error %v", err)
			}
			r, g, b, alpha := img.At(1, 1).RGBA()
			if r <= g || g <= b || alpha != 0xffff {
				t.Fatalf("Copying lost image content: %d %d %d %d", r, g, b, alpha)
			}
			if h.tt.Clipboard() != "" || !h.tt.HasText(zh.LibraryCopiedImage()) {
				t.Fatalf("Copied text or failed to show a success notice: %q", h.message)
			}
			h.tt.Advance(time.Second)
			if fetches.Load() != 1 || h.notices != 1 {
				t.Fatal("Rebuilding the UI repeated the copy operation")
			}
		})
	}
}

func TestCoverActionsCopyFailurePreservesClipboard(t *testing.T) {
	h := newCoverActionHarness(t, []byte("不是图片"))
	h.tt.SetClipboard("保留原内容")
	h.click(t, "复制图片")
	h.complete(t)
	if h.tt.Clipboard() != "保留原内容" || !strings.Contains(h.message, zh.LibraryCoverDecodeFailed()) {
		t.Fatalf("Unexpected clipboard or notice after a failed copy: %q, %q", h.tt.Clipboard(), h.message)
	}
}

func TestCoverActionsMissingCoverOrSession(t *testing.T) {
	for _, tc := range []struct {
		name, path, message string
		fetch               func(context.Context, string) ([]byte, error)
	}{
		{name: "没有封面", path: "", message: zh.LibraryCoverNoURL()},
		{name: "没有会话", path: "/cover", message: zh.LibraryCoverNoSource()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCoverActionHarness(t, nil)
			h.a.fetch = tc.fetch
			h.a.copy(h.ui, tc.path)
			h.complete(t)
			if !strings.Contains(h.message, tc.message) {
				t.Fatalf("Notice %q should contain %q", h.message, tc.message)
			}
		})
	}
}

func TestCoverActionsUseSelectedLanguage(t *testing.T) {
	h := newCoverActionHarness(t, nil)
	h.a.messages = locales.In("en")
	h.a.fetch = nil
	en := locales.In("en")
	if _, err := h.a.load("/cover"); err == nil || errorDetail(en, err) != "Connect to the server before loading covers." {
		t.Fatalf("English cover error: %v", err)
	}
	if _, err := h.a.load(""); err == nil || errorDetail(en, err) != "This manga has no usable cover." {
		t.Fatalf("English missing-image error: %v", err)
	}
	if got := coverFileNameIn(locales.In("en"), "Moon Rabbit"); got != "Cover-Moon Rabbit.png" {
		t.Fatalf("English cover filename: %q", got)
	}
}

func TestCoverActionsFetchDoesNotBlockUI(t *testing.T) {
	data := coverTestImage(t, "png")
	h := newCoverActionHarness(t, data)
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	h.a.fetch = func(ctx context.Context, path string) ([]byte, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return data, nil
	}
	h.click(t, "复制图片")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("Background download did not start")
	}
	h.tt.Frame()
	h.cancel()
	h.complete(t)
	if h.notices != 0 || len(h.tt.ClipboardData().Items()) != 0 {
		t.Fatal("A canceled job returned notices or clipboard data")
	}
}

func TestCoverActionsCancelledSessionDoesNotWrite(t *testing.T) {
	for _, phase := range []string{"开始前", "对话框中", "下载中", "复制完成后"} {
		t.Run(phase, func(t *testing.T) {
			data := coverTestImage(t, "png")
			h := newCoverActionHarness(t, data)
			selected := filepath.Join(t.TempDir(), "封面.png")
			h.a.saveDialog = func(mygo.SaveDialogOptions) (string, error) {
				if phase == "对话框中" {
					h.cancel()
				}
				return selected, nil
			}
			h.a.fetch = func(context.Context, string) ([]byte, error) {
				if phase == "下载中" {
					h.cancel()
				}
				return data, nil
			}
			if phase == "开始前" {
				h.cancel()
			}
			if phase == "复制完成后" {
				h.tt.SetClipboard("原来的文字")
				h.click(t, "复制图片")
				apply := h.workResult(t)
				h.cancel()
				apply()
				if h.tt.Clipboard() != "原来的文字" {
					t.Fatal("A late result from the old session changed the clipboard")
				}
			} else {
				h.click(t, "保存封面")
				h.complete(t)
			}
			if _, err := os.Stat(selected); !errors.Is(err, os.ErrNotExist) || h.notices != 0 {
				t.Fatalf("A file or notice remained after cancellation: file error %v, notices %q", err, h.message)
			}
		})
	}
}

func TestCoverFileNameIsWindowsSafe(t *testing.T) {
	for _, title := range []string{"", " . ", `../虚构:作品<>"\|?*`, "CON", "AUX.txt", "作品\x00\n名", strings.Repeat("漫", 200)} {
		name := coverFileName(title)
		if filepath.Base(name) != name || strings.ContainsAny(name, `<>:"/\|?*`+"\x00\r\n") ||
			!strings.HasSuffix(name, ".png") || len([]rune(name)) > 87 {
			t.Errorf("Suggested filename is unsafe or too long: %q", name)
		}
		stem, _, _ := strings.Cut(name, ".")
		if slices.Contains([]string{"CON", "AUX", "PRN", "NUL", "COM1", "LPT1"}, strings.ToUpper(stem)) {
			t.Errorf("Suggested filename uses a reserved Windows name: %q", name)
		}
	}
}

func TestOpenMangaURLOnlyOpensHTTPAndHTTPS(t *testing.T) {
	var open func(string)
	tt := ui.NewTester(func() {
		open = ui.Current().OpenURL
	}, float32(100), float32(100))
	tt.Frame()
	for _, raw := range []string{"https://example.invalid/作品?id=7#top", "http://example.invalid:8080/manga/2", "HTTPS://example.invalid/"} {
		if err := openMangaURL(raw, open); err != nil {
			t.Fatalf("Rejected valid URL %q: %v", raw, err)
		}
	}
	if len(tt.OpenedURLs()) != 3 {
		t.Fatalf("URL was not handed to the browser: %v", tt.OpenedURLs())
	}
	for _, raw := range []string{
		"", " \t ", "/manga/1", "//example.invalid/1", "file:///C:/test.exe", `C:\test.exe`, `\\host\test.exe`,
		"javascript:alert(1)", "mailto:test@example.invalid", "ftp://example.invalid/", "https://", "https:///manga/1",
		"https://:80/", "https:example.invalid", "https://example.invalid/a b", "https://example.invalid/\n",
		"https://example.invalid:65536/", "https://example.invalid:0/", "https://example.invalid:abc/",
		"https://example.invalid/\x00", `https://example.invalid\test`, "https://name:password@example.invalid/",
	} {
		if err := openMangaURL(raw, open); err == nil {
			t.Errorf("Invalid URL was accepted: %q", raw)
		}
	}
	if len(tt.OpenedURLs()) != 3 {
		t.Fatalf("Unsafe URL was handed to the browser: %v", tt.OpenedURLs())
	}
}

// A reader filename starts with the title. A title starting with NUL. makes Windows treat the whole name as the NUL device.
// Eighty four-byte characters, such as emoji, exceed macOS's 255-byte UTF-8 limit.
func TestSafeFileNameAvoidsReservedStemsAndByteLimit(t *testing.T) {
	m := locales.In("")
	for _, title := range []string{"NUL.虚构", "con .作品", "Aux", "COM1.x", "lpt9", "COM¹.x", "CONIN$"} {
		name := safeFileName(m.ReaderSaveName(title, "第1话", 1), "页面") + ".png"
		if isWindowsDevice(name) {
			t.Errorf("Suggested filename %q is a Windows device name", name)
		}
		if name := safeFileName(title, "页面") + ".png"; isWindowsDevice(name) {
			t.Errorf("Suggested filename %q is a Windows device name", name)
		}
	}
	// Check the prefixed cover name as a whole: Cover-NUL.png is valid and should not collide with the cover for _NUL.
	en := locales.In("en")
	for title, want := range map[string]string{"NUL": "Cover-NUL.png", "_NUL": "Cover-_NUL.png"} {
		if got := coverFileNameIn(en, title); got != want {
			t.Errorf("Suggested cover filename for %q = %q, want %q", title, got, want)
		}
	}
	for _, title := range []string{"NUL", "con .作品", "COM¹"} {
		if name := coverFileNameIn(m, title); isWindowsDevice(name) || strings.HasPrefix(name, "_") {
			t.Errorf("Suggested cover filename %q is not a device name and should not need an underscore", name)
		}
	}
	for _, ok := range []string{"CONSOLE.png", "COM10.png", "NULL 第1页.png", "作品 CON.png"} {
		if isWindowsDevice(ok) {
			t.Errorf("%q was incorrectly treated as a device name", ok)
		}
	}
	for _, title := range []string{strings.Repeat("😀", 100), strings.Repeat("漫", 70) + strings.Repeat("😀", 20)} {
		for _, name := range []string{coverFileName(title), safeFileName(title, "页面") + ".avif"} {
			if len(name) > 255 || !utf8.ValidString(name) {
				t.Errorf("Suggested filename has %d bytes and exceeds the macOS limit of 255 bytes or truncates a character: %q", len(name), name)
			}
		}
	}
	// Apply the byte limit to the whole filename rather than clipping the title at safeNameBytes first:
	// Two titles differing only by a letter after 60 emoji fit with prefix and extension and should not collide.
	for _, loc := range []string{"en", "zh-Hans"} {
		lm := locales.In(loc)
		emoji := strings.Repeat("😀", 60)
		a, b := coverFileNameIn(lm, emoji+"A"), coverFileNameIn(lm, emoji+"B")
		if a == b || len(a) > 255 || len(b) > 255 {
			t.Errorf("%s: two titles differing only at the end yielded %q and %q (%d and %d bytes)", loc, a, b, len(a), len(b))
		}
		for _, title := range []string{strings.Repeat("😀", 100), strings.Repeat("漫", 70) + strings.Repeat("😀", 20)} {
			if name := coverFileNameIn(lm, title); len(name) > 255 || !utf8.ValidString(name) || !strings.HasSuffix(name, ".png") {
				t.Errorf("%s: suggested cover filename has %d bytes and exceeds the limit, truncates a character, or lost its extension: %q", loc, len(name), name)
			}
		}
	}
	if got := safeFileName(strings.Repeat("漫", 80), ""); got != strings.Repeat("漫", 80) {
		t.Errorf("A title of 80 Chinese characters should not be shortened further; got %d characters", len([]rune(got)))
	}
}

// Check the part before the first dot after trimming trailing spaces, as Windows does.
func isWindowsDevice(name string) bool {
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	devices := []string{"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$"}
	for _, p := range []string{"COM", "LPT"} {
		for _, d := range []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³"} {
			devices = append(devices, p+d)
		}
	}
	return slices.Contains(devices, stem)
}

// Clip a long manga title rather than the page number so two pages still have distinct names within the limit.
func TestSavePageNameKeepsPageNumber(t *testing.T) {
	for _, title := range []string{strings.Repeat("😀", 60), strings.Repeat("长", 90)} {
		one := safeFileName(savePageName(zh, title, "1", 1), "x")
		two := safeFileName(savePageName(zh, title, "1", 2), "x")
		if one == two {
			t.Fatalf("The suggested filenames for the two pages are identical: %q", one)
		}
		for i, name := range []string{one, two} {
			if !strings.HasSuffix(name, zh.ReaderSaveName("", "", i+1)[2:]) || len(name)+len(".png") > 255 {
				t.Fatalf("Suggested filename lost the page number or exceeded the byte limit (%d bytes): %q", len(name), name)
			}
		}
	}
	if got := savePageName(zh, "短书名", "第1话", 3); got != zh.ReaderSaveName("短书名", "第1话", 3) {
		t.Fatalf("A short filename should not be truncated: %q", got)
	}
}

// Keep some manga title even for a long chapter name so identically named chapters in different manga do not collide.
func TestSavePageNameKeepsTitleWithLongChapter(t *testing.T) {
	chapter := strings.Repeat("😀", 59)
	for _, m := range []locales.Messages{zh, locales.In("en")} {
		a := safeFileName(savePageName(m, "A", chapter, 1), "x")
		b := safeFileName(savePageName(m, "B", chapter, 1), "x")
		if a == b || !strings.HasPrefix(a, "A ") || !strings.HasPrefix(b, "B ") {
			t.Fatalf("The suggested filenames for page 1 of two manga should include their respective titles: %q / %q", a, b)
		}
		for _, name := range []string{a, b} {
			if !strings.HasSuffix(name, m.ReaderSaveName("", "", 1)[2:]) || len(name)+len(".png") > 255 {
				t.Fatalf("Suggested filename lost the page number or exceeded the byte limit (%d bytes): %q", len(name), name)
			}
		}
	}
}

// Truncation work should not grow with the server title length. The old code rebuilt the whole name per removed character.
func TestSavePageNameBoundedWork(t *testing.T) {
	title, chapter := strings.Repeat("长", 20000), strings.Repeat("话", 20000)
	allocs := testing.AllocsPerRun(1, func() { savePageName(zh, title, chapter, 1) })
	if allocs > 2000 {
		t.Fatalf("Truncating an exceptionally long filename took %.0f allocations; the work grows with title length", allocs)
	}
	if name := savePageName(zh, title, chapter, 1); utf8.RuneCountInString(name) > 80 || len(name) > safeNameBytes {
		t.Fatalf("Truncated filename exceeds the limit: %d characters, %d bytes", utf8.RuneCountInString(name), len(name))
	}
}

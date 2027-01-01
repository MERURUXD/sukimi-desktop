package app

import (
	"bytes"
	"cmp"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestNextToRead(t *testing.T) {
	ch := func(id int, read bool, lastPage int, at int64) chapter {
		return chapter{id: id, read: read, lastPage: lastPage, lastReadAt: at}
	}
	cases := []struct {
		name     string
		chapters []chapter
		lastRead int
		want     int
		verb     string
		action   detailReadAction
	}{
		{"没有章节", nil, 0, -1, "", detailReadActionNone},
		{"从没读过", []chapter{ch(1, false, 0, 0), ch(2, false, 0, 0)}, 1, 0, zh.DetailReadStart(), detailReadActionStart},
		{"服务端给了最近阅读但没读过", []chapter{ch(1, false, 0, 0), ch(2, false, 0, 0)}, 2, 0, zh.DetailReadStart(), detailReadActionStart},
		{"读到一半", []chapter{ch(1, true, 0, 5), ch(2, false, 3, 9)}, 2, 1, zh.CommonContinueReading(), detailReadActionContinue},
		{"读完一话接下一话", []chapter{ch(1, true, 0, 5), ch(2, false, 0, 0), ch(3, false, 0, 0)}, 1, 1, zh.CommonContinueReading(), detailReadActionContinue},
		{"上次读的后面都读完了，回到第一话未读", []chapter{ch(1, false, 0, 0), ch(2, true, 0, 5)}, 2, 0, zh.CommonContinueReading(), detailReadActionContinue},
		{"手动标过已读", []chapter{ch(1, true, 0, 0), ch(2, false, 0, 0)}, 0, 1, zh.CommonContinueReading(), detailReadActionContinue},
		{"全读完", []chapter{ch(1, true, 0, 5), ch(2, true, 0, 6)}, 2, 0, zh.DetailReadRestart(), detailReadActionRestart},
	}
	for _, c := range cases {
		i, action := nextToReadAction(c.chapters, c.lastRead)
		verb := detailReadLabel(locales.In("zh-Hans"), action)
		if i != c.want || action != c.action || verb != c.verb {
			t.Errorf("%s: got %d %v %q, want %d %v %q",
				c.name, i, action, verb, c.want, c.action, c.verb)
		}
	}
}

func TestDetailLocalizedMessagesAndDates(t *testing.T) {
	en := locales.In("en")
	if got := en.DetailChapterSummary(1, 1); got != "1 chapter · 1 unread" {
		t.Errorf("unexpected singular chapter text: %q", got)
	}
	if got := en.DetailChapterSummary(2, 2); got != "2 chapters · 2 unread" {
		t.Errorf("unexpected plural chapter text: %q", got)
	}
	if got := en.DetailPickSelected(1); got != "1 chapter selected" {
		t.Errorf("unexpected single-selection count: %q", got)
	}
	if got := en.DetailPickSelected(3); got != "3 chapters selected" {
		t.Errorf("unexpected multiple-selection count: %q", got)
	}

	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.Local)
	thisYear := time.Date(2026, 3, 4, 12, 0, 0, 0, time.Local)
	otherYear := time.Date(2025, 3, 4, 12, 0, 0, 0, time.Local)
	current := chapterDate(en, thisYear.Unix(), now)
	older := chapterDate(en, otherYear.Unix(), now)
	if current == "" || strings.Contains(current, "2026") {
		t.Errorf("A date in the current year should omit the year; got %q", current)
	}
	if !strings.Contains(older, "2025") {
		t.Errorf("A date from a past year should include the year; got %q", older)
	}
	if got := chapterDate(locales.In("zh-Hans"), otherYear.Unix(), now); got != "2025-03-04" {
		t.Errorf("The shortDate output shared by the offline module changed: %q", got)
	}
}

func TestDetailHeaderHeightIsFixed(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	where := func() (button, head float32) {
		h.tt.Frame()
		h.tt.Frame()
		b, ok1 := h.tt.Find(zh.DetailMoreActions())
		c, ok2 := h.tt.Find(zh.DetailFilterChapters())
		if !ok1 || !ok2 {
			t.Fatalf("Could not find the button or chapter heading; visible text: %q", h.tt.Texts())
		}
		return b.Y, c.Y
	}
	b0, c0 := where()
	d := h.a.detail
	d.m.title = "短"
	d.desc = "一句话。"
	b1, c1 := where()
	d.m.title = strings.Repeat("很长很长的书名", 12)
	d.desc = strings.Repeat("很长的简介，", 200)
	b2, c2 := where()
	if b0 != b1 || b1 != b2 || c0 != c1 || c1 != c2 {
		t.Errorf("The header height changed with its content: button %v %v %v, chapter heading %v %v %v", b0, b1, b2, c0, c1, c2)
	}
}

func TestDetailEnglishViewAndActions(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.tt.SetLocale("en")
	h.click("虚构作品 1")
	h.until("English detail page", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()

	for _, want := range []string{
		"Manga · Ongoing",
		"Chapters",
		"3 chapters · 2 unread",
		"All 3",
		"Unread 2",
		"Downloaded",
		"Bookmarked",
		"Continue reading · 第 2 话",
		"第 3 话 · Unread",
		"第 1 话 · Read",
		"第 2 话 · Read to page 3",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("English details page is missing %q; visible text: %q", want, h.tt.Texts())
		}
	}
	for _, label := range []string{"Filter chapters", "Search tag 奇幻"} {
		if _, ok := h.tt.Find(label); !ok {
			t.Errorf("English details page is missing the accessible label %q", label)
		}
	}

	h.click("More actions")
	for _, want := range []string{"Migrate to another source…", "Refresh details and chapters", "Open in browser"} {
		if !h.tt.HasText(want) {
			t.Errorf("English More menu is missing %q; menu: %q", want, h.tt.Texts())
		}
	}
}

func makeTestPNG(t *testing.T, fill func(x, y int) color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 96))
	for y := range 96 {
		for x := range 64 {
			img.SetRGBA(x, y, fill(x, y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCoverPalette(t *testing.T) {
	whiteImg := image.NewRGBA(image.Rect(0, 0, 48, 48))
	for y := range 48 {
		for x := range 48 {
			whiteImg.SetRGBA(x, y, color.RGBA{250, 248, 245, 255})
		}
	}
	pal := coverPalette(whiteImg)
	if !pal.ok {
		t.Fatal("A near-white monochrome cover did not yield a four-color palette")
	}
	var sum float32
	for i := range 4 {
		sum += pal.weights[i]
		l := flowLuma([3]float64{float64(pal.colors[i][0]), float64(pal.colors[i][1]), float64(pal.colors[i][2])})
		if i < 3 && l > maxFlowLuma+0.02 {
			t.Errorf("color %d luminance %v exceeds the upper limit %v", i, l, maxFlowLuma)
		}
	}
	if sum < 0.99 || sum > 1.01 {
		t.Errorf("palette weights should sum to approximately 1; got %v", sum)
	}
	l0 := flowLuma([3]float64{float64(pal.colors[0][0]), float64(pal.colors[0][1]), float64(pal.colors[0][2])})
	l3 := flowLuma([3]float64{float64(pal.colors[3][0]), float64(pal.colors[3][1]), float64(pal.colors[3][2])})
	if l3-l0 < 0.29 {
		t.Errorf("luminance range is too small: %v (%v to %v)", l3-l0, l0, l3)
	}

	quadImg := image.NewRGBA(image.Rect(0, 0, 48, 48))
	quads := [4]color.RGBA{
		{220, 60, 70, 255},
		{35, 175, 165, 255},
		{45, 70, 190, 255},
		{235, 185, 45, 255},
	}
	for y := range 48 {
		for x := range 48 {
			q := 0
			if x >= 24 {
				q += 1
			}
			if y >= 24 {
				q += 2
			}
			quadImg.SetRGBA(x, y, quads[q])
		}
	}
	qpal := coverPalette(quadImg)
	if !qpal.ok {
		t.Fatal("A four-color cover did not yield a palette")
	}
	for i := range 3 {
		la := flowLuma([3]float64{float64(qpal.colors[i][0]), float64(qpal.colors[i][1]), float64(qpal.colors[i][2])})
		lb := flowLuma([3]float64{float64(qpal.colors[i+1][0]), float64(qpal.colors[i+1][1]), float64(qpal.colors[i+1][2])})
		if la > lb+1e-4 {
			t.Errorf("The four-color palette is not sorted by increasing luminance: [%d]=%v > [%d]=%v", i, la, i+1, lb)
		}
	}

	empty := image.NewRGBA(image.Rect(0, 0, 16, 16))
	if coverPalette(empty).ok {
		t.Error("A fully transparent image should not yield a four-color palette")
	}
}

func backdropSignature(img *image.RGBA) [12]uint32 {
	// Sample background areas outside the text and large cover.
	var sig [12]uint32
	rects := [4]image.Rectangle{
		image.Rect(580, 60, 660, 120),
		image.Rect(780, 80, 880, 160),
		image.Rect(680, 140, 760, 220),
		image.Rect(880, 180, 960, 260),
	}
	for i, r := range rects {
		var sr, sg, sb uint32
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				c := img.RGBAAt(x, y)
				sr += uint32(c.R)
				sg += uint32(c.G)
				sb += uint32(c.B)
			}
		}
		sig[i*3+0], sig[i*3+1], sig[i*3+2] = sr, sg, sb
	}
	return sig
}

func TestDetailBackdropFlowsAndPauses(t *testing.T) {
	heavyTest(t)
	// Run the flowing shader only where backdropSignature and the scrolled-out assertion sample it, avoiding full-page 1000×700 CPU rendering.
	sampleGlassClips(t,
		ui.Rect{X: 580, Y: 60, W: 80, H: 60},
		ui.Rect{X: 780, Y: 80, W: 100, H: 80},
		ui.Rect{X: 680, Y: 140, W: 80, H: 80},
		ui.Rect{X: 880, Y: 180, W: 80, H: 80},
		ui.Rect{X: 2, Y: 80, W: 1, H: 1},
		ui.Rect{X: 2, Y: 200, W: 1, H: 1},
	)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 40
	quadPNG := makeTestPNG(t, func(x, y int) color.RGBA {
		switch {
		case x < 32 && y < 48:
			return color.RGBA{230, 65, 80, 255}
		case x >= 32 && y < 48:
			return color.RGBA{30, 185, 175, 255}
		case x < 32 && y >= 48:
			return color.RGBA{55, 75, 210, 255}
		default:
			return color.RGBA{240, 185, 45, 255}
		}
	})
	h.fake.CoverImage = func(int) []byte { return quadPNG }
	h.connect()
	h.until("library and covers", func() bool { return len(h.a.mangas) > 0 && h.a.mangas[0].image != nil })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()

	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Advance(600 * time.Millisecond)

	t0 := h.a.detail.flowTime
	sig0 := backdropSignature(h.tt.Image())
	h.tt.Advance(1500 * time.Millisecond)
	t1 := h.a.detail.flowTime
	sig1 := backdropSignature(h.tt.Image())
	if t1 <= t0 {
		t.Fatalf("Backdrop animation time did not advance: %v to %v", t0, t1)
	}
	if sig1 == sig0 {
		t.Fatalf("Backdrop sample did not change after advancing %v seconds: %v", t1-t0, sig1)
	}

	h.tt.SetWindowActive(false)
	h.tt.Frame()
	tPause := h.a.detail.flowTime
	sigPause := backdropSignature(h.tt.Image())
	h.tt.Advance(1200 * time.Millisecond)
	if h.a.detail.flowTime != tPause || backdropSignature(h.tt.Image()) != sigPause {
		t.Fatalf("The backdrop kept moving after the window lost focus: %v to %v", tPause, h.a.detail.flowTime)
	}
	h.tt.SetWindowActive(true)
	h.tt.Frame()
	if h.a.detail.flowTime != tPause {
		t.Fatalf("The backdrop jumped on the first frame after the window returned to the foreground: %v to %v", tPause, h.a.detail.flowTime)
	}
	h.tt.Advance(800 * time.Millisecond)
	if h.a.detail.flowTime <= tPause {
		t.Fatalf("The backdrop animation did not resume when the window returned to the foreground: %v", h.a.detail.flowTime)
	}

	h.tt.SetWindowHidden(true)
	h.tt.Frame()
	tHide := h.a.detail.flowTime
	h.tt.Advance(1200 * time.Millisecond)
	if h.a.detail.flowTime != tHide {
		t.Fatalf("The backdrop kept moving after the window was hidden: %v to %v", tHide, h.a.detail.flowTime)
	}
	h.tt.SetWindowHidden(false)
	h.tt.Frame()
	h.tt.Advance(600 * time.Millisecond)
	if h.a.detail.flowTime <= tHide {
		t.Fatalf("The backdrop animation did not resume when the window became visible: %v", h.a.detail.flowTime)
	}

	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 1400, false, 0)
	h.tt.Advance(time.Second)
	h.until("background scrolled out of view", func() bool {
		return h.a.detail.list.state().Y() >= 720
	})
	scrolledImg := h.tt.Image()
	bgPix := scrolledImg.RGBAAt(2, 200)
	// At x=2 on the left, outside the sidebar's left inset, no list row covers the backdrop. Once it scrolls away, only the base color remains.
	if topLeft := scrolledImg.RGBAAt(2, 80); topLeft != bgPix {
		t.Fatalf("Scrolling down did not expose an unobstructed background color at the top left: %v vs %v", topLeft, bgPix)
	}
	if sigScroll := backdropSignature(scrolledImg); sigScroll == sig1 {
		t.Fatalf("The backdrop remained in the top sample area after scrolling down: %v", sigScroll)
	}
	tScroll := h.a.detail.flowTime
	h.tt.Advance(1200 * time.Millisecond)
	if h.a.detail.flowTime != tScroll {
		t.Fatalf("The backdrop kept moving after scrolling out of view: %v to %v", tScroll, h.a.detail.flowTime)
	}
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, -2000, false, 0)
	h.tt.Advance(time.Second)
	h.until("scroll back to top", func() bool {
		return h.a.detail.list.state().Y() == 0
	})
	tBack := h.a.detail.flowTime
	h.tt.Advance(600 * time.Millisecond)
	if h.a.detail.flowTime <= tBack {
		t.Fatalf("The backdrop animation did not resume after scrolling to the top: %v to %v", tBack, h.a.detail.flowTime)
	}
	if backImg := h.tt.Image(); backImg.RGBAAt(2, 80) == bgPix {
		t.Fatalf("The backdrop did not return to the top after scrolling back: %v", backImg.RGBAAt(2, 80))
	}

	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.tt.Frame()
	tReduced := h.a.detail.flowTime
	h.tt.Advance(1200 * time.Millisecond)
	if h.a.detail.flowTime != tReduced {
		t.Fatalf("The backdrop kept moving with Reduce Motion enabled: %v to %v", tReduced, h.a.detail.flowTime)
	}
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()

	h.openSettings(zh.SettingsTabLook())
	if h.tt.HasText("（还没做）") {
		t.Errorf("Appearance settings still show the not-implemented placeholder")
	}
	h.clickSettingControl(zh.SettingsFlowBackdrop())
	if h.a.cfg.flowBackdrop() {
		t.Fatal("The setting remained enabled after turning it off")
	}
	if reloaded := loadConfig(filepath.Dir(h.a.cfg.path)); reloaded.flowBackdrop() {
		t.Error("Disabling the animated details backdrop was not persisted")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to the detail page", func() bool { return h.a.shownDetail() != nil })
	tOff := h.a.detail.flowTime
	h.tt.Advance(riseDuration) // Wait for the page fade-in to finish before comparing stationary background pixels.
	sigOff := backdropSignature(h.tt.Image())
	h.tt.Advance(1200 * time.Millisecond)
	if h.a.detail.flowTime != tOff || backdropSignature(h.tt.Image()) != sigOff {
		t.Fatalf("The backdrop kept moving after turning the setting off: %v to %v", tOff, h.a.detail.flowTime)
	}

	h.openSettings(zh.SettingsTabLook())
	h.clickSettingControl(zh.SettingsFlowBackdrop())
	if !h.a.cfg.flowBackdrop() {
		t.Fatal("The setting remained disabled after turning it back on")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("details page reopened", func() bool { return h.a.shownDetail() != nil })
	h.tt.Advance(600 * time.Millisecond)
	if h.a.detail.flowTime <= tOff {
		t.Fatalf("The animated backdrop did not resume after re-enabling the setting: %v to %v", tOff, h.a.detail.flowTime)
	}
}

func TestDetailFlowShaderOnCPU(t *testing.T) {
	setForTest(t, &flowShaderOnCPU, true)

	pal := flowPalette{
		colors:  [4][3]float32{{0.15, 0.2, 0.45}, {0.7, 0.25, 0.3}, {0.2, 0.65, 0.6}, {0.72, 0.68, 0.25}},
		weights: [4]float32{0.25, 0.25, 0.25, 0.25},
		ok:      true,
	}
	render := func(ft float32) *image.RGBA {
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#0b0b0d"))).Draw(func(p *ui.Painter, box ui.Rect) {
				paintFlowShader(p, box, pal, ft, flowLook{alpha: 0.6, dark: true})
			})
		}, float32(120), float32(80))
		tt.Frame()
		return tt.Image()
	}
	a, b := render(0), render(2.5)
	var diff int
	for i := range a.Pix {
		d := int(a.Pix[i]) - int(b.Pix[i])
		if d < 0 {
			d = -d
		}
		if d > 4 {
			diff++
		}
	}
	if diff == 0 {
		t.Error("flowShader produced identical images at different times")
	}
}

// Muted text sits straight on the backdrop, so even covers of a single extreme color must leave it readable.
func TestDetailFlowKeepsTextReadable(t *testing.T) {
	const w, h = 96, 40
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for _, theme := range []*ui.Theme{lightTheme, darkTheme} {
		page := theme.Background
		worst, cover := 21.0, color.RGBA{}
		for i := range 27 {
			c := color.RGBA{uint8(i % 3 * 127), uint8(i / 3 % 3 * 127), uint8(i / 9 * 127), 255}
			solid := image.NewUniform(c)
			src := image.NewRGBA(image.Rect(0, 0, 8, 8))
			draw.Draw(src, src.Bounds(), solid, image.Point{}, draw.Src)
			pal := coverPalette(src)
			for ft := range 12 {
				paintFlowCPU(img, pal, float32(ft)*2.5, 1280.0/flowH, detailFlowLook(theme.Dark))
				for k := 0; k < len(img.Pix); k += 4 {
					if k/4/w*flowH/h < dragH+16 {
						continue // Above the text there are only glass controls.
					}
					px, under := img.Pix[k:k+4], 255-int(img.Pix[k+3])
					got := s.RGB(px[0]+uint8(int(page.R)*under/255), px[1]+uint8(int(page.G)*under/255), px[2]+uint8(int(page.B)*under/255))
					if r := contrastRatio(theme.TextMuted, got); r < worst {
						worst, cover = r, c
					}
				}
			}
		}
		t.Logf("dark=%v: lowest contrast %.2f with cover %v", theme.Dark, worst, cover)
		if worst < 3 {
			t.Errorf("dark=%v: muted text contrast falls to %.2f with cover %v", theme.Dark, worst, cover)
		}
	}
}

// The CPU fallback and the shader are written twice, so compare what they put on the page.
func TestDetailFlowCPUMatchesShader(t *testing.T) {
	setForTest(t, &flowShaderOnCPU, true)
	pal := flowPalette{
		colors:  [4][3]float32{{0.05, 0.06, 0.2}, {0.7, 0.25, 0.3}, {0.2, 0.65, 0.6}, {0.9, 0.8, 0.3}},
		weights: [4]float32{0.4, 0.2, 0.25, 0.15},
		ok:      true,
	}
	const w, h = 128, 80
	for _, look := range []flowLook{{alpha: 0.72, dark: true}, {alpha: 0.8}, {alpha: 1, full: true}} {
		page := uint8(255)
		if look.dark {
			page = 0
		}
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(page, page, page))).Draw(func(p *ui.Painter, box ui.Rect) {
				paintFlowShader(p, box, pal, 7.3, look)
			})
		}, float32(w), float32(h))
		tt.Frame()
		got := tt.Image()
		want := image.NewRGBA(image.Rect(0, 0, w, h))
		paintFlowCPU(want, pal, 7.3, float32(w)/h, look)
		for y := range h {
			for x := range w {
				g, c := got.RGBAAt(x, y), want.RGBAAt(x, y)
				under := int(page) * (255 - int(c.A)) / 255
				for k, d := range [3]int{int(g.R) - int(c.R) - under, int(g.G) - int(c.G) - under, int(g.B) - int(c.B) - under} {
					if d < -4 || d > 4 {
						t.Fatalf("%+v: channel %d at (%d,%d) differs by %d", look, k, x, y, d)
					}
				}
			}
		}
	}
}

// Capture the detail backdrop and its settings toggle: SUKIMI_UI_ARTIFACTS=/path/to/output go test ./internal/app -run DetailBackdropVisual
// SUKIMI_DEMO_DATA and SUKIMI_DEMO_WORK pick a demo cover. SUKIMI_DEMO_VIDEO=dark or light also records it at normal speed, which needs ffmpeg.
func TestDetailBackdropVisual(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	target := "虚构作品 1"
	if err := useDemoData(h.fake, cmp.Or(os.Getenv("SUKIMI_DEMO_DATA"), demoDataDir)); err == nil {
		target = cmp.Or(os.Getenv("SUKIMI_DEMO_WORK"), "超时空打工姬！")
	}
	h.fake.Chapters = 12
	h.tt.Resize(float32(1280), float32(800))
	h.connect()
	h.until("cover", func() bool { return len(h.a.mangas) > 0 && h.a.mangas[0].image != nil })
	h.click(target)
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.until("the cover's palette", func() bool { return h.a.detail.m.palette.ok })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Advance(600 * time.Millisecond)

	save := func(name string, withShader bool) {
		if withShader {
			setForTest(t, &flowShaderOnCPU, true)
			h.tt.Advance(40 * time.Millisecond)
			defer setForTest(t, &flowShaderOnCPU, false)
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	h.tt.SetDark(true)
	h.tt.Frame()
	save("detail-flow-dark-t0", true)
	h.tt.Advance(4 * time.Second)
	save("detail-flow-dark-t1", true)

	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 420, false, 0)
	h.tt.Advance(time.Second)
	save("detail-flow-dark-scrolled", true)
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, -600, false, 0)
	h.tt.Advance(time.Second)

	h.tt.SetDark(false)
	h.tt.Frame()
	save("detail-flow-light-t1", true)

	if theme := os.Getenv("SUKIMI_DEMO_VIDEO"); theme != "" {
		setForTest(t, &flowShaderOnCPU, true)
		h.tt.SetDark(theme == "dark")
		h.tt.Advance(time.Second)
		frames, n := t.TempDir(), 0
		rec := func(dur time.Duration) {
			for range int(dur / (32 * time.Millisecond)) {
				writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), h.tt.Image())
				n++
				h.tt.Advance(32 * time.Millisecond)
			}
		}
		rec(8 * time.Second)
		for _, dy := range []float32{420, -600} {
			h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, dy, false, 0)
			rec(time.Second)
		}
		out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25", // Each frame is 32 ms.
			"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, "detail-flow-"+theme+".mp4")).CombinedOutput()
		if err != nil {
			t.Fatalf("ffmpeg: %v: %s", err, out)
		}
	}

	h.openSettings(zh.SettingsTabLook())
	h.tt.Advance(300 * time.Millisecond)
	save("settings-look-flow-switch", false)
}

func TestDetailBackdropFade(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.motionOn()
	h.settle()
	base := h.tt.Image().RGBAAt(2, 100)
	strength := func(img *image.RGBA, y int) int { return colorGap(base, img.RGBAAt(2, y)) }
	h.click("虚构作品 1")
	h.tt.Advance(60 * time.Millisecond)
	enter := strength(h.tt.Image(), 100)
	h.tt.Advance(time.Second)
	settled := h.tt.Image()
	full := strength(settled, 100)
	lower, end := strength(settled, flowH/2), strength(settled, flowH-1)
	for y := flowH; y < settled.Bounds().Dy(); y += 8 {
		if got := strength(settled, y); got != 0 {
			t.Fatalf("The backdrop reaches the chapter list: color difference %d at y=%d", got, y)
		}
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(60 * time.Millisecond)
	exit := strength(h.tt.Image(), 100)
	h.tt.Advance(time.Second)
	returned := strength(h.tt.Image(), 100)
	if enter <= 0 || enter >= full || exit <= 0 || exit >= full || returned != 0 || lower <= end || end > 2 {
		t.Fatalf("backdrop color differences: entering %d, settled %d, exiting %d, returning %d, lower area %d, bottom edge %d", enter, full, exit, returned, lower, end)
	}

	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.click("虚构作品 1")
	if strength(h.tt.Image(), 100) == 0 {
		t.Fatal("The backdrop was not visible in the first frame with Reduce Motion enabled")
	}
	h.tt.Key(0, ui.KeyEscape)
	if strength(h.tt.Image(), 100) != 0 {
		t.Fatal("The backdrop lingered after navigating back with Reduce Motion enabled")
	}
}

// A source uploaded its chapters again, so each old upload stays in the list next to its replacement. Neither the next chapter of the
// source's own list nor the reader's next and previous chapters may lead to an old upload.
func TestSingleSourceSkipsReplacedUploads(t *testing.T) {
	state := func(read bool, page int, at int64) backend.ChapterState {
		return backend.ChapterState{Read: read, LastPage: page, LastReadAt: at}
	}
	stored := state(false, 6, 90)
	stored.Downloaded = true
	const start, resume, restart = detailReadActionStart, detailReadActionContinue, detailReadActionRestart
	for _, tc := range []struct {
		name   string
		states map[int]backend.ChapterState // 101–103 are the old uploads, 111–113 the new ones.
		last   int
		want   int
		action detailReadAction
	}{
		{"nothing read", nil, 0, 111, start},
		{"first replacement read", map[int]backend.ChapterState{111: state(true, 0, 90)}, 111, 112, resume},
		{"only old uploads unread", map[int]backend.ChapterState{111: state(true, 0, 80), 112: state(true, 0, 85), 113: state(true, 0, 90)}, 113, 111, restart},
		{"old upload finished last", map[int]backend.ChapterState{101: state(true, 0, 90)}, 101, 112, resume},
		{"old upload unfinished", map[int]backend.ChapterState{102: state(false, 6, 90)}, 102, 112, resume},
		{"old upload unfinished, replacement read", map[int]backend.ChapterState{102: state(false, 6, 90), 112: state(true, 0, 80)}, 102, 113, resume},
		{"old upload unfinished but downloaded", map[int]backend.ChapterState{102: stored}, 102, 102, resume},
	} {
		t.Run(tc.name, func(t *testing.T) {
			md := backend.MangaDetail{ID: 1, Title: "虚构星海", LastReadChapter: tc.last}
			for n := 1; n <= 3; n++ {
				name := fmt.Sprintf("第%d话", n)
				md.Chapters = append(md.Chapters,
					backend.Chapter{ID: 100 + n, Name: name, Missing: true, ChapterState: tc.states[100+n]},
					backend.Chapter{ID: 110 + n, Name: name, ChapterState: tc.states[110+n]})
			}
			d := &detail{m: &manga{id: 1}, asc: true}
			d.fill(md)
			a := &app{}
			i, action := d.nextToRead(a.chapterFiles())
			if i < 0 || d.chapters[i].id != tc.want || action != tc.action {
				t.Fatalf("index %d, action %v; want chapter %d, action %v", i, action, tc.want, tc.action)
			}
			next := tc.want
			if tc.action == restart {
				next = 0 // A restart is not flagged as the next chapter.
			}
			v := a.buildChapterView(d)
			if v.next != next || len(v.lines) != 6 {
				t.Errorf("list flags %d among %d rows; want %d among all 6", v.next, len(v.lines), next)
			}
		})
	}
}

func TestReaderStepsPastReplacedUploads(t *testing.T) {
	d := &detail{m: &manga{id: 1}}
	d.fill(backend.MangaDetail{ID: 1, Title: "虚构星海", Chapters: []backend.Chapter{
		{ID: 101, Name: "第1话", Missing: true}, {ID: 111, Name: "第1话"},
		{ID: 102, Name: "第2话", Missing: true}, {ID: 112, Name: "第2话"},
		{ID: 103, Name: "第3话", Missing: true}, // Withdrawn without a replacement, so it stays in the order.
		{ID: 114, Name: "第4话"}, {ID: 104, Name: "第4话", Missing: true},
	}})
	for _, tc := range []struct{ from, delta, want int }{
		{111, 1, 112}, {112, 1, 103}, {103, 1, 114}, {114, 1, 0},
		{114, -1, 103}, {103, -1, 112}, {112, -1, 111}, {111, -1, 0},
		{102, 1, 103}, {102, -1, 111}, {104, 1, 0},
	} {
		if to, ok := (step{d, tc.from}).beside(tc.delta); to.id != tc.want || ok != (tc.want != 0) {
			t.Errorf("from %d by %d: %d, %v; want %d", tc.from, tc.delta, to.id, ok, tc.want)
		}
	}
}

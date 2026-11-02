package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// reader 是打开的一话。images 只留当前页附近几张，翻远了就丢掉，免得长章节占满内存。
type reader struct {
	title   string
	pages   []string
	images  []*ui.Bitmap
	loading []bool
	errs    []string // 每页的失败原因；有原因就不自动重试，等用户点「重试」
	index   int

	// 顶栏在鼠标停下 barIdle 后隐藏，鼠标一动就出来
	barSince   time.Time
	barHovered bool
	px, py     float32
}

const barIdle = 3 * time.Second

const (
	preloadAhead = 3 // 往后预载几页
	keepBehind   = 2 // 往前留几页
)

func (a *app) openManga(m *manga) {
	s, ctx := a.session, a.sessionCtx
	a.busy, a.message = true, ""
	a.later(func() func() {
		chapters, err := api.MangaChapters(ctx, s, m.id)
		if err != nil {
			return func() { a.busy, a.message = false, "章节载入失败："+err.Error() }
		}
		nodes := chapters.Chapters.Nodes
		if len(nodes) == 0 {
			return func() { a.busy, a.message = false, "这部作品还没有章节" }
		}
		first := slices.MinFunc(nodes, func(x, y api.MangaChaptersChaptersChapterNodeListNodesChapterType) int {
			return x.SourceOrder - y.SourceOrder
		})
		pages, err := api.ChapterPages(ctx, s, first.Id)
		if err != nil {
			return func() { a.busy, a.message = false, "页面载入失败："+err.Error() }
		}
		p := pages.FetchChapterPages.Pages
		if len(p) == 0 {
			return func() { a.busy, a.message = false, "这一话没有页面" }
		}
		return func() {
			a.busy = false
			a.reader = &reader{
				title:   m.title + " · " + first.Name,
				pages:   p,
				images:  make([]*ui.Bitmap, len(p)),
				loading: make([]bool, len(p)),
				errs:    make([]string, len(p)),
			}
			a.screen = screenReader
			a.loadPages()
		}
	})
}

// loadPages 预载当前页前后几张，丢掉翻远了的。
func (a *app) loadPages() {
	r, s, ctx := a.reader, a.session, a.sessionCtx
	for i := range r.pages {
		if i < r.index-keepBehind || i > r.index+preloadAhead {
			r.images[i] = nil
			continue
		}
		if r.images[i] != nil || r.loading[i] || r.errs[i] != "" {
			continue
		}
		r.loading[i] = true
		path, i := r.pages[i], i
		a.later(func() func() {
			bmp, err := fetchPage(ctx, s, path)
			if err != nil {
				log.Printf("第 %d 页载入失败：%v", i+1, err)
			}
			return func() {
				if a.reader != r {
					return
				}
				r.loading[i] = false
				if err != nil {
					r.errs[i] = err.Error()
				} else if i >= r.index-keepBehind && i <= r.index+preloadAhead {
					r.images[i] = bmp
				}
			}
		})
	}
}

// fetchPage 下载并解码一页。大图解码放在后台，界面线程只接现成的位图，翻页才不卡。
func fetchPage(ctx context.Context, s *api.Session, path string) (*ui.Bitmap, error) {
	data, err := s.Fetch(ctx, path)
	if err != nil {
		return nil, err
	}
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		// 带上实际格式，分得清是坏图还是 mygo 不支持的格式（如 AVIF）
		return nil, fmt.Errorf("图片解不开（%s，%d 字节）：%w", sniff(data), len(data), err)
	}
	return bmp, nil
}

func sniff(data []byte) string {
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		return "ISO 媒体，品牌 " + string(data[8:12]) // AVIF / HEIC
	}
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0x0a {
		return "JPEG XL"
	}
	return http.DetectContentType(data)
}

func (a *app) retryPage() {
	r := a.reader
	r.errs[r.index] = ""
	a.loadPages()
}

func (a *app) turn(delta int) {
	r := a.reader
	if r == nil {
		return
	}
	r.index = max(0, min(len(r.pages)-1, r.index+delta))
	a.loadPages()
}

// closeReader 回到打开阅读器之前的那一栏。
func (a *app) closeReader() {
	a.reader, a.screen = nil, screenMain
}

func (a *app) readerView(c *ui.Context) {
	r := a.reader
	c.OnShortcut(0, ui.KeyRight, func() { a.turn(1) })
	c.OnShortcut(0, ui.KeyPageDown, func() { a.turn(1) })
	c.OnShortcut(0, ui.KeySpace, func() { a.turn(1) })
	c.OnShortcut(0, ui.KeyLeft, func() { a.turn(-1) })
	c.OnShortcut(0, ui.KeyPageUp, func() { a.turn(-1) })
	c.OnShortcut(0, ui.KeyEscape, a.closeReader)
	now := c.Now()
	if r.barSince.IsZero() {
		r.barSince = now
	}
	idle := now.Sub(r.barSince)
	showBar := idle < barIdle || r.barHovered
	if showBar && idle < barIdle {
		c.After(barIdle - idle)
	}
	page := ui.Box(c).Fill().Background(ui.RGB(20, 20, 20)).Children(func() {
		if img := r.images[r.index]; img != nil {
			ui.Image(c, img).Fill().Fit(ui.Contain).Label(fmt.Sprintf("第 %d 页", r.index+1))
		} else if msg := r.errs[r.index]; msg != "" {
			ui.Column(c).Fill().Center().Gap(12).Padding(80, 24).Children(func() {
				ui.Text(c, "这一页载入失败").TextColor(ui.RGB(240, 240, 240))
				ui.Text(c, msg).TextColor(ui.RGB(170, 170, 170)).Wrap().MaxWidth(560).TextAlign(ui.Center)
				ui.Button(c, "重试").OnClick(a.retryPage)
			})
		} else {
			ui.Column(c).Fill().Center().Children(func() { ui.Spinner(c) })
		}
		// 点左右两边翻页
		ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).WidthPercent(30).OnClick(func() { a.turn(-1) })
		ui.Box(c).Absolute().Right(0).Top(0).Bottom(0).WidthPercent(30).OnClick(func() { a.turn(1) })
		r.barHovered = false
		if !showBar {
			return
		}
		// 只有浮在图上的顶栏用玻璃
		bar := ui.Row(c).Absolute().Top(12).Left(12).Right(12).Padding(6, 12).Gap(12).Radius(20).AlignItems(ui.Center).
			Material(glass.Glass{Style: glass.Clear}).Children(func() {
			ui.Button(c, "返回").OnClick(a.closeReader)
			ui.Text(c, r.title).SingleLine().Grow(1)
			ui.Textf(c, "%d / %d", r.index+1, len(r.pages))
		})
		r.barHovered = bar.Hovered()
	})
	if x, y, over := page.PointerPosition(); over && (x != r.px || y != r.py) {
		r.px, r.py, r.barSince = x, y, now
		if !showBar {
			c.Invalidate()
		}
	}
}

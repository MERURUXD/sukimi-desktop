package main

import (
	"bytes"
	"image"
	"image/draw"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
)

// 封面在后台缩成小图后常驻内存，避免多尺寸切换或纹理回收后在界面线程重解码原图导致卡顿；总量受 coverBudget 限制。
const (
	// 比书库最宽的格子和详情页大封面（coverW）略宽，各处绘制均不到缩小一半，避免 mygo 生成更小一级缩放。
	coverThumbW = 256
	coverBudget = 192 << 20
	// 最近显示过的不驱逐，避免刚滚出视野就被释放后立刻重新下载。
	coverKeep = 5 * time.Second
)

type coverUse struct {
	seen  time.Time
	bytes int
}

func (a *app) cover(m *manga) *ui.Bitmap {
	a.wantCover(m)
	return m.image
}

// 首帧绘制前尚未拿到屏幕缩放（见 mainView），暂按 1.5 计算。
func (a *app) thumbPx() int {
	s := a.scale
	if s == 0 {
		s = 1.5
	}
	return int(coverThumbW*min(max(s, 1), 3) + 0.5)
}

func (a *app) coverLanded(bmp *ui.Bitmap, size int) {
	if bmp == nil {
		return
	}
	if a.covers == nil {
		a.covers = map[*ui.Bitmap]*coverUse{}
	}
	if old, ok := a.covers[bmp]; ok {
		a.coverBytes -= old.bytes
	}
	a.covers[bmp] = &coverUse{seen: a.now, bytes: size}
	a.coverBytes += size
	if a.coverBytes > coverBudget {
		a.trimCovers()
	}
}

// replaceCover 换掉一部作品的封面位图，并把旧位图从账上摘掉。
func (a *app) replaceCover(m *manga, bmp *ui.Bitmap, size int) {
	if old := m.image; old != nil && old != bmp {
		if u, ok := a.covers[old]; ok {
			a.coverBytes -= u.bytes
			delete(a.covers, old)
		}
	}
	m.image = bmp
	a.coverLanded(bmp, size)
}

// 清理至上限的 3/4，避免每次超限都触发驱逐。
// 先摘掉已经没有作品引用的账目（作品被丢弃），再按最久没看过的顺序驱逐。
func (a *app) trimCovers() {
	live := map[*ui.Bitmap]bool{}
	note := func(m *manga) {
		if m != nil && m.image != nil {
			live[m.image] = true
		}
	}
	for _, m := range a.mangas {
		note(m)
	}
	for _, m := range a.strays {
		note(m)
	}
	for _, m := range a.icons {
		note(m)
	}
	if a.detail != nil {
		note(a.detail.m)
	}
	if a.reader != nil {
		note(a.reader.d.m)
	}
	for bmp, u := range a.covers {
		if !live[bmp] {
			a.coverBytes -= u.bytes
			delete(a.covers, bmp)
		}
	}
	type entry struct {
		bmp *ui.Bitmap
		use *coverUse
	}
	var old []entry
	for bmp, u := range a.covers {
		if a.now.Sub(u.seen) > coverKeep {
			old = append(old, entry{bmp, u})
		}
	}
	slices.SortFunc(old, func(x, y entry) int { return x.use.seen.Compare(y.use.seen) })
	gone := map[*ui.Bitmap]bool{}
	for _, e := range old {
		if a.coverBytes <= coverBudget*3/4 {
			break
		}
		a.coverBytes -= e.use.bytes
		delete(a.covers, e.bmp)
		gone[e.bmp] = true
	}
	if len(gone) == 0 {
		return
	}
	drop := func(m *manga) {
		if m.image != nil && gone[m.image] {
			m.image, m.requested = nil, false
		}
	}
	for _, m := range a.mangas {
		drop(m)
	}
	for _, m := range a.strays {
		drop(m)
	}
	for _, m := range a.icons {
		drop(m)
	}
	if a.detail != nil {
		drop(a.detail.m)
	}
	if a.reader != nil {
		drop(a.reader.d.m)
	}
}

// 在后台 goroutine 中运行，避免阻塞界面线程。
func makeCover(data []byte, maxW int) (bmp *ui.Bitmap, size int, hue, sat float32, tinted bool, pal flowPalette, err error) {
	img, _, decodeErr := image.Decode(bytes.NewReader(data))
	if decodeErr != nil || exifOrientation(data) > 1 {
		// 标准库不支持的格式或带 EXIF 旋转标记的图片交给 mygo 解码（会自动转正）。
		// 它只能按最长边限制，取下面的最大高度：竖封面与主路一样，横图最多宽到 2 倍。
		if bmp, err = ui.DecodeBitmapScaled(data, 2*maxW); err != nil {
			return nil, 0, 0, 0, false, flowPalette{}, err
		}
		if decodeErr == nil {
			hue, sat, tinted = coverTint(img)
			pal = coverPalette(img)
		}
		w, h := bmp.Size()
		return bmp, 4 * w * h, hue, sat, tinted, pal, nil
	}
	hue, sat, tinted = coverTint(img)
	pal = coverPalette(img)
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	// 限制最大高度，避免长条图缩完仍占过多像素内存。
	if maxH := 2 * maxW; w > maxW || h > maxH {
		k := min(float64(maxW)/float64(w), float64(maxH)/float64(h))
		w, h = max(1, int(float64(w)*k+0.5)), max(1, int(float64(h)*k+0.5))
	}
	thumb := image.NewRGBA(image.Rect(0, 0, w, h))
	if w == b.Dx() && h == b.Dy() {
		draw.Draw(thumb, thumb.Bounds(), img, b.Min, draw.Src)
	} else {
		xdraw.CatmullRom.Scale(thumb, thumb.Bounds(), img, b, xdraw.Src, nil)
	}
	return ui.NewBitmap(thumb), 4 * w * h, hue, sat, tinted, pal, nil
}

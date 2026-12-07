package main

import (
	"image"
	"image/draw"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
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

// 封面载入动画对齐网页版 CoverImg：等待时一道斜向流光扫过占位，到了渐显；
// 进来时已在内存里的封面直接显示，不渐显。
const (
	shimmerPeriod = 1600 * time.Millisecond
	// 流光又慢又淡，约 30 帧足够：比 AnimationFrame 少一半整页重建，
	// 也不让 Tester 每次输入都在冻结时钟下连画 20 帧。
	shimmerStep = 33 * time.Millisecond
	coverFadeIn = 400 * time.Millisecond
)

type coverInKey struct{ id int }

// coverLoading 表示封面还在路上：有地址、没失败、取封面的 worker 在跑。
// worker 没启动或取失败时占位是静态的，否则流光会一直转下去。
func (a *app) coverLoading(m *manga) bool {
	return m.image == nil && m.path != "" && !m.coverFailed && a.coverJobs != nil
}

// coverShimmer 在封面框（须已 Clip）里画载入流光，减少动画时不画。
// 相位取全局时钟，同屏的占位一起扫，不各闪各的。
func (a *app) coverShimmer(box ui.Element) {
	c := ui.Current()
	w := box.LayoutBounds().W
	if a.reduceMotion || w <= 0 {
		return
	}
	// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
	c.After(shimmerStep)
	k := ui.EaseInOut(float32(a.now.UnixNano()%int64(shimmerPeriod)) / float32(shimmerPeriod))
	// 带宽 2.2 倍封面宽、亮带占中间 40%，从左边外面扫到右边外面（网页版 -192% → 72%）。
	glow := style.Palette.Text
	// TODO(mygo 1.0): .Width(2.2 * w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .LinearGradient(ui.LinearGradient{Angle: 105, Stops: []ui.GradientStop{{Color: glow.Alpha(0), At: 0.3}, {Color: glow.Alpha(0.07), At: 0.5}, {Color: glow.Alpha(0), At: 0.7}}}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.LinearGradient(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): an element's transform is attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate, s.Skew…, or s.Pose(s.Transform{…}), or ui.Transforms([]s.Transform{…}) in the order given); painting takes a ui.Matrix (p.Transform)
	ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0), style.Width(2.2*w), ui.GradientFill(ui.LinearGradient{Angle: 105, Stops: []ui.GradientStop{
		{Color: glow.Alpha(0), At: 0.3}, {Color: glow.Alpha(0.07), At: 0.5}, {Color: glow.Alpha(0), At: 0.7},
	}})).
		Transform(ui.Translation(lerp(-1.92, 0.72, k)*w, 0))
}

// coverArt 在封面框里画封面：有图时画图（等到的渐显、NSFW 按 show 模糊），还在路上时画流光，
// 都没有时什么也不画，留给调用方的底色或首字。box 须已 Clip，本函数在 box 的 Children 里调用。
// 返回画出的图，没图时为零值。
func (a *app) coverArt(box ui.Element, m *manga, show bool) ui.Element {
	img := a.cover(m)
	var target float32
	if img != nil {
		target = 1
	}
	// 键带作品 id：按位置复用的格子换了作品时不沿用上一部的进度。
	fade := box.AnimateTo(coverInKey{m.id}, target, ui.Animation{Duration: coverFadeIn, Ease: ui.EaseOut})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if img != nil {
		// TODO(mygo 1.0): .Opacity(fade) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Opacity(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		return a.nsfwImage(ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill)), m, show).Style(style.Opacity(fade))
	}
	if a.coverLoading(m) {
		a.coverShimmer(box)
	}
	return ui.Element{}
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
	if err := checkImagePixels(data); err != nil {
		return nil, 0, 0, 0, false, flowPalette{}, err
	}
	img, decodeErr := decodeImage(data)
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

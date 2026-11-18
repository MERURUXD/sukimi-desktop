package main

import (
	"bytes"
	"encoding/binary"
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
	if a.covers == nil {
		a.covers = map[*ui.Bitmap]*coverUse{}
	}
	a.covers[bmp] = &coverUse{seen: a.now, bytes: size}
	a.coverBytes += size
	if a.coverBytes > coverBudget {
		a.trimCovers()
	}
}

// 清理至上限的 3/4，避免每次超限都触发驱逐。
func (a *app) trimCovers() {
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
	if decodeErr != nil || exifTurned(data) {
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

// 检查 JPEG EXIF Orientation 是否要求旋转或镜像（值 2~8）。
func exifTurned(jpg []byte) bool {
	if len(jpg) < 4 || jpg[0] != 0xff || jpg[1] != 0xd8 {
		return false
	}
	for p := 2; p+4 <= len(jpg) && jpg[p] == 0xff; {
		marker, n := jpg[p+1], int(binary.BigEndian.Uint16(jpg[p+2:]))
		if marker == 0xda || n < 2 || p+2+n > len(jpg) { // 到图像数据了，或者段长不对
			return false
		}
		if seg := jpg[p+4 : p+2+n]; marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffTurned(seg[6:])
		}
		p += 2 + n
	}
	return false
}

func tiffTurned(t []byte) bool {
	if len(t) < 8 {
		return false
	}
	var order binary.ByteOrder = binary.BigEndian
	if t[0] == 'I' {
		order = binary.LittleEndian
	}
	at := int(order.Uint32(t[4:]))
	if at < 8 || at+2 > len(t) {
		return false
	}
	count := int(order.Uint16(t[at:]))
	for i := range count {
		e := at + 2 + 12*i
		if e+12 > len(t) {
			return false
		}
		if order.Uint16(t[e:]) == 0x0112 { // Orientation
			v := order.Uint16(t[e+8:])
			return v >= 2 && v <= 8
		}
	}
	return false
}

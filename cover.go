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

// 封面只留一份缩好的小图，像素一直放在内存里。
// 原来留的是原图：显示一秒后丢掉 CPU 里的像素，之后每换一种大小（书库格子 → 更新页小封面 → 详情页背景）、
// 或者滚走几秒显卡收回纹理再滚回来，mygo 都要在界面线程把原图重新解码一遍，一张二三十毫秒，滚动和进出详情就一卡一卡的。
// 小图在下载封面的后台 goroutine 里缩好，界面线程只剩上传；代价是每张多占几百 KB 内存，所以有总量上限（coverBudget）。
const (
	// 小图的宽（DIP，再乘屏幕缩放）：比书库最宽的格子和详情页大封面（coverW）略宽，
	// 这些地方画出来都不到缩小一半，用不着 mygo 再做更小的一级
	coverThumbW = 256
	// 封面像素总量的上限：超了就把最久没显示的丢掉，再出现时重新下载
	coverBudget = 192 << 20
	// 这么久以内显示过的不丢：正在屏幕上，或者刚滚过去马上可能滚回来
	coverKeep = 5 * time.Second
)

// coverUse 记一张封面占多少内存、最近哪一帧显示过。
type coverUse struct {
	seen  time.Time
	bytes int
}

// cover 是 m 的封面（还没取到是 nil）：画封面的地方调用，顺手排队下载、记下这一帧用过（wantCover）。
func (a *app) cover(m *manga) *ui.Bitmap {
	a.wantCover(m)
	return m.image
}

// thumbPx 是现在该缩到多宽（像素）。屏幕缩放要画过一帧才知道（见 mainView），之前按 1.5 算。
func (a *app) thumbPx() int {
	s := a.scale
	if s == 0 {
		s = 1.5
	}
	return int(coverThumbW*min(max(s, 1), 3) + 0.5)
}

// coverLanded 在封面下好后记账，超了上限就丢掉最久没显示的。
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

// trimCovers 丢到上限的四分之三，免得每来一张就丢一张。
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

// makeCover 把下载到的封面解出来、取主色、缩成宽不超过 maxW 的小图；size 是小图像素占的字节数。
// 在后台 goroutine 里跑。
func makeCover(data []byte, maxW int) (bmp *ui.Bitmap, size int, hue, sat float32, tinted bool, pal flowPalette, err error) {
	img, _, decodeErr := image.Decode(bytes.NewReader(data))
	if decodeErr != nil || exifTurned(data) {
		// 标准库解不了的格式、相机拍的带旋转标记的照片：交给 mygo 整张解（它会转正），不缩
		if bmp, err = ui.DecodeBitmap(data); err != nil {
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
	// 高也收住：长条图当封面时不至于缩完还有几千像素高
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

// exifTurned：JPEG 的 EXIF 里写着要旋转或镜像着看（方向不是 1）。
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

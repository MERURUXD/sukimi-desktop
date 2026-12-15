package app

import (
	"errors"
	"image"
	"image/draw"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
)

// 页面处理：裁白边与图像滤镜，规则照网页版 features/reader/pageTools.ts。
// mygo 的图片没有滤镜和取子区域的接口，只能在后台解码成 image.Image 处理完再交给 NewBitmap。

// pageLook 是影响页面像素的设置；全是默认时走 DecodeBitmap 原路，不多花一次转换。
type pageLook struct {
	crop         bool
	bright, warm int // 亮度 30–100，暖色 0–60（百分比）
	gray, invert bool
}

func (l pageLook) plain() bool { return !l.crop && !l.filtered() }

func (l pageLook) filtered() bool { return l.bright < 100 || l.warm > 0 || l.gray || l.invert }

// 宽高比超过它的页当作跨页大图，双页时独占一屏
const wideAspect = 1.1

type shownPage struct {
	bmp  *ui.Bitmap
	w, h int     // 处理后的像素尺寸
	orig float32 // 原图宽高比，拼双页按它判断
}

func processPage(data []byte, look pageLook) (shownPage, error) {
	if look.plain() {
		bmp, err := decodePage(data)
		if err != nil {
			return shownPage{}, err
		}
		w, h := bmp.Size()
		return shownPage{bmp, w, h, float32(w) / float32(h)}, nil
	}
	img, err := decodeImage(data)
	if errors.Is(err, errImageTooLarge) {
		return shownPage{}, err
	}
	if err != nil {
		// 标准库解不开的（如 AVIF）交给 mygo 再试，失败时报它的错
		bmp, err := decodePage(data)
		if err != nil {
			return shownPage{}, err
		}
		w, h := bmp.Size()
		return shownPage{bmp, w, h, float32(w) / float32(h)}, nil
	}
	out, orig := lookImage(img, look, exifOrientation(data))
	return shownPage{lookBitmap(out), out.Rect.Dx(), out.Rect.Dy(), orig}, nil
}

// processImage 把已经解码好的图（超分结果）做成页面位图，不再编码成字节又解开。
// 平常的样子直接交给 NewBitmap：紧排的 *image.RGBA 它不拷贝，位图与 img 共用像素，之后谁也不能改 img。
func processImage(img image.Image, look pageLook) shownPage {
	if look.plain() {
		bmp := ui.NewBitmap(img)
		w, h := bmp.Size()
		return shownPage{bmp, w, h, float32(w) / float32(h)}
	}
	out, orig := lookImage(img, look, 1)
	return shownPage{lookBitmap(out), out.Rect.Dx(), out.Rect.Dy(), orig}
}

// lookBitmap 把 lookImage 的结果做成位图。全不透明时不预乘与预乘的字节相同，
// 直接当 *image.RGBA 交给 NewBitmap 共用像素，省掉再换算拷贝一整页。
func lookBitmap(out *image.NRGBA) *ui.Bitmap {
	if out.Opaque() {
		return ui.NewBitmap(&image.RGBA{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect})
	}
	return ui.NewBitmap(out)
}

// lookImage 裁边、套滤镜，再按 EXIF 方向 o 转正；orig 是裁之前、转正后的宽高比。
// 裁边和滤镜都与方向无关，放在转正前做，转正只搬一次已经裁小的像素。
func lookImage(img image.Image, look pageLook, o int) (*image.NRGBA, float32) {
	b := img.Bounds()
	orig := float32(b.Dx()) / float32(b.Dy())
	if o >= 5 {
		orig = 1 / orig
	}
	if look.crop {
		if box, ok := contentBox(img); ok {
			b = box
		}
	}
	// 用不预乘的 NRGBA：滤镜按直通色计算，半透明像素反色后才不会变色
	out := nrgbaOf(img, b)
	if look.filtered() {
		applyFilters(out.Pix, look)
	}
	return orientNRGBA(out, o), orig
}

// nrgbaOf 把 img 的 b 范围拷成从原点起的 NRGBA。
// 不透明的图预乘与否字节相同，借 draw 给 RGBA 的快路（JPEG 的 YCbCr、灰度图、不透明的 RGBA），
// 结果与直接画进 NRGBA 逐字节一致；画进 NRGBA 走的是逐像素的通用路，慢一倍多。
func nrgbaOf(img image.Image, b image.Rectangle) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	var dst draw.Image = out
	switch src := img.(type) {
	case *image.YCbCr, *image.Gray:
		dst = &image.RGBA{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect}
	case *image.RGBA:
		if src.SubImage(b).(*image.RGBA).Opaque() {
			dst = &image.RGBA{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect}
		}
	}
	draw.Draw(dst, out.Rect, img, b.Min, draw.Src)
	return out
}

const (
	cropSample    = 200   // 先缩到这么宽再找边，整页逐像素太慢
	cropTolerance = 40    // 和底色差多少亮度算有内容
	cropInk       = 0.005 // 一行 / 一列有内容的像素超过这个比例就不算空白
	cropMinKeep   = 0.5   // 至少留下原图这么多，免得把留白页裁成一条
	cropMinCut    = 0.01  // 一边裁不到这么多就不裁
	cropMargin    = 0.006 // 裁到内容后往外留一点边
)

// contentBox 找出页面四周的白边 / 黑边，返回内容所在的范围；没有可裁的边时 ok 为假。
func contentBox(img image.Image) (image.Rectangle, bool) {
	b := img.Bounds()
	w := min(b.Dx(), cropSample)
	h := int(math.Round(float64(b.Dy()) * float64(w) / float64(b.Dx())))
	if w < 8 || h < 8 {
		return b, false
	}
	// 标准库的图都有 RGBA64At，值与 At().RGBA() 相同，但不必每个像素装箱成 color.Color
	at := func(x, y int) (r, g, b, a uint32) { return img.At(x, y).RGBA() }
	if fast, ok := img.(image.RGBA64Image); ok {
		at = func(x, y int) (r, g, b, a uint32) {
			c := fast.RGBA64At(x, y)
			return uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
		}
	}
	lum := make([]float64, w*h)
	for y := range h {
		sy := b.Min.Y + y*b.Dy()/h
		for x := range w {
			r, g, bl, _ := at(b.Min.X+x*b.Dx()/w, sy)
			lum[y*w+x] = (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / 257
		}
	}
	f, ok := cropFrac(lum, w, h)
	if !ok {
		return b, false
	}
	return image.Rect(
		b.Min.X+int(f[0]*float64(b.Dx())), b.Min.Y+int(f[1]*float64(b.Dy())),
		b.Min.X+int(math.Ceil(f[2]*float64(b.Dx()))), b.Min.Y+int(math.Ceil(f[3]*float64(b.Dy()))),
	), true
}

// cropFrac 是 pageTools.ts 的 contentBox：lum 为 w×h 的亮度，返回 [左, 上, 右, 下] 占比。
func cropFrac(lum []float64, w, h int) ([4]float64, bool) {
	row := func(y int) []float64 { return lum[y*w : (y+1)*w] }
	col := func(x int) []float64 {
		c := make([]float64, h)
		for y := range h {
			c[y] = lum[y*w+x]
		}
		return c
	}
	// 底色只认接近白或接近黑的，彩色边框、渐变不当作白边
	background := func(v []float64) (float64, bool) {
		s := slices.Clone(v)
		slices.Sort(s)
		m := s[len(s)/2]
		return m, m >= 200 || m <= 50
	}
	blank := func(v []float64, bg float64) bool {
		n := 0
		for _, x := range v {
			if math.Abs(x-bg) > cropTolerance {
				n++
			}
		}
		return float64(n) <= float64(len(v))*cropInk
	}
	scan := func(count int, line func(int) []float64, from, step int) int {
		bg, ok := background(line(from))
		if !ok {
			return 0
		}
		n := 0
		for i := from; n < count && blank(line(i), bg); i += step {
			n++
		}
		return n
	}
	top := scan(h, row, 0, 1)
	if top >= h {
		return [4]float64{}, false // 纯色页不裁
	}
	bottom := scan(h-top, row, h-1, -1)
	left := scan(w, col, 0, 1)
	right := scan(w-left, col, w-1, -1)
	box := [4]float64{
		max(0, float64(left)/float64(w)-cropMargin),
		max(0, float64(top)/float64(h)-cropMargin),
		min(1, 1-float64(right)/float64(w)+cropMargin),
		min(1, 1-float64(bottom)/float64(h)+cropMargin),
	}
	if box[0] < cropMinCut {
		box[0] = 0
	}
	if box[1] < cropMinCut {
		box[1] = 0
	}
	if 1-box[2] < cropMinCut {
		box[2] = 1
	}
	if 1-box[3] < cropMinCut {
		box[3] = 1
	}
	if box[2]-box[0] < cropMinKeep {
		box[0], box[2] = 0, 1
	}
	if box[3]-box[1] < cropMinKeep {
		box[1], box[3] = 0, 1
	}
	return box, box != [4]float64{0, 0, 1, 1}
}

// applyFilters 按 CSS filter 的顺序与公式处理 NRGBA 像素：invert → grayscale → sepia（暖色）→ brightness。
func applyFilters(pix []byte, l pageLook) {
	a := float64(min(60, l.warm)) / 100
	k := float64(max(30, min(100, l.bright))) / 100
	for i := 0; i+3 < len(pix); i += 4 {
		r, g, b := float64(pix[i]), float64(pix[i+1]), float64(pix[i+2])
		if l.invert {
			r, g, b = 255-r, 255-g, 255-b
		}
		if l.gray {
			v := 0.2126*r + 0.7152*g + 0.0722*b
			r, g, b = v, v, v
		}
		if a > 0 {
			o := 1 - a
			r, g, b = (0.393+0.607*o)*r+(0.769-0.769*o)*g+(0.189-0.189*o)*b,
				(0.349-0.349*o)*r+(0.686+0.314*o)*g+(0.168-0.168*o)*b,
				(0.272-0.272*o)*r+(0.534-0.534*o)*g+(0.131+0.869*o)*b
		}
		pix[i], pix[i+1], pix[i+2] = clampByte(r*k), clampByte(g*k), clampByte(b*k)
	}
}

func clampByte(v float64) byte {
	return byte(max(0, min(255, math.Round(v))))
}

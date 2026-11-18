package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{200, 40, 40, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMakeCoverShrinksLargeCovers(t *testing.T) {
	bmp, size, _, _, tinted, pal, err := makeCover(pngOf(t, 720, 1080), 320)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := bmp.Size(); w != 320 || h != 480 || size != 4*320*480 {
		t.Errorf("缩成了 %d×%d、%d 字节，应是 320×480", w, h, size)
	}
	if !tinted || !pal.ok {
		t.Errorf("红色的封面没取到主色或四色调色盘：tinted=%v pal=%v", tinted, pal.ok)
	}
	var sum float32
	for _, w := range pal.weights {
		sum += w
	}
	if sum < 0.99 || sum > 1.01 {
		t.Errorf("四色调色盘权重和为 %v，应接近 1", sum)
	}
	bmp, _, _, _, _, _, err = makeCover(pngOf(t, 30, 40), 320)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := bmp.Size(); w != 30 || h != 40 {
		t.Errorf("小图被改成了 %d×%d", w, h)
	}
	bmp, _, _, _, _, _, err = makeCover(pngOf(t, 400, 4000), 320)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := bmp.Size(); h != 640 || w != 64 {
		t.Errorf("长条图缩成了 %d×%d，应是 64×640", w, h)
	}
	if _, _, _, _, _, _, err := makeCover([]byte("不是图"), 320); err == nil {
		t.Error("坏数据没报错")
	}
}

// 含 EXIF 旋转标记的 JPEG 需走 mygo 解码路径以保留转正逻辑。
func TestExifTurned(t *testing.T) {
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	if exifTurned(plain.Bytes()) {
		t.Error("没有 EXIF 的图被当成要旋转")
	}
	withExif := func(orientation uint16) []byte {
		tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1}
		tiff = binary.BigEndian.AppendUint16(tiff, 0x0112)
		tiff = append(tiff, 0, 3, 0, 0, 0, 1)
		tiff = binary.BigEndian.AppendUint16(tiff, orientation)
		tiff = append(tiff, 0, 0, 0, 0, 0, 0)
		seg := append([]byte("Exif\x00\x00"), tiff...)
		out := []byte{0xff, 0xd8, 0xff, 0xe1}
		out = binary.BigEndian.AppendUint16(out, uint16(len(seg)+2))
		out = append(out, seg...)
		return append(out, plain.Bytes()[2:]...)
	}
	if exifTurned(withExif(1)) {
		t.Error("方向正常的图被当成要旋转")
	}
	if !exifTurned(withExif(6)) {
		t.Error("要转 90° 的图没认出来")
	}
	if bmp, _, _, _, _, _, err := makeCover(withExif(6), 4); err != nil || bmp == nil {
		t.Errorf("带旋转标记的图没解出来：%v", err)
	}
	bmp, size, _, _, _, _, err := makeCover(withExif(6), 2)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := bmp.Size(); max(w, h) > 4 || size != 4*w*h {
		t.Errorf("走 mygo 解码的封面没按最大高度缩：%d×%d，记账 %d 字节", w, h, size)
	}
}

func TestTrimCoversDropsLeastRecentlyShown(t *testing.T) {
	a := newApp(&config{}, nil, func(fn func()) { fn() })
	t.Cleanup(a.stop)
	a.now = time.Unix(1000, 0)
	one := func() *ui.Bitmap { return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1))) }
	old, mid, fresh := &manga{id: 1, image: one(), requested: true}, &manga{id: 2, image: one(), requested: true}, &manga{id: 3, image: one(), requested: true}
	a.mangas = []*manga{old, mid}
	a.strays = map[int]*manga{3: fresh}
	a.coverLanded(old.image, coverBudget/2)
	a.now = a.now.Add(time.Minute)
	a.coverLanded(mid.image, coverBudget/4)
	a.wantCover(old)
	if old.image == nil || mid.image == nil {
		t.Fatal("没超上限就丢了封面")
	}
	a.now = a.now.Add(time.Minute)
	a.wantCover(mid)
	a.coverLanded(fresh.image, coverBudget/2)
	if old.image != nil || old.requested {
		t.Error("最久没显示的封面没丢，或者丢了之后不能重新下载")
	}
	if mid.image == nil || fresh.image == nil {
		t.Error("刚显示过的封面被丢了")
	}
	if want := coverBudget/4 + coverBudget/2; a.coverBytes != want || len(a.covers) != 2 {
		t.Errorf("账没对上：%d 字节、%d 张，应是 %d 字节、2 张", a.coverBytes, len(a.covers), want)
	}
}

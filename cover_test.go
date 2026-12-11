package main

import (
	"bytes"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	row := make([]byte, w*4)
	for x := range w {
		row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = 200, 40, 40, 255
	}
	for y := range h {
		copy(img.Pix[y*img.Stride:], row)
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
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

// 含 EXIF 旋转标记的封面走 mygo 解码，按最大高度缩。
func TestCoverWithExifOrientation(t *testing.T) {
	data := jpegWithOrientation(t, 8, 8, 6)
	if bmp, _, _, _, _, _, err := makeCover(data, 4); err != nil || bmp == nil {
		t.Errorf("带旋转标记的图没解出来：%v", err)
	}
	bmp, size, _, _, _, _, err := makeCover(data, 2)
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

func TestWorkCardCoverRemainsAccountedUntilEvicted(t *testing.T) {
	one := func() *ui.Bitmap { return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1))) }
	shared, replacement, recent := one(), one(), one()
	source := &manga{id: 1, image: shared}
	card := &manga{id: 1, work: &shelfWork{}, image: shared, requested: true}
	newManga := &manga{id: 3, image: recent}
	a := &app{
		now: time.Unix(1000, 0), mangas: []*manga{source},
		shelfWorks: map[int]*manga{1: card, 2: card}, strays: map[int]*manga{3: newManga},
	}
	a.coverLanded(shared, coverBudget/2)
	a.now = a.now.Add(time.Minute)
	a.replaceCover(source, replacement, coverBudget/4)
	if a.covers[shared] == nil || card.image != shared || a.coverBytes != coverBudget*3/4 {
		t.Fatalf("作品卡仍在用的共享封面应计入缓存：%d 字节、%d 张", a.coverBytes, len(a.covers))
	}
	a.coverLanded(recent, coverBudget/2)
	if card.image != nil || card.requested || a.covers[shared] != nil {
		t.Fatal("作品卡的旧封面没有回收，或不能重新请求")
	}
	if source.image != replacement || newManga.image != recent || a.coverBytes != coverBudget*3/4 {
		t.Fatalf("新封面应保留：%d 字节、%d 张", a.coverBytes, len(a.covers))
	}
}

// 换封面时旧位图的字节要从账上扣掉。
func TestCoverReplaceDropsOldBytes(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 1
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 1 })
	h.until("封面", h.coversLoaded)

	m := h.a.visible[0]
	first := m.image
	if first == nil {
		t.Fatal("没有首张封面")
	}

	// 同一部换一张位图（尺寸不同，字节数不同）
	big, bigBytes, _, _, _, _, err := makeCover(pngOf(t, 120, 160), 120)
	if err != nil {
		t.Fatal(err)
	}
	h.a.replaceCover(m, big, bigBytes)
	if m.image != big {
		t.Fatal("封面没换上去")
	}
	if _, ok := h.a.covers[first]; ok {
		t.Fatal("旧位图还留在账里")
	}
	if h.a.coverBytes != bigBytes {
		t.Fatalf("换封面后账是 %d，应只剩新图的 %d（旧图的字节没人扣）", h.a.coverBytes, bigBytes)
	}

	// 再换一张：账仍应只有当前这一张
	again, againBytes, _, _, _, _, err := makeCover(pngOf(t, 120, 160), 120)
	if err != nil {
		t.Fatal(err)
	}
	h.a.replaceCover(m, again, againBytes)
	if h.a.coverBytes != againBytes {
		t.Fatalf("第二次换封面后账是 %d，应为 %d", h.a.coverBytes, againBytes)
	}
	if len(h.a.covers) != 1 {
		t.Fatalf("账里应有 1 张，实际 %d 张", len(h.a.covers))
	}
}

// trimCovers 先摘掉已经没有作品引用的账目，还在用的封面不动。
func TestTrimCoversDropsUnreferencedEntries(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 1
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 1 })
	h.until("封面", h.coversLoaded)

	m := h.a.visible[0]
	orphan, _, _, _, _, _, err := makeCover(pngOf(t, 120, 160), 120)
	if err != nil {
		t.Fatal(err)
	}
	// 造一张没有任何 manga 引用的账目（例如换封面时旧图被换下、作品随后又被丢弃）
	h.a.covers[orphan] = &coverUse{seen: h.a.now.Add(-2 * coverKeep), bytes: 4096}
	h.a.coverBytes += 4096
	before := h.a.coverBytes

	h.a.now = h.a.now.Add(2 * coverKeep)
	h.a.trimCovers()
	if _, ok := h.a.covers[orphan]; ok {
		t.Fatal("无主的账目没被摘掉")
	}
	if h.a.coverBytes != before-4096 {
		t.Fatalf("账是 %d，应为 %d（无主的 4096 字节没扣）", h.a.coverBytes, before-4096)
	}
	if m.image == nil {
		t.Fatal("还在用的封面被误删了")
	}
}

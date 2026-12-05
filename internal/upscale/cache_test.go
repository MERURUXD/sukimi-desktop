package upscale

import (
	"bytes"
	"crypto/sha256"
	"os"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestCacheRoundTripIsolationAndTrim(t *testing.T) {
	root := t.TempDir()
	c1 := OpenCache(root, backend.SuwayomiAt("https://a.example.com/"))
	c2 := OpenCache(root, backend.SuwayomiAt("https://b.example.com"))

	hash1 := sha256.Sum256([]byte("page-v1"))
	hash2 := sha256.Sum256([]byte("page-v2"))
	k1 := CacheKey(10, 0, ModelWaifu2xV3Art, hash1)
	k2 := CacheKey(10, 0, ModelWaifu2xV3Art, hash2)
	if k1 == k2 {
		t.Fatal("原图内容变化后 CacheKey 应当不同")
	}

	payload := bytes.Repeat([]byte("webp-data"), 20)
	if err := c1.Put(k1, payload); err != nil {
		t.Fatalf("Put 失败：%v", err)
	}
	got, ok := c1.Get(k1)
	if !ok || !bytes.Equal(got, payload) {
		t.Fatalf("Get 未命中或数据不对：ok=%v len=%d", ok, len(got))
	}
	if _, ok := c2.Get(k1); ok {
		t.Fatal("不同服务端之间缓存未隔离")
	}

	// 破坏文件魔数头应视作未命中
	if err := os.WriteFile(c1.file("bad"), []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := c1.Get("bad"); ok {
		t.Fatal("损坏头不应命中缓存")
	}
	_ = os.Remove(c1.file("bad"))

	// LRU Trim：写 3 份，刷旧其中 1 份，裁剪后最旧的先被清理
	kOld := CacheKey(1, 0, ModelWaifu2xV3Art, hash1)
	kMid := CacheKey(2, 0, ModelWaifu2xV3Art, hash1)
	kNew := CacheKey(3, 0, ModelWaifu2xV3Art, hash1)
	big := bytes.Repeat([]byte("A"), 200)
	for _, k := range []string{kOld, kMid, kNew} {
		if err := c1.Put(k, big); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	_ = os.Chtimes(c1.file(kOld), now.Add(-3*time.Hour), now.Add(-3*time.Hour))
	_ = os.Chtimes(c1.file(kMid), now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	_ = os.Chtimes(c1.file(kNew), now.Add(-1*time.Hour), now.Add(-1*time.Hour))
	// 对 k1 也设成最新避免干扰
	_ = os.Chtimes(c1.file(k1), now, now)

	// 此时共有 k1(196B) + kOld/kMid/kNew(各216B) = 844B；上限 600B -> 目标 450B，应删掉 kOld 与 kMid，保留 kNew(216B)+k1(196B)=412B。
	Trim(root, 600)
	if _, ok := c1.Get(kOld); ok {
		t.Fatal("最旧缓存条目未被 Trim 清理")
	}
	if _, ok := c1.Get(kNew); !ok {
		t.Fatal("最新缓存条目不应被 Trim 清理")
	}

	if err := c1.Clear(); err != nil {
		t.Fatalf("Clear 失败：%v", err)
	}
	if c1.Usage() != 0 {
		t.Fatalf("Clear 后仍有残留字节：%d", c1.Usage())
	}
}

func TestCacheNilSafe(t *testing.T) {
	var c *Cache
	if _, ok := c.Get("k"); ok {
		t.Fatal("nil Cache 不应命中")
	}
	if err := c.Put("k", []byte("x")); err != nil {
		t.Fatalf("nil Cache Put 不应报错：%v", err)
	}
	if err := c.Clear(); err != nil {
		t.Fatalf("nil Cache Clear 不应报错：%v", err)
	}
	if c.Usage() != 0 {
		t.Fatal("nil Cache Usage 应为 0")
	}
}

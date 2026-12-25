package upscale

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/color"
	"image/png"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

func init() {
	storage.SetSkipFileSyncForTest(true)
}

func TestCacheRoundTripIsolationAndTrim(t *testing.T) {
	root := t.TempDir()
	c1 := OpenCache(root, backend.SuwayomiAt("https://a.example.com/"))
	c2 := OpenCache(root, backend.SuwayomiAt("https://b.example.com"))

	hash1 := sha256.Sum256([]byte("page-v1"))
	hash2 := sha256.Sum256([]byte("page-v2"))
	k1 := CacheKey(10, 0, ModelWaifu2xV3Art, hash1)
	k2 := CacheKey(10, 0, ModelWaifu2xV3Art, hash2)
	if k1 == k2 {
		t.Fatal("CacheKey should change when the source image content changes")
	}

	payload := bytes.Repeat([]byte("webp-data"), 20)
	if err := c1.Put(k1, payload); err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	got, ok := c1.Get(k1)
	if !ok || !bytes.Equal(got, payload) {
		t.Fatalf("Get missed or returned incorrect data: ok=%v len=%d", ok, len(got))
	}
	if _, ok := c2.Get(k1); ok {
		t.Fatal("The cache was not isolated between servers")
	}

	// A corrupt magic header must produce a cache miss.
	if err := os.WriteFile(c1.file("bad"), []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := c1.Get("bad"); ok {
		t.Fatal("A corrupt header should not yield a cache hit")
	}
	_ = os.Remove(c1.file("bad"))

	// Write three entries, age one of them, and confirm LRU trimming removes the oldest first.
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
	// Mark k1 recent too so it does not interfere.
	_ = os.Chtimes(c1.file(k1), now, now)

	// Total size is 844 B: k1 at 196 B and kOld, kMid, kNew at 216 B each. A 600 B cap targets 450 B, so remove kOld and kMid and keep 412 B.
	Trim(root, 600)
	if _, ok := c1.Get(kOld); ok {
		t.Fatal("Trim did not remove the oldest cache entry")
	}
	if _, ok := c1.Get(kNew); !ok {
		t.Fatal("Trim should not remove the newest cache entry")
	}

	if err := c1.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if c1.Usage() != 0 {
		t.Fatalf("Bytes remained after Clear: %d", c1.Usage())
	}
}

func TestCacheNilSafe(t *testing.T) {
	var c *Cache
	if _, ok := c.Get("k"); ok {
		t.Fatal("A nil Cache should not yield a cache hit")
	}
	if err := c.Put("k", []byte("x")); err != nil {
		t.Fatalf("Put on a nil Cache should not return an error: %v", err)
	}
	if err := c.Clear(); err != nil {
		t.Fatalf("Clear on a nil Cache should not return an error: %v", err)
	}
	if c.Usage() != 0 {
		t.Fatal("Usage on a nil Cache should return 0")
	}
}

// PutImage uses the same BestSpeed PNG encoding and round-trips identical pixels. Older entries still decode.
func TestCachePutImageStoresPNG(t *testing.T) {
	c := OpenCache(t.TempDir(), backend.SuwayomiAt("https://a.example.com/"))
	img := image.NewRGBA(image.Rect(0, 0, 31, 17))
	for i := range img.Pix {
		img.Pix[i] = uint8(i*13) | 0x0f
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	if err := c.PutImage("k", img); err != nil {
		t.Fatal(err)
	}
	got, ok := c.Get("k")
	if !ok {
		t.Fatal("Cache miss after PutImage")
	}
	var want bytes.Buffer
	if err := EncodePNG(&want, img); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Fatal("PutImage stored different bytes from the directly encoded PNG")
	}
	dec, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	if rgba, ok := dec.(*image.RGBA); !ok || !bytes.Equal(rgba.Pix, img.Pix) {
		t.Fatal("Decoded pixel was incorrect")
	}
	if err := c.PutImage("empty", image.NewRGBA(image.Rect(0, 0, 0, 0))); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Get("empty"); ok {
		t.Fatal("An empty image should not be cached")
	}
}

// blockingImage stalls at the first pixel access to simulate an in-flight PNG encode.
type blockingImage struct {
	image.Image
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingImage) At(x, y int) color.Color {
	b.once.Do(func() {
		close(b.started)
		<-b.release
	})
	return b.Image.At(x, y)
}

// Clear waits for writes before deletion: Windows cannot remove an open temporary file, and a late publication must not repopulate the cache.
func TestCacheClearWaitsForInFlightPut(t *testing.T) {
	c := OpenCache(t.TempDir(), backend.SuwayomiAt("https://a.example.com"))
	img := &blockingImage{Image: image.NewNRGBA(image.Rect(0, 0, 4, 4)), started: make(chan struct{}), release: make(chan struct{})}
	put := make(chan error, 1)
	go func() { put <- c.PutImage("k", img) }()
	<-img.started

	cleared := make(chan error, 1)
	go func() { cleared <- c.Clear() }()
	select {
	case err := <-cleared:
		close(img.release)
		<-put
		t.Fatalf("Clear completed while the write was still encoding: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(img.release)
	if err := <-put; err != nil {
		t.Fatal(err)
	}
	if err := <-cleared; err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Get("k"); ok {
		t.Fatal("A write started before Clear left an entry behind after Clear completed")
	}
}

func TestCacheClearPreservesForeignAndOtherServer(t *testing.T) {
	root := t.TempDir()
	a := OpenCache(root, backend.SuwayomiAt("https://a.test"))
	b := OpenCache(root, backend.SuwayomiAt("https://b.test"))
	for _, cache := range []*Cache{a, b} {
		if err := cache.Put("image", []byte("data")); err != nil {
			t.Fatal(err)
		}
	}
	path := a.file("foreign")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Get("image"); ok {
		t.Fatal("The current cache instance was not cleared")
	}
	if _, ok := b.Get("image"); !ok {
		t.Fatal("Another cache instance was cleared")
	}
	Trim(root, 1)
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatalf("Unrelated file was removed: %q %v", data, err)
	}
}

package upscale

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"image"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

const (
	cacheDirName = "upscale-cache"
	cacheTmpPref = ".tmp-"
	cacheMagic   = "sukimi-upscale 1\n"
)

// Cache stores derived images for one server. A nil cache means no disk persistence.
// mu makes Clear wait for writes, including PNG encoding. Windows cannot remove an open temporary file;
// without this ordering a clear could fail midway, or a late write could recreate a removed entry.
type Cache struct {
	dir string
	mu  sync.RWMutex
}

// OpenCache isolates derived images by server (see backend.Instance); it returns nil if root or server identity is missing.
func OpenCache(root string, server backend.Instance) *Cache {
	key := server.Key()
	if root == "" || key == "" {
		return nil
	}
	return &Cache{dir: filepath.Join(root, cacheDirName, backend.DirName(key))}
}

// CacheKey identifies an output by chapter, page number, model, and the source image hash.
func CacheKey(chapter, page int, model ModelID, contentHash [32]byte) string {
	return cacheKey(chapter, page, model, contentHash, "")
}

// CacheKeyForModel isolates the output of the Core ML model from existing DirectML entries.
func CacheKeyForModel(chapter, page int, model ModelID, contentHash [32]byte, installed map[EngineID]bool) string {
	return cacheKey(chapter, page, model, contentHash, modelCacheVariant(model, installed))
}

// StitchedCacheKeyForModel identifies an upscaled spread formed by joining two pages in reading order.
func StitchedCacheKeyForModel(chapter, page1, page2 int, rtl bool, model ModelID, hash1, hash2 [32]byte, installed map[EngineID]bool) string {
	h := sha256.New()
	h.Write([]byte("stitched\x00"))
	var buf [25]byte
	binary.BigEndian.PutUint64(buf[0:8], uint64(chapter))
	binary.BigEndian.PutUint64(buf[8:16], uint64(page1))
	binary.BigEndian.PutUint64(buf[16:24], uint64(page2))
	if rtl {
		buf[24] = 1
	}
	h.Write(buf[:])
	h.Write([]byte(model))
	h.Write([]byte{0})
	h.Write(hash1[:])
	h.Write(hash2[:])
	if spec, ok := LookupModel(model); ok && spec.CacheRev > 0 {
		h.Write([]byte{spec.CacheRev})
	}
	h.Write([]byte(modelCacheVariant(model, installed)))
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func modelCacheVariant(model ModelID, installed map[EngineID]bool) string {
	if installed[EngineCoreML] || installed[EngineCoreMLWaifu] {
		digest := coreMLEngine.SHA256
		if model == ModelWaifu2xV3Art {
			digest = coreMLWaifuEngine.SHA256 + "/" + coreMLWaifuEngine.Version
		}
		return "coreml/" + coreMLRuntimeVersion + "/" + coreMLModelFormat + "/" + coreMLComputeUnits + "/" + strconv.Itoa(coreMLTile) + "/" + digest
	}
	return ""
}

func cacheKey(chapter, page int, model ModelID, contentHash [32]byte, variant string) string {
	h := sha256.New()
	var buf [16]byte
	binary.BigEndian.PutUint64(buf[0:8], uint64(chapter))
	binary.BigEndian.PutUint64(buf[8:16], uint64(page))
	h.Write(buf[:])
	h.Write([]byte(model))
	h.Write([]byte{0})
	h.Write(contentHash[:])
	if spec, ok := LookupModel(model); ok && spec.CacheRev > 0 {
		h.Write([]byte{spec.CacheRev})
	}
	h.Write([]byte(variant))
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func (c *Cache) file(key string) string {
	if _, err := hex.DecodeString(key); len(key) != 32 || err != nil {
		sum := sha256.Sum256([]byte(key))
		key = hex.EncodeToString(sum[:16])
	}
	return filepath.Join(c.dir, key)
}

// Get checks the entry's magic header and touches hits so LRU trimming keeps recently read pages.
func (c *Cache) Get(key string) ([]byte, bool) {
	if c == nil || key == "" {
		return nil, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	name := c.file(key)
	raw, err := os.ReadFile(name)
	if err != nil {
		return nil, false
	}
	body, ok := bytes.CutPrefix(raw, []byte(cacheMagic))
	if !ok || len(body) == 0 {
		return nil, false
	}
	now := time.Now()
	_ = os.Chtimes(name, now, now)
	return body, true
}

// Put writes a temporary file and renames it into place only after writing and closing it successfully.
func (c *Cache) Put(key string, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	return c.put(key, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// PutImage streams PNG directly to the cache entry in the same format as Put, without holding a second encoded image in memory.
func (c *Cache) PutImage(key string, img image.Image) error {
	if img == nil || img.Bounds().Empty() {
		return nil
	}
	return c.put(key, func(w io.Writer) error {
		bw := bufio.NewWriterSize(w, 64<<10)
		if err := EncodePNG(bw, img); err != nil {
			return err
		}
		return bw.Flush()
	})
}

func (c *Cache) put(key string, write func(io.Writer) error) error {
	if c == nil || key == "" {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(c.dir, cacheTmpPref+"*")
	if err != nil {
		return err
	}
	_, err = f.WriteString(cacheMagic)
	if err == nil {
		err = write(f)
	}
	if err == nil {
		err = storage.SyncFile(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), c.file(key))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// Usage counts the current server's derived cache bytes on disk.
func (c *Cache) Usage() int64 {
	if c == nil {
		return 0
	}
	return diskcache.Upscaled.ServerUsage(c.dir)
}

func (c *Cache) Clear() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return diskcache.Upscaled.ClearServer(c.dir)
}

func Trim(root string, limit int64) {
	if limit > 0 {
		diskcache.Trim(root, diskcache.Upscaled, limit)
	}
}

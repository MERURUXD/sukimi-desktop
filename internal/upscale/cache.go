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
)

const (
	cacheDirName = "upscale-cache"
	cacheTmpPref = ".tmp-"
	cacheMagic   = "sukimi-upscale 1\n"
)

// Cache 保存单台服务端的超分派生缓存；nil 表示不落盘。
// mu 让清空等进行中的写入：写入（含编码 PNG）持读锁，Clear 持写锁。不然 Windows 上删不掉
// 正开着的临时文件，清空只删一半就报错；写完晚到的条目也会在清空之后又出现。
type Cache struct {
	dir string
	mu  sync.RWMutex
}

// OpenCache 按服务端（见 backend.Instance）隔离打开派生缓存目录；root 为空或不知道是哪台时返回 nil。
func OpenCache(root string, server backend.Instance) *Cache {
	key := server.Key()
	if root == "" || key == "" {
		return nil
	}
	return &Cache{dir: filepath.Join(root, cacheDirName, backend.DirName(key))}
}

// CacheKey 计算唯一缓存键（章节、页号、模型与原图内容哈希）。
func CacheKey(chapter, page int, model ModelID, contentHash [32]byte) string {
	return cacheKey(chapter, page, model, contentHash, "")
}

// CacheKeyForModel isolates the output of the Core ML model from existing DirectML entries.
func CacheKeyForModel(chapter, page int, model ModelID, contentHash [32]byte, installed map[EngineID]bool) string {
	var variant string
	if installed[EngineCoreML] || installed[EngineCoreMLWaifu] {
		digest := coreMLEngine.SHA256
		if model == ModelWaifu2xV3Art {
			digest = coreMLWaifuEngine.SHA256 + "/" + coreMLWaifuEngine.Version
		}
		variant = "coreml/" + coreMLRuntimeVersion + "/" + coreMLModelFormat + "/" + coreMLComputeUnits + "/" + strconv.Itoa(coreMLTile) + "/" + digest
	}
	return cacheKey(chapter, page, model, contentHash, variant)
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

// Get 读取并校验魔数头，命中后刷新修改时间供 LRU 裁剪。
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

// Put 通过临时文件与原子重命名写入缓存条目。
func (c *Cache) Put(key string, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	return c.put(key, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// PutImage 把放大结果编码成 PNG 直接写进缓存条目，格式与 Put 存的 PNG 相同，不在内存里另留一份编码结果。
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
		err = f.Sync()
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

// Usage 统计当前服务端超分缓存的磁盘占用字节数。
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

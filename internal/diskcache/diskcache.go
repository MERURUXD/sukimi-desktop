// Package diskcache 把服务端给的图片原样存在本机（书库封面、阅读器页图），再看时不用重新下载。
//
// 每个键一个文件，文件头记版本号，对不上就当没有，重新下载后覆盖。键和版本号由调用方定：
// 它们要在内容没变时保持稳定，内容换了而版本号看不出来的，由调用方 Drop。
// 存的是服务端原样的字节，解码结果与首次下载时完全一致。
package diskcache

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const (
	tmpPrefix = ".tmp-"
	// 没写完就退出留下的临时文件，过了这么久一定不是还在写的
	tmpStale = time.Hour
)

// Kind 是一类缓存：各占 root 下的一个目录，上限、清除互不影响。
type Kind struct{ dir, magic string }

var (
	Covers   = Kind{"covers", "sukimi-cover 1 "}
	Upscaled = Kind{"upscale-cache", "sukimi-upscale 1\n"}
	Pages    = Kind{"pages", "sukimi-page 1 "}
)

// Cache 是一台服务端的某类缓存目录。nil 表示不落盘，各方法都可在 nil 上调用。
type Cache struct {
	dir, magic string
	guard      *Guard
	wrote      func(int64)
}

// Guard 让不同会话的缓存句柄共用清理锁和下载代次。
type Guard struct {
	sync.RWMutex
	Epoch atomic.Uint64
}

func (c *Cache) Guarded(g *Guard, wrote func(int64)) *Cache {
	if c == nil {
		return nil
	}
	guarded := *c
	guarded.guard, guarded.wrote = g, wrote
	return &guarded
}

func (c *Cache) Epoch() uint64 {
	if c == nil || c.guard == nil {
		return 0
	}
	return c.guard.Epoch.Load()
}

func (c *Cache) PutAt(epoch uint64, key, version string, data []byte) error {
	if c == nil || c.guard == nil {
		return c.put(key, version, data)
	}
	c.guard.Lock()
	defer c.guard.Unlock()
	if c.Epoch() != epoch {
		return nil
	}
	if err := c.put(key, version, data); err != nil {
		return err
	}
	if c.wrote != nil {
		c.wrote(int64(len(data)))
	}
	return nil
}

// Open 在 root 为空时返回 nil（不落盘）；目录延后到第一次写入时建立。
// 按服务端分目录（见 backend.Instance）：作品、章节编号换一台服务端就不是同一部了。
func Open(root string, kind Kind, server backend.Instance) *Cache {
	key := server.Key()
	if root == "" || key == "" {
		return nil
	}
	return &Cache{dir: filepath.Join(root, kind.dir, backend.DirName(key)), magic: kind.magic}
}

func (c *Cache) file(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(c.dir, hex.EncodeToString(sum[:16]))
}

func (c *Cache) header(version string) []byte { return []byte(c.magic + version + "\n") }

// Get 只认版本号对得上的；读到后把修改时间刷成现在，Trim 据此判断最近用过。
func (c *Cache) Get(key, version string) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	if c.guard != nil {
		c.guard.RLock()
		defer c.guard.RUnlock()
	}
	name := c.file(key)
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, false
	}
	body, ok := bytes.CutPrefix(data, c.header(version))
	if !ok || len(body) == 0 {
		return nil, false
	}
	now := time.Now()
	os.Chtimes(name, now, now)
	return body, true
}

// Put 先写临时文件再改名，读的一方不会读到半截文件；同一个键的旧版本被覆盖。
func (c *Cache) Put(key, version string, data []byte) error {
	return c.PutAt(c.Epoch(), key, version, data)
}

func (c *Cache) put(key, version string, data []byte) error {
	if c == nil || len(data) == 0 {
		return nil
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(c.dir, tmpPrefix+"*")
	if err != nil {
		return err
	}
	_, err = f.Write(c.header(version))
	if err == nil {
		_, err = f.Write(data)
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

// Drop 删掉解不开的文件，下次改从服务端取。
func (c *Cache) Drop(key string) {
	if c != nil {
		if c.guard != nil {
			c.guard.Lock()
			defer c.guard.Unlock()
		}
		os.Remove(c.file(key))
	}
}

type entry struct {
	path string
	size int64
	mod  time.Time
}

func digest(name string, n int) bool {
	if len(name) != n {
		return false
	}
	_, err := hex.DecodeString(name)
	return err == nil
}

// 自选父目录里可能已有同名目录。只处理实例目录下的缓存文件，删除前再核对文件头。
func (k Kind) maintain(root, server string, limit int64, clear bool) (int64, error) {
	if root == "" || k.dir == "" {
		return 0, nil
	}
	r, err := os.OpenRoot(root)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer r.Close()
	// fs.WalkDir 对起点使用 Stat，会跟随指向同一父目录内其他目录的链接。
	info, err := r.Lstat(k.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, fs.ErrInvalid
	}
	var files []entry
	var total int64
	var first error
	record := func(err error) {
		if first == nil && !errors.Is(err, fs.ErrNotExist) {
			first = err
		}
	}
	remove := func(path string) bool {
		f, err := r.Open(path)
		if err != nil {
			record(err)
			return false
		}
		header := make([]byte, len(k.magic))
		_, err = io.ReadFull(f, header)
		f.Close()
		if err != nil || string(header) != k.magic {
			if err != io.EOF && err != io.ErrUnexpectedEOF {
				record(err)
			}
			return false
		}
		err = r.Remove(path)
		record(err)
		return err == nil
	}
	err = fs.WalkDir(r.FS(), k.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			record(err)
			return nil
		}
		if path == k.dir {
			return nil
		}
		if d.IsDir() {
			if filepath.Dir(path) != k.dir || !digest(d.Name(), 16) || server != "" && d.Name() != server {
				return fs.SkipDir
			}
			return nil
		}
		if filepath.Dir(path) == k.dir || !d.Type().IsRegular() {
			return nil
		}
		tmp := strings.HasPrefix(d.Name(), tmpPrefix)
		if !tmp && !digest(d.Name(), 32) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			record(err)
			return nil
		}
		if tmp {
			if (limit > 0 || clear) && time.Since(info.ModTime()) > tmpStale {
				remove(path)
			}
			return nil
		}
		if clear {
			remove(path)
			return nil
		}
		total += info.Size()
		if limit > 0 {
			files = append(files, entry{path, info.Size(), info.ModTime()})
		}
		return nil
	})
	record(err)
	if limit > 0 && total > limit {
		slices.SortFunc(files, func(x, y entry) int { return cmp.Compare(x.mod.UnixNano(), y.mod.UnixNano()) })
		for _, f := range files {
			if total <= limit*3/4 {
				break
			}
			if remove(f.path) {
				total -= f.size
			}
		}
	}
	return total, first
}

func Usage(root string, kind Kind) int64 { n, _ := kind.maintain(root, "", 0, false); return n }

func Clear(root string, kind Kind) error { _, err := kind.maintain(root, "", 0, true); return err }

func Trim(root string, kind Kind, limit int64) { kind.maintain(root, "", limit, false) }

func (k Kind) ServerUsage(dir string) int64 {
	n, _ := k.maintain(filepath.Dir(filepath.Dir(dir)), filepath.Base(dir), 0, false)
	return n
}

func (k Kind) ClearServer(dir string) error {
	_, err := k.maintain(filepath.Dir(filepath.Dir(dir)), filepath.Base(dir), 0, true)
	return err
}

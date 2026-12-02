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
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	Covers = Kind{"covers", "sukimi-cover 1 "}
	Pages  = Kind{"pages", "sukimi-page 1 "}
)

// Cache 是一台服务端的某类缓存目录。nil 表示不落盘，各方法都可在 nil 上调用。
type Cache struct{ dir, magic string }

// Open 在 root 为空时返回 nil（不落盘）；目录延后到第一次写入时建立。
// 按服务端分目录（见 backend.Instance）：作品、章节编号换一台服务端就不是同一部了。
func Open(root string, kind Kind, server backend.Instance) *Cache {
	key := server.Key()
	if root == "" || key == "" {
		return nil
	}
	return &Cache{filepath.Join(root, kind.dir, backend.DirName(key)), kind.magic}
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
		os.Remove(c.file(key))
	}
}

type entry struct {
	path string
	size int64
	mod  time.Time
}

// scan 列出某类缓存在所有服务端下的文件，顺带清掉过期的临时文件。
func scan(root string, kind Kind) (files []entry, total int64) {
	if root == "" {
		return nil, 0
	}
	now := time.Now()
	filepath.WalkDir(filepath.Join(root, kind.dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if strings.HasPrefix(d.Name(), tmpPrefix) {
			if now.Sub(info.ModTime()) > tmpStale {
				os.Remove(path)
			}
			return nil
		}
		files = append(files, entry{path, info.Size(), info.ModTime()})
		total += info.Size()
		return nil
	})
	return files, total
}

// Usage 是某类缓存在所有服务端下占的字节数。
func Usage(root string, kind Kind) int64 {
	_, total := scan(root, kind)
	return total
}

// Clear 删掉某类缓存在所有服务端下的全部文件。
func Clear(root string, kind Kind) error {
	if root == "" {
		return nil
	}
	return os.RemoveAll(filepath.Join(root, kind.dir))
}

// Trim 在某类缓存所有服务端合计超过 limit 时，按修改时间从旧到新删到 limit 的 3/4，
// 留出余量免得很快又要删。只扫一遍目录，适合放后台跑。
func Trim(root string, kind Kind, limit int64) {
	files, total := scan(root, kind)
	if total <= limit {
		return
	}
	slices.SortFunc(files, func(x, y entry) int { return cmp.Compare(x.mod.UnixNano(), y.mod.UnixNano()) })
	for _, f := range files {
		if total <= limit*3/4 {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

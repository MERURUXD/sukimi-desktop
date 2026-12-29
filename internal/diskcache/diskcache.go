// Package diskcache stores original server images, such as covers and reader pages, so they can be reused without another download.
//
// Each key has one file with a version in its header. A mismatch is a miss; a later download replaces it.
// Callers choose stable keys and versions and call Drop when content changes without a version change.
// Storing the original bytes keeps the decoded result equivalent to the first download.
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
	// Temporary files older than this cannot realistically belong to an active write.
	tmpStale = time.Hour
)

// Kind has its own directory under root, with independent limits and cleanup.
type Kind struct{ dir, magic string }

var (
	Covers   = Kind{"covers", "sukimi-cover 1 "}
	Upscaled = Kind{"upscale-cache", "sukimi-upscale 1\n"}
	Pages    = Kind{"pages", "sukimi-page 1 "}
)

// Cache is one server's cache for one kind. A nil cache disables disk persistence and supports method calls.
type Cache struct {
	dir, magic string
	guard      *Guard
	wrote      func(int64)
}

// Guard shares cleanup synchronization and download generations between session handles.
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

// Open returns nil for an empty root and creates the directory only on the first write.
// Partition by server instance (see backend.Instance), because manga and chapter IDs are backend-local.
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

// Get requires a matching version and touches the modification time used by Trim to identify recently used files.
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

// Put writes a temporary file and renames it over the previous version, so readers never see a partial write.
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

// DropRejected removes only the bytes a decoder rejected. Decoding runs outside
// the guard, so another loader may have repaired or replaced this entry already.
// A false result also tells the caller not to cache its fallback over that repair.
func (c *Cache) DropRejected(epoch uint64, key, version string, rejected []byte) bool {
	if c == nil {
		return false
	}
	if c.guard != nil {
		c.guard.Lock()
		defer c.guard.Unlock()
		if epoch != c.Epoch() {
			return false
		}
	}
	name := c.file(key)
	data, err := os.ReadFile(name)
	if err != nil {
		return false
	}
	body, ok := bytes.CutPrefix(data, c.header(version))
	if !ok || !bytes.Equal(body, rejected) {
		return false
	}
	return os.Remove(name) == nil
}

// Drop discards an unreadable file so the next access can fetch it again.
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

// A custom parent may contain unrelated directories. Limit cleanup to the instance cache, and check the header before deleting.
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
	// Check the starting directory with Lstat: fs.WalkDir uses Stat on its root and would follow a symlink to another directory under the same parent.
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

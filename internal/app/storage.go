package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

type storageAction string

const (
	moveShiki    storageAction = "shiki"
	clearShiki   storageAction = "clear-images"
	changeImages storageAction = "images"
	changeAI     storageAction = "upscale"
)

// Schedule only one operation at a time. Record the source path so changed environment variables after restart do not select a different library to migrate.
type storagePlan struct {
	Action storageAction `json:"action"`
	From   string        `json:"from"`
	To     string        `json:"to,omitempty"`
}

func (c *config) shikiRoot(dir string) string {
	if c.ShikiDir != "" {
		return c.ShikiDir
	}
	return localShikiDir(dir)
}

func (c *config) localDialer(dir string) *connect.Dialer {
	if c.ShikiDir != "" {
		return connect.ExistingDialer(c.ShikiDir, c.ShikiLocation)
	}
	return connect.NewDialer(localShikiDir(dir))
}

func (c *config) setStoragePlan(plan *storagePlan) error {
	if c.path == "" {
		return fs.ErrPermission
	}
	next := *c
	next.StoragePlan = plan
	if err := next.save(); err != nil {
		return err
	}
	c.StoragePlan = plan
	return nil
}

func (c *config) applyStorage(ctx context.Context, dir string) error {
	p := c.StoragePlan
	if p == nil {
		return nil
	}
	if c.path == "" {
		return fs.ErrPermission
	}
	next := *c
	next.StoragePlan = nil
	commit := func() error {
		if err := next.save(); err != nil {
			return err
		}
		*c = next
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.Action != clearShiki {
		if p.Action.folder() == "" || filepath.Base(p.To) != p.Action.folder() {
			return storage.ErrUnsafe
		}
		roots := protectedStorage(c.shikiRoot(dir), offlineRoot(c, false, dir), cacheRoot(), c.ImageDir, c.UpscaleDir)
		roots = append(roots, bookmarkStorage(dir)...)
		target, err := checkStorageTarget(p.To, roots)
		if err != nil {
			return err
		}
		if target != p.To {
			return storage.ErrUnsafe
		}
	}
	switch p.Action {
	case moveShiki, clearShiki:
		if p.From != c.shikiRoot(dir) || !filepath.IsAbs(p.From) {
			return storage.ErrUnsafe
		}
		if c.ShikiDir != "" {
			if err := storage.CheckLibrary(c.ShikiDir, c.ShikiLocation); err != nil {
				return err
			}
		}
		db, err := os.Lstat(filepath.Join(p.From, "shiki.db"))
		if err != nil {
			return err
		}
		if !db.Mode().IsRegular() {
			return storage.ErrUnsafe
		}
		if p.Action == clearShiki {
			if err := storage.ClearImages(p.From); err != nil {
				return err
			}
			return commit()
		}

		for _, path := range []string{c.path, filepath.Join(offlineRoot(c, false, dir), "offline"), c.ImageDir, c.UpscaleDir} {
			if path != "" && insideStorage(path, p.From) {
				return storage.ErrUnsafe
			}
		}
		next.ShikiDir = p.To
		return storage.Move(ctx, p.From, p.To, func() error {
			id, err := storage.Mark(p.To)
			if err != nil {
				return err
			}
			next.ShikiLocation = id
			return commit()
		})
	case changeImages, changeAI:

		if p.Action == changeImages {
			next.ImageDir = p.To
		} else {
			next.UpscaleDir = p.To
		}
		// Write the rebuildable cache only in a freshly created dedicated directory. Do not adopt an existing user folder with the same name.
		if err := os.Mkdir(p.To, 0700); err != nil {
			return err
		}
		if err := commit(); err != nil {
			_ = os.Remove(p.To)
			return err
		}
		return nil
	}
	return fs.ErrInvalid
}

func (action storageAction) folder() string {
	switch action {
	case moveShiki:
		return "Shiki"
	case changeImages:
		return "Sukimi-images"
	case changeAI:
		return "Sukimi-upscale"
	}
	return ""
}

func protectedStorage(local, offline, cache, images, ai string) []string {
	if images == "" {
		images = cache
	}
	if ai == "" {
		ai = cache
	}
	return []string{local, filepath.Join(offline, "offline"), filepath.Join(cache, "upscale-plugins"), filepath.Join(images, "covers"), filepath.Join(images, "pages"), filepath.Join(ai, "upscale-cache")}
}

// bookmarkStorage lists the folders under root that hold the originals of bookmarked pages and the other halves of spreads.
func bookmarkStorage(root string) []string {
	if root == "" {
		return nil
	}
	return []string{bookmarkmedia.Root(root), bookmarkMateRoot(root)}
}

func checkStorageTarget(to string, protected []string) (string, error) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(to))
	if err != nil {
		return "", err
	}
	to = filepath.Join(parent, filepath.Base(to))
	if !filepath.IsAbs(to) {
		return "", storage.ErrUnsafe
	}
	for _, root := range protected {
		if root == "" {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		if insideStorage(to, root) {
			return "", storage.ErrUnsafe
		}
	}
	if _, err := os.Lstat(to); err == nil {
		return "", fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	f, err := os.CreateTemp(parent, ".sukimi-write-*")
	if err != nil {
		return "", err
	}
	return to, errors.Join(f.Close(), os.Remove(f.Name()))
}

func insideStorage(path, root string) bool {
	if path == "" || root == "" {
		return false
	}
	resolvedPath := resolveExistingPath(path)
	resolvedRoot := resolveExistingPath(root)
	rel, err := filepath.Rel(strings.ToLower(resolvedRoot), strings.ToLower(resolvedPath))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// resolveExistingPath resolves symlinks along the longest existing ancestor of path
// and reattaches any trailing components that do not exist yet.
func resolveExistingPath(path string) string {
	if path == "" {
		return ""
	}
	cur := filepath.Clean(path)
	if abs, err := filepath.Abs(cur); err == nil {
		cur = abs
	}
	fallback := cur
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return fallback
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

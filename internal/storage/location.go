package storage

import (
	"crypto/rand"
	"os"
	"path/filepath"
)

// Mark writes a library identity marker that is published with the migrated
// copy. A replacement disk can reuse the same drive letter, so a database
// with the expected name is not enough to identify the library.
func Mark(dir string) (string, error) {
	id := rand.Text()
	f, err := os.OpenFile(filepath.Join(dir, ".sukimi-"+id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return "", err
	}
	return id, f.Close()
}

func CheckLibrary(dir, id string) error {
	if err := checkPath(dir, nil); err != nil {
		return err
	}
	if id == "" || !filepath.IsLocal(id) || filepath.Base(id) != id {
		return ErrUnsafe
	}
	for _, name := range []string{"shiki.db", ".sukimi-" + id} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || linked(info) {
			return ErrUnsafe
		}
	}
	return nil
}

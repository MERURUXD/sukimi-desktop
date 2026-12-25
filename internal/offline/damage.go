package offline

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// A damaged manifest hides only its own title. The title stays out of the index,
// which keeps every cleanup path away from its directory, and nothing may write
// to it: a new manifest would unlist the chapters that are still on disk, and
// the next Open would then sweep them as orphans.

// BrokenManga is a title skipped by Open because its manifest cannot be decoded.
type BrokenManga struct {
	ID     int
	Title  string // Empty if the damaged file no longer contains it.
	Folder string // Title directory, relative to the offline root.
}

// BrokenMangaError refuses an operation that would overwrite or delete a damaged title.
type BrokenMangaError struct{ Folder string }

func (e *BrokenMangaError) Error() string {
	return "the offline manifest in " + e.Folder + " is damaged"
}

var errManifestID = errors.New("manifest ID does not match its directory")

// readManga returns an IndexDecodeError if the manifest is damaged. An empty
// JSON value decodes without an error, so the ID must match the directory too.
func (s *Store) readManga(id int) (*Manga, error) {
	m := &Manga{}
	if err := readJSON(filepath.Join(s.mangaDir(id), mangaFile), m); err != nil {
		return nil, err
	}
	if m.ID != id {
		return nil, &IndexDecodeError{cause: errManifestID}
	}
	return m, nil
}

func (s *Store) skipBroken(id int, cause error) {
	log.Printf("Skipping offline title %d: %v", id, cause)
	b, _ := os.ReadFile(filepath.Join(s.mangaDir(id), mangaFile))
	s.broken = append(s.broken, BrokenManga{
		ID: id, Title: salvageTitle(b),
		Folder: filepath.Join("offline", filepath.Base(s.dir), filepath.Base(s.mangaDir(id))),
	})
}

// salvageTitle reads the title from a truncated manifest, which stores it before the chapters.
func salvageTitle(b []byte) string {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return ""
	}
	for {
		key, err := dec.Token()
		if err != nil {
			return ""
		}
		if key == "title" {
			title, _ := dec.Token()
			text, _ := title.(string)
			return text
		}
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return ""
		}
	}
}

// Broken lists the titles that Open skipped, ordered by ID.
func (s *Store) Broken() []BrokenManga {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.broken)
}

// CheckManga returns a BrokenMangaError if the title cannot be saved because its
// manifest is damaged. It accepts the title again once its directory is gone.
func (s *Store) CheckManga(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkManga(id)
}

func (s *Store) checkManga(id int) error {
	i := slices.IndexFunc(s.broken, func(b BrokenManga) bool { return b.ID == id })
	if i < 0 {
		return nil
	}
	// With the whole store missing, the volume is probably gone rather than the title.
	if _, err := os.Lstat(s.dir); err == nil {
		if _, err := os.Lstat(s.mangaDir(id)); errors.Is(err, os.ErrNotExist) {
			s.broken = slices.Delete(s.broken, i, i+1)
			return nil
		}
	}
	return &BrokenMangaError{Folder: s.broken[i].Folder}
}

// SetAside returns the names of damaged queue files that Open renamed.
func (s *Store) SetAside() []string { return slices.Clone(s.setAside) }

// loadQueue reads a queue file. A damaged one is renamed so the library still
// opens and the next write cannot replace the original. If the rename fails,
// Open fails too.
func loadQueue[T any](s *Store, name string) ([]T, error) {
	path := filepath.Join(s.dir, name)
	var queue []T
	err := readJSON(path, &queue)
	var damaged *IndexDecodeError
	switch {
	case err == nil:
		return queue, nil
	case errors.Is(err, os.ErrNotExist):
		return nil, nil
	case !errors.As(err, &damaged):
		return nil, err
	}
	kept, moveErr := setAside(path)
	if moveErr != nil {
		return nil, errors.Join(err, moveErr)
	}
	log.Printf("Set aside a damaged offline queue as %s: %v", filepath.Base(kept), err)
	s.setAside = append(s.setAside, filepath.Base(kept))
	return nil, nil
}

func setAside(path string) (string, error) {
	base := path + ".corrupt-" + time.Now().UTC().Format("20060102-150405")
	to := base
	for i := 1; ; i++ {
		_, err := os.Lstat(to)
		if errors.Is(err, os.ErrNotExist) {
			return to, os.Rename(path, to)
		}
		if err != nil {
			return "", err
		}
		to = fmt.Sprintf("%s-%d", base, i)
	}
}

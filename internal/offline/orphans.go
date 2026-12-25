package offline

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Orphan describes offline data for a backend or instance replaced at the same address.
type Orphan struct {
	Owner    backend.Account
	Chapters int
	Bytes    int64
	Pending  int // progress entries that can no longer be sent to their owner
}

// Orphans lists offline directories at addr that belong to an instance other
// than current. It checks owner.json, or the legacy Suwayomi directory named
// for the address digest. A legacy directory still eligible for claim is not
// an orphan. Entries with neither saved chapters nor pending progress are
// omitted. Errors opening individual directories are returned alongside results.
func Orphans(root, addr string, current backend.Instance) ([]Orphan, error) {
	if root == "" || current.Key() == "" {
		return nil, nil
	}
	addr = strings.TrimRight(addr, "/")
	base := filepath.Join(root, "offline")
	entries, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	legacy := backend.SuwayomiAt(addr).Unclaimed()
	var out []Orphan
	var bad error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var rec ownerRecord
		switch err := readJSON(filepath.Join(base, e.Name(), ownerFile), &rec); {
		case err == nil:
			if rec.Addr != addr || rec.Instance == current || !rec.Resolved() || e.Name() != backend.DirName(rec.Key()) {
				continue
			}
		case errors.Is(err, os.ErrNotExist) && e.Name() == backend.DirName(legacy.Key()) && legacy.Instance != current:
			rec.Account = legacy
		default:
			continue
		}
		st, err := Open(root, rec.Account, addr)
		if err != nil {
			bad = errors.Join(bad, err) // one unreadable directory should not block the rest
			continue
		}
		if len(st.broken) > 0 {
			bad = errors.Join(bad, &BrokenMangaError{Folder: st.broken[0].Folder}) // Discard refuses it, so do not offer it
			continue
		}
		// An interrupted Discard leaves metadata for chapters it already moved aside.
		// Count them so the directory stays listed and removal can be retried.
		o := Orphan{Owner: rec.Account, Chapters: st.Count() + st.missing, Bytes: st.Usage(), Pending: len(st.Pending())}
		if o.Chapters > 0 || o.Pending > 0 {
			out = append(out, o)
		}
	}
	return out, bad
}

// Discard removes the owner's tracked chapter directories and offline metadata.
// It leaves unrelated files outside those chapter directories in place, and
// removes nothing if a title's manifest is damaged. Remove
// owner.json last so an interrupted cleanup can still be identified and retried.
// The caller must ensure no other Store has the directory open.
func Discard(root string, owner backend.Account, addr string) error {
	s, err := Open(root, owner, addr)
	if err != nil {
		return err
	}
	if len(s.broken) > 0 {
		// Without the manifest, its chapters cannot be told apart from the user's files.
		return &BrokenMangaError{Folder: s.broken[0].Folder}
	}
	var trash []string
	var bad error
	for _, m := range s.idx.Mangas {
		dir := s.mangaDir(m.ID)
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			bad = errors.Join(bad, err)
		}
		var asideTrash []string
		var extraIDs []int
		seen := map[int]bool{}
		for _, c := range m.Chapters {
			if c.Saved() {
				seen[c.ID] = true
				final := s.chapterDir(m.ID, c.ID)
				bad = errors.Join(bad, s.discardOverwrite(final, &trash), s.trash(final, &trash))
			}
		}
		for _, e := range entries {
			if e.IsDir() && markedChapterTrash(e.Name()) {
				asideTrash = append(asideTrash, filepath.Join(dir, e.Name()))
				continue
			}
			var id int
			var ok bool
			if e.Type().IsRegular() {
				id, ok = parseChapterMarkedName(e.Name(), txnMark)
			} else if e.IsDir() {
				id, ok = parseChapterMarkedName(e.Name(), nextMark)
			}
			if ok && !seen[id] {
				seen[id] = true
				extraIDs = append(extraIDs, id)
			}
		}
		for _, id := range extraIDs {
			bad = errors.Join(bad, s.discardOverwrite(s.chapterDir(m.ID, id), &trash))
		}
		trash = append(trash, asideTrash...)
	}
	if err := errors.Join(bad, removeTrash(trash)); err != nil {
		return err
	}
	for _, m := range s.idx.Mangas {
		dir := s.mangaDir(m.ID)
		bad = errors.Join(bad, removeFile(filepath.Join(dir, coverFile)), removeFile(filepath.Join(dir, mangaFile)))
		os.Remove(dir) // leave the directory if it still contains the user's files
	}
	if err := errors.Join(bad, removeFile(filepath.Join(s.dir, pendingFile)), removeFile(filepath.Join(s.dir, readingFile))); err != nil {
		return err
	}
	if err := removeFile(filepath.Join(s.dir, ownerFile)); err != nil {
		return err
	}
	os.Remove(s.dir)
	return nil
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

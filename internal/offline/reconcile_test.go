package offline

import (
	"os"
	"path/filepath"
	"testing"
)

// An exit or a full disk between moving a chapter directory aside and saving the manifest leaves the manifest
// listing pages that no longer exist. Reopening must offer the chapter for saving again rather than for reading.
func TestOpenDropsChaptersWhoseDirectoryIsGone(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "a", "bb")
	saveChapter(t, s, 7, 72, "ccc")
	if err := s.Record(Progress{Chapter: 71, Page: 1, Read: true, At: 200}, true); err != nil {
		t.Fatal(err)
	}

	// Put back the manifest that preceded the deletion, as if the save after it never happened.
	manifest := filepath.Join(s.mangaDir(7), mangaFile)
	before, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(71); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, before, 0o644); err != nil {
		t.Fatal(err)
	}

	s = open(t, root)
	if s.Has(71) || s.Pages(71) != 0 {
		t.Fatalf("Chapter without files is still reported as saved with %d pages", s.Pages(71))
	}
	if !s.Has(72) || s.Count() != 1 || s.Usage() != 3 {
		t.Fatalf("Remaining copies: Has(72)=%v, count %d, usage %d; want true, 1, 3", s.Has(72), s.Count(), s.Usage())
	}
	if m := s.Mangas()[0]; !m.Chapters[0].Read || m.Chapters[0].LastPage != 1 || len(s.Pending()) != 1 {
		t.Fatalf("Reading progress was lost with the files: %+v, pending %v", m.Chapters[0], s.Pending())
	}

	saveChapter(t, s, 7, 71, "again")
	s = open(t, root)
	if b, err := s.Page(71, 0); err != nil || string(b) != "again" {
		t.Fatalf("Chapter saved again reads %q, %v", b, err)
	}
}

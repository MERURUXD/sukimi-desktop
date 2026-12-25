package offline

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func damage(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A damaged manifest must hide only its own title. The original manifest, cover,
// and pages survive opening, cleanup, and attempts to save the title again.
func TestBrokenMangaFileSkipsOnlyThatTitle(t *testing.T) {
	for name, tc := range map[string]struct{ content, title string }{
		"empty":     {"", ""},
		"zeros":     {strings.Repeat("\x00", 64), ""},
		"null":      {"null", ""},
		"truncated": {`{"id":7,"seq":1,"title":"星海","chapters":[{"id":71,`, "星海"},
		"other id":  {`{"id":9,"seq":1,"title":"星海","chapters":[]}`, "星海"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			s := open(t, root)
			other := Manga{ID: 8, Title: "雨巷", Chapters: []Chapter{{ID: 81, Order: 1, Name: "第 1 话", Read: true}}}
			for _, m := range []Manga{work(), other} {
				if err := s.PutManga(m, 1); err != nil {
					t.Fatal(err)
				}
			}
			saveChapter(t, s, 7, 71, "page")
			saveChapter(t, s, 8, 81, "other")
			if err := s.SaveCover(7, []byte("cover")); err != nil {
				t.Fatal(err)
			}
			manifest := filepath.Join(s.mangaDir(7), mangaFile)
			damage(t, manifest, tc.content)

			intact := func(step string) {
				t.Helper()
				if got := readFile(t, manifest); got != tc.content {
					t.Fatalf("%s changed the damaged manifest to %q", step, got)
				}
				if readFile(t, filepath.Join(s.chapterDir(7, 71), pageName(0))) != "page" || readFile(t, filepath.Join(s.mangaDir(7), coverFile)) != "cover" {
					t.Fatalf("%s changed files of the damaged title", step)
				}
			}
			s = open(t, root)
			intact("Open")
			if got := s.Mangas(); len(got) != 1 || got[0].ID != 8 || !s.Has(81) || s.Has(71) {
				t.Fatalf("The other title should stay readable: %+v", got)
			}
			folder := filepath.Join("offline", filepath.Base(s.dir), "m7")
			if got := s.Broken(); !slices.Equal(got, []BrokenManga{{ID: 7, Title: tc.title, Folder: folder}}) {
				t.Fatalf("Broken = %+v", got)
			}

			var broken *BrokenMangaError
			if err := s.PutManga(work(), 2); !errors.As(err, &broken) || broken.Folder != folder {
				t.Fatalf("Saving a damaged title returned %v", err)
			}
			intact("PutManga")
			if _, err := s.Expire(1 << 40); err != nil {
				t.Fatal(err)
			}
			if err := s.Delete(71, 81); err != nil {
				t.Fatal(err)
			}
			s.Trim(0, 0)
			intact("Cleanup")
			if err := Discard(root, server, addr); !errors.As(err, &broken) {
				t.Fatalf("Discard returned %v", err)
			}
			if _, err := os.Stat(filepath.Join(s.dir, ownerFile)); err != nil {
				t.Fatalf("Discard removed files before refusing: %v", err)
			}
			open(t, root)
			intact("Reopening")

			// Once the user moves the folder away, the title can be saved again without reopening.
			if err := os.Rename(s.mangaDir(7), filepath.Join(root, "moved")); err != nil {
				t.Fatal(err)
			}
			if err := s.PutManga(work(), 3); err != nil {
				t.Fatal(err)
			}
			saveChapter(t, s, 7, 71, "again")
			if s = open(t, root); !s.Has(71) || len(s.Broken()) != 0 {
				t.Fatal("The title saved again should be readable")
			}
		})
	}
}

// If the volume disappears, a damaged title only looks gone and must stay blocked.
func TestBrokenMangaStaysBlockedWithoutVolume(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	damage(t, filepath.Join(s.mangaDir(7), mangaFile), "")
	s = open(t, root)
	if err := os.Rename(s.dir, s.dir+"-away"); err != nil {
		t.Fatal(err)
	}
	var broken *BrokenMangaError
	if err := s.CheckManga(7); !errors.As(err, &broken) {
		t.Fatalf("CheckManga returned %v", err)
	}
}

// A damaged queue keeps its content under a new name, and later writes start a
// fresh queue without touching it.
func TestBrokenQueueIsSetAside(t *testing.T) {
	for _, name := range []string{pendingFile, readingFile} {
		for _, content := range []string{"", `[{"chapter":71,`, `[{"chapter":71,"id":"a"},{"chapter":"x"}]`} {
			t.Run(name+content, func(t *testing.T) {
				root := t.TempDir()
				s := open(t, root)
				if err := s.PutManga(work(), 1); err != nil {
					t.Fatal(err)
				}
				saveChapter(t, s, 7, 71, "page")
				damage(t, filepath.Join(s.dir, name), content)

				s = open(t, root)
				kept := s.SetAside()
				if len(kept) != 1 || !strings.HasPrefix(kept[0], name+".corrupt-") {
					t.Fatalf("SetAside = %q", kept)
				}
				if !s.Has(71) || len(s.Pending()) != 0 || len(s.Reading()) != 0 {
					t.Fatal("The library should open with an empty queue")
				}
				if err := s.Record(Progress{Chapter: 71, Page: 1, At: 5}, true); err != nil {
					t.Fatal(err)
				}
				if err := s.KeepReading(backend.ReadingSession{ID: "b", Chapter: 71}); err != nil {
					t.Fatal(err)
				}
				s = open(t, root)
				if len(s.SetAside()) != 0 || len(s.Pending()) != 1 || len(s.Reading()) != 1 {
					t.Fatalf("New progress was not kept: aside=%q pending=%v reading=%v", s.SetAside(), s.Pending(), s.Reading())
				}
				if got := readFile(t, filepath.Join(s.dir, kept[0])); got != content {
					t.Fatalf("The damaged file was changed to %q", got)
				}
			})
		}
	}
}

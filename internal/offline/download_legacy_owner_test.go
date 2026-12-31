package offline

import (
	"errors"
	"slices"
	"testing"
)

// The server moved chapter 71 from manga 7 to manga 8 without changing its ID.
// Both titles already had device downloads when the new listing arrived.
func mergedDeviceStore(t *testing.T, root string, currentFirst bool) *Store {
	t.Helper()
	s := open(t, root)
	current := Manga{ID: 8, Chapters: []Chapter{{ID: 81, Order: 1}}}
	titles := []Manga{work(), current}
	if currentFirst {
		slices.Reverse(titles)
	}
	for _, m := range titles {
		if err := s.PutManga(m, 1); err != nil {
			t.Fatal(err)
		}
	}
	saveChapter(t, s, 7, 71, "old-1", "old-2", "old-3")
	saveChapter(t, s, 8, 81, "other")
	current.Chapters = append(current.Chapters, Chapter{ID: 71, Order: 2})
	if err := s.PutMangaAt(current, 101, s.Stamp()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDownloadLegacyOwnerReadsAndRecords(t *testing.T) {
	for _, tc := range []struct {
		name         string
		currentFirst bool
	}{{"saved first", false}, {"listing first", true}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			s := mergedDeviceStore(t, root, tc.currentFirst)
			check := func() {
				t.Helper()
				page, err := s.Page(71, 2)
				if err != nil || string(page) != "old-3" || s.Pages(71) != 3 || s.MangaOf(71) != 7 || s.Count() != 2 {
					t.Fatalf("owner=%d pages=%d last=%q count=%d err=%v", s.MangaOf(71), s.Pages(71), page, s.Count(), err)
				}
			}
			check()
			s = open(t, root)
			check()
			p := Progress{Chapter: 71, Page: 1, At: 102, ServerManga: 8}
			if err := s.Record(p, true); err != nil {
				t.Fatal(err)
			}
			// A subsequent offline turn only knows the old title.
			p.Page, p.At = 2, 103
			if err := s.Record(Progress{Chapter: 71, Page: p.Page, At: p.At, ServerManga: 7}, true); err != nil {
				t.Fatal(err)
			}
			s = open(t, root)
			if got := s.PendingByManga(); len(got) != 1 || !slices.Equal(got[7], []Progress{p}) {
				t.Fatalf("lost the local or server owner: %+v", got)
			}
			for _, m := range s.Mangas() {
				for _, c := range m.Chapters {
					if c.ID != 71 {
						continue
					}
					wantPage := 0
					if m.ID == 7 {
						wantPage = 2
					}
					if c.Saved() != (m.ID == 7) || c.LastPage != wantPage {
						t.Fatalf("wrong progress in manga %d: %+v", m.ID, c)
					}
				}
			}
			if err := s.MarkChapters([]int{71, 81}, true, 104); err != nil {
				t.Fatal(err)
			}
			s = open(t, root)
			if len(s.Pending()) != 0 {
				t.Fatalf("explicit mark left pending progress: %+v", s.Pending())
			}
			for _, m := range s.Mangas() {
				for _, c := range m.Chapters {
					if c.Saved() && (!c.Read || c.DoneAt != 104) {
						t.Fatalf("missed saved chapter in manga %d: %+v", m.ID, c)
					}
					if c.ID == 71 && m.ID == 8 && c.Read {
						t.Fatalf("marked the empty listing as well: %+v", c)
					}
				}
			}
			check()
		})
	}
}

func TestDownloadLegacyOwnerDeleteAndResave(t *testing.T) {
	root := t.TempDir()
	s := mergedDeviceStore(t, root, false)
	p := Progress{Chapter: 71, Page: 1, At: 105, ServerManga: 8}
	if err := s.Record(p, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(71); err != nil {
		t.Fatal(err)
	}
	s = open(t, root)
	if s.Has(71) || s.Pages(71) != 0 || !s.Queued(p) || !s.Tracks(7) || !s.Has(81) || exists(s.chapterDir(7, 71)) {
		t.Fatalf("unexpected files or pending progress: %+v %+v", s.Mangas(), s.Pending())
	}
	if err := s.Settle(p); err != nil {
		t.Fatal(err)
	}
	if s.Tracks(7) || s.MangaOf(71) != 8 || len(s.Pending()) != 0 {
		t.Fatalf("pruning the old title lost the surviving listing: %d, %+v", s.MangaOf(71), s.Pending())
	}
	saveChapter(t, s, 8, 71, "replacement")
	s = open(t, root)
	if got, err := s.Page(71, 0); err != nil || string(got) != "replacement" || s.Pages(71) != 1 || s.MangaOf(71) != 8 {
		t.Fatalf("new download: %q, %v, %+v", got, err, s.Mangas())
	}
	if got, err := s.Page(81, 0); err != nil || string(got) != "other" {
		t.Fatalf("unrelated chapter changed: %q, %v", got, err)
	}
}

func TestDownloadLegacyOwnerRejectsForeignWrite(t *testing.T) {
	root := t.TempDir()
	s := mergedDeviceStore(t, root, true)
	if w, err := s.Begin(8, 71); !errors.Is(err, ErrChapterNotListed) {
		if w != nil {
			w.Abort()
		}
		t.Fatalf("second device copy under another title: %v", err)
	}
	saveChapter(t, s, 7, 71, "updated")
	if err := s.Delete(81); err != nil {
		t.Fatal(err)
	}
	for _, st := range []*Store{s, open(t, root)} {
		got, err := st.Page(71, 0)
		if err != nil || string(got) != "updated" || st.Pages(71) != 1 || st.MangaOf(71) != 7 || st.Tracks(8) {
			t.Fatalf("pruning another listing affected the file: %q %v %+v", got, err, st.Mangas())
		}
	}
}

func TestDownloadLegacyOwnerRechecksWriterAtCommit(t *testing.T) {
	root := t.TempDir()
	s := mergedDeviceStore(t, root, false)
	saveChapter(t, s, 7, 72, "keep")
	if err := s.Delete(71); err != nil {
		t.Fatal(err)
	}
	stale, err := s.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	defer stale.Abort()
	if err := stale.Add([]byte("stale")); err != nil {
		t.Fatal(err)
	}

	// A queued listing can restore the chapter under its new title even
	// though an older title still lists it without any pages.
	if err := s.PutManga(Manga{ID: 8, Chapters: []Chapter{{ID: 81}}}, 102); err != nil {
		t.Fatal(err)
	}
	queued := Manga{ID: 8, Chapters: []Chapter{{ID: 71}}}
	current, err := s.BeginFromListing(8, 71, &queued)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Abort()
	if err := current.Add([]byte("current")); err != nil {
		t.Fatal(err)
	}
	if err := current.Commit(103); err != nil {
		t.Fatal(err)
	}
	if err := stale.Commit(104); !errors.Is(err, ErrChapterNotListed) {
		t.Fatalf("stale writer committed over another title: %v", err)
	}
	for _, st := range []*Store{s, open(t, root)} {
		page, err := st.Page(71, 0)
		if err != nil || string(page) != "current" || st.MangaOf(71) != 8 || st.Count() != 3 || exists(st.chapterDir(7, 71)) {
			t.Fatalf("wrong copy after competing saves: %q, %v, %+v", page, err, st.Mangas())
		}
	}
}

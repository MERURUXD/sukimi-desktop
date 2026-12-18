package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// workSources builds sources by name. Chapter IDs for source k are (k+1)*100 plus their sequence numbers.
func workSources(names ...[]string) ([]workch.Source, map[workch.Ref]backend.Chapter) {
	var srcs []workch.Source
	chs := map[workch.Ref]backend.Chapter{}
	for k, list := range names {
		src := workch.Source{Manga: k + 1, Title: "潮汐"}
		for i, name := range list {
			id := (k+1)*100 + i
			src.Chapters = append(src.Chapters, workch.Chapter{ID: id, Name: name})
			chs[workch.Ref{Manga: k + 1, Chapter: id}] = backend.Chapter{ID: id, Name: name}
		}
		srcs = append(srcs, src)
	}
	return srcs, chs
}

func TestUnreadVersionsOnePerChapter(t *testing.T) {
	srcs, chs := workSources(numbered("第%d话", 1, 3), numbered("第%d话", 1, 5))
	u := workch.Unify(1, srcs, nil)
	if got := unreadVersions(u, chs, 1); !slices.Equal(got, []int{100, 101, 102, 203, 204}) {
		t.Fatalf("reading source 1: %v; want chapters 1–3 from that source and 4–5 filled in from source 2", got)
	}
	if got := unreadVersions(u, chs, 2); !slices.Equal(got, []int{200, 201, 202, 203, 204}) {
		t.Fatalf("unexpected download choices when reading source 2: %v", got)
	}

	// Skip a chapter if any version is read or downloaded. Use another source if a version is no longer available.
	mark := func(r workch.Ref, f func(*backend.Chapter)) {
		c := chs[r]
		f(&c)
		chs[r] = c
	}
	mark(workch.Ref{Manga: 2, Chapter: 200}, func(c *backend.Chapter) { c.Read = true })
	mark(workch.Ref{Manga: 1, Chapter: 101}, func(c *backend.Chapter) { c.Downloaded = true })
	mark(workch.Ref{Manga: 1, Chapter: 102}, func(c *backend.Chapter) { c.Missing = true })
	if got := unreadVersions(u, chs, 1); !slices.Equal(got, []int{202, 203, 204}) {
		t.Fatalf("unexpected download choices for read, downloaded or missing chapters: %v", got)
	}
}

func TestUnreadVersionsStableWithoutChapters(t *testing.T) {
	srcs, chs := workSources(nil, numbered("第%d话", 1, 2))
	u := workch.Unify(1, srcs, nil)
	if got := unreadVersions(u, chs, 1); !slices.Equal(got, []int{200, 201}) {
		t.Fatalf("if the preferred source has no chapters, use a source that has them: %v", got)
	}
}

func TestUnreadVersionsSkipsOtherSequences(t *testing.T) {
	srcs, chs := workSources(numbered("第%d话", 1, 3), numbered("第%d卷", 1, 2))
	u := workch.Unify(1, srcs, nil)
	if len(u.Sequences) < 2 {
		t.Skipf("the volume-based source merged into the main sequence, so a separate sequence cannot be tested: %+v", u.Sequences)
	}
	if got := unreadVersions(u, chs, 1); !slices.Equal(got, []int{100, 101, 102}) {
		t.Fatalf("do not download from a source in a separate sequence: %v", got)
	}
	if got := unreadVersions(u, chs, 2); !slices.Equal(got, []int{200, 201}) {
		t.Fatalf("when reading the volume-based source, download only from its sequence: %v", got)
	}
}

// Choose the download source using reading history across the whole work, including non-favorited members. If no version has been read, use the preferred source.
func TestRecentMemberUsesAllMembers(t *testing.T) {
	srcs, chs := workSources(numbered("第%d话", 1, 3), numbered("第%d话", 1, 3))
	if got := recentMember(chs, 1); got != 1 {
		t.Fatalf("when nothing has been read, use the preferred source; got %d", got)
	}
	set := func(r workch.Ref, at int64) {
		c := chs[r]
		c.LastReadAt = at
		chs[r] = c
	}
	set(workch.Ref{Manga: 1, Chapter: 100}, 100)
	set(workch.Ref{Manga: 2, Chapter: 201}, 200)
	if got := recentMember(chs, 1); got != 2 {
		t.Fatalf("source 2 was read most recently; got %d", got)
	}
	u := workch.Unify(1, srcs, nil)
	if got := unreadVersions(u, chs, recentMember(chs, 1)); !slices.Equal(got, []int{200, 201, 202}) {
		t.Fatalf("downloads should use source 2: %v", got)
	}
}

// On older servers, Library multi-select lists sources separately and acts only on the selected source. An action on a work card applies to all members.
func TestWholeWorkRespectsSourceRows(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	act(func() {
		card := &manga{id: 1, work: &shelfWork{Work: backend.Work{ID: 8, PrimaryMangaID: 1, MangaIDs: []int{1, 2, 3}}}}
		h.a.mangas = []*manga{{id: 1}, {id: 2}}
		h.a.shelfWorks = map[int]*manga{1: card, 2: card, 3: card}
	})()
	cases := []struct {
		name    string
		picking bool
		editor  backend.WorkLibraryEditor
		want    []int
	}{
		{"旧服务端多选", true, nil, []int{2}},
		{"旧服务端作品卡", false, nil, []int{2, 1, 3}},
		{"按作品改书库时多选", true, nopWorkEditor{}, []int{1, 2, 3}},
	}
	for _, tc := range cases {
		var got []int
		act(func() {
			h.a.picking, h.a.workEditor = tc.picking, tc.editor
			got = h.a.markTargets([]int{2})
		})()
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: Mark Read modified %v; want %v", tc.name, got, tc.want)
		}
	}
}

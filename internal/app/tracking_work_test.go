package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// workTrackFake supports tracking at the work level. Work 7 contains 1 (preferred) and 2, and pushes only forward progress like Shiki.
var _ backend.WorkTracking = (*workTrackFake)(nil)

type workTrackFake struct {
	backend.Conn
	backend.Works
	mu       sync.Mutex
	details  map[int]backend.MangaDetail
	tracks   []backend.WorkTrack
	advanced []float64
	bound    []float64
	marked   []int
}

var workTrackTracker = backend.Tracker{ID: 5, Name: "虚构追踪", LoggedIn: true, Statuses: []backend.TrackStatus{{Value: 1, Name: "在读"}}}

func newWorkTrackFake(a, b []string) *workTrackFake {
	f := &workTrackFake{details: map[int]backend.MangaDetail{}}
	for manga, names := range map[int][]string{1: a, 2: b} {
		d := backend.MangaDetail{ID: manga, Title: "虚构星海"}
		for i, name := range names {
			d.Chapters = append(d.Chapters, backend.Chapter{ID: manga*100 + i + 1, Name: name})
		}
		f.details[manga] = d
	}
	return f
}

func (f *workTrackFake) read(manga int, names ...string) {
	d := f.details[manga]
	for i := range d.Chapters {
		if slices.Contains(names, d.Chapters[i].Name) {
			d.Chapters[i].Read = true
		}
	}
}

func (f *workTrackFake) bind(remote string, progress float64, members ...int) {
	f.tracks = append(f.tracks, backend.WorkTrack{Track: backend.Track{ID: len(f.tracks) + 1, MangaID: members[0], TrackerID: 5,
		RemoteID: remote, LastChapterRead: progress}, MangaIDs: members})
}

func chapterNames(from, to int) []string {
	var out []string
	for n := from; n <= to; n++ {
		out = append(out, fmt.Sprintf("第%d话", n))
	}
	return out
}

func (f *workTrackFake) Trackers(context.Context) ([]backend.Tracker, error) {
	return []backend.Tracker{workTrackTracker}, nil
}
func (f *workTrackFake) WorkTrackingSupported(context.Context) (bool, error) { return true, nil }
func (f *workTrackFake) WorkForManga(_ context.Context, id int) (backend.Work, error) {
	if id != 1 && id != 2 {
		return backend.Work{}, backend.ErrNotFound
	}
	return backend.Work{ID: 7, Revision: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, nil
}
func (f *workTrackFake) MangaDetail(_ context.Context, id int, _ bool) (backend.MangaDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.details[id], nil
}
func (f *workTrackFake) WorkTracks(context.Context, int64) ([]backend.WorkTrack, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.tracks), nil
}
func (f *workTrackFake) find(tracker int, remote string) (int, error) {
	i := slices.IndexFunc(f.tracks, func(w backend.WorkTrack) bool { return w.TrackerID == tracker && w.RemoteID == remote })
	if i < 0 {
		return i, backend.ErrNotFound
	}
	for _, w := range f.tracks {
		if w.TrackerID == tracker && w.RemoteID != remote {
			return i, backend.ErrRejected
		}
	}
	return i, nil
}
func (f *workTrackFake) BindWorkTrack(_ context.Context, _ int64, tracker int, remote string, _ *bool, progress float64) (backend.WorkTrack, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bound = append(f.bound, progress)
	f.bind(remote, progress, 1, 2)
	return f.tracks[len(f.tracks)-1], nil
}
func (f *workTrackFake) AdvanceWorkTrack(_ context.Context, _ int64, tracker int, remote string, progress float64) (backend.WorkTrack, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i, err := f.find(tracker, remote)
	if err != nil {
		return backend.WorkTrack{}, err
	}
	f.advanced = append(f.advanced, progress)
	f.tracks[i].LastChapterRead = max(f.tracks[i].LastChapterRead, progress)
	return f.tracks[i], nil
}
func (f *workTrackFake) RefreshWorkTrack(_ context.Context, _ int64, tracker int, remote string) (backend.WorkTrack, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i, err := f.find(tracker, remote)
	if err != nil {
		return backend.WorkTrack{}, err
	}
	return f.tracks[i], nil
}
func (f *workTrackFake) UpdateWorkTrack(_ context.Context, _ int64, tracker int, remote string, _ backend.TrackPatch) (backend.WorkTrack, error) {
	return f.RefreshWorkTrack(context.Background(), 0, tracker, remote)
}
func (f *workTrackFake) UnbindWorkTrack(_ context.Context, _ int64, tracker int, remote string, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tracks = slices.DeleteFunc(f.tracks, func(w backend.WorkTrack) bool { return w.TrackerID == tracker && w.RemoteID == remote })
	return nil
}
func (f *workTrackFake) MarkChapters(_ context.Context, ids []int, read bool) ([]backend.Unread, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.marked = append(f.marked, ids...)
	return []backend.Unread{{Manga: 1}, {Manga: 2}}, nil
}

func runWorkTrack(f *workTrackFake, manga int, kind trackCommandKind) trackCommandResult {
	return runTrackCommand(context.Background(), f, manga, trackCommand{kind: kind}, nil, false, []backend.Tracker{workTrackTracker}, true)
}

// Reading the fallback source advances work progress. If A is read through chapter 10 and B through 15, push 15 rather than the preferred source's 10.
func TestWorkTrackPushUsesUnifiedChapters(t *testing.T) {
	f := newWorkTrackFake(chapterNames(1, 10), chapterNames(1, 30))
	f.read(1, chapterNames(1, 10)...)
	f.read(2, chapterNames(11, 15)...)
	f.bind("77", 3, 1, 2)
	out := runWorkTrack(f, 2, trackPush)
	if out.err != nil || !slices.Equal(f.advanced, []float64{15}) {
		t.Fatalf("Push result %v, error %v", f.advanced, out.err)
	}
	if len(out.records) != 1 || out.records[0].MangaID != 2 || out.records[0].LastChapterRead != 15 {
		t.Fatalf("Tracking record: %+v", out.records)
	}
	// Do not push if the tracker is already at or ahead of local progress.
	f.advanced = nil
	if out := runWorkTrack(f, 1, trackPush); out.err != nil || len(f.advanced) != 0 {
		t.Fatalf("Repeated push result %v, error %v", f.advanced, out.err)
	}
}

// If this entry leaves the work after the panel loads, the displayed projected record belongs to another member and cannot be used for an entry-level write.
func TestWorkTrackDetachedMemberDoesNotWriteProjection(t *testing.T) {
	f := &detachedTrackFake{newWorkTrackFake(nil, nil)}
	projected := backend.Track{ID: 1, MangaID: 3, TrackerID: 5, RemoteID: "77"} // Record 1 belongs to member 2.
	status := 1
	out := runTrackCommand(context.Background(), f, 3, trackCommand{kind: trackUpdate, trackTarget: targetOfTrack(projected), patch: trackPatch{status: &status}},
		[]backend.Track{projected}, true, []backend.Tracker{workTrackTracker}, true)
	if out.err == nil || len(out.records) != 0 {
		t.Fatalf("A projection record was written: %+v, %v", out.records, out.err)
	}
}

type detachedTrackFake struct{ *workTrackFake }

func (f *detachedTrackFake) Tracks(context.Context, int) ([]backend.Track, error) { return nil, nil }

// If members link to different tracker entries, do not push. Explain the conflict so the user can unlink the extras.
func TestWorkTrackConflictBlocksSync(t *testing.T) {
	f := newWorkTrackFake(chapterNames(1, 10), chapterNames(1, 10))
	f.read(1, chapterNames(1, 5)...)
	f.bind("77", 0, 1)
	f.bind("78", 0, 2)
	out := runWorkTrack(f, 1, trackPush)
	var ce catalogError
	if !errors.As(out.err, &ce) || len(f.advanced) != 0 {
		t.Fatalf("Push result during a conflict %v, error %v", f.advanced, out.err)
	}
	if got := conflictedTrackers(out.records); !slices.Equal(got, []int{5}) {
		t.Fatalf("Conflicting sites: %v", got)
	}
}

// When pulling tracker progress, mark unread versions of the same chapter across all sources as read. Only include whole chapters with reliably identified numbers.
func TestWorkTrackPullMarksEveryVersion(t *testing.T) {
	f := newWorkTrackFake(append(chapterNames(1, 10), "番外"), chapterNames(1, 20))
	f.read(1, chapterNames(1, 10)...)
	f.read(2, chapterNames(11, 12)...)
	f.bind("77", 12, 1, 2)
	out := runWorkTrack(f, 1, trackPull)
	if out.err != nil {
		t.Fatal(out.err)
	}
	var want []int
	for n := 1; n <= 10; n++ {
		want = append(want, 200+n)
	}
	slices.Sort(f.marked)
	if !slices.Equal(f.marked, want) {
		t.Fatalf("Marked read %v, want %v", f.marked, want)
	}
}

// Link with progress calculated from unified chapters; the server does not compare chapter numbers across sources.
func TestWorkTrackBindSendsUnifiedProgress(t *testing.T) {
	f := newWorkTrackFake(chapterNames(1, 10), chapterNames(1, 30))
	f.read(2, chapterNames(1, 8)...)
	out := runTrackCommand(context.Background(), &searchingFake{f}, 1, trackCommand{kind: trackBind, trackTarget: trackTarget{trackerID: 5, remoteID: "77"}, keywords: []string{"虚构星海"}},
		nil, false, []backend.Tracker{workTrackTracker}, true)
	if out.err != nil || !slices.Equal(f.bound, []float64{8}) {
		t.Fatalf("Progress sent on linking %v, error %v", f.bound, out.err)
	}
}

type searchingFake struct{ *workTrackFake }

func (f *searchingFake) SearchTracker(context.Context, int, string) ([]backend.TrackSearchResult, error) {
	return []backend.TrackSearchResult{{RemoteID: "77", Title: "虚构星海"}}, nil
}

func TestWorkTrackProgressRules(t *testing.T) {
	unify := func(read []string, names ...[]string) (workch.Unified, map[workch.Ref]bool) {
		var sources []workch.Source
		done := map[workch.Ref]bool{}
		for i, list := range names {
			src := workch.Source{Manga: i + 1, Title: "虚构星海"}
			for j, name := range list {
				id := (i+1)*100 + j + 1
				src.Chapters = append(src.Chapters, workch.Chapter{ID: id, Name: name})
				if slices.Contains(read, name) {
					done[workch.Ref{Manga: i + 1, Chapter: id}] = true
				}
			}
			sources = append(sources, src)
		}
		return workch.Unify(1, sources, nil), done
	}
	cases := []struct {
		name  string
		read  []string
		lists [][]string
		want  float64
	}{
		{"拆开的一话只读了上篇不算", []string{"第1话", "第2话上"}, [][]string{{"第1话", "第2话上", "第2话下"}}, 1},
		{"拆开的一话读完几部分算", []string{"第1话", "第2话上", "第2话下"}, [][]string{{"第1话", "第2话上", "第2话下"}}, 2},
		{"只有下篇时读完也不算", []string{"第1话", "第2话下"}, [][]string{{"第1话", "第2话下"}}, 1},
		{"只有一部分时读完也不算", []string{"第1话", "第2话上"}, [][]string{{"第1话", "第2话上"}}, 1},
		{"只有第二部分时读完也不算", []string{"第1话", "第2话 Part 2"}, [][]string{{"第1话", "第2话 Part 2"}}, 1},
		{"番外与小数话不算", []string{"第1话", "第1.5话", "番外"}, [][]string{{"第1话", "第1.5话", "番外", "第2话"}}, 1},
		{"同号的推图不妨碍本话", []string{"第1话", "第2话"}, [][]string{{"第1话", "第2话", "推图02"}, {"第1话", "第2话", "推图02"}}, 2},
		{"只读了同号的推图不算", []string{"第1话", "推图02"}, [][]string{{"第1话", "第2话", "推图02"}, {"第1话", "第2话", "推图02"}}, 1},
		{"按季重新编号不推", []string{"第一季 第3话"}, [][]string{{"第一季 第1话", "第一季 第2话", "第一季 第3话", "第二季 第1话", "第二季 第2话", "第二季 第3话"}}, 0},
	}
	for _, c := range cases {
		u, read := unify(c.read, c.lists...)
		if got := workTrackProgress(u, read); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

type memberBooks struct {
	backend.Books
	details map[int]backend.MangaDetail
}

func (b memberBooks) MangaDetail(_ context.Context, id int, _ bool) (backend.MangaDetail, error) {
	return b.details[id], nil
}

// Chapters a source uploaded again still count toward tracking; as repeated numbers they would be in conflict and skipped.
func TestWorkTrackProgressAfterReupload(t *testing.T) {
	b := memberBooks{details: map[int]backend.MangaDetail{
		1: {ID: 1, Title: "虚构星海", Chapters: []backend.Chapter{
			{ID: 101, Name: "第1话", Missing: true}, {ID: 111, Name: "第1话"},
			{ID: 102, Name: "第2话", Missing: true}, {ID: 112, Name: "第2话"},
		}},
		2: {ID: 2, Title: "虚构星海", Chapters: []backend.Chapter{{ID: 201, Name: "第01話"}, {ID: 202, Name: "第02話"}, {ID: 203, Name: "第03話"}}},
	}}
	u, _, err := unifyMembers(t.Context(), b, 1, []int{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := workTrackProgress(u, map[workch.Ref]bool{{Manga: 1, Chapter: 111}: true, {Manga: 1, Chapter: 112}: true}); got != 2 {
		t.Errorf("progress = %v; want 2", got)
	}
}

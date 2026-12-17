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

// workTrackFake 是支持作品级追踪的服务端：作品 7 由 1（首选）和 2 组成，只前进的推送同 Shiki。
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

// 读备用来源也推进作品的进度：A 读完 1–10 话，B 接着读到 15 话，推的是 15 而不是首选来源自己的 10。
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
	// 网站已经不低于本地时不推。
	f.advanced = nil
	if out := runWorkTrack(f, 1, trackPush); out.err != nil || len(f.advanced) != 0 {
		t.Fatalf("Repeated push result %v, error %v", f.advanced, out.err)
	}
}

// 面板载入后这一部被移出作品：界面上的投影记录是别的成员的，不能拿它按条目写。
func TestWorkTrackDetachedMemberDoesNotWriteProjection(t *testing.T) {
	f := &detachedTrackFake{newWorkTrackFake(nil, nil)}
	projected := backend.Track{ID: 1, MangaID: 3, TrackerID: 5, RemoteID: "77"} // 1 是成员 2 的记录
	status := 1
	out := runTrackCommand(context.Background(), f, 3, trackCommand{kind: trackUpdate, recordID: 1, patch: trackPatch{status: &status}},
		[]backend.Track{projected}, true, []backend.Tracker{workTrackTracker}, true)
	if out.err == nil || len(out.records) != 0 {
		t.Fatalf("A projection record was written: %+v, %v", out.records, out.err)
	}
}

type detachedTrackFake struct{ *workTrackFake }

func (f *detachedTrackFake) Tracks(context.Context, int) ([]backend.Track, error) { return nil, nil }

// 成员绑了不同条目时不推，说出冲突，由用户解除多余的。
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

// 拉回网站进度时各来源同一话的未读版本都标已读，只标可靠认号的整话。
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

// 绑定时带上按统一章节算的进度，服务端不比不同来源的话号。
func TestWorkTrackBindSendsUnifiedProgress(t *testing.T) {
	f := newWorkTrackFake(chapterNames(1, 10), chapterNames(1, 30))
	f.read(2, chapterNames(1, 8)...)
	out := runTrackCommand(context.Background(), &searchingFake{f}, 1, trackCommand{kind: trackBind, trackerID: 5, remoteID: "77", keywords: []string{"虚构星海"}},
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
		{"按季重新编号不推", []string{"第一季 第3话"}, [][]string{{"第一季 第1话", "第一季 第2话", "第一季 第3话", "第二季 第1话", "第二季 第2话", "第二季 第3话"}}, 0},
	}
	for _, c := range cases {
		u, read := unify(c.read, c.lists...)
		if got := workTrackProgress(u, read); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

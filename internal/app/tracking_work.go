package app

import (
	"context"
	"errors"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// trackScope 是一次追踪操作的对象：多来源作品在服务端支持作品级追踪时按作品，其余按条目。
type trackScope struct {
	work    int64
	primary int
	members []int
}

func (sc trackScope) byWork() bool { return sc.work != 0 }

// trackScopeOf 每次操作都按服务端此刻的归属定，不用界面里可能过时的作品。
func trackScopeOf(ctx context.Context, s backend.Conn, mangaID int) (trackScope, error) {
	wt, ok := s.(backend.WorkTracking)
	ws, ok2 := s.(backend.Works)
	if !ok || !ok2 {
		return trackScope{}, nil
	}
	if supported, err := wt.WorkTrackingSupported(ctx); err != nil || !supported {
		return trackScope{}, err
	}
	w, err := ws.WorkForManga(ctx, mangaID)
	if errors.Is(err, backend.ErrNotFound) || err == nil && len(w.MangaIDs) < 2 {
		return trackScope{}, nil
	}
	if err != nil {
		return trackScope{}, err
	}
	return trackScope{work: w.ID, primary: w.PrimaryMangaID, members: w.MangaIDs}, nil
}

// acceptWork 认作品级写操作的结果：条目对得上、打开的这一部在绑定里，再整份重读（这时各成员的记录一致）。
func (out *trackCommandResult) acceptWork(ctx context.Context, s backend.Conn, sc trackScope, mangaID int, w backend.WorkTrack, err error, trackerID int, remoteID string, unconfirmed catalogError) error {
	if err != nil {
		return incomplete(err, unconfirmed)
	}
	if w.TrackerID != trackerID || w.RemoteID != remoteID || !slices.Contains(w.MangaIDs, mangaID) {
		return catalogError(locales.Messages.TrackingErrorLinkUnconfirmed)
	}
	records, err := trackRecords(ctx, s, sc, mangaID)
	if err != nil {
		return incomplete(err, locales.Messages.TrackingErrorMissingRecords)
	}
	out.records, out.loaded = records, true
	out.changed++
	return nil
}

// trackRecords 是界面上这一部的绑定。按作品时每个绑定投影到打开的这一部上：成员哪个先绑的不重要。
func trackRecords(ctx context.Context, s backend.Conn, sc trackScope, mangaID int) ([]backend.Track, error) {
	if !sc.byWork() {
		return s.Tracks(ctx, mangaID)
	}
	got, err := s.(backend.WorkTracking).WorkTracks(ctx, sc.work)
	if err != nil {
		return nil, err
	}
	out := make([]backend.Track, len(got))
	for i, w := range got {
		out[i] = w.Track
		out[i].MangaID = mangaID
	}
	return out, nil
}

// conflictedTrackers 是绑了不止一个条目的网站：成员原先各绑各的，关联后由用户解除多余的。
func conflictedTrackers(records []backend.Track) []int {
	var seen, out []int
	for _, r := range records {
		if slices.Contains(seen, r.TrackerID) && !slices.Contains(out, r.TrackerID) {
			out = append(out, r.TrackerID)
		}
		seen = append(seen, r.TrackerID)
	}
	return out
}

// workChapters 取各成员的章节并统一；read 是读完的实际版本。
func workChapters(ctx context.Context, s backend.Conn, sc trackScope) (workch.Unified, map[workch.Ref]bool, error) {
	u, chs, err := unifyMembers(ctx, s, sc.primary, sc.members)
	read := map[workch.Ref]bool{}
	for r, c := range chs {
		if c.Read {
			read[r] = true
		}
	}
	return u, read, err
}

// unifyMembers 从服务端取各成员此刻的章节并统一，连同每个实际版本的章节。任一成员取不到就报错：
// 缺了成员的统一结果会把别的来源独有的话当成缺话去补，或把同一话当成两话。
func unifyMembers(ctx context.Context, s backend.Books, primary int, members []int) (workch.Unified, map[workch.Ref]backend.Chapter, error) {
	var sources []workch.Source
	chs := map[workch.Ref]backend.Chapter{}
	for _, id := range members {
		if err := ctx.Err(); err != nil {
			return workch.Unified{}, nil, err
		}
		d, err := s.MangaDetail(ctx, id, false)
		if err != nil {
			return workch.Unified{}, nil, err
		}
		src := workch.Source{Manga: id, Title: d.Title, Chapters: make([]workch.Chapter, len(d.Chapters))}
		for i, c := range d.Chapters {
			src.Chapters[i] = workch.Chapter{ID: c.ID, Name: c.Name, Scanlator: c.Scanlator}
			chs[workch.Ref{Manga: id, Chapter: c.ID}] = c
		}
		sources = append(sources, src)
	}
	return workch.Unify(primary, sources, nil), chs, nil
}

// trackableEntries 是统一视图里号能对上追踪网站话数的行：主序列连续编号时，不在冲突区的整话与它的拆分。
// 按季重新编号、单行本、另成一列的来源、小数话与番外都不算，它们的号和网站的话数对不上，宁可少推少拉。
func trackableEntries(u workch.Unified) []workch.Entry {
	if len(u.Sequences) == 0 || u.Sequences[0].Scheme != workch.Continuous {
		return nil
	}
	var out []workch.Entry
	for _, e := range u.Sequences[0].Entries {
		k := e.Key
		if e.Conflict != 0 || e.Match == workch.Ambiguous || k.Season != 0 || !(k.Kind == workch.Regular || k.Kind == workch.Part) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// workTrackProgress 是作品读到的话数：可靠认号的整话里读过的最高一话，任一版本读完即算；
// 拆开的一话要看得出拆法完整（从第 1 部分起连续、至少两部分、没有认不出位置的「下篇」）且都读完才算。
func workTrackProgress(u workch.Unified, read map[workch.Ref]bool) float64 {
	whole := map[workch.Num]bool{}
	parts := map[workch.Num]map[int8]bool{}
	for _, e := range trackableEntries(u) {
		done := slices.ContainsFunc(e.Versions, func(r workch.Ref) bool { return read[r] })
		if e.Key.Kind == workch.Regular {
			whole[e.Key.Num] = whole[e.Key.Num] || done
			continue
		}
		if parts[e.Key.Num] == nil {
			parts[e.Key.Num] = map[int8]bool{}
		}
		parts[e.Key.Num][e.Key.Part] = parts[e.Key.Num][e.Key.Part] || done
	}
	var top workch.Num
	for n, done := range whole {
		if done {
			top = max(top, n)
		}
	}
	for n, ps := range parts {
		if len(ps) >= 2 && splitDone(ps) {
			top = max(top, n)
		}
	}
	return float64(top) / 1000
}

// splitDone：各部分编号是 1..n 且都读过。认不出位置的部分（只有「下篇」时）编号不在其中，自然不算。
func splitDone(ps map[int8]bool) bool {
	for i := 1; i <= len(ps); i++ {
		if !ps[int8(i)] {
			return false
		}
	}
	return true
}

// workPullTargets 是网站进度 remote 覆盖到的未读版本：只看 trackableEntries，同一话的各版本都标。
func workPullTargets(u workch.Unified, read map[workch.Ref]bool, remote float64) []workch.Ref {
	var out []workch.Ref
	for _, e := range trackableEntries(u) {
		if float64(e.Key.Num) > remote*1000 {
			continue
		}
		for _, r := range e.Versions {
			if !read[r] {
				out = append(out, r)
			}
		}
	}
	return out
}

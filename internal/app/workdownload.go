package app

import (
	"context"
	"errors"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// downloadUnread 下载几部作品的未读章节。单来源按条目交给服务端；整部多来源作品按统一章节每话只下一个版本，
// 免得各来源把同一话都下一遍。
func (a *app) downloadUnread(ids []int) {
	cmd := downloadCommand{kind: downloadUnread}
	var plain []int
	for _, id := range ids {
		card := a.wholeWork(id)
		if card == nil {
			plain = append(plain, id)
			continue
		}
		if !slices.Contains(cmd.works, card.id) {
			cmd.works = append(cmd.works, card.id)
		}
	}
	cmd.ids = a.pickedSources(plain)
	a.runDownload(cmd)
}

// workUnreadChapters 是几部多来源作品要排进下载队列的章节。works 是各部里的一个成员，归属按服务端此刻的算。
func workUnreadChapters(ctx context.Context, s downloadConn, works []int) ([]int, error) {
	ws, ok := s.(backend.Works)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	var out []int
	for _, manga := range works {
		w, err := ws.WorkForManga(ctx, manga)
		switch {
		case errors.Is(err, backend.ErrNotFound):
			w = backend.Work{PrimaryMangaID: manga, MangaIDs: []int{manga}}
		case err != nil:
			return nil, err
		}
		u, chs, err := unifyMembers(ctx, s, w.PrimaryMangaID, w.MangaIDs)
		if err != nil {
			return nil, err
		}
		out = append(out, unreadVersions(u, chs, recentMember(chs, w.PrimaryMangaID))...)
	}
	return out, nil
}

// recentMember 是最近读过的成员：按各成员章节的阅读时间，连没收藏的成员也算（同续读看全作品的阅读记录）；
// 都没读过为首选。
func recentMember(chs map[workch.Ref]backend.Chapter, primary int) int {
	stable, at := primary, int64(0)
	for r, c := range chs {
		if c.LastReadAt > at || c.LastReadAt == at && at > 0 && r.Manga < stable {
			stable, at = r.Manga, c.LastReadAt
		}
	}
	return stable
}

// unreadVersions 沿 stable 所在的序列挑要下载的版本，每话一个，按阅读顺序：
//   - 任一版本读过或已下载的话不下；源上已经没有的版本不下。
//   - 这话 stable 有就下 stable 的，没有就用排在前面的来源补（同阅读路径从别的来源补缺话）。
//   - 冲突区拿不准是不是同一话，只下 stable 自己的；stable 不在的序列（结构对不上另成一列）不下。
//
// stable 不在任何序列里（它没有章节）时，按第一条序列的第一个来源算。
func unreadVersions(u workch.Unified, chs map[workch.Ref]backend.Chapter, stable int) []int {
	if len(u.Sequences) > 0 && !slices.ContainsFunc(u.Sequences, func(q workch.Sequence) bool { return slices.Contains(q.Members, stable) }) {
		stable = u.Sequences[0].Members[0]
	}
	var out []int
	for _, q := range u.Sequences {
		if !slices.Contains(q.Members, stable) {
			continue
		}
		for _, e := range q.Entries {
			if slices.ContainsFunc(e.Versions, func(r workch.Ref) bool { c := chs[r]; return c.Read || c.Downloaded }) {
				continue
			}
			pick := 0
			for _, r := range e.Versions {
				if chs[r].Missing {
					continue
				}
				if r.Manga == stable {
					pick = r.Chapter
					break
				}
				if pick == 0 && e.Conflict == 0 {
					pick = r.Chapter
				}
			}
			if pick != 0 {
				out = append(out, pick)
			}
		}
	}
	return out
}

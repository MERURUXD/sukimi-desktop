package app

import (
	"context"
	"errors"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// workUnread 是「下载未读」里的一部多来源作品。成员在后台按服务端此刻的归属取；
// stable 是发命令时最近在读的成员（都没读过为首选），每话优先下它的版本。
type workUnread struct {
	manga, stable int
}

// downloadUnread 下载几部作品的未读章节。单来源按条目交给服务端；多来源作品按统一章节每话只下一个版本，
// 免得各来源把同一话都下一遍。
func (a *app) downloadUnread(ids []int) {
	cmd := downloadCommand{kind: downloadUnread}
	var plain []int
	seen := map[*manga]bool{}
	for _, id := range ids {
		card := a.shelfWorks[id]
		if card == nil || !card.work.multi() {
			plain = append(plain, id)
			continue
		}
		if !seen[card] {
			seen[card] = true
			cmd.works = append(cmd.works, workUnread{manga: card.id, stable: a.stableMember(card.work.Work)})
		}
	}
	cmd.ids = a.pickedSources(plain)
	a.runDownload(cmd)
}

// stableMember 是已收藏成员里最近读过的那一部，都没读过为首选。
func (a *app) stableMember(w backend.Work) int {
	stable, at := w.PrimaryMangaID, int64(0)
	for _, id := range w.MangaIDs {
		if m := a.mangaByID(id); m != nil && m.read > at {
			stable, at = id, m.read
		}
	}
	return stable
}

// workUnreadChapters 是几部多来源作品要排进下载队列的章节。
func workUnreadChapters(ctx context.Context, s downloadConn, works []workUnread) ([]int, error) {
	ws, ok := s.(backend.Works)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	var out []int
	for _, wu := range works {
		w, err := ws.WorkForManga(ctx, wu.manga)
		switch {
		case errors.Is(err, backend.ErrNotFound):
			w = backend.Work{PrimaryMangaID: wu.manga, MangaIDs: []int{wu.manga}}
		case err != nil:
			return nil, err
		}
		u, chs, err := unifyMembers(ctx, s, w.PrimaryMangaID, w.MangaIDs)
		if err != nil {
			return nil, err
		}
		out = append(out, unreadVersions(u, chs, wu.stable)...)
	}
	return out, nil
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

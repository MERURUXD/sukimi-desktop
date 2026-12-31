package app

import (
	"context"
	"errors"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// A work can include both managed and plugin editions. Check each known
// member here, then resolve the current membership again before enqueueing.
func (a *app) canDownloadUnread(id int) bool {
	can := func(member int) bool {
		if m := a.mangaByID(member); m != nil {
			return a.downloadSourceAllowed(m.source)
		}
		if m := a.shelfWorks[member]; m != nil && m.id == member {
			return a.downloadSourceAllowed(m.source)
		}
		return a.downloadSourceAllowed(a.personalSource(member))
	}
	if card := a.wholeWork(id); card != nil {
		return slices.ContainsFunc(card.work.MangaIDs, can)
	}
	return can(id)
}

// downloadUnread queues unread chapters for selected works. Source-scoped selections are passed to the server as individual manga IDs.
// For a whole multi-source work, queue at most one version per unified chapter to avoid duplicate downloads.
func (a *app) downloadUnread(ids []int) {
	cmd := downloadCommand{kind: downloadUnread}
	var plain []int
	for _, id := range ids {
		if !a.canDownloadUnread(id) {
			continue
		}
		card := a.wholeWork(id)
		if card == nil {
			plain = append(plain, id)
			continue
		}
		if !slices.Contains(cmd.works, card.id) {
			cmd.works = append(cmd.works, card.id)
		}
	}
	for _, id := range a.pickedSources(plain) {
		if a.canDownloadUnread(id) {
			cmd.ids = append(cmd.ids, id)
		}
	}
	a.runDownload(cmd)
}

// workUnreadChapters resolves one representative manga ID per work against the server's current membership before choosing chapters.
func workUnreadChapters(ctx context.Context, s downloadConn, works []int, skip map[int]bool, owners map[int]int) ([]int, error) {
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
		managed := make(map[int]bool)
		u, chs, err := unifyMembersWithSources(ctx, s, w.PrimaryMangaID, w.MangaIDs, managed)
		if err != nil {
			return nil, err
		}
		for ref, ch := range chs {
			if owners != nil {
				owners[ch.ID] = ref.Manga
			}
			if skip[ch.ID] {
				ch.Downloaded = true
			}
			// Keep the original for alignment and read state, but never select it as a job.
			if managed[ref.Manga] {
				ch.Missing = true
			}
			chs[ref] = ch
		}
		out = append(out, unreadVersions(u, chs, recentMember(chs, w.PrimaryMangaID))...)
	}
	return out, nil
}

// recentMember follows the latest chapter read across all members, even those outside the library, as resume does.
// Use the primary member if none has been read.
func recentMember(chs map[workch.Ref]backend.Chapter, primary int) int {
	stable, at := primary, int64(0)
	for r, c := range chs {
		if c.LastReadAt > at || c.LastReadAt == at && at > 0 && r.Manga < stable {
			stable, at = r.Manga, c.LastReadAt
		}
	}
	return stable
}

// unreadVersions picks at most one version per chapter in reading order from stable's sequence:
//   - Skip a chapter if any version is read or downloaded. Do not choose versions no longer listed by their source.
//   - Prefer stable's version; otherwise take the first eligible source, as the reading path does for gaps.
//   - In an ambiguous match, use only stable's version. Skip structurally incompatible sequences that do not contain stable.
//
// If stable has no sequence (no chapters), fall back to the first member of the first sequence.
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

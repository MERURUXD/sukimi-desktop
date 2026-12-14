package app

import (
	"context"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func loadLibraryWithWorks(ctx context.Context, conn backend.Conn) (backend.Library, backend.WorkLibrary, error) {
	works, ok := conn.(backend.Works)
	if !ok {
		lib, err := conn.Library(ctx)
		return lib, backend.WorkLibrary{}, err
	}
	supported, err := works.WorksSupported(ctx)
	if err != nil || !supported {
		lib, err := conn.Library(ctx)
		return lib, backend.WorkLibrary{}, err
	}
	projection, err := works.LibraryWorks(ctx)
	if err != nil {
		return backend.Library{}, backend.WorkLibrary{}, err
	}
	// Without grouped favorites this projection already contains every
	// source entry. Only grouped cards need a separate list for edits.
	if slices.ContainsFunc(projection.Entries, func(entry backend.WorkLibraryEntry) bool { return entry.ID != 0 }) {
		lib, err := conn.Library(ctx)
		return lib, projection, err
	}
	lib := backend.Library{Categories: projection.Categories, Manga: make([]backend.Manga, 0, len(projection.Entries))}
	for _, entry := range projection.Entries {
		lib.Manga = append(lib.Manga, entry.Manga)
	}
	return lib, backend.WorkLibrary{Editor: projection.Editor}, nil
}

// shelfWork 是书库上一张作品卡的作品分组。
type shelfWork struct {
	backend.Work
	// primary 是分组投影里首选条目的数：首选没收藏时卡上按它
	primary shelfCount
	// from 说卡上的数按什么算，libraryShelfManga 每次重算
	from unreadFrom
}

// multi 说卡合了几个来源；只有一个成员的分组同单来源卡一样显示。
func (w *shelfWork) multi() bool { return w != nil && len(w.MangaIDs) > 1 }

// shelfCount 是卡上的未读话数、总话数与最近阅读时间（秒）。
type shelfCount struct {
	unread, total int
	read          int64
}

func countOf(m *manga) shelfCount { return shelfCount{m.unread, m.total, m.read} }

// unreadFrom 说多来源作品卡上的数按什么算：本次运行算过、仍可信的完整统一视图（unified），
// 否则是 source 这个来源自己的数。
type unreadFrom struct {
	unified bool
	source  string
}

func (a *app) acceptShelfWorks(library backend.WorkLibrary) {
	works := make(map[int]*manga)
	for _, entry := range library.Entries {
		if entry.ID == 0 {
			continue
		}
		if a.personalMarksActive() {
			known := a.personalWork(entry.PrimaryMangaID)
			if known == nil || known.ID != entry.ID || known.Revision != entry.Revision {
				a.reloadPersonalMembership()
			}
		}
		card := libraryManga(entry.Manga)
		card.work = &shelfWork{Work: entry.Work, primary: countOf(card)}
		if old := a.shelfWorks[entry.PrimaryMangaID]; old != nil && old.id == card.id && old.work.ID == entry.ID {
			keepCovers([]*manga{old}, []*manga{card})
			*old = *card
			card = old
		}
		for _, id := range entry.MangaIDs {
			works[id] = card
		}
	}
	a.shelfWorks = works
	a.workEditor = library.Editor
}

// 旧服务端多选仍按实际收藏操作，支持作品写入时则始终显示同一组卡片。
func (a *app) libraryShelfManga() []*manga {
	if (a.picking && a.workEditor == nil) || len(a.shelfWorks) == 0 {
		return a.mangas
	}
	books := make([]*manga, 0, len(a.mangas))
	collected := make(map[*manga][]*manga)
	for _, member := range a.mangas {
		card := a.shelfWorks[member.id]
		if card == nil {
			books = append(books, member)
			continue
		}
		if collected[card] == nil {
			books = append(books, card)
		}
		collected[card] = append(collected[card], member)
	}
	for card, members := range collected {
		a.countWork(card, members)
	}
	return books
}

// countWork 填作品卡上的数，members 是它已收藏的成员。多来源时先用本次运行算过、仍可信的完整统一视图；
// 没有就用最近读过的已收藏成员（书库摘要里的最近阅读），都没读过用首选。只用手上的数据，不发请求。
func (a *app) countWork(card *manga, members []*manga) {
	w := card.work
	count, src := w.primary, card
	var recent *manga
	for _, m := range members {
		if m.id == card.id {
			count, src = countOf(m), m
			card.downloaded = m.downloaded
		}
		if m.read > 0 && (recent == nil || m.read > recent.read) {
			recent = m
		}
	}
	if recent != nil {
		count, src = countOf(recent), recent
	}
	w.from = unreadFrom{source: workSourceName(src.sourceName, src.source)}
	if t, ok := a.tally(w); ok {
		count = shelfCount{unread: t.unread, total: t.total, read: max(count.read, t.read)}
		w.from = unreadFrom{unified: true}
	}
	card.unread, card.total, card.read = count.unread, count.total, count.read
}

// workTally 是一部多来源作品完整统一视图（各成员的章节都在）主序列的计数，本次运行里记下给书库的作品卡用。
// 成员集、修订号，以及书库摘要与进度记录里各成员的样子都没变才可信：变了说明章节状态可能已经不同，卡上退回单个成员的数。
type workTally struct {
	revision int64
	members  []int
	marks    []memberMark
	count    shelfCount
}

// memberMark 是一个成员此刻在书库摘要与进度记录里的样子，没收藏的只有进度记录。
type memberMark struct {
	unread, total int
	progress      uint64
}

func (a *app) memberMarks(ids []int) []memberMark {
	out := make([]memberMark, len(ids))
	for i, id := range ids {
		if m := a.mangaByID(id); m != nil {
			out[i].unread, out[i].total = m.unread, m.total
		}
		out[i].progress = a.progressChanges.mangas[id].revision
	}
	return out
}

// noteTally 记下作品 w 此刻完整统一视图的主序列计数；和记着的不同才换，并让书库重排。
func (a *app) noteTally(w backend.Work, count shelfCount) {
	t := workTally{revision: w.Revision, members: slices.Clone(w.MangaIDs), marks: a.memberMarks(w.MangaIDs), count: count}
	if old, ok := a.tallies[w.ID]; ok && old.revision == t.revision && old.count == t.count &&
		slices.Equal(old.members, t.members) && slices.Equal(old.marks, t.marks) {
		return
	}
	if a.tallies == nil {
		a.tallies = map[int64]workTally{}
	}
	a.tallies[w.ID] = t
	a.libraryRev++
}

// dropTallies 在服务端说某些作品变了时，丢掉含有它们的合并数：没收藏的成员不在书库摘要里，
// memberMarks 看不出别处读过它，作品卡退回单个来源的数，等再算一次统一视图。
func (a *app) dropTallies(changed func(id int) bool) {
	for id, t := range a.tallies {
		if slices.ContainsFunc(t.members, changed) {
			delete(a.tallies, id)
			a.libraryRev++
		}
	}
}

// tally 是作品卡此刻还可信的统一视图计数。
func (a *app) tally(w *shelfWork) (shelfCount, bool) {
	t, ok := a.tallies[w.ID]
	if !ok || !w.multi() || t.revision != w.Revision || !slices.Equal(t.members, w.MangaIDs) || !slices.Equal(t.marks, a.memberMarks(w.MangaIDs)) {
		return shelfCount{}, false
	}
	return t.count, true
}

func (a *app) shelfWorkSource(card *manga) *manga {
	if manga := a.mangaByID(card.id); manga != nil {
		return manga
	}
	if manga := a.strays[card.id]; manga != nil {
		return manga
	}
	member := *card
	// 卡上的数可能取自别的成员或统一视图，首选自己的是分组投影里的
	p := card.work.primary
	member.unread, member.total, member.read = p.unread, p.total, p.read
	member.work, member.added, member.categories, member.shelved = nil, 0, nil, false
	member.requested, member.coverFailed = false, false
	keepCovers([]*manga{card}, []*manga{&member})
	member.search = strings.ToLower(member.title + "\n" + member.author)
	if a.strays == nil {
		a.strays = make(map[int]*manga)
	}
	a.strays[member.id] = &member
	return &member
}

// libraryCard 只供书库操作使用，下载、阅读和来源管理仍按各自的漫画 ID。
func (a *app) libraryCard(id int) *manga {
	if a.workEditor != nil && a.shelfWorks[id] != nil {
		return a.shelfWorks[id]
	}
	return a.mangaByID(id)
}

// 在界面线程固定操作范围。后台请求只发作品和版本，成员由服务端在事务里解析。
type librarySelection struct {
	editor  backend.WorkLibraryEditor
	targets []backend.WorkLibraryTarget
	ids     []int
}

func (a *app) librarySelection(ids []int) librarySelection {
	if a.workEditor == nil {
		return librarySelection{ids: slices.Clone(ids)}
	}
	seen := map[int]bool{}
	var targets []backend.WorkLibraryTarget
	for _, id := range ids {
		t := backend.WorkLibraryTarget{MangaID: id}
		if card := a.shelfWorks[id]; card != nil {
			t.MangaID, t.WorkID, t.Revision = card.id, card.work.ID, card.work.Revision
		}
		if !seen[t.MangaID] {
			targets = append(targets, t)
			seen[t.MangaID] = true
		}
	}
	return librarySelection{editor: a.workEditor, targets: targets}
}

func (a *app) refreshLibraryEdit(targets []backend.WorkLibraryTarget) {
	if d := a.detail; d != nil && d.work != nil && slices.ContainsFunc(targets, func(t backend.WorkLibraryTarget) bool { return t.WorkID != 0 && d.work.work.ID == t.WorkID }) {
		a.refreshWorkDetail(d)
	}
	a.loadLibrary()
	for _, target := range targets {
		if target.WorkID != 0 {
			a.reloadPersonalMembership()
			break
		}
	}
}

// wholeWork 是 id 代表的整部多来源作品卡，按来源操作时为 nil。旧服务端多选时书库按来源分行列出
// （libraryShelfManga），选中的就是那一个来源，不能扩成整部。
func (a *app) wholeWork(id int) *manga {
	card := a.shelfWorks[id]
	if card == nil || !card.work.multi() || a.picking && a.workEditor == nil {
		return nil
	}
	return card
}

// markTargets 是标已读、未读要动的条目：整部多来源作品是它的全部成员，连没收藏的也算，
// 否则只有那个来源才有的话在统一视图里还是未读。
func (a *app) markTargets(ids []int) []int {
	var out []int
	for _, id := range a.pickedSources(ids) {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, id := range ids {
		if card := a.wholeWork(id); card != nil {
			for _, member := range card.work.MangaIDs {
				if !slices.Contains(out, member) {
					out = append(out, member)
				}
			}
		}
	}
	return out
}

// 批量已读和下载仍针对实际收藏的来源。首选只负责展示，可能没有收藏。
func (a *app) pickedSources(ids []int) []int {
	if a.workEditor == nil || len(a.shelfWorks) == 0 {
		return ids
	}
	selected := make(map[int]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
		if card := a.shelfWorks[id]; card != nil {
			selected[card.id] = true
		}
	}
	var sources []int
	for _, m := range a.mangas {
		card := a.shelfWorks[m.id]
		if selected[m.id] || card != nil && selected[card.id] {
			sources = append(sources, m.id)
		}
	}
	return sources
}

package app

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 多来源作品的统一章节视图要各成员的章节。当前这部就是详情本身，其余成员各开一份只用章节的详情
// （workDetail.others），和详情页、阅读器共用取详情、快照、进度与书签同步的那一套：
// 写成的进度改到每一份开着的详情上（liveDetails），阅读器开着某个成员时它的章节列表照旧不换。

// memberLoads 是同时在取的成员数上限：一部作品的成员一般只有两三个，上限只防成员多时一下子全发出去。
const memberLoads = 3

// multi 说这部作品有几个成员，章节列表默认是统一视图。
func (w *workDetail) multi() bool {
	return w != nil && w.work.ID != 0 && len(w.work.MangaIDs) > 1
}

// sourcesState 是作品有几个来源此刻清不清楚。
type sourcesState uint8

const (
	sourcesOne     sourcesState = iota // 只有这一个：后端不支持作品分组、不在作品里，或作品只有这一部
	sourcesMany                        // 有几个来源
	sourcesPending                     // 归属在查
	sourcesUnknown                     // 归属没查成
)

func (w *workDetail) sources() sourcesState {
	switch {
	case w == nil || !w.loading && w.loadErr == nil && w.checked && !w.multi():
		return sourcesOne
	case w.loading || !w.checked && w.loadErr == nil:
		return sourcesPending
	case w.loadErr != nil:
		return sourcesUnknown
	}
	return sourcesMany
}

// member 是成员 id 的章节所在的详情：当前这部是 d 本身，其余从 others 里取，没开过为 nil。
func (d *detail) member(id int) *detail {
	if d.m != nil && d.m.id == id {
		return d
	}
	if d.work == nil {
		return nil
	}
	return d.work.others[id]
}

// workHomes 是此刻开着的作品详情：详情页上的，阅读器的，和续读时等着规划下一话的（resumeWork）。
// 从首页、历史、更新等处不经详情页打开阅读器时，阅读器自带一份（openChapterAlone），同样载入各成员的章节，
// 关掉阅读器就作废。
func (a *app) workHomes() []*detail {
	var hs []*detail
	if a.detail != nil {
		hs = append(hs, a.detail)
	}
	if r := a.reader; r != nil && r.home != nil && r.home != a.detail {
		hs = append(hs, r.home)
	}
	if rs := a.resuming; rs != nil && !slices.Contains(hs, rs.home) {
		hs = append(hs, rs.home)
	}
	return hs
}

// hosts 说 d 是开着的作品详情，由它载入成员的章节。
func (a *app) hosts(d *detail) bool { return d != nil && slices.Contains(a.workHomes(), d) }

// shows 说 d 此刻开着：某份开着的作品详情本身，或它统一视图里的其他成员。
func (a *app) shows(d *detail) bool {
	if d == nil {
		return false
	}
	return slices.ContainsFunc(a.workHomes(), func(h *detail) bool { return h == d || d.m != nil && h.member(d.m.id) == d })
}

// liveDetails 是此刻开着的各份详情（详情页、统一视图里的其他成员、阅读器的），去重。
// 写成的进度、书签、下载状态要改到每一份上。
func (a *app) liveDetails() []*detail {
	var ds []*detail
	add := func(d *detail) {
		if d != nil && !slices.Contains(ds, d) {
			ds = append(ds, d)
		}
	}
	for _, h := range a.workHomes() {
		add(h)
		if h.work != nil {
			for _, id := range h.work.work.MangaIDs {
				add(h.work.others[id])
			}
		}
	}
	add(a.readerDetail())
	return ds
}

// loadMembers 把还没有章节、上次没取到的成员排进队列；在取的、已有章节的不重取。
// 成员集变了（关联、解除）时去掉不在里面的。
func (a *app) loadMembers(d *detail) {
	w := d.work
	if !w.multi() || !a.hosts(d) {
		return
	}
	for id := range w.others {
		if !slices.Contains(w.work.MangaIDs, id) {
			delete(w.others, id)
		}
	}
	w.pending = slices.DeleteFunc(w.pending, func(id int) bool { return w.others[id] == nil })
	for _, id := range w.work.MangaIDs {
		if id == d.m.id {
			continue
		}
		md := w.others[id]
		if md == nil {
			md = &detail{m: a.workManga(memberSummary(w, id)), loading: true}
			if w.others == nil {
				w.others = map[int]*detail{}
			}
			w.others[id] = md
			a.showDetailSnap(md)
		}
		if md.refreshing || slices.Contains(w.pending, id) || !md.loading {
			continue
		}
		w.pending = append(w.pending, id)
	}
	a.pumpMembers(d)
}

// reloadMembers 是详情页「刷新」：已有章节的成员也重取。
func (a *app) reloadMembers(d *detail) {
	w := d.work
	if !w.multi() {
		return
	}
	for _, id := range w.work.MangaIDs {
		md := w.others[id]
		switch {
		case md == nil || slices.Contains(w.pending, id):
		case md.refreshing:
			md.again = true
		default:
			w.pending = append(w.pending, id)
		}
	}
	a.loadMembers(d)
}

// membersChanged 在服务端说某些成员变了时，把已载入的那几份重新排队取（同样受并发上限）；
// 正在取的那份可能是变之前的，取完再取一次。还没载入的由 loadMembers 照常去取。
func (a *app) membersChanged(d *detail, changed func(id int) bool) {
	w := d.work
	if !w.multi() || !a.hosts(d) {
		return
	}
	for _, id := range w.work.MangaIDs {
		md := w.others[id]
		switch {
		case md == nil || md.loading || !changed(id) || slices.Contains(w.pending, id):
		case md.refreshing:
			md.again = true
		default:
			w.pending = append(w.pending, id)
		}
	}
	a.pumpMembers(d)
}

// pumpMembers 在上限内发出排队的成员；每取完一个由 loadDetail 再叫一次。
func (a *app) pumpMembers(d *detail) {
	w := d.work
	if w == nil || !a.hosts(d) {
		return
	}
	busy := 0
	for _, md := range w.others {
		if md.refreshing {
			busy++
		}
	}
	for busy < memberLoads && len(w.pending) > 0 {
		md := w.others[w.pending[0]]
		w.pending = w.pending[1:]
		if md == nil || md.refreshing {
			continue
		}
		a.loadDetail(md, false)
		busy++
	}
}

// memberLoaded 在一个成员取完（成或败）时接着发下一个。
func (a *app) memberLoaded(md *detail) {
	for _, h := range a.workHomes() {
		if h != md && h.member(md.m.id) == md {
			a.pumpMembers(h)
		}
	}
	// 阅读器在等成员的章节：到了就开始路径（还没有时），按新的统一结果看要不要预取下一话；
	// 读着的这部重取完了，翻过末页时在等它的「有没有下一话」也接着走（settleCross）
	if r := a.reader; r != nil && len(r.pages) > 0 &&
		(r.home != nil && r.home.member(md.m.id) == md || slices.ContainsFunc(r.path, func(s step) bool { return s.d == md })) {
		a.readerSettled()
	}
	a.resumeCheck()
}

// memberSummary 是成员的资料；归属查询没带回它的资料时只有 id。
func memberSummary(w *workDetail, id int) backend.Manga {
	if i := slices.IndexFunc(w.members, func(m backend.Manga) bool { return m.ID == id }); i >= 0 {
		return w.members[i]
	}
	return backend.Manga{ID: id}
}

// membersPending 是 membersMissing 里还在取章节的成员数：当前这部没取到的在简介处报错，不在 failed 里，也不算还在取。
func (d *detail) membersPending(missing, failed []int) int {
	n := len(missing) - len(failed)
	if d.loading && d.err != nil && !d.refreshing {
		n--
	}
	return n
}

// membersMissing 是统一视图此刻缺章节的成员（还在取或没取到），以及其中没取到的几个。
func (d *detail) membersMissing() (missing, failed []int) {
	w := d.work
	if !w.multi() {
		return nil, nil
	}
	for _, id := range w.work.MangaIDs {
		md := d.member(id)
		switch {
		case md == nil:
			missing = append(missing, id)
		case md.loading:
			missing = append(missing, id)
			// 当前这部没取到时在简介处说，不算在这里
			if md != d && md.err != nil && !md.refreshing {
				failed = append(failed, id)
			}
		}
	}
	return missing, failed
}

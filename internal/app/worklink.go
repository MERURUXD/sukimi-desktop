package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/hanzi"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// workLinkSearch 是「关联来源」的一轮全局搜索：改词、换语言范围都新建一份，回包按指针身份认领。
type workLinkSearch struct {
	q         string
	spellings []string // 原词在前，再是简体、繁体写法
	all       bool
	currentID string
	lang      string // 当前条目所在图源的语言；不知道时为空
	srcState  loadState
	hits      []*searchHit // 当前图源排最后

	ctx    context.Context
	cancel context.CancelFunc
	slots  chan struct{}
}

// workLinkGroupSize 是每个图源最多列出的结果数；最可能是同一部的另列在最前。
const workLinkGroupSize = 5

// workLinkToastLife 是关联后可以撤销的时长。
const workLinkToastLife = 10 * time.Second

func (a *app) startWorkLink(d *detail) {
	w := d.work
	if w == nil {
		return
	}
	w.mode, w.search, w.linkAll, w.actionErr = workSheetLink, d.m.title, false, nil
	a.searchWorkLink(d)
}

func (a *app) closeWorkLink(d *detail) {
	w := d.work
	if w.link != nil {
		w.link.cancel()
		w.link = nil
	}
	w.mode, w.actionErr = workSheetSources, nil
}

func (a *app) searchWorkLink(d *detail) {
	w := d.work
	if a.shownDetail() != d || w == nil {
		return
	}
	var slots chan struct{}
	if prev := w.link; prev != nil {
		// 旧请求正在退出时也占用额度，免得快速改词叠出更多外部请求。
		slots = prev.slots
		prev.cancel()
	}
	w.link = nil
	sess, q := a.conn, strings.TrimSpace(w.search)
	if sess == nil || q == "" {
		return
	}
	if slots == nil {
		slots = make(chan struct{}, searchParallel)
	}
	ctx, cancel := context.WithCancel(w.ctx)
	s := &workLinkSearch{
		q: q, spellings: hanzi.Spellings(q), all: w.linkAll, currentID: cmp.Or(d.sourceID, d.m.source),
		srcState: loadState{loading: true}, ctx: ctx, cancel: cancel, slots: slots,
	}
	w.link = s
	a.later(func() func() {
		r, err := sess.Sources(ctx)
		return func() { a.finishWorkLinkSources(d, s, r, err) }
	})
}

func (a *app) finishWorkLinkSources(d *detail, s *workLinkSearch, r []backend.Source, err error) {
	if d.work.link != s || s.ctx.Err() != nil {
		return
	}
	if err != nil {
		s.srcState = loadState{err: func(m locales.Messages) string { return m.MigrationSourcesLoadFailed(errorDetail(m, err)) }}
		return
	}
	s.srcState = loadState{loaded: true}
	sources := sourcesOf(r)
	if i := slices.IndexFunc(sources, func(src source) bool { return src.id == s.currentID }); i >= 0 {
		s.lang = sources[i].lang
	}
	for _, h := range workLinkTargets(sources, s.currentID, s.all) {
		s.hits = append(s.hits, h)
		a.fetchWorkLinkHit(d, s, h)
	}
}

// workLinkTargets 是要搜的图源：默认只搜当前图源同语言的，当前图源排最后。
func workLinkTargets(sources []source, currentID string, all bool) []*searchHit {
	list := make([]migration.Source, 0, len(sources))
	byID := make(map[string]source, len(sources))
	for _, src := range sources {
		list = append(list, migration.Source{ID: src.id, Lang: src.lang})
		byID[src.id] = src
	}
	var hits []*searchHit
	lang := byID[currentID].lang
	if byID[currentID].local() {
		lang = "" // 本地漫画不属于哪种语言，搜全部图源
	}
	for _, src := range migration.Sources(list, currentID, lang, all) {
		hits = append(hits, &searchHit{src: byID[src.ID], state: searchWait})
	}
	if current, ok := byID[currentID]; ok && !current.local() {
		hits = append(hits, &searchHit{src: current, state: searchWait})
	}
	return hits
}

func (a *app) retryWorkLink(d *detail) {
	s := d.work.link
	if a.shownDetail() != d || s == nil {
		return
	}
	if s.srcState.err != nil {
		a.searchWorkLink(d)
		return
	}
	for _, h := range s.hits {
		if h.state == searchFail {
			h.state, h.err, h.items = searchWait, nil, nil
			a.fetchWorkLinkHit(d, s, h)
		}
	}
}

// fetchWorkLinkHit 在一个图源里把每种写法都搜一遍，合并结果；有一种写法搜到就不算失败。
func (a *app) fetchWorkLinkHit(d *detail, s *workLinkSearch, hit *searchHit) {
	sess, ctx, slots := a.conn, s.ctx, s.slots
	src, spellings, timeout := hit.src, s.spellings, searchWaitFor
	a.later(func() func() {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}
		var found []backend.Manga
		var firstErr error
		seen := map[int]bool{}
		for _, q := range spellings {
			reqCtx, cancel := context.WithTimeout(ctx, timeout)
			r, err := sess.Browse(reqCtx, backend.BrowseQuery{Source: src.id, Listing: backend.Search, Query: q})
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				firstErr = cmp.Or(firstErr, err)
				continue
			}
			for _, n := range r.Items {
				if !seen[n.ID] {
					seen[n.ID] = true
					found = append(found, n)
				}
			}
		}
		return func() {
			if d.work.link != s || ctx.Err() != nil {
				return
			}
			switch {
			case len(found) == 0 && firstErr != nil && ctxTimedOut(firstErr):
				hit.state, hit.err = searchFail, func(m locales.Messages) string { return m.MigrationSearchTimeout(int(timeout.Seconds())) }
			case len(found) == 0 && firstErr != nil:
				hit.state, hit.err = searchFail, func(m locales.Messages) string { return m.MigrationSearchFailed(errorDetail(m, firstErr)) }
			default:
				hit.state, hit.inLib = searchNone, map[int]bool{}
				for _, n := range found {
					if n.ID == d.m.id {
						continue
					}
					m := a.strayFrom(a.mangaRef(n.ID, n.Title, n.Cover), src.id)
					if m.sourceName == "" {
						m.sourceName = src.name
					}
					hit.items = append(hit.items, m)
					hit.inLib[n.ID] = n.InLibrary || a.inLibrary(m)
				}
				if len(hit.items) > 0 {
					hit.state = searchOK
				}
			}
		}
	})
}

type workLinkRow struct {
	m       *manga
	inLib   bool
	variant bool // 书名写法与正在看的不同，繁简转换后才相同
}

type workLinkGroup struct {
	src     source
	current bool
	rows    []workLinkRow
}

// workLinkResults 排出结果：繁简转换后书名相同、还没关联的排最前；再是书库里书名或图源名含搜索词的，
// 图源搜不到的（本地漫画、书名不同的）也能从这里关联；其余按图源分组，前面列过的不再重复。
// cur 是正在看的条目，members 是已在这部作品里的。
func workLinkResults(hits []*searchHit, currentID string, cur *manga, members []int, library []*manga, q string) (best, lib []workLinkRow, groups []workLinkGroup) {
	key := titleKey(cur.title)
	plain := plainTitleKey(cur.title)
	same := func(m *manga) bool {
		return key != "" && titleKey(m.title) == key && !slices.Contains(members, m.id)
	}
	listed := map[int]bool{}
	for _, h := range hits {
		for _, m := range h.items {
			if same(m) && !listed[m.id] {
				listed[m.id] = true
				best = append(best, workLinkRow{m: m, inLib: h.inLib[m.id], variant: plainTitleKey(m.title) != plain})
			}
		}
	}
	qk := titleKey(q)
	for _, m := range library {
		if m.id == cur.id || listed[m.id] || slices.Contains(members, m.id) {
			continue
		}
		switch {
		case same(m):
			listed[m.id] = true
			best = append(best, workLinkRow{m: m, inLib: true, variant: plainTitleKey(m.title) != plain})
		case qk != "" && len(lib) < workLinkGroupSize && (strings.Contains(titleKey(m.title), qk) || strings.Contains(titleKey(m.sourceName), qk)):
			listed[m.id] = true
			lib = append(lib, workLinkRow{m: m, inLib: true})
		}
	}
	for _, h := range hits {
		g := workLinkGroup{src: h.src, current: h.src.id == currentID}
		for _, m := range h.items {
			if !listed[m.id] && len(g.rows) < workLinkGroupSize {
				g.rows = append(g.rows, workLinkRow{m: m, inLib: h.inLib[m.id]})
			}
		}
		if len(g.rows) > 0 {
			groups = append(groups, g)
		}
	}
	return best, lib, groups
}

// plainTitleKey 是不做繁简转换的 titleKey，用来认出「繁简同名」。
func plainTitleKey(title string) string {
	return titleKeyWith(title, false)
}

type workLinkUndo struct {
	current, candidate int
	workLinkChange     // 撤销时只去掉这次并进去的条目
	added              bool
}

// linkWorkCandidate 只改变关联。旧服务端沿用先收藏再关联的流程。
// inLib 是搜索结果里服务端给的收藏状态：别处刚收藏、本地书库还没刷新的条目不再加入书库，撤销时也不移出。
func (a *app) linkWorkCandidate(d *detail, cand *manga, inLib bool) {
	w := d.work
	if a.shownDetail() != d || w == nil || !w.supported || w.writing || w.linking != 0 || cand == nil || cand.id == d.m.id {
		return
	}
	linkOnly := a.workEditor != nil
	add := !linkOnly && !inLib && !a.inLibrary(cand)
	if add && !a.startLibraryWrite() {
		return
	}
	w.linking, w.linkAdding, w.actionErr = cand.id, add, nil
	conn, works, ctx := a.conn, a.conn.(backend.Works), w.ctx
	current, candidate, currentInLib := d.m.id, cand.id, a.inLibrary(d.m)
	downloadRevision := a.downloadSnapshot()
	a.later(func() func() {
		var added backend.Manga
		var addErr, linkErr error
		if add {
			added, addErr = conn.AddToLibrary(ctx, candidate)
		}
		var change workLinkChange
		if addErr == nil {
			primary := candidate
			if linkOnly || currentInLib {
				primary = current
			}
			change, linkErr = linkWork(ctx, works, current, candidate, primary)
		}
		return func() {
			if add {
				a.endLibraryWrite()
			}
			if w.linking == candidate {
				w.linking = 0
			}
			if errors.Is(addErr, backend.ErrIncomplete) {
				addErr = catalogError(locales.Messages.LibraryAddIncomplete)
			}
			if add && addErr == nil {
				a.acceptLibraryManga(libraryManga(added), cand, downloadRevision)
			}
			a.reloadPersonalMembership()
			a.loadLibrary()
			if a.detail != d {
				return
			}
			switch {
			case addErr != nil:
				w.actionErr = func(m locales.Messages) string { return m.LibraryAddFailed(errorDetail(m, addErr)) }
			case linkErr != nil:
				reason := workWriteError(linkErr)
				if add {
					name := joinNonEmpty(" · ", cand.title, cand.sourceName)
					w.actionErr = func(m locales.Messages) string { return m.WorkLinkAddedButFailed(name, reason(m)) }
				} else {
					w.actionErr = func(m locales.Messages) string { return m.WorkSaveFailed(reason(m)) }
				}
			default:
				if w.linked == nil {
					w.linked = map[int]bool{}
				}
				w.linked[candidate] = true
				undo := workLinkUndo{current: current, candidate: candidate, workLinkChange: change, added: add}
				m := a.messages()
				toast := ui.Toast{
					ID:      "work-link-" + strconv.Itoa(candidate),
					Title:   m.WorkLinkedToast(workSourceName(cand.sourceName, cand.source)),
					Timeout: workLinkToastLife,
				}
				toast.Action, toast.OnAction = m.WorkUndo(), func() { a.undoWorkLink(undo) }
				a.toast(toast)
			}
			a.refreshWorkDetail(d)
		}
	})
}

// workWriteError 把分组写入的错误说成用户能看懂的原因。
func workWriteError(err error) catalogError {
	if ce, ok := err.(catalogError); ok {
		return ce
	}
	if errors.Is(err, backend.ErrRejected) {
		return locales.Messages.WorkChanged
	}
	return func(m locales.Messages) string { return errorDetail(m, err) }
}

// undoWorkLink 把刚关联的条目移出作品，是这次才加入书库的也移出书库。
func (a *app) undoWorkLink(u workLinkUndo) {
	works, ok := a.conn.(backend.Works)
	if !ok || u.added && !a.startLibraryWrite() {
		return
	}
	conn, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		err := unlinkWorkMember(ctx, works, u)
		removed := false
		if err == nil && u.added {
			err = conn.RemoveFromLibrary(ctx, []int{u.candidate})
			removed = err == nil
		}
		return func() {
			if u.added {
				a.endLibraryWrite()
			}
			m := a.messages()
			if removed {
				a.droppedFromLibrary([]int{u.candidate})
			}
			if err != nil {
				a.fail(m.WorkUndoFailed(workWriteError(err)(m)))
			} else {
				a.say(m.WorkUndone())
			}
			a.reloadPersonalMembership()
			a.loadLibrary()
			if d := a.detail; d != nil && d.work != nil {
				delete(d.work.linked, u.candidate)
				a.refreshWorkDetail(d)
			}
		}
	})
}

func unlinkWorkMember(ctx context.Context, works backend.Works, u workLinkUndo) error {
	if personal, ok := works.(backend.WorkMarks); ok && u.linked.ID != 0 {
		if err := personal.UndoWorkLink(ctx, u.linked); !errors.Is(err, backend.ErrNotSupported) {
			return err
		}
	}
	if u.joined == 0 {
		return nil // 本来就在同一部作品里，关联没有改动
	}
	w, err := workForManga(ctx, works, u.candidate)
	if err != nil {
		return err
	}
	if w.ID == 0 || !slices.Contains(w.MangaIDs, u.current) {
		return backend.ErrRejected
	}
	if u.linked.ID != 0 && (u.linked.ID != w.ID || u.linked.Revision != w.Revision) {
		return backend.ErrRejected
	}
	remaining := slices.DeleteFunc(slices.Clone(w.MangaIDs), func(id int) bool { return id == u.joined })
	if len(remaining) == 0 || u.created && len(remaining) == 1 {
		return works.DeleteWork(ctx, w.ID, w.Revision)
	}
	primary := w.PrimaryMangaID
	if primary == u.joined {
		primary = remaining[0]
		if slices.Contains(remaining, u.current) {
			primary = u.current
		}
	}
	return replaceWorkMembers(ctx, works, w, primary, remaining)
}

// workSameTitleCandidates 是书库里繁简转换后与正在看的同名、还没关联的条目。
func (a *app) workSameTitleCandidates(d *detail) []*manga {
	key := titleKey(d.m.title)
	if key == "" {
		return nil
	}
	var out []*manga
	for _, m := range a.mangas {
		if m.id != d.m.id && !slices.Contains(d.work.work.MangaIDs, m.id) && titleKey(m.title) == key {
			out = append(out, m)
		}
	}
	return out
}

func (a *app) workLinkView(d *detail, m locales.Messages) {
	w := d.work
	row, input := kitTextInput(&w.search, kitInputOpts{Search: true, Placeholder: m.WorkSearchSources(), Label: m.WorkSearchSources()})
	row.Style(style.Margin(0, 8))
	input.OnSubmit(act(func() { a.searchWorkLink(d) }))
	ui.Dynamic(func() {
		epoch.Get()
		s := w.link
		if s == nil {
			return
		}
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Margin(0, 8)).Children(func() {
			if g := langGroup(s.lang); s.srcState.loaded && g != "all" {
				filterChip(languageName(m, g), chipIs(!s.all), chipOpts{}).OnClick(act(func() {
					w.linkAll = false
					a.searchWorkLink(d)
				}))
				filterChip(m.BrowseAllLanguages(), chipIs(s.all), chipOpts{}).OnClick(act(func() {
					w.linkAll = true
					a.searchWorkLink(d)
				}))
			}
			ui.Spacer()
			if done, total := workLinkProgress(s); total > 0 {
				ui.Text(m.WorkSearchProgress(done, total)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			}
		})
		if len(s.spellings) > 1 {
			ui.Text(m.WorkAlsoSearching(strings.Join(s.spellings[1:], "、"))).
				Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Margin(0, 8))
		}
	})
	ui.Dynamic(func() {
		epoch.Get()
		if w.actionErr != nil {
			problemLine(w.actionErr(m), nil)
		}
	})
	ui.ScrollView().Style(style.Shrink(1), style.MaxHeight(380)).Children(func() {
		ui.Column().Style(style.Gap(2), style.Padding(0, 4)).Children(func() {
			ui.Dynamic(func() {
				epoch.Get()
				a.workLinkResultsView(d, m)
			})
		})
	})
}

func workLinkProgress(s *workLinkSearch) (done, total int) {
	for _, h := range s.hits {
		if h.state != searchWait {
			done++
		}
	}
	return done, len(s.hits)
}

func (a *app) workLinkResultsView(d *detail, m locales.Messages) {
	w := d.work
	s := w.link
	if s == nil {
		return
	}
	// 书库里的条目不靠图源搜索，图源列表没取到时也照样列出
	best, lib, groups := workLinkResults(s.hits, s.currentID, d.m, w.work.MangaIDs, a.mangas, s.q)
	if len(best) > 0 {
		workLinkLabel(m.WorkBestMatches())
		for _, row := range best {
			a.workLinkRowView(d, row, true, m)
		}
	}
	if len(lib) > 0 {
		workLinkLabel(m.WorkLibraryGroup())
		for _, row := range lib {
			a.workLinkRowView(d, row, false, m)
		}
	}
	switch {
	case s.srcState.err != nil:
		problemLine(s.srcState.err(m), act(func() { a.retryWorkLink(d) }))
		return
	case s.srcState.loading:
		spinner().Label(m.CommonLoading())
		return
	case len(s.hits) == 0:
		if len(best)+len(lib) == 0 {
			emptyBlock(m.WorkNoSources(), "")
		}
		return
	}
	for _, g := range groups {
		label := g.src.name
		if g.current {
			label = m.WorkCurrentSourceGroup(g.src.name)
		}
		workLinkLabel(label)
		for _, row := range g.rows {
			a.workLinkRowView(d, row, false, m)
		}
	}
	done, total := workLinkProgress(s)
	var failed []string
	for _, h := range s.hits {
		if h.state == searchFail {
			failed = append(failed, h.src.name)
		}
	}
	if len(failed) > 0 {
		problemLine(m.WorkSearchFailedSources(len(failed), strings.Join(failed, m.LibraryListSeparator())), act(func() { a.retryWorkLink(d) }))
	}
	switch {
	case done < total && len(best)+len(lib)+len(groups) == 0:
		spinner().Label(m.CommonLoading()).Style(style.Margin(12, 0))
	case done == total && len(best)+len(lib)+len(groups) == 0:
		hint := m.WorkSearchEmptyHint()
		if len(s.spellings) > 1 {
			hint = m.WorkSearchEmptyAlsoTried(strings.Join(s.spellings[1:], "、"))
		}
		emptyBlock(m.WorkSearchEmpty(total, s.q), hint)
		if !s.all && langGroup(s.lang) != "all" {
			ui.Row().Style(style.Justify(style.Center)).Children(func() {
				softPill(m.WorkSearchAllLanguages()).OnClick(act(func() {
					w.linkAll = true
					a.searchWorkLink(d)
				}))
			})
		}
	}
}

func workLinkLabel(text string) {
	ui.Text(text).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Margin(10, rowPadX, 4, rowPadX))
}

func (a *app) workLinkRowView(d *detail, row workLinkRow, best bool, m locales.Messages) {
	w := d.work
	cand := row.m
	a.wantCover(cand)
	source := workSourceName(cand.sourceName, cand.source)
	member := slices.Contains(w.work.MangaIDs, cand.id) || w.linked[cand.id]
	info := source
	if row.inLib {
		info = joinNonEmpty(" · ", info, m.MigrationUiInLibrary())
	}
	ui.Row().Key("link-"+strconv.Itoa(cand.id)).Style(style.Gap(12), style.Align(style.Center), style.Padding(6, rowPadX), style.Radius(rowR)).Children(func() {
		a.workMiniCover(cand, 33, 44)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.Text(cand.title).Tooltip(cand.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
				if best && row.variant {
					kitBadge(m.WorkVariantTitle(), toneNeutral)
				}
			})
			ui.Text(info).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
		switch {
		case member:
			kitBadge(m.WorkLinked(), toneSuccess)
		case w.linking == cand.id:
			label := m.WorkLinking()
			if w.linkAdding {
				label = m.WorkLinkingAdd()
			}
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				spinner().Style(style.Width(14), style.Height(14))
				ui.Text(label).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			})
		default:
			kitButton(m.WorkLink(), kitButtonOpts{Variant: btnGlass, Size: sizeSM, Disabled: w.linking != 0}).
				Label(m.WorkLinkNamed(joinNonEmpty(" · ", cand.title, source))).
				OnClick(act(func() { a.linkWorkCandidate(d, cand, row.inLib) }))
		}
	})
}

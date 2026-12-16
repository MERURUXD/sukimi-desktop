package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type workSheetMode uint8

const (
	workSheetSources workSheetMode = iota
	workSheetLink
	workSheetUnlink
	workSheetDissolve
	workSheetChooseRead
	workSheetActivity
)

type workDetail struct {
	ctx    context.Context
	cancel context.CancelFunc

	supported bool
	checked   bool
	loading   bool
	writing   bool
	reading   bool
	query     int
	work      backend.Work
	members   []backend.Manga
	loadErr   error
	actionErr catalogError

	open              bool
	mode              workSheetMode
	search            string
	unlinkID          int
	unlinkPick        int // 解除首选来源时选的新首选
	activitySupported bool
	activity          *workActivity

	// 关联来源的全局搜索
	link       *workLinkSearch
	linkAll    bool         // 搜全部语言的图源
	linking    int          // 正在关联的条目，0 为没有
	linkAdding bool         // 正在关联的条目要先加入书库
	linked     map[int]bool // 这次打开后刚关联上、服务端成员集还没刷新到的

	// 统一章节视图，只在有几个成员时用
	view     int             // 章节列表看哪个来源：0 为全部来源，否则是那个成员的作品号（原始列表）
	others   map[int]*detail // 其他成员的章节，按需载入（loadMembers）
	pending  []int           // 排队等着取章节的成员
	expanded map[int]bool    // 展开了版本的行，按行的身份（chapterLine.key.id）
	base     chapterBase     // 统一的结果，成员的章节列表换了才重算
}

func (a *app) initWorkDetail(d *detail) {
	if _, ok := a.conn.(backend.Works); ok {
		ctx, cancel := context.WithCancel(a.sessionCtx)
		d.work = &workDetail{ctx: ctx, cancel: cancel}
		a.refreshWorkDetail(d)
	}
}

func (d *detail) cancelWorkDetail() {
	if d != nil && d.work != nil {
		d.work.cancel()
	}
}

func workForManga(ctx context.Context, works backend.Works, mangaID int) (backend.Work, error) {
	w, err := works.WorkForManga(ctx, mangaID)
	if errors.Is(err, backend.ErrNotFound) {
		return backend.Work{}, nil
	}
	return w, err
}

func (a *app) refreshWorkDetail(d *detail) {
	w := d.work
	if w == nil || w.ctx.Err() != nil || w.writing || !a.hosts(d) {
		return
	}
	conn := a.conn
	works := conn.(backend.Works)
	w.query++
	query, ctx, mangaID := w.query, w.ctx, d.m.id
	w.loading, w.loadErr = true, nil
	a.later(func() func() {
		supported, err := works.WorksSupported(ctx)
		membershipKnown := err == nil
		var group backend.Work
		var activitySupported bool
		var members []backend.Manga
		if err == nil && supported {
			if activity, ok := conn.(backend.WorkReading); ok {
				activitySupported, _ = activity.WorkReadingSupported(ctx)
			}
			group, err = workForManga(ctx, works, mangaID)
			membershipKnown = err == nil
			if membershipKnown && group.ID != 0 {
				members, err = conn.MangaSummaries(ctx, group.MangaIDs)
			}
		}
		return func() {
			if !a.hosts(d) || query != w.query || w.writing {
				return
			}
			defer a.resumeCheck()
			defer a.resumeDetail(d)
			// 阅读器读到这部的最后一话时在等作品有几个来源（onward）：查完了（成或败）接着走
			if r := a.reader; r != nil && r.home == d && len(r.pages) > 0 {
				defer a.readerSettled()
			}
			w.loading, w.loadErr = false, err
			if !membershipKnown {
				w.supported = w.supported || supported
				// 能力探测不可用时保留旧服务端的阅读入口。已确认支持分组时先确认归属。
				w.checked = !w.supported
				return
			}
			changed := w.work.ID != group.ID || w.work.Revision != group.Revision
			w.checked, w.supported, w.activitySupported = true, supported, activitySupported
			w.work, w.members = group, members
			w.linked = nil // 服务端的成员集已经算上刚关联的，乐观标记不再需要
			if w.view != 0 && !slices.Contains(group.MangaIDs, w.view) {
				w.view = 0
			}
			a.loadMembers(d)
			if w.open && err == nil {
				switch w.mode {
				case workSheetActivity:
					a.showWorkActivity(d)
				case workSheetDissolve, workSheetUnlink:
					if changed {
						w.mode, w.actionErr = workSheetSources, locales.Messages.WorkChanged
					}
				}
			}
		}
	})
}

func (a *app) openWorkSources(d *detail) {
	if d == nil || a.shownDetail() != d || d.work == nil {
		return
	}
	w := d.work
	a.closeWorkLink(d)
	w.open, w.search = true, ""
	if !w.loading {
		a.refreshWorkDetail(d)
	}
}

type workWrite func(context.Context, backend.Works) error

func (a *app) writeWork(d *detail, write workWrite) {
	w := d.work
	if a.shownDetail() != d || w == nil || !w.supported || w.writing {
		return
	}
	// 后台刷新不拦截已展示的操作。服务端按用户确认时的版本校验写入。
	w.writing, w.actionErr = true, nil
	works, ctx := a.conn.(backend.Works), w.ctx
	a.later(func() func() {
		err := write(ctx, works)
		return func() {
			a.reloadPersonalMembership()
			a.loadLibrary()
			if a.detail != d {
				// 导航后写入仍可能提交。新详情读它自己归属，以免写入前的结果覆盖。
				if next := a.detail; next != nil {
					a.refreshWorkDetail(next)
				}
				return
			}
			w.writing = false
			w.mode = workSheetSources
			if err != nil {
				w.actionErr = func(m locales.Messages) string { return m.WorkSaveFailed(errorDetail(m, err)) }
				if ce, ok := err.(catalogError); ok {
					w.actionErr = ce
				} else if errors.Is(err, backend.ErrRejected) {
					w.actionErr = locales.Messages.WorkChanged
				}
			}
			a.refreshWorkDetail(d)
		}
	})
}

func replaceWorkMembers(ctx context.Context, works backend.Works, w backend.Work, primary int, ids []int) error {
	_, err := works.ReplaceWork(ctx, w.ID, backend.WorkEdit{Revision: w.Revision, PrimaryMangaID: primary, MangaIDs: ids})
	return err
}

func linkWorkMembers(ctx context.Context, works backend.Works, current, candidate, primary int) error {
	_, err := linkWork(ctx, works, current, candidate, primary)
	return err
}

// linked 记录关联后的作品修订。旧服务端撤销时用 joined 与 created 还原分组。
type workLinkChange struct {
	joined  int
	linked  backend.Work
	created bool
}

// linkWork 把两个条目放进同一部作品：一方已在作品里就把另一方并进去，都不在就新建。
// primary 只在新建时用，已有作品保留原来的首选。
func linkWork(ctx context.Context, works backend.Works, current, candidate, primary int) (workLinkChange, error) {
	w, err := workForManga(ctx, works, current)
	if err != nil {
		return workLinkChange{}, err
	}
	other, err := workForManga(ctx, works, candidate)
	if err != nil {
		return workLinkChange{}, err
	}
	switch {
	case w.ID != 0 && other.ID != 0:
		if w.ID == other.ID {
			return workLinkChange{}, nil
		}
		if personal, ok := works.(backend.WorkMarks); ok {
			merged, err := personal.MergeWorks(ctx, w, other)
			if !errors.Is(err, backend.ErrNotSupported) {
				return workLinkChange{linked: merged}, err
			}
		}
		return workLinkChange{}, catalogError(locales.Messages.WorkDifferentGroups)
	case w.ID != 0:
		linked, err := works.ReplaceWork(ctx, w.ID, backend.WorkEdit{Revision: w.Revision, PrimaryMangaID: w.PrimaryMangaID, MangaIDs: append(slices.Clone(w.MangaIDs), candidate)})
		return workLinkChange{joined: candidate, linked: linked}, err
	case other.ID != 0:
		linked, err := works.ReplaceWork(ctx, other.ID, backend.WorkEdit{Revision: other.Revision, PrimaryMangaID: other.PrimaryMangaID, MangaIDs: append(slices.Clone(other.MangaIDs), current)})
		return workLinkChange{joined: current, linked: linked}, err
	default:
		ids := []int{current, candidate}
		if primary == candidate {
			ids[0], ids[1] = ids[1], ids[0]
		}
		linked, err := works.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: primary, MangaIDs: ids})
		return workLinkChange{joined: candidate, linked: linked, created: err == nil}, err
	}
}

func (a *app) preferWorkSource(d *detail, id int) {
	w := d.work.work
	if id == w.PrimaryMangaID || !slices.Contains(w.MangaIDs, id) {
		return
	}
	a.writeWork(d, func(ctx context.Context, works backend.Works) error {
		return replaceWorkMembers(ctx, works, w, id, w.MangaIDs)
	})
}

func (a *app) unlinkWorkSource(d *detail, id, primary int) {
	w := d.work.work
	if !slices.Contains(w.MangaIDs, id) {
		return
	}
	remaining := slices.DeleteFunc(slices.Clone(w.MangaIDs), func(member int) bool { return member == id })
	if len(remaining) == 0 {
		d.work.mode = workSheetDissolve
		return
	}
	if w.PrimaryMangaID != id {
		primary = w.PrimaryMangaID
	} else if len(remaining) == 1 {
		primary = remaining[0]
	} else if !slices.Contains(remaining, primary) {
		d.work.mode, d.work.unlinkID, d.work.unlinkPick = workSheetUnlink, id, remaining[0]
		return
	}
	a.writeWork(d, func(ctx context.Context, works backend.Works) error {
		return replaceWorkMembers(ctx, works, w, primary, remaining)
	})
}

func (a *app) dissolveWork(d *detail) {
	w := d.work.work
	if w.ID != 0 {
		a.writeWork(d, func(ctx context.Context, works backend.Works) error {
			return works.DeleteWork(ctx, w.ID, w.Revision)
		})
	}
}

func (a *app) switchWorkSource(d *detail, sum backend.Manga) {
	if a.shownDetail() != d {
		return
	}
	if d.m.id == sum.ID {
		d.work.open = false
		return
	}
	if next := a.openDetail(a.workManga(sum)); next != nil {
		a.persistDetail(d)
		next.from = d.from
	}
}

func (a *app) workManga(sum backend.Manga) *manga {
	if m := a.mangaByID(sum.ID); m != nil {
		return m
	}
	return a.laterRef(libraryManga(sum))
}

func workSourceName(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

// 始终按服务端的成员集排版，即使条目资料暂缺，也能把它解除。
func workSheetMembers(w *workDetail) []backend.Manga {
	members := make([]backend.Manga, 0, len(w.work.MangaIDs))
	for _, id := range w.work.MangaIDs {
		if i := slices.IndexFunc(w.members, func(sum backend.Manga) bool { return sum.ID == id }); i >= 0 {
			members = append(members, w.members[i])
		} else {
			members = append(members, backend.Manga{ID: id})
		}
	}
	if i := slices.IndexFunc(members, func(m backend.Manga) bool { return m.ID == w.work.PrimaryMangaID }); i > 0 {
		primary := members[i]
		copy(members[1:i+1], members[:i])
		members[0] = primary
	}
	return members
}

func (a *app) workDetailSheet(d *detail) {
	w := d.work
	if w == nil {
		return
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	openDialog(&w.open, func(backdrop, panel ui.Element) {
		backdrop.Key("work-sources")
		sheetEnter(backdrop, panel, sheetDim(t))
		panelGlass(panel.Style(style.Width(520), style.MaxWidth(style.Percent(92)), style.MaxHeight(style.Percent(82)), style.Padding(16, 12), style.Gap(12), style.Radius(sheetR))).Label(m.WorkSources())
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Show(live(func() bool { return w.mode == workSheetLink || w.mode == workSheetUnlink }), func() {
				kitIconButton(m.WorkBack(), iconBack, kitButtonOpts{Variant: btnGlass, Size: sizeSM}).
					Style(style.Width(30), style.Height(30), style.Radius(15)).
					OnClick(act(func() { a.closeWorkLink(d) }))
			})
			ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				sheetHead(live(func() string { return a.workSheetTitle(d, m) }), act(func() { w.open = false }))
			})
		})
		type content struct {
			mode    workSheetMode
			writing bool
		}
		ui.DynamicOn(live(func() content { return content{mode: w.mode, writing: w.writing} }), func(view content) {
			if view.writing {
				spinner().Label(m.CommonLoading())
				return
			}
			switch view.mode {
			case workSheetLink:
				a.workLinkView(d, m)
			case workSheetUnlink:
				a.workUnlinkView(d, m)
			case workSheetChooseRead:
				a.workPickView(d, m)
			case workSheetDissolve:
				a.workDissolveView(d, m)
			case workSheetActivity:
				a.workActivityView(d, m)
			default:
				a.workSourcesView(d, m)
			}
		})
	})
}

func (a *app) workSheetTitle(d *detail, m locales.Messages) string {
	w := d.work
	switch w.mode {
	case workSheetLink:
		return m.WorkLinkSource()
	case workSheetUnlink:
		for _, sum := range workSheetMembers(w) {
			if sum.ID == w.unlinkID {
				return m.WorkUnlinkNamed(workSourceName(sum.SourceName, sum.SourceID))
			}
		}
		return m.WorkChoosePrimary()
	case workSheetChooseRead:
		return m.WorkChooseSource()
	case workSheetActivity:
		return m.WorkActivity()
	}
	return m.WorkSources()
}

func (a *app) workSourcesView(d *detail, m locales.Messages) {
	w := d.work
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	ui.Dynamic(func() {
		epoch.Get()
		if w.actionErr != nil {
			problemLine(w.actionErr(m), nil)
		}
		switch {
		case w.loading && !w.checked:
			spinner().Label(m.CommonLoading())
		case w.loadErr != nil:
			problemLine(m.WorkLoadFailed(errorDetail(m, w.loadErr)), act(func() { a.refreshWorkDetail(d) }))
		case !w.supported:
			emptyBlock(m.WorkUnavailable(), "")
		default:
			members := workSheetMembers(w)
			multi := len(members) > 1
			sub := m.WorkSourcesSingle()
			if multi {
				sub = m.WorkSourcesCount(len(members))
			}
			ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Margin(-6, 8, 0, 8))
			workList(func() {
				if len(members) == 0 {
					a.workSourceRow(d, a.workCurrentSummary(d), m)
				}
				for _, sum := range members {
					a.workSourceRow(d, sum, m)
				}
				if !multi {
					if candidates := a.workSameTitleCandidates(d); len(candidates) > 0 {
						workLinkLabel(m.WorkMaybeSame())
						for _, cand := range candidates {
							a.workCandidateRow(d, cand, m)
						}
					}
				}
			})
			if multi {
				workAddRow(m.WorkLinkMore(), m.WorkLinkMoreHint(), act(func() { a.startWorkLink(d) }))
			} else {
				workAddRow(m.WorkSearchAll(), m.WorkSearchAllHint(), act(func() { a.startWorkLink(d) }))
				ui.Text(m.WorkLinkHint()).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.Margin(0, 8))
			}
			// 只剩一个成员的分组也能解散
			if w.work.ID != 0 {
				ui.Box().Style(style.Height(1), style.Background(kitTokens().Border), style.Margin(0, 8))
				ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
					if w.activitySupported {
						kitButton(m.WorkActivity(), kitButtonOpts{Variant: btnLink, Icon: iconHistory}).OnClick(act(func() { a.showWorkActivity(d) }))
					}
					ui.Spacer()
					workDangerLink(m.WorkDissolve(), errText(t), func() { w.mode = workSheetDissolve })
				})
			}
		}
	})
}

// workCurrentSummary 是还没进作品分组时正在看的条目，按服务端成员的样子排版。
func (a *app) workCurrentSummary(d *detail) backend.Manga {
	return backend.Manga{
		ID: d.m.id, Title: d.m.title, SourceID: cmp.Or(d.sourceID, d.m.source), SourceName: cmp.Or(d.source, d.m.sourceName),
		Chapters: len(d.chapters), Unread: d.m.unread,
	}
}

// workDangerLink 是文字样式的危险操作（解散作品分组）：和 btnLink 一样大小，文字用报错色。
func workDangerLink(label string, fg style.Color, do func()) ui.Element {
	tk := kitTokens()
	b := ui.ButtonBase().Label(label).Style(style.Height(28), style.Padding(0, 8), style.Radius(14),
		style.Align(style.Center), style.NoShrink(true), ui.Animate(&kitColorTransition))
	stateFill(b, style.Transparent, tk.DangerWash, tk.DangerWash.Mix(tk.Danger, 0.14))
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
	b.OnClick(act(do))
	return b
}

func workList(rows func()) {
	ui.ScrollView().Style(style.Shrink(1), style.MaxHeight(400)).Children(func() {
		ui.Column().Style(style.Gap(4), style.Padding(0, 4)).Children(rows)
	})
}

// workSourceMeta 是来源行的第二行小字：这个来源读到哪一话，以及它比合并后的章节少几话。
// 只用手上已有的章节算，不为此取任何成员：这个来源的章节没载入时为空。缺几话在成员没载齐、
// 序列里有拿不准的话、这个来源不在主序列里（结构不兼容）时不说——宁可不说，也不给错的数。
func (a *app) workSourceMeta(d *detail, id int, m locales.Messages) string {
	md := d.member(id)
	if md == nil || md.loading || len(md.chapters) == 0 {
		return ""
	}
	// 多来源取统一结果里的号（各成员都在里面），单来源按这个来源自己的章节认一次；两者都只在
	// 章节列表换了时才真的重算，和章节列表此刻看的是哪个来源无关
	w := d.work
	var heads map[int]workch.Heading
	if w.multi() {
		d.unify()
		heads = w.base.heads
	} else {
		md.base.update([]*detail{md}, 0, nil, false)
		heads = md.base.heads
	}
	var parts []string
	if i := lastReadIn(md.chapters); i >= 0 {
		ch := md.chapters[i]
		parts = append(parts, m.WorkSourceReadTo(chapterTitle(m, heads[ch.id], ch.name)))
	} else {
		parts = append(parts, m.WorkSourceNotStarted())
	}
	if u := w.base.unified; w.multi() && !u.Partial {
		if c := u.CoverageOf(id); c.In && !c.Unsure && c.Missing() > 0 {
			lacks := m.WorkSourceLacks(c.Missing())
			if c.Scheme == workch.Volumes {
				lacks = m.WorkSourceLacksVolumes(c.Missing())
			}
			parts = append(parts, lacks)
		}
	}
	return strings.Join(parts, " · ")
}

// lastReadIn 是一份章节列表里读到的那一话：最近读过的一话，都没有阅读时间时是标成已读或读到一半的
// 最新一话（别处「全部标为已读」不带时间）；没读过为 -1。
func lastReadIn(chs []chapter) int {
	recent, marked := -1, -1
	for i, c := range chs {
		if c.lastReadAt > 0 && (recent < 0 || c.lastReadAt > chs[recent].lastReadAt) {
			recent = i
		}
		if c.read || c.lastPage > 0 {
			marked = i
		}
	}
	if recent >= 0 {
		return recent
	}
	return marked
}

// workSourceRow 是作品来源里的一行：封面、书名与标记、来源与话数、读到哪一话与缺几话；
// 按钮读或切换，更多操作收在 ⋯ 里。
func (a *app) workSourceRow(d *detail, sum backend.Manga, m locales.Messages) {
	w := d.work
	tk := kitTokens()
	missing := sum.Title == ""
	current := sum.ID == d.m.id
	grouped := w.work.ID != 0
	title := workMemberTitle(sum, m)
	source := workSourceName(sum.SourceName, sum.SourceID)
	info, meta := source, ""
	if !missing {
		if sum.Chapters > 0 {
			info = joinNonEmpty(" · ", info, m.LibraryChapterCount(sum.Chapters))
		}
		if sum.Unread > 0 {
			info = joinNonEmpty(" · ", info, m.BrowseUnreadCount(sum.Unread))
		}
		meta = a.workSourceMeta(d, sum.ID, m)
	}
	row := ui.Row().Key(sum.ID).Style(style.Gap(12), style.Align(style.Center), style.Padding(8, rowPadX), style.Radius(rowR))
	if current {
		row.Style(style.Background(tk.SurfaceSubtle))
	}
	row.Children(func() {
		var mg *manga
		switch {
		case current:
			mg = d.m // 正在看的条目就是详情里那一个；按摘要重建会丢掉它的封面
		case !missing:
			mg = a.workManga(sum)
		}
		if mg != nil {
			a.wantCover(mg)
		}
		a.workMiniCover(mg, 36, 48)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.Text(title).Tooltip(title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
				if grouped && sum.ID == w.work.PrimaryMangaID {
					kitBadge(m.WorkPrimaryTag(), toneAccent)
				}
				if current {
					kitBadge(m.WorkCurrent(), toneNeutral)
				}
			})
			if info != "" {
				ui.Text(info).Tooltip(info).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
			}
			if meta != "" {
				ui.Text(meta).Tooltip(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
			}
		})
		if !grouped {
			return
		}
		if !missing {
			if current {
				kitButton(m.WorkRead(), kitButtonOpts{Variant: btnPrimary, Size: sizeSM}).Label(m.WorkReadThisSource()).
					OnClick(act(func() { a.readWorkSource(d, sum) }))
			} else {
				kitButton(m.WorkSwitch(), kitButtonOpts{Variant: btnGlass, Size: sizeSM}).
					OnClick(act(func() { a.switchWorkSource(d, sum) }))
			}
		}
		name := joinNonEmpty(" · ", title, source)
		more := kitIconButton(m.WorkSourceActions(name), iconMore, kitButtonOpts{Variant: btnGhost, Size: sizeSM})
		more.OnClick(act(func() {
			var items []menuItem
			if !missing && sum.ID != w.work.PrimaryMangaID {
				items = append(items, menuItem{label: m.WorkMakePrimary(), icon: iconPin, do: func() { a.preferWorkSource(d, sum.ID) }})
			}
			if !missing {
				items = append(items, menuItem{label: m.WorkReadThisSource(), icon: iconPlay, do: func() { a.readWorkSource(d, sum) }})
			}
			items = append(items, menuItem{label: m.WorkUnlinkSource(), icon: iconLink, danger: true, do: func() { a.unlinkWorkSource(d, sum.ID, 0) }})
			a.openMenuBelow(more, "work-source-"+strconv.Itoa(sum.ID), m.WorkSourceActions(name), items)
		}))
	})
}

// workCandidateRow 是书库里繁简转换后同名的条目，点关联直接并进来。
func (a *app) workCandidateRow(d *detail, cand *manga, m locales.Messages) {
	w := d.work
	a.wantCover(cand)
	source := workSourceName(cand.sourceName, cand.source)
	info := source
	if cand.total > 0 {
		info = joinNonEmpty(" · ", info, m.LibraryChapterCount(cand.total))
	}
	ui.Row().Key("cand-"+strconv.Itoa(cand.id)).Style(style.Gap(12), style.Align(style.Center), style.Padding(6, rowPadX), style.Radius(rowR)).Children(func() {
		a.workMiniCover(cand, 36, 48)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.Text(cand.title).Tooltip(cand.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
				if plainTitleKey(cand.title) != plainTitleKey(d.m.title) {
					kitBadge(m.WorkVariantTitle(), toneNeutral)
				}
			})
			ui.Text(info).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
		})
		if w.linking == cand.id {
			spinner().Label(m.WorkLinking()).Style(style.Width(14), style.Height(14))
			return
		}
		kitButton(m.WorkLink(), kitButtonOpts{Variant: btnGlass, Size: sizeSM, Disabled: w.linking != 0}).
			Label(m.WorkLinkNamed(joinNonEmpty(" · ", cand.title, source))).
			OnClick(act(func() { a.linkWorkCandidate(d, cand, true) }))
	})
}

// workAddRow 是进全局搜索的入口行。
func workAddRow(title, hint string, click func()) {
	tk := kitTokens()
	row := ui.ButtonBase().Key("work-add").Label(title).Style(
		style.Gap(12), style.Align(style.Center), style.Padding(10, rowPadX), style.Radius(rowR), style.Margin(0, 4),
	)
	stateFill(row, style.Transparent, tk.SurfaceSubtle, tk.SurfaceSelected)
	hov := ui.NewSignal(false)
	row.OnHover(hov.Set)
	row.Children(func() {
		ui.Box().Style(style.Width(36), style.Height(36), style.Radius(18), style.Align(style.Center), style.Justify(style.Center), style.Background(tk.SurfaceSubtle), style.NoShrink(true)).Children(func() {
			animIcon(iconSearch, 16, iconAnimOpts{Hovered: hov.Get})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Text(hint).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
		})
		animIcon(iconChevron, 14, iconAnimOpts{Hovered: hov.Get, Opacity: 0.5})
	}).OnClick(click)
}

func workMemberTitle(sum backend.Manga, m locales.Messages) string {
	if sum.Title != "" {
		return sum.Title
	}
	return m.WorkMissingSource(strconv.Itoa(sum.ID))
}

func workSourceButton(key int, title, info string, disabled bool, click func()) {
	tk := kitTokens()
	label := joinNonEmpty(" · ", title, info)
	row := ui.ButtonBase().Key(key).Label(label).Disabled(disabled).DimDisabled(false).Style(
		style.Align(style.Stretch), style.Direction(style.Vertical), style.Gap(2), style.Padding(8), style.Radius(rowR), style.Width(style.Fill),
	)
	stateFill(row, style.Transparent, tk.SurfaceSubtle, tk.SurfaceSelected)
	// 主来源与当前来源在次行标记，书名与来源各保留一行以免截掉版本。
	row.Children(func() {
		ui.Text(title).Tooltip(title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MinWidth(0))
		if info != "" {
			ui.Text(info).Tooltip(info).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
		}
	}).OnClick(click)
}

// workDissolveView 是解散作品分组前的确认：各来源回到各自独立的作品。
func (a *app) workDissolveView(d *detail, m locales.Messages) {
	w := d.work
	ui.Text(m.WorkDissolveHint()).Style(style.Margin(0, 8), style.FontSize(fontBody))
	ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
		softPill(m.CommonCancel()).OnClick(act(func() { w.mode = workSheetSources }))
		kitButton(m.WorkDissolve(), kitButtonOpts{Variant: btnDanger, Size: sizeMD}).OnClick(act(func() { a.dissolveWork(d) }))
	})
}

// workUnlinkView 在解除首选来源前选一个新的首选。
func (a *app) workUnlinkView(d *detail, m locales.Messages) {
	w := d.work
	name := ""
	for _, sum := range workSheetMembers(w) {
		if sum.ID == w.unlinkID {
			name = workSourceName(sum.SourceName, sum.SourceID)
		}
	}
	ui.Text(m.WorkUnlinkPrimaryHint()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Margin(-6, 8, 0, 8))
	ui.RadioGroup(func() {
		for _, sum := range workSheetMembers(w) {
			if sum.ID == w.unlinkID {
				continue
			}
			kitRadioRow("primary-"+strconv.Itoa(sum.ID), &w.unlinkPick, sum.ID, workMemberTitle(sum, m), workSourceName(sum.SourceName, sum.SourceID), false)
		}
	}).Style(style.Gap(2))
	ui.Text(m.WorkUnlinkKeeps(name)).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.Margin(0, 8))
	ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
		softPill(m.CommonCancel()).OnClick(act(func() { w.mode = workSheetSources }))
		kitButton(m.WorkUnlinkSource(), kitButtonOpts{Variant: btnDanger, Size: sizeMD}).
			OnClick(act(func() { a.unlinkWorkSource(d, w.unlinkID, w.unlinkPick) }))
	})
}

func (a *app) workPickView(d *detail, m locales.Messages) {
	w := d.work
	ui.Text(m.WorkLastReadUnavailable()).Style(style.FontSize(fontBody), style.Margin(0, 8))
	ui.Dynamic(func() {
		epoch.Get()
		if w.actionErr != nil {
			problemLine(w.actionErr(m), nil)
		}
	})
	workList(func() {
		ui.Dynamic(func() {
			epoch.Get()
			for _, sum := range workSheetMembers(w) {
				workSourceButton(sum.ID, workMemberTitle(sum, m), workSourceName(sum.SourceName, sum.SourceID), sum.Title == "", act(func() {
					a.readWorkSource(d, sum)
				}))
			}
		})
	})
	softPill(m.CommonCancel()).OnClick(act(func() { w.mode = workSheetSources }))
}

type workReadTarget struct {
	manga       backend.Manga
	detail      backend.MangaDetail
	chapterID   int
	unavailable bool
	// after 是读完的那一话：作品有几个来源时，下一话在打开前按会话路径定（resumeWork），chapterID 只是单个来源的
	after int
}

func (a *app) readWorkSource(d *detail, sum backend.Manga) {
	a.startWorkRead(d, sum.ID, 0, entryHero)
}

func (a *app) startWorkRead(d *detail, mangaID, chapterID int, entry string) {
	w := d.work
	if a.shownDetail() != d || a.screen != screenMain || w == nil || w.work.ID == 0 || w.reading || w.writing {
		return
	}
	w.reading, w.actionErr = true, nil
	request, open, mode := a.readerRequest, w.open, w.mode
	// 解析、等成员、核对读得了，整个过程中读者换了详情、开了阅读器或动了来源浮层，结果就作废
	valid := func() bool {
		return a.shownDetail() == d && a.screen == screenMain && a.readerRequest == request && w.open == open && w.mode == mode
	}
	conn, store, ctx, current := a.conn, a.offStore(), w.ctx, d.m.id
	hasLocal := func(id int) bool { return store != nil && store.Has(id) }
	bookmarkRevision, downloadRevision, progressRevision := a.bookmarkSnapshot(), a.downloadSnapshot(), a.progressSnapshot()
	a.later(func() func() {
		target, err := resolveWorkRead(ctx, conn, current, mangaID, chapterID, hasLocal)
		return func() {
			w.reading = false
			if !valid() {
				return
			}
			m := a.messages()
			switch {
			case errors.Is(err, backend.ErrNotFound):
				a.refreshWorkDetail(d)
				a.fail(m.WorkChanged())
			case target.unavailable || errors.Is(err, backend.ErrUnavailable):
				if w.mode == workSheetChooseRead && w.open {
					w.actionErr = locales.Messages.WorkSelectedReadUnavailable
				} else {
					w.open, w.mode = true, workSheetChooseRead
				}
				a.refreshWorkDetail(d)
			case err != nil:
				a.fail(m.WorkContinueFailed(errorDetail(m, err)))
			case a.progressChanges.mangas[target.manga.ID].revision > progressRevision:
				a.startWorkRead(d, mangaID, chapterID, entry)
			case target.after != 0 && w.multi():
				// 解析时取到的那一部是最新的：先换上，规划按它（详情上的可能还是旧的，缺了刚出的话）
				if md := d.member(target.manga.ID); md != nil {
					a.applyDetail(md, target.detail, bookmarkRevision, downloadRevision)
				}
				w.reading = true
				a.resumeWork(&resume{
					home: d, last: workch.Ref{Manga: target.manga.ID, Chapter: target.after}, from: entry,
					done:  func() { w.reading = false },
					open:  func(to step, st readerStart) { a.openWorkStep(d, to, st, entry, valid) },
					valid: valid,
					single: func(done func()) {
						done()
						a.openWorkTarget(d, target, entry, bookmarkRevision, downloadRevision)
					},
					unsure: func() { a.say(m.WorkResumeUnsure()) },
				})
			default:
				a.openWorkTarget(d, target, entry, bookmarkRevision, downloadRevision)
			}
		}
	})
}

// openWorkStep 打开续读按路径定下的那一话：同解析单个来源的下一话一样先核对读得了，撤下了或图源没装就请读者选。
func (a *app) openWorkStep(d *detail, to step, st readerStart, entry string, valid func() bool) {
	w, conn, store, ch := d.work, a.conn, a.offStore(), to.chapter()
	sourceID := to.d.m.source // 书库刷新会原地替换作品，后台只读本次续读选定的来源。
	hasLocal := func(id int) bool { return store != nil && store.Has(id) }
	w.reading = true
	a.later(func() func() {
		ok, err := readable(w.ctx, conn, ch, sourceID, hasLocal)
		return func() {
			w.reading = false
			if !valid() {
				return
			}
			m := a.messages()
			switch {
			case err != nil:
				a.fail(m.WorkContinueFailed(errorDetail(m, err)))
			case !ok:
				w.open, w.mode = true, workSheetChooseRead
				a.refreshWorkDetail(d)
			default:
				a.openReaderAt(to.d, to.d.indexOf(to.id), entry, st)
			}
		}
	})
}

// openWorkTarget 打开「继续阅读」定下的那一话；在别的成员里时先换到它的详情。
func (a *app) openWorkTarget(d *detail, target workReadTarget, entry string, bookmarkRevision, downloadRevision uint64) {
	m, w := a.messages(), d.work
	next := d
	if target.manga.ID != d.m.id {
		next = a.showDetail(a.workManga(target.manga))
		if next == nil {
			return
		}
		next.from = d.from
		a.persistDetail(d)
	} else if a.libraryWriting {
		a.say(m.DetailLibraryUpdating())
		return
	}
	w.open = false
	a.applyDetail(next, target.detail, bookmarkRevision, downloadRevision)
	a.openChapter(next, next.indexOf(target.chapterID), entry)
}

func resolveWorkRead(ctx context.Context, conn backend.Conn, current, mangaID, chapterID int, hasLocal func(int) bool) (workReadTarget, error) {
	var target workReadTarget
	works := conn.(backend.Works)
	group, err := workForManga(ctx, works, current)
	if err != nil {
		return target, err
	}
	if group.ID == 0 || mangaID != 0 && !slices.Contains(group.MangaIDs, mangaID) {
		return target, backend.ErrNotFound
	}
	var latest backend.WorkChapter
	if mangaID == 0 {
		latest, err = works.LatestWorkChapter(ctx, group)
		if err != nil {
			return target, err
		}
		mangaID = group.PrimaryMangaID
		if latest.MangaID != 0 {
			mangaID = latest.MangaID
		}
	}
	sums, err := conn.MangaSummaries(ctx, []int{mangaID})
	if err != nil {
		return target, err
	}
	i := slices.IndexFunc(sums, func(m backend.Manga) bool { return m.ID == mangaID })
	if i < 0 {
		return workReadTarget{unavailable: true}, nil
	}
	sum := sums[i]
	data, err := conn.MangaDetail(ctx, mangaID, false)
	if errors.Is(err, backend.ErrUnavailable) || errors.Is(err, backend.ErrNotFound) || errors.Is(err, backend.ErrUpstream) {
		return workReadTarget{unavailable: true}, nil
	}
	if err != nil {
		return target, err
	}
	d := detail{}
	d.fill(data)
	if latest.ChapterID != 0 {
		d.lastRead = latest.ChapterID
	}
	selected := d.indexOf(chapterID)
	if chapterID == 0 {
		selected, _ = nextToReadAction(d.chapters, d.lastRead)
	}
	if selected < 0 {
		return workReadTarget{unavailable: true}, nil
	}
	toRead := d.chapters[selected]
	sourceID := data.SourceID
	if sourceID == "" {
		sourceID = sum.SourceID
	}
	// 原先读的章节若已撤下，先问用户。另一个连载版本的同话号未必是同一章。
	if latest.ChapterID != 0 {
		last := d.indexOf(latest.ChapterID)
		if last < 0 || d.chapters[last].missing && !d.chapters[last].downloaded && !hasLocal(latest.ChapterID) {
			return workReadTarget{unavailable: true}, nil
		}
	}
	// 读完了上一话、作品有几个来源：单个来源的下一话可能越过别的来源才有的那一话，不在这里核对它
	if chapterID == 0 && latest.ChapterID != 0 && toRead.id != latest.ChapterID && len(group.MangaIDs) > 1 {
		return workReadTarget{manga: sum, detail: data, chapterID: toRead.id, after: latest.ChapterID}, nil
	}
	if ok, err := readable(ctx, conn, toRead, sourceID, hasLocal); err != nil || !ok {
		return workReadTarget{unavailable: err == nil}, err
	}
	return workReadTarget{manga: sum, detail: data, chapterID: toRead.id}, nil
}

// readable 说 ch 读得了：已下载或有本机副本，或者没撤下、图源（sourceID，空为不查）还装着。
func readable(ctx context.Context, conn backend.Conn, ch chapter, sourceID string, hasLocal func(int) bool) (bool, error) {
	if ch.downloaded || hasLocal(ch.id) {
		return true, nil
	}
	if ch.missing {
		return false, nil
	}
	if sourceID == "" {
		return true, nil
	}
	sources, err := conn.Sources(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(sources, func(src backend.Source) bool { return src.ID == sourceID }), nil
}

type workActivity struct {
	workID     int64
	items      []backend.Read
	cursor     string
	loading    bool
	loaded     bool
	historyErr error
	stats      backend.WorkReadingSummary
	statsErr   error
}

func (a *app) showWorkActivity(d *detail) {
	w := d.work
	if w.work.ID == 0 || !w.activitySupported {
		w.mode = workSheetSources
		return
	}
	w.mode = workSheetActivity
	w.activity = &workActivity{workID: w.work.ID}
	a.loadWorkActivity(d, w.activity)
}

func (a *app) loadWorkActivity(d *detail, activity *workActivity) {
	w := d.work
	reading, ok := a.conn.(backend.WorkReading)
	if !ok || activity.loading {
		return
	}
	activity.loading, activity.historyErr = true, nil
	ctx, workID, cursor := w.ctx, activity.workID, activity.cursor
	loadStats := !activity.loaded || activity.statsErr != nil
	a.later(func() func() {
		page, err := reading.WorkHistory(ctx, workID, backend.ReadsQuery{Cursor: cursor, Limit: 25})
		var stats backend.WorkReadingSummary
		var statsErr error
		if loadStats && !errors.Is(err, backend.ErrNotSupported) {
			stats, statsErr = reading.WorkReadingStats(ctx, workID)
		}
		return func() {
			if a.detail != d || w.activity != activity || w.mode != workSheetActivity {
				return
			}
			activity.loading, activity.historyErr = false, err
			if err == nil {
				activity.items, activity.cursor = append(activity.items, page.Items...), page.Next
				activity.loaded = true
			}
			if loadStats {
				activity.stats, activity.statsErr = stats, statsErr
			}
		}
	})
}

func (a *app) workActivityView(d *detail, m locales.Messages) {
	w := d.work
	ui.Dynamic(func() {
		epoch.Get()
		activity := w.activity
		if activity == nil {
			return
		}
		switch {
		case errors.Is(activity.historyErr, backend.ErrNotSupported):
			emptyBlock(m.WorkActivityUnavailable(), "")
		default:
			if activity.statsErr != nil {
				problemLine(m.WorkLoadFailed(errorDetail(m, activity.statsErr)), act(func() { a.showWorkActivity(d) }))
			} else if activity.loaded {
				totals := activity.stats
				metrics := []string{m.WorkActivityChapters(totals.ChaptersRead)}
				if totals.Sessions > 0 {
					ui.Text(m.WorkActivityTime(workDuration(totals.Duration))).Style(style.FontSize(fontBody), style.Margin(0, 8))
					metrics = append(metrics, m.WorkActivitySessions(totals.Sessions))
				}
				if totals.SessionsWithPages > 0 {
					metrics = append(metrics, m.WorkActivityPages(int(totals.UniquePages)))
				}
				ui.Text(strings.Join(metrics, " · ")).
					Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Margin(0, 8))
			}
			if len(activity.items) > 0 {
				workList(func() {
					for _, r := range activity.items {
						name := r.Manga.SourceName
						if i := slices.IndexFunc(w.members, func(sum backend.Manga) bool { return sum.ID == r.Manga.ID }); i >= 0 {
							name = w.members[i].SourceName
						}
						info := joinNonEmpty(" · ", r.Manga.Title, workSourceName(name, r.Manga.SourceID), chapterDate(m, r.Chapter.LastReadAt, a.now))
						workSourceButton(r.Chapter.ID, r.Chapter.Name, info, false, act(func() { a.startWorkRead(d, r.Manga.ID, r.Chapter.ID, entryHero) }))
					}
				})
			}
			switch {
			case activity.loading:
				spinner().Label(m.CommonLoading())
			case activity.historyErr != nil:
				problemLine(m.WorkLoadFailed(errorDetail(m, activity.historyErr)), act(func() { a.loadWorkActivity(d, activity) }))
			case len(activity.items) == 0:
				emptyBlock(m.WorkNoHistory(), "")
			case activity.cursor != "":
				softPill(m.WorkMoreHistory()).OnClick(act(func() { a.loadWorkActivity(d, activity) }))
			}
		}
	})
	softPill(m.CommonCancel()).OnClick(act(func() { w.mode = workSheetSources }))
}

func workDuration(elapsed time.Duration) string {
	seconds := int64(elapsed / time.Second)
	return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}

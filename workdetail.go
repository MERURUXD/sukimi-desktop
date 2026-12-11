package main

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
	activitySupported bool
	activity          *workActivity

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
	if w == nil || w.ctx.Err() != nil || w.writing || a.detail != d {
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
			if a.detail != d || query != w.query || w.writing {
				return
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
			if w.view != 0 && !slices.Contains(group.MangaIDs, w.view) {
				w.view = 0
			}
			a.loadMembers(d)
			if w.open && err == nil {
				switch w.mode {
				case workSheetActivity:
					a.showWorkActivity(d)
				case workSheetDissolve, workSheetUnlink, workSheetLink:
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
	w.open, w.mode, w.search, w.actionErr = true, workSheetSources, "", nil
	if !w.loading {
		a.refreshWorkDetail(d)
	}
}

type workLinkChoice struct {
	id            int
	title, source string
	inLibrary     bool
}

func (a *app) workLinkChoices(d *detail, query string) []workLinkChoice {
	var choices []workLinkChoice
	seen := map[int]bool{d.m.id: true}
	for _, id := range d.work.work.MangaIDs {
		seen[id] = true
	}
	query = strings.ToLower(strings.TrimSpace(query))
	names := map[string]string{}
	if a.browse != nil {
		for _, source := range a.browse.sources {
			names[source.id] = source.name
		}
	}
	if a.search != nil {
		for _, hit := range a.search.hits {
			names[hit.src.id] = hit.src.name
		}
	}
	add := func(m *manga, inLibrary bool) {
		if seen[m.id] {
			return
		}
		seen[m.id] = true
		source := workSourceName(m.sourceName, workSourceName(names[m.source], m.source))
		if strings.Contains(strings.ToLower(m.title+" "+source), query) {
			choices = append(choices, workLinkChoice{m.id, m.title, source, inLibrary})
		}
	}
	for _, m := range a.mangas {
		add(m, true)
	}
	for _, m := range a.strays {
		add(m, false)
	}
	slices.SortFunc(choices, func(a, b workLinkChoice) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.title), strings.ToLower(b.title)), cmp.Compare(a.source, b.source), cmp.Compare(a.id, b.id))
	})
	return choices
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

func (a *app) linkWorkSource(d *detail, choice workLinkChoice) {
	if choice.id == d.m.id {
		return
	}
	current, candidate := d.m.id, choice.id
	primary := current
	if !a.inLibrary(d.m) && choice.inLibrary {
		primary = candidate
	}
	a.writeWork(d, func(ctx context.Context, works backend.Works) error {
		return linkWorkMembers(ctx, works, current, candidate, primary)
	})
}

func linkWorkMembers(ctx context.Context, works backend.Works, current, candidate, primary int) error {
	w, err := workForManga(ctx, works, current)
	if err != nil {
		return err
	}
	other, err := workForManga(ctx, works, candidate)
	if err != nil {
		return err
	}
	switch {
	case w.ID != 0 && other.ID != 0:
		if w.ID == other.ID {
			return nil
		}
		return catalogError(locales.Messages.WorkDifferentGroups)
	case w.ID != 0:
		return replaceWorkMembers(ctx, works, w, w.PrimaryMangaID, append(slices.Clone(w.MangaIDs), candidate))
	case other.ID != 0:
		return replaceWorkMembers(ctx, works, other, other.PrimaryMangaID, append(slices.Clone(other.MangaIDs), current))
	default:
		ids := []int{current, candidate}
		if primary == candidate {
			ids[0], ids[1] = ids[1], ids[0]
		}
		_, err := works.CreateWork(ctx, backend.WorkEdit{PrimaryMangaID: primary, MangaIDs: ids})
		return err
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
		d.work.mode, d.work.unlinkID = workSheetUnlink, id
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
		navGlass(panel.Style(style.Width(520), style.MaxWidth(style.Percent(92)), style.MaxHeight(style.Percent(82)), style.Padding(16, 12), style.Gap(12), style.Radius(sheetR))).Label(m.WorkSources())
		sheetHead(live(func() string {
			switch w.mode {
			case workSheetLink:
				return m.WorkLinkSource()
			case workSheetUnlink:
				return m.WorkChoosePrimary()
			case workSheetChooseRead:
				return m.WorkChooseSource()
			case workSheetActivity:
				return m.WorkActivity()
			}
			return m.WorkSources()
		}), act(func() { w.open = false }))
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
			case workSheetUnlink, workSheetChooseRead:
				a.workPickView(d, m, view.mode)
			case workSheetDissolve:
				ui.Text(m.WorkDissolveHint()).Style(style.Margin(0, 8), style.FontSize(fontBody))
				ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
					softPill(m.CommonCancel()).OnClick(act(func() { w.mode = workSheetSources }))
					softPill(m.WorkDissolve()).OnClick(act(func() { a.dissolveWork(d) }))
				})
			case workSheetActivity:
				a.workActivityView(d, m)
			default:
				a.workSourcesView(d, m)
			}
		})
	})
}

func (a *app) workSourcesView(d *detail, m locales.Messages) {
	w := d.work
	ui.Dynamic(func() {
		epoch.Get()
		if w.actionErr != nil {
			problemLine(w.actionErr(m), nil)
		}
		switch {
		case w.loading:
			spinner().Label(m.CommonLoading())
		case w.loadErr != nil:
			problemLine(m.WorkLoadFailed(errorDetail(m, w.loadErr)), act(func() { a.refreshWorkDetail(d) }))
		case !w.supported:
			emptyBlock(m.WorkUnavailable(), "")
		default:
			if w.work.ID != 0 {
				workList(func() {
					for _, sum := range workSheetMembers(w) {
						a.workSourceRow(d, sum, m)
					}
				})
			}
			ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
				softPill(m.WorkLinkSource()).OnClick(act(func() {
					w.mode, w.search, w.actionErr = workSheetLink, "", nil
				}))
				if w.work.ID != 0 {
					if w.activitySupported {
						softPill(m.WorkActivity()).OnClick(act(func() { a.showWorkActivity(d) }))
					}
					softPill(m.WorkDissolve()).OnClick(act(func() { w.mode = workSheetDissolve }))
				}
			})
		}
	})
}

func workList(rows func()) {
	ui.ScrollView().Style(style.Shrink(1), style.MaxHeight(352)).Children(func() {
		ui.Column().Style(style.Gap(4), style.Padding(0, 4)).Children(rows)
	})
}

func (a *app) workSourceRow(d *detail, sum backend.Manga, m locales.Messages) {
	w := d.work
	ui.Column().Key(sum.ID).Style(style.Gap(4), style.Padding(4, 0)).Children(func() {
		title := workMemberTitle(sum, m)
		info := workSourceName(sum.SourceName, sum.SourceID)
		if sum.Title != "" {
			info = joinNonEmpty(" · ", info, m.BrowseUnreadCount(sum.Unread))
		}
		if sum.ID == w.work.PrimaryMangaID {
			info = joinNonEmpty(" · ", info, m.WorkPrimary())
		}
		if sum.ID == d.m.id {
			info = joinNonEmpty(" · ", info, m.WorkCurrent())
		}
		workSourceButton(sum.ID, title, info,
			sum.Title == "" || sum.ID == d.m.id, act(func() { a.switchWorkSource(d, sum) }))
		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Margin(0, 8)).Children(func() {
			if sum.Title != "" && sum.ID == d.m.id {
				linkButton(m.WorkReadThisSource(), act(func() { a.readWorkSource(d, sum) }))
			}
			if sum.ID != w.work.PrimaryMangaID {
				linkButton(m.WorkMakePrimary(), act(func() { a.preferWorkSource(d, sum.ID) }))
			}
			name := joinNonEmpty(" · ", title, workSourceName(sum.SourceName, sum.SourceID))
			kitButton(m.WorkUnlinkSource(), kitButtonOpts{Variant: btnLink}).
				Label(m.WorkUnlinkNamed(name)).OnClick(act(func() { a.unlinkWorkSource(d, sum.ID, 0) }))
		})
	})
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

func (a *app) workLinkView(d *detail, m locales.Messages) {
	w := d.work
	searchBox(&w.search, m.WorkSearchSources(), 0)
	choices := ui.NewMemoFunc(live(func() []workLinkChoice { return a.workLinkChoices(d, w.search) }), slices.Equal)
	ui.Show(func() bool { return len(choices.Get()) == 0 }, func() { emptyBlock(m.WorkNoMatches(), "") })
	ui.Show(func() bool { return len(choices.Get()) > 0 }, func() {
		ui.List(choices.Get, func(choice workLinkChoice) int { return choice.id }, func(choice workLinkChoice, _ ui.ListRow) {
			workSourceButton(choice.id, choice.title, choice.source, false, act(func() { a.linkWorkSource(d, choice) }))
		}).Style(style.Height(300), style.Width(style.Fill), style.Shrink(1))
	})
	softPill(m.CommonCancel()).OnClick(act(func() { w.mode = workSheetSources }))
}

func (a *app) workPickView(d *detail, m locales.Messages, mode workSheetMode) {
	w := d.work
	if mode == workSheetChooseRead {
		ui.Text(m.WorkLastReadUnavailable()).Style(style.FontSize(fontBody), style.Margin(0, 8))
		ui.Dynamic(func() {
			epoch.Get()
			if w.actionErr != nil {
				problemLine(w.actionErr(m), nil)
			}
		})
	}
	workList(func() {
		ui.Dynamic(func() {
			epoch.Get()
			for _, sum := range workSheetMembers(w) {
				if mode == workSheetUnlink && sum.ID == w.unlinkID {
					continue
				}
				workSourceButton(sum.ID, workMemberTitle(sum, m), workSourceName(sum.SourceName, sum.SourceID), sum.Title == "" && mode == workSheetChooseRead, act(func() {
					if mode == workSheetUnlink {
						a.unlinkWorkSource(d, w.unlinkID, sum.ID)
					} else {
						a.readWorkSource(d, sum)
					}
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
	conn, store, ctx, current := a.conn, a.offStore(), w.ctx, d.m.id
	hasLocal := func(id int) bool { return store != nil && store.Has(id) }
	bookmarkRevision, downloadRevision, progressRevision := a.bookmarkSnapshot(), a.downloadSnapshot(), a.progressSnapshot()
	a.later(func() func() {
		target, err := resolveWorkRead(ctx, conn, current, mangaID, chapterID, hasLocal)
		return func() {
			w.reading = false
			if a.shownDetail() != d || a.screen != screenMain || a.readerRequest != request || w.open != open || w.mode != mode {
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
			default:
				next := d
				if target.manga.ID != current {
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
		}
	})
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
	if !toRead.downloaded && !hasLocal(toRead.id) {
		if toRead.missing {
			return workReadTarget{unavailable: true}, nil
		}
		if sourceID != "" {
			sources, err := conn.Sources(ctx)
			if err != nil {
				return target, err
			}
			if !slices.ContainsFunc(sources, func(src backend.Source) bool { return src.ID == sourceID }) {
				return workReadTarget{unavailable: true}, nil
			}
		}
	}
	return workReadTarget{manga: sum, detail: data, chapterID: toRead.id}, nil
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

package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 各整数条件 0 均表示「全部」；三种阅读进度互斥。
type shelfFilter struct {
	read    int
	dl      int
	status  int
	shelved int
	nsfw    int    // 判定依赖服务端标记，不在 pass 内，由调用方用 passNSFW 另判
	sources string // 排好序逗号分隔，使 shelf 可直接按值比较；空表示全部
	tags    string // 排好序按行存储「1 名字」（包含）或「2 名字」（排除），使 shelf 可直接按值比较；空表示不限
}

func readFilters(m locales.Messages) []string {
	return []string{m.LibraryFilterAll(), m.LibraryFilterNotStarted(), m.LibraryFilterHasUnread(), m.LibraryFilterCaughtUp()}
}

func downloadFilters(m locales.Messages) []string {
	return []string{m.LibraryFilterAll(), m.LibraryFilterDownloaded(), m.LibraryFilterNotDownloaded()}
}

func statusFilters(m locales.Messages) []string {
	return []string{m.LibraryFilterAll(), m.LibraryFilterOngoing(), m.LibraryFilterCompleted()}
}

// 搁置作品默认正常列出（对齐网页版），仅通过此处筛选隔离。
func shelvedFilters(m locales.Messages) []string {
	return []string{m.LibraryFilterAll(), m.LibraryFilterShelved(), m.LibraryFilterNotShelved()}
}

func nsfwFilters(m locales.Messages) []string {
	return []string{m.LibraryFilterAll(), m.LibraryFilterNSFW(), m.LibraryFilterNotNSFW()}
}

func (f shelfFilter) active() int {
	n := 0
	for _, v := range []int{f.read, f.dl, f.status, f.shelved, f.nsfw} {
		if v != 0 {
			n++
		}
	}
	if f.sources != "" {
		n++
	}
	if f.tags != "" {
		n++
	}
	return n
}

func (f shelfFilter) pass(m *manga) bool {
	switch f.read {
	case 1:
		if m.read > 0 {
			return false
		}
	case 2:
		if m.read == 0 || m.unread == 0 {
			return false
		}
	case 3:
		if m.read == 0 || m.unread > 0 {
			return false
		}
	}
	if f.dl == 1 && m.downloaded == 0 || f.dl == 2 && m.downloaded > 0 {
		return false
	}
	done := m.status == backend.StatusCompleted || m.status == backend.StatusPublishingFinished
	if f.status == 1 && (done || m.status != backend.StatusOngoing) || f.status == 2 && !done {
		return false
	}
	if f.shelved == 1 && !m.shelved || f.shelved == 2 && m.shelved {
		return false
	}
	if f.tags != "" && !marks.MatchTags(m.filterTags, f.tagPicks()) {
		return false
	}
	return f.sources == "" || slices.Contains(strings.Split(f.sources, ","), m.source)
}

func (f shelfFilter) passNSFW(nsfw bool) bool { return f.nsfw == 0 || (f.nsfw == 1) == nsfw }

func (f *shelfFilter) toggleSource(id string) {
	var ids []string
	if f.sources != "" {
		ids = strings.Split(f.sources, ",")
	}
	if i := slices.Index(ids, id); i >= 0 {
		ids = slices.Delete(ids, i, i+1)
	} else {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	f.sources = strings.Join(ids, ",")
}

func (f shelfFilter) tagPicks() map[string]int {
	out := map[string]int{}
	for _, line := range strings.Split(f.tags, "\n") {
		if pick, name, ok := strings.Cut(line, " "); ok {
			out[name], _ = strconv.Atoi(pick)
		}
	}
	return out
}

func (f *shelfFilter) cycleTag(name string) {
	picks := f.tagPicks()
	picks[name] = (picks[name] + 1) % 3
	var lines []string
	for k, v := range picks {
		if v != 0 {
			lines = append(lines, strconv.Itoa(v)+" "+k)
		}
	}
	slices.Sort(lines)
	f.tags = strings.Join(lines, "\n")
}

func (f *shelfFilter) clearTag(name string) {
	picks := f.tagPicks()
	delete(picks, name)
	var lines []string
	for k, v := range picks {
		if v != 0 {
			lines = append(lines, strconv.Itoa(v)+" "+k)
		}
	}
	slices.Sort(lines)
	f.tags = strings.Join(lines, "\n")
}

func (f shelfFilter) hasSource(id string) bool {
	return f.sources != "" && slices.Contains(strings.Split(f.sources, ","), id)
}

func (a *app) shelfTags() []marks.TagCount {
	var out []marks.TagCount
	at := map[string]int{}
	for _, m := range a.mangas {
		for _, name := range m.filterTags {
			k := strings.ToLower(name)
			if i, ok := at[k]; ok {
				out[i].Count++
				continue
			}
			at[k] = len(out)
			out = append(out, marks.TagCount{Name: name, Count: 1})
		}
	}
	slices.SortFunc(out, func(x, y marks.TagCount) int {
		if x.Count != y.Count {
			return y.Count - x.Count
		}
		return naturalCompare(x.Name, y.Name)
	})
	return out
}

func (a *app) sourceLabel(id string) string {
	for _, m := range a.mangas {
		if m.source == id && m.sourceName != "" {
			return m.sourceName
		}
	}
	for _, m := range a.strays {
		if m.source == id && m.sourceName != "" {
			return m.sourceName
		}
	}
	if a.browse != nil {
		for _, s := range a.browse.sources {
			if s.id == id && s.name != "" {
				return s.name
			}
		}
	}
	return id
}

func (a *app) shelfSources() [][2]string {
	seen := map[string]bool{}
	var out [][2]string
	for _, m := range a.mangas {
		if m.source != "" && !seen[m.source] {
			seen[m.source] = true
			out = append(out, [2]string{m.source, m.sourceName})
		}
	}
	slices.SortFunc(out, func(x, y [2]string) int { return naturalCompare(x[1], y[1]) })
	return out
}

// 面板内修改的是草稿 filterDraft，仅点击应用时生效，关闭则丢弃。
func (a *app) filterButton() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	activeN := live(func() int { return a.shelf.filter.active() })
	label := live(func() string {
		if n := a.shelf.filter.active(); n > 0 {
			return m.LibraryFilterActiveCount(n)
		}
		return m.LibraryFilter()
	})
	var hov bool
	b := iconPill(m.LibraryFilter(), iconFilter).Label(label).Tooltip(label).Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true))
	glassToggle(b, t, func() bool { return activeN() > 0 })
	b.OnHover(func(in bool) { hov = in })
	b.Children(func() {
		ui.Show(func() bool { return activeN() > 0 }, func() {
			countDot(strconv.Itoa(activeN()))
		})
	})
	press := act(func() {
		a.filterFromIsland = false
		a.filterOpen = !a.filterOpen
		a.filterDraft = a.shelf.filter
		a.menu = nil
	})
	b.OnClick(press)
	src := popSource{
		reopen:  press,
		glass:   true,
		hovered: &hov,
		glyph: func() {
			ui.Icon(iconFilter).Style(style.Width(15), style.Height(15))
			if n := a.shelf.filter.active(); n > 0 {
				countDot(strconv.Itoa(n))
			}
		},
	}
	if a.shelf.filter.active() > 0 {
		src.tint = glassOnTint(t)
	}
	ui.Show(live(func() bool { return !a.filterFromIsland }), func() {
		popMorph(b, &a.filterOpen, &a.filterMotion, src, sheetR,
			func() ui.Placement { return morphPlacement(b, style.AnchorTopEnd) },
			func(p ui.Element) { p.Label(m.LibraryFilterLibrary()).Style(style.Width(360), style.MaxHeight(560)) },
			func() { a.filterPanel() },
		)
	})
}

func (a *app) islandFilterButton() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	activeN := live(func() int { return a.shelf.filter.active() })
	label := live(func() string {
		if n := a.shelf.filter.active(); n > 0 {
			return m.LibraryFilterActiveCount(n)
		}
		return m.LibraryFilter()
	})
	hov := ui.NewSignal(false)
	var hovBool bool
	on := live(func() bool { return a.shelf.filter.active() > 0 || (a.filterFromIsland && a.filterOpen) })
	b := ui.ButtonBase().Key("island-filter").Label(label).Tooltip(label).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(func() style.Color {
			if on() {
				return navSelected(t)
			}
			if hov.Get() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	b.Children(func() {
		animIcon(iconFilter, 15, iconAnimOpts{Hovered: hov.Get})
		ui.Show(func() bool { return activeN() > 0 }, func() {
			countDot(strconv.Itoa(activeN()))
		})
	})
	press := act(func() {
		a.filterFromIsland = true
		a.filterOpen = !a.filterOpen
		a.filterDraft = a.shelf.filter
		a.menu = nil
	})
	b.OnClick(press)
	src := popSource{
		reopen:  press,
		hovered: &hovBool,
		glyph: func() {
			ui.Icon(iconFilter).Style(style.Width(15), style.Height(15))
			if n := a.shelf.filter.active(); n > 0 {
				countDot(strconv.Itoa(n))
			}
		},
	}
	ui.Show(live(func() bool { return a.filterFromIsland }), func() {
		popMorph(b, &a.filterOpen, &a.filterMotion, src, sheetR,
			func() ui.Placement { return morphPlacement(b, style.AnchorTopStart) },
			func(p ui.Element) { p.Label(m.LibraryFilterLibrary()).Style(style.Width(360), style.MaxHeight(560)) },
			func() { a.filterPanel() },
		)
	})
}

func (a *app) filterPanel() {
	c := ui.Current()
	m := locales.In(c.Locale())
	d := &a.filterDraft
	ui.ScrollView().Style(style.Shrink(1)).Children(func() {
		ui.Column().Style(style.Padding(20, 20, 6, 20), style.Gap(22)).Children(func() {
			group := func(title string, body func()) {
				ui.Column().Style(style.Gap(8)).Children(func() {
					ui.Text(title).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.Text), style.Opacity(0.88))
					body()
				})
			}
			group(m.LibraryFilterReadingProgress(), func() {
				capsuleTabsWith(&d.read, capsuleTabsOpts{Size: sizeSM}, readFilters(m)...).Label(m.LibraryFilterReadingProgress()).Style(style.AlignSelf(style.Start))
			})
			group(m.LibraryFilterDownloadStatus(), func() {
				capsuleTabsWith(&d.dl, capsuleTabsOpts{Size: sizeSM}, downloadFilters(m)...).Label(m.LibraryFilterDownloadStatus()).Style(style.AlignSelf(style.Start))
			})
			group(m.LibraryFilterStatus(), func() {
				capsuleTabsWith(&d.status, capsuleTabsOpts{Size: sizeSM}, statusFilters(m)...).Label(m.LibraryFilterStatus()).Style(style.AlignSelf(style.Start))
			})
			ui.Show(live(func() bool {
				return d.shelved != 0 || slices.ContainsFunc(a.mangas, func(mg *manga) bool { return mg.shelved })
			}), func() {
				group(m.LibraryFilterShelved(), func() {
					capsuleTabsWith(&d.shelved, capsuleTabsOpts{Size: sizeSM}, shelvedFilters(m)...).Label(m.LibraryFilterShelved()).Style(style.AlignSelf(style.Start))
				})
			})
			ui.Show(live(func() bool {
				return a.marksReady(marks.NSFW) && (d.nsfw != 0 || slices.ContainsFunc(a.mangas, a.libNSFW))
			}), func() {
				group(m.LibraryFilterNSFW(), func() {
					capsuleTabsWith(&d.nsfw, capsuleTabsOpts{Size: sizeSM}, nsfwFilters(m)...).Label(m.LibraryFilterNSFW()).Style(style.AlignSelf(style.Start))
				})
			})
			ui.Dynamic(func() {
				epoch.Get()
				tags := a.shelfTags()
				picks := d.tagPicks()
				if len(picks) > 0 {
					seen := make(map[string]bool, len(tags))
					for _, tg := range tags {
						seen[tg.Name] = true
					}
					var extra []marks.TagCount
					for name := range picks {
						if !seen[name] {
							extra = append(extra, marks.TagCount{Name: name})
						}
					}
					slices.SortFunc(extra, func(x, y marks.TagCount) int { return naturalCompare(x.Name, y.Name) })
					tags = append(tags, extra...)
				}
				if len(tags) > 0 {
					group(m.LibraryTags(), func() {
						ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
							for _, tg := range tags {
								tg := tg
								triChip(tg.Name, a.shelfTagLabel(m, tg.Name), picks[tg.Name]).OnClick(act(func() {
									if tg.Count == 0 {
										d.clearTag(tg.Name)
									} else {
										d.cycleTag(tg.Name)
									}
								}))
							}
						})
					})
				}
				srcs := a.shelfSources()
				if d.sources != "" {
					seen := make(map[string]bool, len(srcs))
					for _, s := range srcs {
						seen[s[0]] = true
					}
					var extra [][2]string
					for _, id := range strings.Split(d.sources, ",") {
						if id != "" && !seen[id] {
							extra = append(extra, [2]string{id, a.sourceLabel(id)})
						}
					}
					slices.SortFunc(extra, func(x, y [2]string) int { return naturalCompare(x[1], y[1]) })
					srcs = append(srcs, extra...)
				}
				if len(srcs) > 1 || d.sources != "" {
					group(m.LibrarySource(), func() {
						ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
							for _, sr := range srcs {
								sr := sr
								chip(sr[1], d.hasSource(sr[0])).OnClick(act(func() {
									d.toggleSource(sr[0])
								}))
							}
						})
					})
				}
			})
		})
	})

	countMatch := live(func() int {
		draft := a.shelf
		draft.filter = *d
		match, nsfw, n := draft.matcher(a.defaultCategory()), a.libNSFW, 0
		if a.shelf.category == laterCategory {
			nsfw = a.isNSFW
		}
		for _, mg := range a.shelfPool() {
			if match(mg) && d.passNSFW(nsfw(mg)) {
				n++
			}
		}
		return n
	})
	emptyDraft := live(func() bool { return *d == (shelfFilter{}) })
	ui.Row().Style(style.Padding(12, 14, 14, 14), style.Gap(8), style.Align(style.Center)).Children(func() {
		reset := softButton(m.LibraryReset()).Disabled(emptyDraft).Style(style.Opacity(func() float32 {
			if emptyDraft() {
				return 0.4
			}
			return 1
		}))
		reset.OnClick(act(func() { *d = shelfFilter{} }))
		ui.Spacer()
		applyLabel := func() string { return m.LibraryFilterApply(countMatch()) }
		apply := ui.ButtonBase().Key("apply").Label(applyLabel).Style(style.Height(32), style.Padding(0, 18), style.Radius(16), style.Align(style.Center), style.Justify(style.Center))
		apply.Children(func() {
			ui.Text(applyLabel).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
		})
		solidFace(apply, ui.Untrack(c.Theme).Accent, 16)
		apply.OnClick(act(func() {
			a.shelf.filter = *d
			a.filterOpen = false
			if a.filterFromIsland {
				a.filterFromIsland = false
				a.filterMotion = popMotion{}
			}
			a.shelfScrollTop()
		}))
	})
}

func chip(label string, on bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	bg := style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	if on {
		bg = style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22))
	}
	b := ui.ButtonBase().Key(label).Label(label).Checked(on).Style(
		style.Height(30), style.Padding(0, 12), style.Gap(5), style.Radius(15),
		style.Align(style.Center), style.Background(bg),
	)
	b.Children(func() {
		if on {
			ui.Icon(iconCheck).Style(style.Width(11), style.Height(11))
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			return
		}
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	})
	return b
}

func triChip(key, label string, pick int) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	state := []string{"", m.LibraryTagIncludeSuffix(), m.LibraryTagExcludeSuffix()}[pick]
	bg := style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	if pick != 0 {
		bg = style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22))
	}
	b := ui.ButtonBase().Key("tri"+key).Label(label+state).Style(
		style.Height(30), style.Padding(0, 12), style.Gap(5), style.Radius(15),
		style.Align(style.Center), style.Background(bg),
	)
	b.Children(func() {
		switch pick {
		case 1:
			ui.Icon(iconCheck).Style(style.Width(11), style.Height(11))
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
		case 2:
			ui.Icon(iconEyeOff).Style(style.Width(12), style.Height(12))
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		default:
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
	})
	return b
}

func (a *app) togglePicking() {
	a.picking = !a.picking
	a.picked = map[int]bool{}
	a.removeConfirm = nil
}

func (a *app) tileMenu(m *manga) []menuItem {
	c := ui.Current()
	messages := locales.In(c.Locale())
	pick := menuItem{label: messages.LibrarySelect(), do: func() {
		a.picking, a.picked = true, map[int]bool{m.id: true}
	}}
	if !a.inLibrary(m) {
		items := []menuItem{
			{label: messages.LibraryOpenDetails(), do: func() { a.openDetail(m) }},
			{label: messages.LibraryAddToLibrary(), do: func() { a.startLibraryAdd(m) }},
			{separator: true},
		}
		return append(append(items, a.laterMenuItem(m.id)...), pick)
	}
	second := messages.LibraryContinueReading()
	switch {
	case m.read == 0:
		second = messages.LibraryStartFirstChapter()
	case m.unread == 0:
		second = messages.LibraryReadAgain()
	}
	mark := menuItem{label: messages.LibraryMarkAllRead(), do: func() { a.markLibrary([]int{m.id}, true) }}
	if m.unread == 0 {
		mark = menuItem{label: messages.LibraryMarkAllUnread(), do: func() { a.markLibrary([]int{m.id}, false) }}
	}
	remove := messages.LibraryRemoveFromLibrary()
	if a.removalConfirmed([]int{m.id}) {
		remove = messages.LibraryConfirmRemoveFromLibrary()
	}
	return append([]menuItem{
		{label: messages.LibraryOpenDetails(), do: func() { a.openDetail(m) }},
		{label: second, do: func() {
			if d := a.openDetail(m); d != nil {
				d.resume = true
			}
		}},
		{separator: true},
		mark,
		{label: messages.LibraryEditCategories(), do: func() { a.openCategorySheet([]int{m.id}) }},
		{label: messages.LibraryDownloadUnread(), do: func() { a.runDownload(downloadCommand{kind: downloadUnread, ids: []int{m.id}}) }},
	}, append(append(append(append(a.favoriteMenuItem(m.id), withoutIcons(a.shelveMenuItem(m.id))...), a.laterMenuItem(m.id)...),
		withoutIcons(a.nsfwMenuItem(m))...), pick,
		menuItem{separator: true},
		menuItem{label: remove, danger: true, do: func() { a.askRemoveLibrary([]int{m.id}) }},
	)...)
}

// widest 为完整展开所有按钮文字所需的宽度，低于该值时切换为仅图标紧凑模式。
type shelfPickAction struct {
	key, label string
	icon       *ui.SVG
	danger     bool
	disabled   bool
	run        func()
}

func pickBar(w, widest float32, count int, allPicked bool, all, exit func(), actions []shelfPickAction) {
	c := ui.Current()
	m := locales.In(c.Locale())
	status := m.LibrarySelectionHintCovers()
	if count > 0 {
		unit := m.LibraryUnitTitles()
		if count == 1 {
			unit = m.LibraryUnitTitle()
		}
		status = m.LibrarySelectedCount(count, unit)
	}
	selectLabel := m.LibrarySelectAll()
	if allPicked {
		selectLabel = m.LibraryDeselectAll()
	}
	labels := make([]string, 0, len(actions))
	for _, action := range actions {
		labels = append(labels, action.label)
	}
	text := selectionBarText{status, selectLabel, m.LibrarySelectionActions(), m.LibraryExitSelection(), m.LibraryExitSelectionShortcut()}
	selectionBar(w, widest, text, all, exit, labels, func(compact bool) {
		for _, action := range actions {
			action := action
			barAction(action.key, action.label, action.icon, action.danger, count == 0 || action.disabled, compact).OnClick(act(func() {
				action.run()
			}))
		}
	})
}

type selectionBarText struct {
	status, toggle, label, exit, exitTip string
}

// selectionBar 是书库与详情多选时底部的玻璃操作条：状态、全选、动作按钮、退出；放不下时动作只留图标。
func selectionBar(w, widest float32, text selectionBarText, all, exit func(), labels []string, actions func(compact bool)) {
	barW := min(widest, max(w-sideRoom-2*edge, 240))
	compact := pickBarNeedsCompact(barW, widest, text.status, text.toggle, labels)
	left := sideRoom + max(0, (w-sideRoom-barW)/2)
	bar := ui.Row().Key("pickbar").Label(text.label).Style(
		style.Position(style.Absolute), style.Left(left), style.Bottom(20), style.Width(barW),
		style.Height(barH), style.Padding(barPad-1), style.Gap(6), style.Align(style.Center), style.Radius(barH/2),
	)
	navGlass(bar).Children(func() {
		ui.Text(text.status).Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true), style.Margin(0, 6, 0, 12))
		softButton(text.toggle).OnClick(act(all))
		ui.Spacer()
		actions(compact)
		exitHov := ui.NewSignal(false)
		exitB := ui.ButtonBase().Key("exit").Label(text.exit).Tooltip(text.exitTip).Style(
			style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
			style.Align(style.Center), style.Justify(style.Center), style.Margin(0, 0, 0, 4),
			style.Hover(style.Background(rowHover)),
		)
		exitB.OnHover(exitHov.Set)
		exitB.Children(func() {
			animIcon(iconClose, 13, iconAnimOpts{Hovered: exitHov.Get})
		})
		exitB.OnClick(act(exit))
	})
}

func barAction(key, label string, icon *ui.SVG, danger, none, compact bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	fg := t.Text
	if danger {
		fg = dangerText(t)
	}
	padX := float32(14)
	if compact {
		padX = 13
	}
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Disabled(none).Style(
		style.Height(barBtn), style.Padding(0, padX), style.Gap(6), style.Radius(barBtn/2),
		style.Align(style.Center), style.TextColor(fg),
	)
	if compact {
		b.Tooltip(label)
	}
	if none {
		b.Style(style.Opacity(0.4))
	} else {
		b.Style(style.Hover(style.Background(rowHover)))
	}
	b.OnHover(hov.Set)
	b.Children(func() {
		animIcon(icon, 15, iconAnimOpts{Hovered: hov.Get, Color: fg, Disabled: none})
		if !compact {
			ui.Text(label).Style(style.FontSize(fontBody), style.TextColor(fg), style.SingleLine(true))
		}
	})
	return b
}

func (a *app) shelfPickBar(w float32) {
	c := ui.Current()
	messages := locales.In(c.Locale())
	n, allPicked := 0, len(a.visible) > 0
	var ids []int
	for _, m := range a.visible {
		if a.picked[m.id] {
			n++
			ids = append(ids, m.id)
		} else {
			allPicked = false
		}
	}
	actions := a.shelfPickActions(messages, ids)
	a.raiseFloor(20 + barH)
	pickBar(w, 1240, n, allPicked, func() {
		a.picked = map[int]bool{}
		if !allPicked {
			for _, m := range a.visible {
				a.picked[m.id] = true
			}
		}
	}, a.togglePicking, actions)
}

func (a *app) shelfPickActions(m locales.Messages, ids []int) []shelfPickAction {
	// 稍后再看里也有未入库的作品，只能移出稍后再看。
	if a.shelf.category == laterCategory {
		return []shelfPickAction{{
			key: "remove-later", label: m.LibraryRemoveFromLater(), icon: iconTrash,
			run: func() {
				a.deleteMarks(marks.Later, ids, func(err error) {
					if err != nil {
						a.fail(a.messages().LibraryMoveOutLaterFailed(errorDetail(a.messages(), err)))
					}
				})
				a.togglePicking()
			},
		}}
	}
	var actions []shelfPickAction
	if a.marksReady(marks.Favorite) {
		allFav := a.allFavorite(ids)
		label, icon := m.LibraryFavorite(), iconStar
		if allFav {
			label, icon = m.LibraryUnfavorite(), iconStarFill
		}
		actions = append(actions, shelfPickAction{key: "favorite", label: label, icon: icon, run: func() { a.setFavorites(ids, !allFav) }})
	}
	allShelf := a.allShelved(ids)
	label, icon := m.LibraryShelve(), iconArchive
	if allShelf {
		label, icon = m.LibraryUnshelve(), iconArchiveRestore
	}
	actions = append(actions, shelfPickAction{key: "shelve", label: label, icon: icon, disabled: a.libraryWriting, run: func() { a.setShelved(ids, !allShelf) }})
	if a.marksReady(marks.NSFW) {
		var picked []*manga
		for _, id := range ids {
			if item := a.mangaByID(id); item != nil {
				picked = append(picked, item)
			}
		}
		allNSFW := a.allNSFW(picked)
		label, icon := m.LibraryMarkNSFW(), iconEyeOff
		if allNSFW {
			label, icon = m.LibraryUnmarkNSFW(), iconEye
		}
		actions = append(actions, shelfPickAction{key: "nsfw", label: label, icon: icon, run: func() { a.setNSFW(picked, !allNSFW) }})
	}
	removeLabel := m.LibraryRemoveFromLibrary()
	if a.removalConfirmed(ids) {
		removeLabel = m.LibraryConfirmRemoveFromLibrary()
	}
	writePending := a.libraryWriting
	return append(actions,
		shelfPickAction{key: "mark-read", label: m.LibraryBulkMarkRead(), icon: iconCheckAll, disabled: writePending, run: func() { a.markLibrary(ids, true) }},
		shelfPickAction{key: "mark-unread", label: m.LibraryBulkMarkUnread(), icon: iconCircle, disabled: writePending, run: func() { a.markLibrary(ids, false) }},
		shelfPickAction{key: "categories", label: m.LibraryBulkEditCategories(), icon: iconFolders, disabled: writePending, run: func() { a.openCategorySheet(ids) }},
		shelfPickAction{key: "download", label: m.LibraryBulkDownloadUnread(), icon: iconDownloaded, disabled: writePending || a.downloadBusy(),
			run: func() { a.runDownload(downloadCommand{kind: downloadUnread, ids: ids}) }},
		shelfPickAction{key: "remove", label: removeLabel, icon: iconTrash, disabled: writePending, danger: true, run: func() { a.askRemoveLibrary(ids) }},
	)
}

package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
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

var (
	iconFolders = lucide(`<path d="M20 10a1 1 0 0 0 1-1V6a1 1 0 0 0-1-1h-2.5a1 1 0 0 1-.8-.4l-.9-1.2A1 1 0 0 0 15 3h-2a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1Z"/><path d="M20 21a1 1 0 0 0 1-1v-3a1 1 0 0 0-1-1h-2.9a1 1 0 0 1-.88-.55l-.42-.85a1 1 0 0 0-.92-.6H13a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1Z"/><path d="M3 5a2 2 0 0 0 2 2h3"/><path d="M3 3v13a2 2 0 0 0 2 2h3"/>`)
	iconTrash   = lucide(`<path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="M19 6l-1 14H6L5 6"/>`)
)

// 面板内修改的是草稿 filterDraft，仅点击应用时生效，关闭则丢弃。
func (a *app) filterButton(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	n := a.shelf.filter.active()
	label := m.LibraryFilter()
	if n > 0 {
		label = m.LibraryFilterActiveCount(n)
	}
	b := glassButton(iconPill(c, label, iconFilter).Size(ctrlH, ctrlH).Shrink(0), t, n > 0)
	if n > 0 {
		b.Children(func() { countDot(c, strconv.Itoa(n)) })
	}
	if b.Clicked() {
		a.filterFromIsland = false
		a.filterOpen = !a.filterOpen
		a.filterDraft = a.shelf.filter
		a.menu = nil
	}
	if a.filterFromIsland {
		return
	}
	src := popSource{
		glass: true,
		glyph: func() {
			ui.Icon(c, iconFilter).Size(15, 15)
			if n > 0 {
				countDot(c, strconv.Itoa(n))
			}
		},
	}
	if n > 0 {
		src.tint = glassOnTint(t)
	}
	popMorph(c, b, &a.filterOpen, &a.filterMotion, src, sheetR, func(p ui.Element) {
		p.AttachTo(b, ui.AnchorTopEnd, ui.AnchorTopEnd).Width(360).MaxHeight(560).Label(m.LibraryFilterLibrary())
	}, func() { a.filterPanel(c) })
}

func (a *app) islandFilterButton(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	n := a.shelf.filter.active()
	label := m.LibraryFilter()
	if n > 0 {
		label = m.LibraryFilterActiveCount(n)
	}
	b := ui.ButtonBase(c.Key("island-filter")).Label(label).Size(barBtn, barBtn).Radius(barBtn / 2).Center()
	if !a.filterFromIsland || a.filterMotion.closed() {
		b.Tooltip(label)
	}
	on := n > 0 || (a.filterFromIsland && a.filterOpen)
	switch {
	case on:
		b.Background(navSelected(t))
	case b.Hovered():
		b.Background(rowHover)
	}
	b.Children(func() {
		ui.Icon(c, iconFilter).Size(15, 15)
		if n > 0 {
			countDot(c, strconv.Itoa(n))
		}
	})
	if b.Clicked() {
		a.filterFromIsland = true
		a.filterOpen = !a.filterOpen
		a.filterDraft = a.shelf.filter
		a.menu = nil
	}
	if !a.filterFromIsland {
		return
	}
	tint := ui.Transparent
	switch {
	case on:
		tint = navSelected(t)
	case b.Hovered():
		tint = rowHover
	}
	src := popSource{
		tint: tint,
		glyph: func() {
			ui.Icon(c, iconFilter).Size(15, 15)
			if n > 0 {
				countDot(c, strconv.Itoa(n))
			}
		},
	}
	popMorph(c, b, &a.filterOpen, &a.filterMotion, src, sheetR, func(p ui.Element) {
		p.AttachTo(b, ui.AnchorTopStart, ui.AnchorTopStart).Width(360).MaxHeight(560).Label(m.LibraryFilterLibrary())
	}, func() { a.filterPanel(c) })
}

func (a *app) filterPanel(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	d := &a.filterDraft
	ui.Scroll(c).Shrink(1).Children(func() {
		ui.Column(c).Padding(20, 20, 6).Gap(22).Children(func() {
			group := func(title string, body func()) {
				ui.Column(c).Gap(8).Children(func() {
					ui.Text(c, title).FontSize(fontSmall).FontWeight(600).TextColor(t.Text).Opacity(0.88)
					body()
				})
			}
			group(m.LibraryFilterReadingProgress(), func() {
				capsuleTabsWith(c.Key("read"), &d.read, capsuleTabsOpts{Size: sizeSM}, readFilters(m)...).Label(m.LibraryFilterReadingProgress()).AlignSelf(ui.Start)
			})
			group(m.LibraryFilterDownloadStatus(), func() {
				capsuleTabsWith(c.Key("dl"), &d.dl, capsuleTabsOpts{Size: sizeSM}, downloadFilters(m)...).Label(m.LibraryFilterDownloadStatus()).AlignSelf(ui.Start)
			})
			group(m.LibraryFilterStatus(), func() {
				capsuleTabsWith(c.Key("status"), &d.status, capsuleTabsOpts{Size: sizeSM}, statusFilters(m)...).Label(m.LibraryFilterStatus()).AlignSelf(ui.Start)
			})
			if d.shelved != 0 || slices.ContainsFunc(a.mangas, func(m *manga) bool { return m.shelved }) {
				group(m.LibraryFilterShelved(), func() {
					capsuleTabsWith(c.Key("shelved"), &d.shelved, capsuleTabsOpts{Size: sizeSM}, shelvedFilters(m)...).Label(m.LibraryFilterShelved()).AlignSelf(ui.Start)
				})
			}
			if a.marksReady(marks.NSFW) && (d.nsfw != 0 || slices.ContainsFunc(a.mangas, a.libNSFW)) {
				group(m.LibraryFilterNSFW(), func() {
					capsuleTabsWith(c.Key("nsfw"), &d.nsfw, capsuleTabsOpts{Size: sizeSM}, nsfwFilters(m)...).Label(m.LibraryFilterNSFW()).AlignSelf(ui.Start)
				})
			}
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
					ui.Row(c).Gap(8).Wrap().Children(func() {
						for _, tg := range tags {
							if triChip(c, tg.Name, a.shelfTagLabel(m, tg.Name), picks[tg.Name]).Clicked() {
								if tg.Count == 0 {
									d.clearTag(tg.Name)
								} else {
									d.cycleTag(tg.Name)
								}
							}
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
					ui.Row(c).Gap(8).Wrap().Children(func() {
						for _, s := range srcs {
							if chip(c, s[1], d.hasSource(s[0])).Clicked() {
								d.toggleSource(s[0])
							}
						}
					})
				})
			}
		})
	})
	// 与 refreshShelf 同一取数与筛选，只计数不排序以保持帧率
	draft := a.shelf
	draft.filter = *d
	match, nsfw, n := draft.matcher(a.defaultCategory()), a.libNSFW, 0
	if a.shelf.category == laterCategory {
		nsfw = a.isNSFW // 稍后再看含书库外作品，不能只按书库对象判断
	}
	for _, m := range a.shelfPool() {
		if match(m) && d.passNSFW(nsfw(m)) {
			n++
		}
	}
	ui.Row(c).Padding(12, 14, 14).Gap(8).AlignItems(ui.Center).Children(func() {
		reset := softButton(c, m.LibraryReset()).Disabled(*d == shelfFilter{})
		if *d == (shelfFilter{}) {
			reset.Opacity(0.4)
		}
		if reset.Clicked() {
			*d = shelfFilter{}
		}
		ui.Spacer(c)
		label := m.LibraryFilterApply(n)
		apply := ui.ButtonBase(c.Key("apply")).Label(label).Height(32).Padding(0, 18).Radius(16).
			Children(func() { ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.AccentText) })
		solidFace(c, apply, t.Accent, 16)
		if apply.Clicked() {
			a.shelf.filter = *d
			a.filterOpen = false
			if a.filterFromIsland {
				a.filterFromIsland = false
				a.filterMotion = popMotion{}
			}
			a.shelfScrollTop()
		}
	})
}

func chip(c *ui.Context, label string, on bool) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(label)).Label(label).Checked(on).Height(30).Padding(0, 12).Gap(5).Radius(15).AlignItems(ui.Center)
	bg := ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	if on {
		bg = ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22))
	}
	b.Background(bg).Children(func() {
		if on {
			ui.Icon(c, iconCheck).Size(11, 11)
			ui.Text(c, label).FontSize(fontBody).FontWeight(600).SingleLine()
			return
		}
		ui.Text(c, label).FontSize(fontBody).FontWeight(500).TextColor(t.TextMuted).SingleLine()
	})
	return b
}

func triChip(c *ui.Context, key, label string, pick int) ui.Element {
	t := c.Theme()
	m := locales.In(c.Locale())
	state := []string{"", m.LibraryTagIncludeSuffix(), m.LibraryTagExcludeSuffix()}[pick]
	b := ui.ButtonBase(c.Key("tri"+key)).Label(label+state).Height(30).Padding(0, 12).Gap(5).Radius(15).AlignItems(ui.Center)
	bg := ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	if pick != 0 {
		bg = ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.4, 0.22))
	}
	b.Background(bg).Children(func() {
		switch pick {
		case 1:
			ui.Icon(c, iconCheck).Size(11, 11)
			ui.Text(c, label).FontSize(fontBody).FontWeight(600).SingleLine()
		case 2:
			ui.Icon(c, iconEyeOff).Size(12, 12)
			ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.TextMuted).SingleLine()
		default:
			ui.Text(c, label).FontSize(fontBody).FontWeight(500).TextColor(t.TextMuted).SingleLine()
		}
	})
	return b
}

func (a *app) togglePicking() {
	a.picking = !a.picking
	a.picked = map[int]bool{}
	a.removeConfirm = nil
}

func (a *app) tileMenu(c *ui.Context, m *manga) []menuItem {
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

func pickBar(c *ui.Context, w, widest float32, count int, allPicked bool, all, exit func(), actions []shelfPickAction) {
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
	selectionBar(c, w, widest, text, all, exit, labels, func(compact bool) {
		for _, action := range actions {
			if barAction(c, action.key, action.label, action.icon, action.danger, count == 0 || action.disabled, compact).Clicked() {
				action.run()
			}
		}
	})
}

type selectionBarText struct {
	status, toggle, label, exit, exitTip string
}

// selectionBar 是书库与详情多选时底部的玻璃操作条：状态、全选、动作按钮、退出；放不下时动作只留图标。
func selectionBar(c *ui.Context, w, widest float32, text selectionBarText, all, exit func(), labels []string, actions func(compact bool)) {
	barW := min(widest, w-sideRoom-2*edge)
	compact := pickBarNeedsCompact(c, barW, widest, text.status, text.toggle, labels)
	left := sideRoom + max(0, (w-sideRoom-barW)/2)
	bar := ui.Row(c.Key("pickbar")).Absolute().Left(left).Bottom(20).Width(barW).Height(barH).Padding(barPad - 1).Gap(6).
		AlignItems(ui.Center).Radius(barH / 2).Label(text.label)
	navGlass(bar).Children(func() {
		ui.Text(c, text.status).FontSize(fontBody).FontWeight(600).FontFeatures("tnum").SingleLine().Shrink(0).Margin(0, 6, 0, 12)
		if softButton(c.Key("pick-all"), text.toggle).Clicked() {
			all()
		}
		ui.Spacer(c)
		actions(compact)
		exitB := ui.ButtonBase(c.Key("exit")).Label(text.exit).Tooltip(text.exitTip).Size(barBtn, barBtn).Radius(barBtn/2).Center().
			Margin(0, 0, 0, 4).Children(func() { ui.Icon(c, iconClose).Size(13, 13) })
		if exitB.Hovered() {
			exitB.Background(rowHover)
		}
		exitB.OnClick(exit)
	})
}

func barAction(c *ui.Context, key, label string, icon *ui.SVG, danger, none, compact bool) ui.Element {
	t := c.Theme()
	fg := t.Text
	if danger {
		fg = dangerText(t)
	}
	b := ui.ButtonBase(c.Key(key)).Label(label).Height(barBtn).Padding(0, 14).Gap(6).Radius(barBtn / 2).AlignItems(ui.Center).
		TextColor(fg).Disabled(none).Children(func() {
		ui.Icon(c, icon).Size(15, 15)
		if !compact {
			ui.Text(c, label).FontSize(fontBody).TextColor(fg).SingleLine()
		}
	})
	if compact {
		b.Padding(0, 13).Tooltip(label)
	}
	if none {
		b.Opacity(0.4)
	} else if b.Hovered() {
		b.Background(rowHover)
	}
	return b
}

func (a *app) shelfPickBar(c *ui.Context, w float32) {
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
	pickBar(c, w, 1240, n, allPicked, func() {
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

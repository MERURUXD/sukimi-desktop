package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 仅保存面板界面状态；迁移执行状态在 a.migration，关闭面板后仍在后台运行并在重开时恢复显示。
type migrationSheet struct {
	open    bool
	from    *manga
	to      *manga
	fixed   bool
	query   string
	allLang bool
	options migrationOptions
}

func (a *app) openMigration(from *manga) {
	if from == nil {
		return
	}
	if m := a.migration; m != nil && m.pair.from == from.id && m.phase != migrationLoading {
		a.migSheet = &migrationSheet{open: true, from: from, to: a.migrationTarget(m), options: m.options}
		return
	}
	a.cancelMigration()
	a.migSheet = &migrationSheet{open: true, from: from, query: from.title, options: defaultMigrationOptions()}
	a.searchMigration(from, from.title, false)
}

func (a *app) openMigrationTo(from, to *manga) {
	if from == nil || to == nil {
		return
	}
	a.cancelLibraryAdd()
	a.cancelMigrationSearch()
	a.migSheet = &migrationSheet{open: true, from: from, to: to, fixed: true, options: defaultMigrationOptions()}
	if a.prepareMigration(from.id, to.id) == nil && !a.migrationActive() {
		a.say(a.messages().MigrationUiNeedConnection())
	}
}

func (a *app) migrationTarget(m *migrationState) *manga {
	if t := a.mangaByID(m.pair.to); t != nil {
		return t
	}
	t := a.mangaRef(m.pair.to, m.preview.to.Title, "")
	if s := m.preview.to.SourceName; s != "" && t.sourceName == "" {
		t.sourceName = s
	}
	return t
}

func (a *app) pickMigrationTarget(s *migrationSheet, to *manga) {
	if a.prepareMigration(s.from.id, to.id) == nil {
		a.say(a.messages().MigrationUiAlreadyRunning())
		return
	}
	s.to, s.options = to, defaultMigrationOptions()
}

func (a *app) closeMigrationSheet() {
	if a.migSheet == nil {
		return
	}
	a.migSheet = nil
	a.cancelMigrationSearch()
	if m := a.migration; m != nil && m.phase != migrationRunning && m.phase != migrationFailed && m.phase != migrationDone {
		a.cancelMigration()
	}
}

func (a *app) migrationSheetView() {
	c := ui.Current()
	s := a.migSheet
	if s == nil {
		return
	}
	t := c.Theme()
	openDialog("migration-sheet", &s.open, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Width(600).MaxHeight(760).Padding(20, 12, 20, 12).Radius(sheetR)).Label(locales.In(c.Locale()).MigrationUiTitle())
		m := a.migration
		running := m != nil && m.phase == migrationRunning
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(0, 8)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if s.to != nil && !s.fixed && !running {
				back := glassButton(ui.ButtonBase().Key("mig-back").Label(locales.In(c.Locale()).MigrationUiChooseDifferent()).Tooltip(locales.In(c.Locale()).MigrationUiChooseDifferent()).Size(30, 30).Style(style.Radius(15), style.Align(style.Center), style.Justify(style.Center)), t, false).
					Style(style.NoShrink(true)).Children(func() { ui.Icon(iconBack).Size(14, 14) })
				back.OnClick(func() {
					a.cancelMigration()
					s.to = nil
					if a.migrationSearch == nil {
						a.searchMigration(s.from, s.query, s.allLang)
					}
				})
			}
			ui.Text(locales.In(c.Locale()).MigrationUiTitle()).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			glassButton(ui.ButtonBase().Key("sheet-close").Label(locales.In(c.Locale()).MigrationUiClosePanel()).Size(30, 30).Style(style.Radius(15), style.Align(style.Center), style.Justify(style.Center)), t, false).Style(style.NoShrink(true)).
				Children(func() { ui.Icon(iconClose).Size(12, 12) }).OnClick(a.closeMigrationSheet)
		})
		if s.to == nil {
			a.migrationCandidates(s)
		} else {
			a.migrationPreviewView(s)
		}
	})
	if !s.open && a.migSheet == s {
		a.closeMigrationSheet()
	}
}

func (a *app) migrationCandidates(s *migrationSheet) {
	c := ui.Current()
	from := s.from
	msg := locales.In(c.Locale())
	hint := ""
	switch {
	case from.sourceName != "" && from.total > 0:
		hint = msg.MigrationUiSearchFromWithCount(from.sourceName, from.total)
	case from.sourceName != "":
		hint = msg.MigrationUiSearchFrom(from.sourceName)
	case from.total > 0:
		hint = msg.MigrationUiSearchWithCount(from.total)
	}
	if hint != "" {
		ui.Text(hint).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.Margin(6, 8, 12, 8))
	}
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(0, 8), style.Margin(0, 0, 10, 0)).Children(func() {
		// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
		row, in := kitTextInput(&s.query, kitInputOpts{Icon: iconSearch, Label: locales.In(c.Locale()).MigrationUiSearchOtherSources()})
		row.Grow(1)
		if in.Submitted() {
			a.searchMigration(from, s.query, s.allLang)
		}
		// TODO(mygo 1.0): this handler changes s.allLang, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		// TODO(mygo 1.0): chip no longer takes a context: give the key to the element it makes with .Key
		chip(locales.In(c.Locale()).MigrationUiIncludeLanguages(), s.allLang).Style(style.NoShrink(true)).OnClick(func() {
			s.allLang = !s.allLang
			a.searchMigration(from, s.query, s.allLang)
		})
	})
	ms := a.migrationSearch
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case ms == nil:
		return
	case ms.srcState.err != nil:
		ui.Column().Style(style.Padding(0, 8)).Children(func() {
			problemLine(ms.srcState.err(locales.In(c.Locale())), func() { a.searchMigration(from, s.query, s.allLang) })
		})
		return
	case ms.srcState.loading:
		spinner().Style(style.Margin(20, 0), style.AlignSelf(style.Center))
		return
	}
	none := 0
	ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			for _, h := range ms.hits {
				switch h.state {
				case searchNone:
					none++
				case searchWait:
					a.migrationSourceRow(h, locales.In(c.Locale()).MigrationUiSearching(), false)
				case searchFail:
					a.migrationSourceRow(h, h.err(locales.In(c.Locale())), true)
				case searchOK:
					for i, m := range h.items {
						if i == 3 {
							break // 每个图源只展示前 3 条匹配，避免长结果冲散候选列表
						}
						a.migrationHitRow(s, h, m)
					}
				}
			}
		})
	})
	note := locales.In(c.Locale()).MigrationUiPreviewHint()
	if none > 0 {
		note = locales.In(c.Locale()).MigrationUiNoMatchCount(none, note)
	}
	if len(ms.hits) == 0 {
		note = locales.In(c.Locale()).MigrationUiNoSources()
	}
	ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Margin(10, 8, 0, 8))
}

func (a *app) migrationSourceRow(h *searchHit, note string, failed bool) {
	c := ui.Current()
	t := c.Theme()
	ui.Row().Key("src-"+h.src.id).Style(style.Height(60), style.Padding(0, rowPadX), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Box().Size(36, 48).Style(style.Radius(miniR), style.Background(fillColor(t)), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(h.src.name).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			n := ui.Text(note).Style(style.FontSize(fontSmall), style.SingleLine(true))
			if failed {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				n.TextColor(errText(t))
			} else {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				n.TextColor(style.Palette.TextMuted)
			}
		})
		if failed {
			softButton(locales.In(c.Locale()).CommonRetry()).OnClick(func() { a.retryMigrationSearch(h) })
		} else {
			spinner().Size(14, 14).Style(style.Opacity(0.6))
		}
	})
}

func (a *app) migrationHitRow(s *migrationSheet, h *searchHit, m *manga) {
	c := ui.Current()
	t := c.Theme()
	a.wantCover(m)
	meta := joinNonEmpty(" · ", h.src.name, detailStatusLabel(locales.In(c.Locale()), m.status))
	row := ui.ButtonBase().Key("hit-"+strconv.Itoa(m.id)).Label(locales.In(c.Locale()).MigrationUiPreviewResult(m.title, meta)).
		Style(style.Height(60), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(fillColor(t))
	}
	row.Children(func() {
		miniCover(m, 36, 48)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if h.inLib[m.id] {
			ui.Box().Style(style.Height(22), style.Padding(0, 8), style.Radius(11), style.Align(style.Center), style.Justify(style.Center), style.Background(fillColor(t)), style.NoShrink(true)).
				Children(func() {
					ui.Text(locales.In(c.Locale()).MigrationUiInLibrary()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
				})
		}
	}).OnClick(func() { a.pickMigrationTarget(s, m) })
}

func miniCover(m *manga, w, h float32) {
	ui.Box().Size(w, h).Style(style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.Surface), style.NoShrink(true)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m != nil && m.image != nil {
			ui.Image(m.image).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
		}
	})
}

func (a *app) migrationPreviewView(s *migrationSheet) {
	c := ui.Current()
	m := a.migration
	if m != nil && m.pair != (migrationPair{s.from.id, s.to.id}) {
		m = nil
	}
	a.wantCover(s.from)
	a.wantCover(s.to)
	if m != nil && s.to.sourceName == "" && m.preview.to.SourceName != "" {
		s.to.sourceName = m.preview.to.SourceName // 从同名提示打开或恢复时目标可能缺少图源名，用预览结果补全
	}
	toMeta := s.to.sourceName
	if m != nil && m.phase == migrationLoading {
		toMeta = joinNonEmpty(" · ", toMeta, locales.In(c.Locale()).MigrationUiLoadingChapters())
	} else if m != nil && len(m.preview.to.Chapters) > 0 {
		toMeta = joinNonEmpty(" · ", toMeta, locales.In(c.Locale()).MigrationUiChapterCount(len(m.preview.to.Chapters)))
	}
	fromMeta := s.from.sourceName
	if s.from.total > 0 {
		fromMeta = joinNonEmpty(" · ", fromMeta, locales.In(c.Locale()).MigrationUiChapterCount(s.from.total))
	}
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	ui.Row().Style(style.Gap(14), style.Align(style.Center)).Padding(16, 8, 4).Children(func() {
		book := func(b *manga, meta string) {
			miniCover(b, 36, 48)
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(b.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			})
		}
		book(s.from, fromMeta)
		ui.Icon(iconArrowRight).Size(18, 18).Style(style.Opacity(0.6), style.NoShrink(true))
		book(s.to, toMeta)
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if m == nil {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		ui.Column().Padding(12, 8, 0).Children(func() {
			problemLine(locales.In(c.Locale()).MigrationUiPreviewFailed(), func() { a.pickMigrationTarget(s, s.to) })
		})
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if m.phase == migrationLoading {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Padding(28, 8, 30).Children(func() {
			spinner().Size(14, 14)
			ui.Text(locales.In(c.Locale()).MigrationUiFetchingChapters(s.to.sourceName)).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
		})
		a.migrationFooter(s, m)
		return
	}
	p := m.preview
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if p.to.ID != 0 {
		busy := m.phase == migrationRunning
		text := locales.In(c.Locale()).MigrationUiMatched(p.chapters.Matched)
		if p.chapters.Matched < len(p.from.Chapters) {
			text += locales.In(c.Locale()).MigrationUiUnmatchedHint()
		}
		ui.Text(text).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.Margin(10, 8, 0, 8))
		o := &s.options
		type item struct {
			label string
			on    *bool
		}
		var items []item
		// 服务端全带的，那几项不让选，只在下面说一句
		all := a.conn.MigratesAll()
		if n := len(p.chapters.Read); n > 0 && !all {
			items = append(items, item{locales.In(c.Locale()).MigrationUiReadCount(n), &o.read})
		}
		if n := len(p.chapters.Bookmarked); n > 0 && !all {
			items = append(items, item{locales.In(c.Locale()).MigrationUiBookmarkCount(n), &o.bookmarks})
		}
		// 搁置分类不展示为可选项，迁移时固定保留（同网页版）。
		if n := len(p.categories); n > 0 && !all {
			items = append(items, item{locales.In(c.Locale()).MigrationUiCategoryCount(n), &o.categories})
		}
		if p.tracks > 0 && !all {
			items = append(items, item{locales.In(c.Locale()).MigrationUiTrackCount(p.tracks), &o.tracks})
		}
		if p.later {
			items = append(items, item{locales.In(c.Locale()).MigrationUiReadLater(), &o.later})
		}
		if p.favorite {
			items = append(items, item{locales.In(c.Locale()).MigrationUiFavorite(), &o.favorite})
		}
		group := func(title string, body func()) {
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			ui.Column().Style(style.Gap(8)).Padding(16, 8, 0).Children(func() {
				ui.Text(title).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
				body()
			})
		}
		if len(items) > 0 || all {
			group(locales.In(c.Locale()).MigrationUiTransfer(), func() {
				if all {
					ui.Text(locales.In(c.Locale()).MigrationUiServerTransfersAll()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
				}
				if len(items) == 0 {
					return
				}
				ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
					for i, it := range items {
						// TODO(mygo 1.0): chip no longer takes a context: give the key to the element it makes with .Key
						// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
						if b := chip(it.label, *it.on).Disabled(busy); b.Clicked() && !busy {
							*it.on = !*it.on
						}
					}
				})
			})
		}
		group(locales.In(c.Locale()).MigrationUiOriginal(), func() {
			keep := 0
			if o.keepOld {
				keep = 1
			}
			// TODO(mygo 1.0): capsuleTabsWith no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if capsuleTabsWith(&keep, capsuleTabsOpts{Size: sizeSM}, locales.In(c.Locale()).MigrationUiRemove(), locales.In(c.Locale()).MigrationUiKeepBoth()).Label(locales.In(c.Locale()).MigrationUiOriginal()).Style(style.AlignSelf(style.Start)).Disabled(busy).Changed() && !busy {
				o.keepOld = keep == 1
				if o.keepOld {
					o.deleteDownloads = false
				}
			}
			if n := len(p.downloaded); n > 0 && !o.keepOld && !all {
				label := locales.In(c.Locale()).MigrationUiDeleteDownloads(n)
				// 勾选框贴着分组标题的左边，悬停底往外伸
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if checkRow("mig-dl", label, "", o.deleteDownloads, busy, nil).Style(style.Margin(0, -rowPadX)).Clicked() && !busy {
					o.deleteDownloads = !o.deleteDownloads
				}
			}
		})
	}
	a.migrationFooter(s, m)
}

func (a *app) migrationFooter(s *migrationSheet, m *migrationState) {
	c := ui.Current()
	msg := locales.In(c.Locale())
	t := c.Theme()
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch m.phase {
	case migrationRunning:
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Padding(18, 8, 0).Children(func() {
			spinner().Size(14, 14)
			step := msg.MigrationUiInProgress()
			if m.step != nil {
				step = m.step(msg)
			}
			ui.Text(step+"…").Style(style.FontSize(fontBody), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			ui.Text(locales.In(c.Locale()).MigrationUiKeepsRunning()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		})
	case migrationDone:
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		ui.Column().Style(style.Gap(6)).Padding(18, 8, 0).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Icon(iconCheck).Size(14, 14)
				msg := locales.In(c.Locale()).MigrationUiDone()
				if m.options.keepOld {
					msg = locales.In(c.Locale()).MigrationUiCopied(s.to.sourceName)
				}
				ui.Text(msg).Style(style.FontSize(fontBody), style.FontWeight(600))
			})
			for _, w := range m.warnings {
				ui.Text(w(msg)).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted))
			}
		})
	case migrationFailed:
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		ui.Column().Style(style.Gap(4)).Padding(18, 8, 0).Children(func() {
			ui.Text(m.message(msg)).Style(style.FontSize(fontBody), style.TextColor(errText(t)))
			hint := locales.In(c.Locale()).MigrationUiResumeHint()
			if m.refreshError != nil {
				hint = locales.In(c.Locale()).MigrationUiVerifyHint()
			}
			ui.Text(hint).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted))
			for _, w := range m.warnings {
				ui.Text(w(msg)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
			}
		})
	case migrationReady:
		if m.message != nil {
			ui.Text(m.message(msg)).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.Margin(18, 8, 0, 8))
		}
	}
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Padding(18, 8, 0).Children(func() {
		ui.Spacer()
		running := m.phase == migrationRunning
		if m.phase == migrationDone {
			softPill(locales.In(c.Locale()).CommonClose()).OnClick(a.closeMigrationSheet)
		} else {
			softPill(locales.In(c.Locale()).CommonCancel()).Disabled(running).OnClick(a.closeMigrationSheet)
		}
		label, off := locales.In(c.Locale()).MigrationUiStart(), m.phase == migrationLoading
		do := func() { a.confirmMigration(m, s.options) }
		switch m.phase {
		case migrationRunning:
			label, off = locales.In(c.Locale()).MigrationUiWorking(), true
		case migrationDone:
			label = locales.In(c.Locale()).MigrationUiOpenTarget()
			do = func() {
				to := s.to
				a.closeMigrationSheet()
				a.migration = nil
				a.openDetailFrom(to, a.section)
			}
		case migrationFailed:
			label = locales.In(c.Locale()).CommonRetry()
			do = func() { a.pickMigrationTarget(s, s.to) }
			if m.refreshError != nil {
				label = locales.In(c.Locale()).MigrationUiReloadResult()
				do = func() { a.refreshMigration(m) }
			}
		}
		accent, on := coverAccent(s.to, t)
		b := ui.ButtonBase().Key("mig-go").Label(label).Style(style.Height(36), style.Padding(0, 20), style.Gap(8), style.Radius(18)).Disabled(off).
			Children(func() {
				if running {
					spinnerColored(on).Size(14, 14)
				}
				// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on), style.SingleLine(true))
			})
		solidFace(b, accent, 18)
		if off {
			// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
			b.Style(ui.LiveOpacity(0.45))
		}
		b.OnClick(do)
	})
}

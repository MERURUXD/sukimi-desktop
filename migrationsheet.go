package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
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

func (a *app) migrationSheetView(c *ui.Context) {
	s := a.migSheet
	if s == nil {
		return
	}
	t := c.Theme()
	openDialog(c, "migration-sheet", &s.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(600).MaxHeight(760).Padding(20, 12, 20, 12).Radius(sheetR)).Label(locales.In(c.Locale()).MigrationUiTitle())
		m := a.migration
		running := m != nil && m.phase == migrationRunning
		ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(0, 8).Children(func() {
			if s.to != nil && !s.fixed && !running {
				back := glassButton(ui.ButtonBase(c.Key("mig-back")).Label(locales.In(c.Locale()).MigrationUiChooseDifferent()).Tooltip(locales.In(c.Locale()).MigrationUiChooseDifferent()).Size(30, 30).Radius(15).Center(), t, false).
					Shrink(0).Children(func() { ui.Icon(c, iconBack).Size(14, 14) })
				back.OnClick(func() {
					a.cancelMigration()
					s.to = nil
					if a.migrationSearch == nil {
						a.searchMigration(s.from, s.query, s.allLang)
					}
				})
			}
			ui.Text(c, locales.In(c.Locale()).MigrationUiTitle()).FontSize(fontTitle).Bold().Grow(1).MinWidth(0).SingleLine()
			glassButton(ui.ButtonBase(c.Key("sheet-close")).Label(locales.In(c.Locale()).MigrationUiClosePanel()).Size(30, 30).Radius(15).Center(), t, false).Shrink(0).
				Children(func() { ui.Icon(c, iconClose).Size(12, 12) }).OnClick(a.closeMigrationSheet)
		})
		if s.to == nil {
			a.migrationCandidates(c, s)
		} else {
			a.migrationPreviewView(c, s)
		}
	})
	if !s.open && a.migSheet == s {
		a.closeMigrationSheet()
	}
}

func (a *app) migrationCandidates(c *ui.Context, s *migrationSheet) {
	t := c.Theme()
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
		ui.Text(c, hint).FontSize(fontBody).LineHeight(1.5).TextColor(t.TextMuted).Wrap().Margin(6, 8, 12, 8)
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(0, 8).Margin(0, 0, 10, 0).Children(func() {
		ui.Row(c.Key("mig-q")).Grow(1).MinWidth(0).Height(34).Padding(0, 4, 0, 14).Gap(8).Radius(17).AlignItems(ui.Center).
			Background(fillColor(t)).Children(func() {
			ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
			in := ui.TextInput(c.Key("q"), &s.query).Label(locales.In(c.Locale()).MigrationUiSearchOtherSources()).Grow(1).MinWidth(0).Padding(0).
				Background(ui.Transparent).Border(0, ui.Transparent).FontSize(fontBody)
			if in.Submitted() {
				a.searchMigration(from, s.query, s.allLang)
			}
		})
		if chip(c.Key("mig-lang"), locales.In(c.Locale()).MigrationUiIncludeLanguages(), s.allLang).Shrink(0).Clicked() {
			s.allLang = !s.allLang
			a.searchMigration(from, s.query, s.allLang)
		}
	})
	ms := a.migrationSearch
	switch {
	case ms == nil:
		return
	case ms.srcState.err != nil:
		ui.Column(c).Padding(0, 8).Children(func() {
			problemLine(c, ms.srcState.err(locales.In(c.Locale())), func() { a.searchMigration(from, s.query, s.allLang) })
		})
		return
	case ms.srcState.loading:
		ui.Spinner(c).Margin(20, 0).AlignSelf(ui.Center)
		return
	}
	none := 0
	ui.Scroll(c).Shrink(1).MinHeight(0).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			for _, h := range ms.hits {
				switch h.state {
				case searchNone:
					none++
				case searchWait:
					a.migrationSourceRow(c, h, locales.In(c.Locale()).MigrationUiSearching(), false)
				case searchFail:
					a.migrationSourceRow(c, h, h.err(locales.In(c.Locale())), true)
				case searchOK:
					for i, m := range h.items {
						if i == 3 {
							break // 每个图源只展示前 3 条匹配，避免长结果冲散候选列表
						}
						a.migrationHitRow(c, s, h, m)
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
	ui.Text(c, note).FontSize(fontSmall).TextColor(t.TextMuted).Wrap().Margin(10, 8, 0, 8)
}

func (a *app) migrationSourceRow(c *ui.Context, h *searchHit, note string, failed bool) {
	t := c.Theme()
	ui.Row(c.Key("src-"+h.src.id)).Height(60).Padding(0, 10).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(36, 48).Radius(miniR).Background(fillColor(t)).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, h.src.name).FontSize(fontBody).FontWeight(600).SingleLine()
			n := ui.Text(c, note).FontSize(fontSmall).SingleLine()
			if failed {
				n.TextColor(errText(t))
			} else {
				n.TextColor(t.TextMuted)
			}
		})
		if failed {
			softButton(c, locales.In(c.Locale()).CommonRetry()).OnClick(func() { a.retryMigrationSearch(h) })
		} else {
			ui.Spinner(c).Size(14, 14).Opacity(0.6)
		}
	})
}

func (a *app) migrationHitRow(c *ui.Context, s *migrationSheet, h *searchHit, m *manga) {
	t := c.Theme()
	a.wantCover(m)
	meta := joinNonEmpty(" · ", h.src.name, detailStatusLabel(locales.In(c.Locale()), m.status))
	row := ui.ButtonBase(c.Key("hit-"+strconv.Itoa(m.id))).Label(locales.In(c.Locale()).MigrationUiPreviewResult(m.title, meta)).
		Height(60).Padding(0, 10).Gap(12).Radius(rowR).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(fillColor(t))
	}
	row.Children(func() {
		miniCover(c, m, 36, 48)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, m.title).FontSize(fontBody).FontWeight(600).SingleLine()
			ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		if h.inLib[m.id] {
			ui.Box(c).Height(22).Padding(0, 8).Radius(11).Center().Background(fillColor(t)).Shrink(0).
				Children(func() {
					ui.Text(c, locales.In(c.Locale()).MigrationUiInLibrary()).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted)
				})
		}
	}).OnClick(func() { a.pickMigrationTarget(s, m) })
}

func miniCover(c *ui.Context, m *manga, w, h float32) {
	ui.Box(c).Size(w, h).Radius(miniR).Clip().Background(c.Theme().Surface).Shrink(0).Children(func() {
		if m != nil && m.image != nil {
			ui.Image(c, m.image).Fill().Fit(ui.Cover)
		}
	})
}

func (a *app) migrationPreviewView(c *ui.Context, s *migrationSheet) {
	t := c.Theme()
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
	ui.Row(c).Gap(14).AlignItems(ui.Center).Padding(16, 8, 4).Children(func() {
		book := func(b *manga, meta string) {
			miniCover(c, b, 36, 48)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, b.title).FontSize(fontBody).FontWeight(600).SingleLine()
				ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			})
		}
		book(s.from, fromMeta)
		ui.Icon(c, iconArrowRight).Size(18, 18).Opacity(0.6).Shrink(0)
		book(s.to, toMeta)
	})
	if m == nil {
		ui.Column(c).Padding(12, 8, 0).Children(func() {
			problemLine(c, locales.In(c.Locale()).MigrationUiPreviewFailed(), func() { a.pickMigrationTarget(s, s.to) })
		})
		return
	}
	if m.phase == migrationLoading {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(28, 8, 30).Children(func() {
			ui.Spinner(c).Size(14, 14)
			ui.Text(c, locales.In(c.Locale()).MigrationUiFetchingChapters(s.to.sourceName)).FontSize(fontBody).TextColor(t.TextMuted)
		})
		a.migrationFooter(c, s, m)
		return
	}
	p := m.preview
	if p.to.ID != 0 {
		busy := m.phase == migrationRunning
		text := locales.In(c.Locale()).MigrationUiMatched(p.chapters.Matched)
		if p.chapters.Matched < len(p.from.Chapters) {
			text += locales.In(c.Locale()).MigrationUiUnmatchedHint()
		}
		ui.Text(c, text).FontSize(fontBody).LineHeight(1.5).Wrap().Margin(10, 8, 0, 8)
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
			ui.Column(c).Gap(8).Padding(16, 8, 0).Children(func() {
				ui.Text(c, title).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted)
				body()
			})
		}
		if len(items) > 0 || all {
			group(locales.In(c.Locale()).MigrationUiTransfer(), func() {
				if all {
					ui.Text(c, locales.In(c.Locale()).MigrationUiServerTransfersAll()).FontSize(fontBody).TextColor(t.TextMuted).Wrap()
				}
				if len(items) == 0 {
					return
				}
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for i, it := range items {
						if b := chip(c.Key(i), it.label, *it.on).Disabled(busy); b.Clicked() && !busy {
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
			if capsuleTabs(c.Key("mig-old"), &keep, locales.In(c.Locale()).MigrationUiRemove(), locales.In(c.Locale()).MigrationUiKeepBoth()).Label(locales.In(c.Locale()).MigrationUiOriginal()).AlignSelf(ui.Start).Disabled(busy).Changed() && !busy {
				o.keepOld = keep == 1
				if o.keepOld {
					o.deleteDownloads = false
				}
			}
			if n := len(p.downloaded); n > 0 && !o.keepOld && !all {
				label := locales.In(c.Locale()).MigrationUiDeleteDownloads(n)
				// 勾选框贴着分组标题的左边，悬停底往外伸
				if checkRow(c, "mig-dl", label, "", o.deleteDownloads, busy, nil).Margin(0, -10).Clicked() && !busy {
					o.deleteDownloads = !o.deleteDownloads
				}
			}
		})
	}
	a.migrationFooter(c, s, m)
}

func (a *app) migrationFooter(c *ui.Context, s *migrationSheet, m *migrationState) {
	msg := locales.In(c.Locale())
	t := c.Theme()
	switch m.phase {
	case migrationRunning:
		ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(18, 8, 0).Children(func() {
			ui.Spinner(c).Size(14, 14)
			step := msg.MigrationUiInProgress()
			if m.step != nil {
				step = m.step(msg)
			}
			ui.Text(c, step+"…").FontSize(fontBody).Grow(1).MinWidth(0).SingleLine()
			ui.Text(c, locales.In(c.Locale()).MigrationUiKeepsRunning()).FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0)
		})
	case migrationDone:
		ui.Column(c).Gap(6).Padding(18, 8, 0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconCheck).Size(14, 14)
				msg := locales.In(c.Locale()).MigrationUiDone()
				if m.options.keepOld {
					msg = locales.In(c.Locale()).MigrationUiCopied(s.to.sourceName)
				}
				ui.Text(c, msg).FontSize(fontBody).FontWeight(600).Wrap()
			})
			for _, w := range m.warnings {
				ui.Text(c, w(msg)).FontSize(fontSmall).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
			}
		})
	case migrationFailed:
		ui.Column(c).Gap(4).Padding(18, 8, 0).Children(func() {
			ui.Text(c, m.message(msg)).FontSize(fontBody).TextColor(errText(t)).Wrap()
			hint := locales.In(c.Locale()).MigrationUiResumeHint()
			if m.refreshError != nil {
				hint = locales.In(c.Locale()).MigrationUiVerifyHint()
			}
			ui.Text(c, hint).FontSize(fontSmall).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
			for _, w := range m.warnings {
				ui.Text(c, w(msg)).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
			}
		})
	case migrationReady:
		if m.message != nil {
			ui.Text(c, m.message(msg)).FontSize(fontBody).TextColor(errText(t)).Wrap().Margin(18, 8, 0, 8)
		}
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(18, 8, 0).Children(func() {
		ui.Spacer(c)
		running := m.phase == migrationRunning
		if m.phase == migrationDone {
			softPill(c, locales.In(c.Locale()).CommonClose()).OnClick(a.closeMigrationSheet)
		} else {
			softPill(c, locales.In(c.Locale()).CommonCancel()).Disabled(running).OnClick(a.closeMigrationSheet)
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
		b := ui.ButtonBase(c.Key("mig-go")).Label(label).Height(36).Padding(0, 20).Gap(8).Radius(18).Disabled(off).
			Children(func() {
				if running {
					ui.Spinner(c).Size(14, 14).TextColor(on)
				}
				ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(on).SingleLine()
			})
		solidFace(c, b, accent, 18)
		if off {
			b.Opacity(0.45)
		}
		b.OnClick(do)
	})
}

var iconArrowRight = lucide(`<path d="M5 12h14"/><path d="m13 6 6 6-6 6"/>`)

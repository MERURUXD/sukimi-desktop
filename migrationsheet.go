package main

import (
	"strconv"

	"github.com/egoist/mygo/ui"
)

// migrationSheet 是「迁移到其他图源」面板的界面状态。迁移本身的状态在 a.migration（功能层），
// 面板关掉后迁移照样在后台跑完；再从详情页打开时接着显示。
type migrationSheet struct {
	open    bool
	from    *manga
	to      *manga // 选中的那一部；nil 时是找候选
	fixed   bool   // 从同名提示进来的：目标已定，不能换一部
	query   string
	allLang bool
	options migrationOptions
}

// openMigration 从详情页打开：先在其他图源里按书名找。上一次迁移还在跑或停在结果上，就接着显示那一次。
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

// openMigrationTo 从同名提示打开：旧的是书库里那一部，目标是刚才要加入的那一部，直接读预览。
func (a *app) openMigrationTo(from, to *manga) {
	if from == nil || to == nil {
		return
	}
	a.cancelLibraryAdd()
	a.cancelMigrationSearch()
	a.migSheet = &migrationSheet{open: true, from: from, to: to, fixed: true, options: defaultMigrationOptions()}
	if a.prepareMigration(from.id, to.id) == nil && !a.migrationActive() {
		a.message = "现在不能迁移，请先连接服务端"
	}
}

// migrationTarget 找回迁移目标的那一部：书库里有就用书库的（有封面、图源名），没有就按预览补一份。
func (a *app) migrationTarget(m *migrationState) *manga {
	if t := a.mangaByID(m.pair.to); t != nil {
		return t
	}
	t := a.mangaRef(m.pair.to, m.preview.to.Title, "")
	if s := m.preview.to.Source; s != nil && t.sourceName == "" {
		t.sourceName = s.DisplayName
	}
	return t
}

func (a *app) pickMigrationTarget(s *migrationSheet, to *manga) {
	if a.prepareMigration(s.from.id, to.id) == nil {
		a.message = "有迁移正在进行，请等它做完"
		return
	}
	s.to, s.options = to, defaultMigrationOptions()
}

// closeMigrationSheet 关面板。没开始执行的预览和搜索一并取消；执行中的留着在后台做完。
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
	ui.DialogBase(c, &s.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(600).MaxHeight(760).Padding(20, 12, 20, 12).Radius(sheetR)).Label("迁移到其他图源")
		m := a.migration
		running := m != nil && m.phase == migrationRunning
		ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(0, 8).Children(func() {
			if s.to != nil && !s.fixed && !running {
				back := glassButton(ui.ButtonBase(c.Key("mig-back")).Label("换一部").Tooltip("换一部").Size(30, 30).Radius(15).Center(), t, false).
					Shrink(0).Children(func() { ui.Icon(c, iconBack).Size(14, 14) })
				back.OnClick(func() {
					a.cancelMigration()
					s.to = nil
					if a.migrationSearch == nil {
						a.searchMigration(s.from, s.query, s.allLang)
					}
				})
			}
			ui.Text(c, "迁移到其他图源").FontSize(fontTitle).Bold().Grow(1).MinWidth(0).SingleLine()
			glassButton(ui.ButtonBase(c.Key("sheet-close")).Label("关闭迁移面板").Size(30, 30).Radius(15).Center(), t, false).Shrink(0).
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

// migrationCandidates 是找候选：可改搜索词、包括其他语言；每个图源先回来的先显示，没找到的合成一句。
func (a *app) migrationCandidates(c *ui.Context, s *migrationSheet) {
	t := c.Theme()
	from := s.from
	where := "现在"
	if from.sourceName != "" {
		where += "在「" + from.sourceName + "」"
	}
	if from.total > 0 {
		where += "，" + strconv.Itoa(from.total) + " 话"
	}
	ui.Text(c, where+"。在其他图源里按书名找：").FontSize(fontBody).LineHeight(1.5).TextColor(t.TextMuted).Wrap().Margin(6, 8, 12, 8)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(0, 8).Margin(0, 0, 10, 0).Children(func() {
		ui.Row(c.Key("mig-q")).Grow(1).MinWidth(0).Height(34).Padding(0, 4, 0, 14).Gap(8).Radius(17).AlignItems(ui.Center).
			Background(fillColor(t)).Children(func() {
			ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
			in := ui.TextInput(c.Key("q"), &s.query).Label("在其他图源里搜").Grow(1).MinWidth(0).Padding(0).
				Background(ui.Transparent).Border(0, ui.Transparent).FontSize(fontBody)
			if in.Submitted() {
				a.searchMigration(from, s.query, s.allLang)
			}
		})
		if chip(c.Key("mig-lang"), "包括其他语言", s.allLang).Shrink(0).Clicked() {
			s.allLang = !s.allLang
			a.searchMigration(from, s.query, s.allLang)
		}
	})
	ms := a.migrationSearch
	switch {
	case ms == nil:
		return
	case ms.srcState.err != "":
		ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(8, 8, 0).Children(func() {
			ui.Text(c, ms.srcState.err).FontSize(fontBody).TextColor(t.Danger).Grow(1).MinWidth(0).Wrap()
			softButton(c, "重试").OnClick(func() { a.searchMigration(from, s.query, s.allLang) })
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
					a.migrationSourceRow(c, h, "还在找…", false)
				case searchFail:
					a.migrationSourceRow(c, h, h.err, true)
				case searchOK:
					for i, m := range h.items {
						if i == 3 {
							break // 一个图源最多列三部，找同一部通常就在前面
						}
						a.migrationHitRow(c, s, h, m)
					}
				}
			}
		})
	})
	note := "点一部看能带过去什么，还不会改动书库。"
	if none > 0 {
		note = "另有 " + strconv.Itoa(none) + " 个图源没找到。" + note
	}
	if len(ms.hits) == 0 {
		note = "没有别的图源可以找；可以勾上「包括其他语言」再试"
	}
	ui.Text(c, note).FontSize(fontSmall).TextColor(t.TextMuted).Wrap().Margin(10, 8, 0, 8)
}

// migrationSourceRow 是还在找或出错的图源，一个图源一行。
func (a *app) migrationSourceRow(c *ui.Context, h *searchHit, note string, failed bool) {
	t := c.Theme()
	ui.Row(c.Key("src-"+h.src.id)).Height(60).Padding(0, 10).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(36, 48).Radius(miniR).Background(fillColor(t)).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, h.src.name).FontSize(fontBody).FontWeight(600).SingleLine()
			n := ui.Text(c, note).FontSize(fontSmall).SingleLine()
			if failed {
				n.TextColor(t.Danger)
			} else {
				n.TextColor(t.TextMuted)
			}
		})
		if failed {
			softButton(c, "重试").OnClick(func() { a.retryMigrationSearch(h) })
		} else {
			ui.Spinner(c).Size(14, 14).Opacity(0.6)
		}
	})
}

func (a *app) migrationHitRow(c *ui.Context, s *migrationSheet, h *searchHit, m *manga) {
	t := c.Theme()
	a.wantCover(m)
	meta := joinNonEmpty(" · ", h.src.name, h.meta[m.id])
	row := ui.ButtonBase(c.Key("hit-"+strconv.Itoa(m.id))).Label(m.title+"，"+meta+"。看能带过去什么").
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
				Children(func() { ui.Text(c, "在书库").FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted) })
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

// migrationPreviewView 是选中一部之后：先读它的章节（服务端去图源抓），对上了才能点迁移。
func (a *app) migrationPreviewView(c *ui.Context, s *migrationSheet) {
	t := c.Theme()
	m := a.migration
	if m != nil && m.pair != (migrationPair{s.from.id, s.to.id}) {
		m = nil
	}
	a.wantCover(s.from)
	a.wantCover(s.to)
	if m != nil && s.to.sourceName == "" && m.preview.to.Source != nil {
		s.to.sourceName = m.preview.to.Source.DisplayName // 目标不是从候选里点的（没带图源名），用预览里读到的
	}
	toMeta := s.to.sourceName
	if m != nil && m.phase == migrationLoading {
		toMeta = joinNonEmpty(" · ", toMeta, "正在读章节")
	} else if m != nil && len(m.preview.to.chapters) > 0 {
		toMeta = joinNonEmpty(" · ", toMeta, strconv.Itoa(len(m.preview.to.chapters))+" 话")
	}
	fromMeta := s.from.sourceName
	if s.from.total > 0 {
		fromMeta = joinNonEmpty(" · ", fromMeta, strconv.Itoa(s.from.total)+" 话")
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
		ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(20, 8, 0).Children(func() {
			ui.Text(c, "迁移预览没载入").FontSize(fontBody).TextColor(t.Danger).Grow(1)
			softButton(c, "重试").OnClick(func() { a.pickMigrationTarget(s, s.to) })
		})
		return
	}
	if m.phase == migrationLoading {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(28, 8, 30).Children(func() {
			ui.Spinner(c).Size(14, 14)
			ui.Text(c, "正在读「"+s.to.sourceName+"」这一部的章节…").FontSize(fontBody).TextColor(t.TextMuted)
		})
		a.migrationFooter(c, s, m)
		return
	}
	p := m.preview
	if p.to.Id != 0 {
		busy := m.phase == migrationRunning
		text := "按话数对上 " + strconv.Itoa(p.chapters.Matched) + " 话。"
		if p.chapters.Matched < len(p.from.chapters) {
			text += "旧的有些话在新图源里找不到，它们的已读和书签带不过去。"
		}
		ui.Text(c, text).FontSize(fontBody).LineHeight(1.5).Wrap().Margin(10, 8, 0, 8)
		o := &s.options
		type item struct {
			label string
			on    *bool
		}
		var items []item
		if n := len(p.chapters.Read); n > 0 {
			items = append(items, item{"已读 " + strconv.Itoa(n) + " 话", &o.read})
		}
		if n := len(p.chapters.Bookmarked); n > 0 {
			items = append(items, item{"书签 " + strconv.Itoa(n) + " 话", &o.bookmarks})
		}
		// 搁置分类不算用户的分类：不计入「复制分类」，换源后照样保持搁置，同网页版
		if n := len(p.categories); n > 0 {
			items = append(items, item{"分类 " + strconv.Itoa(n) + " 个", &o.categories})
		}
		if p.tracks > 0 {
			items = append(items, item{"追踪 " + strconv.Itoa(p.tracks) + " 条", &o.tracks})
		}
		if p.later {
			items = append(items, item{"稍后看", &o.later})
		}
		if p.favorite {
			items = append(items, item{"特别关心", &o.favorite})
		}
		group := func(title string, body func()) {
			ui.Column(c).Gap(8).Padding(16, 8, 0).Children(func() {
				ui.Text(c, title).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted)
				body()
			})
		}
		if len(items) > 0 {
			group("一起带过去", func() {
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for i, it := range items {
						if b := chip(c.Key(i), it.label, *it.on).Disabled(busy); b.Clicked() && !busy {
							*it.on = !*it.on
						}
					}
				})
			})
		}
		group("旧的那部", func() {
			keep := 0
			if o.keepOld {
				keep = 1
			}
			if capsuleTabs(c.Key("mig-old"), &keep, "移出书库", "两部都留着").Label("旧的那部").AlignSelf(ui.Start).Disabled(busy).Changed() && !busy {
				o.keepOld = keep == 1
				if o.keepOld {
					o.deleteDownloads = false // 留着旧的，下载也原样留着
				}
			}
			if n := len(p.downloaded); n > 0 && !o.keepOld {
				label := "同时删掉旧图源的 " + strconv.Itoa(n) + " 话下载"
				if chip(c.Key("mig-dl"), label, o.deleteDownloads).AlignSelf(ui.Start).Disabled(busy).Clicked() && !busy {
					o.deleteDownloads = !o.deleteDownloads
				}
			}
		})
	}
	a.migrationFooter(c, s, m)
}

// migrationFooter 是结果和按钮：进行中、完成、失败、冲突都在这一块说。
func (a *app) migrationFooter(c *ui.Context, s *migrationSheet, m *migrationState) {
	t := c.Theme()
	switch m.phase {
	case migrationRunning:
		ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(18, 8, 0).Children(func() {
			ui.Spinner(c).Size(14, 14)
			step := m.step
			if step == "" {
				step = "正在迁移"
			}
			ui.Text(c, step+"…").FontSize(fontBody).Grow(1).MinWidth(0).SingleLine()
			ui.Text(c, "关掉面板也会在后台做完").FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0)
		})
	case migrationDone:
		ui.Column(c).Gap(6).Padding(18, 8, 0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconCheck).Size(14, 14)
				msg := "迁移完成，旧的那部已移出书库"
				if m.options.keepOld {
					msg = "已复制到「" + s.to.sourceName + "」这一部，旧的那部还在书库"
				}
				ui.Text(c, msg).FontSize(fontBody).FontWeight(600).Wrap()
			})
			for _, w := range m.warnings {
				ui.Text(c, w).FontSize(fontSmall).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
			}
		})
	case migrationFailed:
		ui.Column(c).Gap(4).Padding(18, 8, 0).Children(func() {
			ui.Text(c, m.message).FontSize(fontBody).TextColor(t.Danger).Wrap()
			hint := "已经做完的部分不会重复做，重试只接着做没完成的。"
			if m.refreshError != "" {
				hint = "先重读一次，看旧的那部到底移出了没有，再决定要不要重试。"
			}
			ui.Text(c, hint).FontSize(fontSmall).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
			for _, w := range m.warnings {
				ui.Text(c, w).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
			}
		})
	case migrationReady:
		if m.message != "" {
			// 有书库操作、下载、书签或追踪正在写，功能层不让开始
			ui.Text(c, m.message).FontSize(fontBody).TextColor(t.Danger).Wrap().Margin(18, 8, 0, 8)
		}
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(18, 8, 0).Children(func() {
		ui.Spacer(c)
		running := m.phase == migrationRunning
		if m.phase == migrationDone {
			softPill(c, "关闭").OnClick(a.closeMigrationSheet)
		} else {
			softPill(c, "取消").Disabled(running).OnClick(a.closeMigrationSheet)
		}
		label, off := "迁移", m.phase == migrationLoading
		do := func() { a.confirmMigration(m, s.options) }
		switch m.phase {
		case migrationRunning:
			label, off = "正在迁移…", true
		case migrationDone:
			label = "打开新的这部"
			do = func() {
				to := s.to
				a.closeMigrationSheet()
				a.migration = nil
				a.openDetailFrom(to, a.section)
			}
		case migrationFailed:
			label = "重试"
			do = func() { a.pickMigrationTarget(s, s.to) }
			if m.refreshError != "" {
				label = "重读结果"
				do = func() { a.refreshMigration(m) }
			}
		}
		accent, on := coverAccent(s.to, t)
		b := ui.ButtonBase(c.Key("mig-go")).Label(label).Height(36).Padding(0, 20).Gap(8).Radius(18).Background(accent).Disabled(off).
			Children(func() {
				if running {
					ui.Spinner(c).Size(14, 14).TextColor(on)
				}
				ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(on).SingleLine()
			})
		if off {
			b.Opacity(0.45)
		}
		b.OnClick(do)
	})
}

var iconArrowRight = lucide(`<path d="M5 12h14"/><path d="m13 6 6 6-6 6"/>`)

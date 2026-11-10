package main

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"
)

// categorySheet 是开着的改分类面板：给哪几部改。每点一行就写一次服务端，没有「保存」。
type categorySheet struct {
	ids   []int
	title string
	open  bool
}

// categoryWrite 是改分类的最近一次写入：正在写哪个分类，失败了重试时按原样再写一次。
type categoryWrite struct {
	id      int
	add     bool
	pending bool
	failed  bool
}

func (a *app) openCategorySheet(ids []int) {
	if len(ids) == 0 {
		return
	}
	title := "给 " + strconv.Itoa(len(ids)) + " 部改分类"
	if len(ids) == 1 {
		if m := a.mangaByID(ids[0]); m != nil {
			title = "「" + m.title + "」的分类"
		}
	}
	a.categoryWrite = categoryWrite{}
	a.catSheet = &categorySheet{ids: slices.Clone(ids), title: title, open: true}
}

func (a *app) categorySheetView(c *ui.Context) {
	sh := a.catSheet
	if sh == nil {
		return
	}
	t := c.Theme()
	choices := a.libraryCategoryChoices(sh.ids)
	w := a.categoryWrite
	ui.DialogBase(c, &sh.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(440).MaxHeight(560).Padding(20, 12, 20, 12).Radius(sheetR), t, true).Label(sh.title)
		sheetHead(c, sh.title, func() { sh.open = false })
		ui.Box(c).Height(12)
		if len(choices) == 0 {
			ui.Text(c, "还没有自己建的分类").FontSize(fontBody).TextColor(t.TextMuted).Margin(0, 10)
		}
		ui.Scroll(c).Shrink(1).Children(func() {
			ui.Column(c).Gap(2).Label("分类").Children(func() {
				for _, k := range choices {
					a.categoryRow(c, sh, k, w.pending && w.id == k.id)
				}
			})
		})
		if w.failed {
			name := ""
			for _, k := range choices {
				if k.id == w.id {
					name = "「" + k.name + "」"
				}
			}
			ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(12, 8, 0, 8).Children(func() {
				ui.Text(c, name+"没改成").FontSize(fontBody).TextColor(t.Danger).Grow(1).MinWidth(0).SingleLine()
				linkButton(c, "重试", func() { a.changeLibraryCategory(sh.ids, w.id, w.add) })
			})
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(18, 8, 0, 8).Children(func() {
			manage := ui.ButtonBase(c.Key("manage")).Label("管理分类").Height(28).Padding(0, 2).
				Children(func() { ui.Text(c, "管理分类…").FontSize(fontBody).TextColor(t.TextMuted) })
			manage.OnClick(func() {
				sh.open = false
				a.closeDetail()
				a.section, a.settingsTab = sectionSettings, "library"
			})
			ui.Spacer(c)
			ui.ButtonBase(c.Key("done")).Label("完成").Height(36).Padding(0, 20).Radius(18).Background(t.Text).
				Children(func() { ui.Text(c, "完成").FontSize(fontBody).FontWeight(600).TextColor(t.Background) }).
				OnClick(func() { sh.open = false })
		})
	})
	if !sh.open {
		a.catSheet = nil
	}
}

// categoryRow 是一个分类：两态方框，选的几部都在才打勾；多部里只有一些在时右边写几部已在。
func (a *app) categoryRow(c *ui.Context, sh *categorySheet, k libraryCategoryChoice, busy bool) {
	t := c.Theme()
	some := 0
	if len(sh.ids) > 1 && !k.inAll {
		for _, id := range sh.ids {
			if m := a.mangaByID(id); m != nil && slices.Contains(m.categories, k.id) {
				some++
			}
		}
	}
	want := !k.inAll
	row := ui.CheckboxBase(c.Key("cat-"+strconv.Itoa(k.id)), &k.inAll).Label(k.name).Height(44).Padding(0, 10).Gap(12).
		Radius(rowR).AlignItems(ui.Center).Disabled(a.libraryWriting)
	if row.Hovered() {
		row.Background(fillColor(t))
	}
	row.Children(func() {
		box := ui.Box(c).Size(20, 20).Radius(6).Center().Shrink(0)
		if k.inAll {
			box.Background(t.Text).TextColor(t.Background).Children(func() { ui.Icon(c, iconCheck).Size(12, 12) })
		} else {
			box.Border(1.5, t.TextMuted)
		}
		ui.Text(c, k.name).FontSize(fontBody).FontWeight(500).Grow(1).MinWidth(0).SingleLine()
		if busy {
			ui.Spinner(c).Size(14, 14).Opacity(0.6)
		}
		if some > 0 {
			ui.Text(c, strconv.Itoa(some)+" 部已在").FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0)
		}
	})
	// 勾选框自己会翻 inAll，那是这一帧的副本；真正的变化等服务端回来
	row.OnClick(func() { a.changeLibraryCategory(sh.ids, k.id, want) })
}

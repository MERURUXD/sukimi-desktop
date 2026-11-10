package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

var (
	iconUp     = lucide(`<path d="m18 15-6-6-6 6"/>`)
	iconRename = lucide(`<path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/>`)
)

// settingsDrafts 是设置页里还没提交的输入。写服务端是异步的，提交后先记下发出去的内容，
// 等写完再看服务端上有没有，有了才清空输入框，失败时字还在。
type settingsDrafts struct {
	newCat, newCatSent string
	newCatBefore       int // 提交前同名分类有几个，服务端可能允许重名
	renameID           int // 0 表示没在改名；默认分类的 id 也是 0，但它不能改
	rename             string
	renameSent         bool
	repo, repoSent     string
}

// categoryTabShown 时分类的结果在分栏里原地说，不在页顶再说一遍。
func (a *app) categoryTabShown() bool {
	return a.section == sectionSettings && a.settingsTab == "library"
}

// problemText 是要标红的结果：进行中和完成的不显示，留下来的都是要用户看的。
func problemText(s string) bool {
	return s != "" && !strings.HasPrefix(s, "正在") && !strings.HasSuffix(s, "完成")
}

func problemLine(c *ui.Context, s string, retry func()) {
	ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(8, 0, 0, 0).Label(s).Children(func() {
		ui.Text(c, s).FontSize(fontBody).TextColor(c.Theme().Danger).Wrap().Grow(1).MinWidth(0)
		if retry != nil {
			linkButton(c, "重试", retry)
		}
	})
}

// spinRight 给正在读写服务端的分组标题右边挂一个转圈。
func spinRight(c *ui.Context, busy bool) func() {
	if !busy {
		return nil
	}
	return func() { ui.Spinner(c).Size(12, 12).Opacity(0.6) }
}

func toolButton(c *ui.Context, key, label string, icon *ui.SVG, off bool, do func()) {
	b := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(label).Size(30, 30).Radius(15).Center().Shrink(0).Disabled(off).
		Children(func() {
			i := ui.Icon(c, icon).Size(14, 14).Opacity(0.75)
			if off {
				i.Opacity(0.25)
			}
		})
	if b.Hovered() && !off {
		b.Background(ui.RGBA(128, 128, 128, 0.2))
	}
	b.OnClick(do)
}

// solidButton 是一行里的主按钮（保存、删除），黑底白字或白底黑字，不用颜色。
func solidButton(c *ui.Context, label string, off bool, do func()) {
	t := c.Theme()
	ui.ButtonBase(c.Key("solid-"+label)).Label(label).Height(32).Padding(0, 16).Radius(16).Shrink(0).Background(t.Text).Disabled(off).
		Children(func() { ui.Text(c, label).FontSize(fontBody).FontWeight(600).TextColor(t.Background).SingleLine() }).
		OnClick(do)
}

func rowText(c *ui.Context, title, sub string, subColor ui.Color) {
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
		ui.Text(c, title).FontSize(fontBody).FontWeight(500).SingleLine()
		if sub != "" {
			ui.Text(c, sub).FontSize(fontSmall).TextColor(subColor).SingleLine()
		}
	})
}

// categorySettings 是「书库」分栏：分类按服务端的顺序列出来，默认分类和网页版书架只看不改。
// 顺序一次挪一格，不做拖动；改名和删除都在原地。
func (a *app) categorySettings(c *ui.Context) {
	if a.settingsFresh && a.categoryManager != nil {
		a.loadCategoryManager()
	}
	m := a.openCategoryManager()
	d := &a.drafts
	idle := m.action == categoryIdle
	busy := !idle || m.state.loading || a.libraryWriting
	if idle && d.renameSent {
		d.renameSent = false
		if k := m.find(d.renameID); k == nil || k.name == strings.TrimSpace(d.rename) {
			d.renameID = 0
		}
	}
	if idle && d.newCatSent != "" {
		if sameName(m.items, d.newCatSent) > d.newCatBefore {
			d.newCat = ""
		}
		d.newCatSent = ""
	}
	if d.renameID != 0 && m.find(d.renameID) == nil {
		d.renameID = 0
	}
	sectionHead(c, "分类", "", spinRight(c, busy && m.state.loaded)).Margin(30, 0, 6, 0)
	if m.state.loading && !m.state.loaded {
		ui.Spinner(c).Margin(12, 0)
	}
	if m.state.err != "" {
		problemLine(c, m.state.err, a.loadCategoryManager)
	}
	editable := m.visibleItems()
	for _, k := range m.items {
		pos := -1
		for i, e := range editable {
			if e.id == k.id {
				pos = i
			}
		}
		a.manageCategoryRow(c, m, k, pos, len(editable), busy)
	}
	if m.state.loaded {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(12, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key("new-cat"), &d.newCat).Label("新分类名").Placeholder("新分类名").Height(36).Radius(18).
				Grow(1).MinWidth(0).Disabled(busy).OnSubmit(a.submitNewCategory)
			softButton(c, "新建").Disabled(busy || strings.TrimSpace(d.newCat) == "").OnClick(a.submitNewCategory)
		})
	}
	if problemText(m.actionText) {
		problemLine(c, m.actionText, nil)
	}
}

func sameName(items []managedCategory, name string) int {
	n := 0
	for _, k := range items {
		if k.name == strings.TrimSpace(name) {
			n++
		}
	}
	return n
}

func (a *app) submitNewCategory() {
	d, m := &a.drafts, a.categoryManager
	if m == nil || strings.TrimSpace(d.newCat) == "" {
		return
	}
	d.newCatSent, d.newCatBefore = d.newCat, sameName(m.items, d.newCat)
	a.createCategory(d.newCat)
}

// manageCategoryRow 是一个分类。pos 是它在能改的分类里的位置，-1 表示默认分类或网页版书架这种固定的。
func (a *app) manageCategoryRow(c *ui.Context, m *categoryManager, k managedCategory, pos, total int, busy bool) {
	t := c.Theme()
	d := &a.drafts
	id := k.id
	row := ui.Row(c.Key("cat"+strconv.Itoa(id))).MinHeight(52).Padding(6, 10).Gap(8).Radius(rowR).AlignItems(ui.Center)
	show := row.Hovered() || row.FocusWithin()
	if show && pos >= 0 {
		row.Background(rowHover)
	}
	deleting := m.remove != nil && m.remove.id == id
	row.Children(func() {
		switch {
		case deleting:
			rowText(c, "删除「"+k.name+"」？", "里面的漫画回到「默认」", t.TextMuted)
			softButton(c, "取消").Disabled(!m.action.idle()).OnClick(a.cancelCategoryDeletion)
			solidButton(c, "删除", busy, a.confirmCategoryDeletion)
		case pos >= 0 && d.renameID == id:
			cancel := func() { d.renameID, d.renameSent = 0, false }
			save := func() {
				d.renameSent = true
				a.renameCategory(id, d.rename)
			}
			ui.TextInput(c.Key("rename"), &d.rename).Label("分类名").Height(36).Radius(18).Grow(1).MinWidth(0).AutoFocus().
				Disabled(busy).OnSubmit(save).OnShortcut(0, ui.KeyEscape, cancel)
			softButton(c, "取消").OnClick(cancel)
			solidButton(c, "保存", busy || strings.TrimSpace(d.rename) == "", save)
		default:
			inc := k.includeInUpdate != api.IncludeOrExcludeExclude
			meta := strconv.Itoa(k.count) + " 部"
			name := k.name
			switch {
			case k.isDefault:
				name = "默认"
			case pos < 0:
				// 网页版用来存书架的分类，在这里改了网页版会乱
				meta += " · 网页版书架"
			case !inc:
				meta += " · 不检查更新"
			}
			rowText(c, name, meta, t.TextMuted)
			if pos < 0 {
				return
			}
			if show {
				off := busy || m.remove != nil
				toolButton(c, "up", "把「"+k.name+"」往上挪", iconUp, off || pos == 0, func() { a.moveCategory(id, -1) })
				toolButton(c, "down", "把「"+k.name+"」往下挪", iconDown, off || pos == total-1, func() { a.moveCategory(id, 1) })
				toolButton(c, "rename", "给「"+k.name+"」改名", iconRename, off, func() {
					d.renameID, d.rename, d.renameSent = id, k.name, false
					m.actionText = ""
				})
				toolButton(c, "delete", "删除「"+k.name+"」", iconTrash, off, func() { a.requestCategoryDeletion(id) })
			}
			// 开关跟着服务端的值走，点了才写
			shown := inc
			ui.Switch(c.Key("inc"), &shown).Label("「"+k.name+"」检查更新").Margin(0, 0, 0, 6).
				Disabled(busy || m.remove != nil).OnClick(func() { a.toggleCategoryUpdate(id) })
		}
	})
}

func (a categoryAction) idle() bool { return a == categoryIdle }

// extensionSettings 是「来源与扩展」分栏：扩展仓库的列表、移除确认和添加。
func (a *app) extensionSettings(c *ui.Context) {
	t := c.Theme()
	if a.settingsFresh && a.extensionStores != nil {
		a.loadExtensionStores()
	}
	e := a.openExtensionStores()
	d := &a.drafts
	idle := e.action == extensionStoreIdle
	busy := !idle || e.state.loading || a.extensionBusy()
	if idle && d.repoSent != "" {
		if e.contains(strings.TrimSpace(d.repoSent)) {
			d.repo = ""
		}
		d.repoSent = ""
	}
	sectionHead(c, "扩展仓库", "", spinRight(c, !idle)).Margin(30, 0, 6, 0)
	settingHint(c, "只添加信任的仓库")
	if e.state.loading && !e.state.loaded {
		ui.Spinner(c).Margin(12, 0)
	}
	if e.state.err != "" {
		problemLine(c, e.state.err, a.loadExtensionStores)
	}
	ui.Column(c).Margin(6, 0, 0, 0).Children(func() {
		for _, s := range e.items {
			a.storeRow(c, e, s, busy)
		}
	})
	if e.state.loaded && len(e.items) == 0 {
		ui.Text(c, "还没添加仓库，「浏览 › 扩展」里将没有可装的扩展。").FontSize(fontBody).TextColor(t.TextMuted).Wrap().Margin(8, 0, 0, 0)
	}
	if e.state.loaded {
		add := func() {
			if strings.TrimSpace(d.repo) == "" {
				return
			}
			d.repoSent = d.repo
			a.addExtensionStore(d.repo)
		}
		label := "添加"
		if e.action == extensionStoreAdd {
			label = "正在添加…"
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(12, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key("repo"), &d.repo).Label("扩展仓库地址").Placeholder("仓库索引地址（index.min.json / repo.json）").
				Height(36).Radius(18).Grow(1).MinWidth(0).Disabled(busy).OnSubmit(add)
			glassButton(ui.ButtonBase(c.Key("add-repo")).Label("添加").Height(32).Padding(0, 16).Radius(16), t, false).Shrink(0).
				Disabled(busy || strings.TrimSpace(d.repo) == "").
				Children(func() { ui.Text(c, label).FontSize(fontBody).SingleLine() }).OnClick(add)
		})
	}
	if problemText(e.actionText) {
		problemLine(c, e.actionText, nil)
	}
}

func (a *app) storeRow(c *ui.Context, e *extensionStores, s extensionStore, busy bool) {
	t := c.Theme()
	name := s.name
	if name == "" {
		name = s.indexURL
	}
	removing := e.remove != nil && e.remove.indexURL == s.indexURL
	ui.Row(c.Key("repo-"+s.indexURL)).MinHeight(52).Padding(6, 10).Gap(8).Radius(rowR).AlignItems(ui.Center).Label(name).Children(func() {
		if removing {
			rowText(c, "移除「"+name+"」？", "已装的扩展不会卸载", t.TextMuted)
			softButton(c, "取消").Disabled(e.action != extensionStoreIdle).OnClick(a.cancelExtensionStoreRemoval)
			solidButton(c, "移除", busy, a.confirmExtensionStoreRemoval)
			return
		}
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, name).FontSize(fontBody).FontWeight(500).SingleLine().Shrink(1).MinWidth(0)
				if s.legacy {
					ui.Box(c).Height(18).Padding(0, 7).Radius(9).Center().Shrink(0).Background(fillColor(t)).Children(func() {
						ui.Text(c, "旧格式").FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted)
					})
				}
			})
			ui.Text(c, s.indexURL).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
		})
		toolButton(c, "remove", "移除仓库「"+name+"」", iconClose, busy || e.remove != nil, func() { a.requestExtensionStoreRemoval(s.indexURL) })
	})
}

// trackingSettings 是「追踪」分栏：只看服务端上各追踪网站的登录状态。桌面端先不做登录，去网页版登。
func (a *app) trackingSettings(c *ui.Context) {
	t := c.Theme()
	tr := a.trackingData()
	if a.settingsFresh || !tr.loaded && !tr.loading && tr.message == "" {
		a.loadTrackers()
	}
	sectionHead(c, "追踪网站", "", spinRight(c, tr.loading && tr.loaded)).Margin(30, 0, 6, 0)
	settingHint(c, "在网页版登录后这里会自动显示")
	if tr.message != "" {
		problemLine(c, "读不到追踪服务："+strings.TrimPrefix(tr.message, "追踪网站没载入："), a.loadTrackers)
		return
	}
	if tr.loading && !tr.loaded {
		ui.Spinner(c).Margin(12, 0)
		return
	}
	ui.Column(c).Margin(6, 0, 0, 0).Children(func() {
		for _, k := range tr.trackers {
			state, color := "已登录", t.TextMuted
			switch {
			case k.IsTokenExpired:
				state, color = "登录已过期，到网页版重新登录", t.Danger
			case !k.IsLoggedIn:
				state = "未登录，到网页版登录"
			}
			row := ui.Row(c.Key("tracker"+strconv.Itoa(k.Id))).MinHeight(52).Padding(6, 10).Gap(12).AlignItems(ui.Center).
				Label(k.Name + "：" + state)
			if !k.IsLoggedIn && !k.IsTokenExpired {
				row.Opacity(0.55)
			}
			row.Children(func() {
				trackerBadge(c, k.Name, 30)
				rowText(c, k.Name, state, color)
			})
		}
	})
}

package main

import (
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 异步提交后暂存已发内容，待服务端确认写回后再清空输入，失败时保留草稿。
type settingsDrafts struct {
	newCat, newCatSent string
	newCatBefore       int // 提交前同名分类有几个，服务端可能允许重名
	renameID           int // 0 表示没在改名；默认分类的 id 也是 0，但它不能改
	rename             string
	renameSent         bool
	repo, repoSent     string
	repoKey            string // 仓库公钥，仅 Shiki
}

// categoryTabShown 时分类的结果在分栏里原地说，不在页顶再说一遍。
func (a *app) categoryTabShown() bool {
	return a.section == sectionSettings && a.settingsTab == "library"
}

func toolButton(key, label string, icon *ui.SVG, off bool, do func()) {
	// TODO(mygo 1.0): kitIconButton no longer takes a context: give the key to the element it makes with .Key
	kitIconButton(label, icon, kitButtonOpts{
		Variant:  btnGhost,
		Size:     sizeSM,
		Disabled: off,
	}).OnClick(do)
}

func settingsSolidButton(key, label string, off bool, do func()) {
	// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
	kitButton(label, kitButtonOpts{
		Variant:  btnPrimary,
		Size:     sizeSM,
		Disabled: off,
	}).Style(style.Padding(0, 16)).OnClick(do)
}

func rowText(title, sub string, subColor style.Color) {
	ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(3)).Children(func() {
		ui.Text(title).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
		if sub != "" {
			ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(subColor), style.SingleLine(true))
		}
	})
}

func (a *app) categorySettings() {
	unported("settingsmore.go:app.categorySettings")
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

func (a *app) manageCategoryRow(m *categoryManager, k managedCategory, pos, total int, busy bool) {
	unported("settingsmore.go:app.manageCategoryRow")
}

func (a categoryAction) idle() bool { return a == categoryIdle }

func (a *app) extensionSettings() {
	unported("settingsmore.go:app.extensionSettings")
}

func (a *app) storeRow(e *extensionStores, s extensionStore, busy bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := c.Theme()
	name := s.name
	if name == "" {
		name = s.indexURL
	}
	removing := e.remove != nil && e.remove.indexURL == s.indexURL
	// TODO(mygo 1.0): settingsListTile no longer takes a context: give the key to the element it makes with .Key
	settingsListTile().Label(name).Children(func() {
		ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
			if removing {
				rowText(m.SettingsRemoveExtensionPrompt(name), m.SettingsRemoveExtensionHint(), style.Palette.TextMuted)
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(m.CommonCancel()).Disabled(e.action != extensionStoreIdle).OnClick(a.cancelExtensionStoreRemoval)
				settingsSolidButton("settings-extension-remove-confirm", m.SettingsRemove(), busy, a.confirmExtensionStoreRemoval)
				return
			}
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
					if s.legacy {
						ui.Box().Style(style.Height(18), style.Padding(0, 7), style.Radius(9), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(fillColor(t))).Children(func() {
							ui.Text(m.SettingsExtensionLegacy()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
						})
					}
				})
				ui.Text(s.indexURL).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			})
			toolButton("remove", m.SettingsRemoveExtensionTooltip(name), iconClose, busy || e.remove != nil, func() { a.requestExtensionStoreRemoval(s.indexURL) })
		})
	})
}

func (a *app) trackingSettings() {
	unported("settingsmore.go:app.trackingSettings")
}

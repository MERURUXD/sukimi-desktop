package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// downloadSettingsView 是「下载」分栏。离线阅读那组还没做（本机缓存另做），下面接服务端的下载设置。
// 读写都走 download_settings.go：它一次只写一组，写完以服务端读回的为准。
func (a *app) downloadSettingsView(c *ui.Context) {
	sectionHead(c, "离线阅读", "", nil).Margin(30, 0, 6, 0)
	for _, r := range [][2]string{
		{"保存位置", `默认 %LOCALAPPDATA%\Sukimi`},
		{"占用上限", "超过时先删最早读完的"},
		{"读完后自动删除", "读完过几天删掉本机的离线副本"},
	} {
		settingRow(c, r[0], r[1], func() {
			softButton(c, "还没做").OnClick(func() { todo(c, "离线阅读的"+r[0]) })
		})
	}

	s := a.downloadSettings
	if s == nil || a.settingsFresh && !s.loading && !s.saving {
		s = a.loadDownloadSettings()
	}
	if s == nil {
		return
	}
	if s.loading && s.global == nil && s.personal == nil {
		sectionHead(c, "服务端下载", "", nil).Margin(30, 0, 6, 0)
		ui.Spinner(c).Margin(12, 0)
		return
	}
	if s.accountErr != nil {
		sectionHead(c, "服务端下载", "", nil).Margin(30, 0, 6, 0)
		problemLine(c, s.accountErr.Error(), func() { a.loadDownloadSettings() })
		return
	}
	busy := s.loading || s.saving
	head := func(title string, shared bool) {
		sectionHead(c, title, "", spinRight(c, s.saving && a.dlSaving == title)).Margin(30, 0, 6, 0)
		if shared {
			sharedNote(c, s.access.Legacy, s.access.CanManageGlobal)
		} else {
			personalNote(c, s.access.Legacy)
		}
		if s.saveErr != nil && !s.saving && a.dlSaving == title {
			saveProblem(c, "保存失败："+s.saveErr.Error(), func() {
				if err := a.retryDownloadSettingsSave(); err != nil {
					c.Toast(err.Error())
				}
			})
		}
	}
	saveG := func(group string, p api.GlobalDownloadSettingsPatch) error {
		a.dlSaving = group
		return a.saveGlobalDownloadSettings(p)
	}
	saveP := func(group string, p api.PersonalDownloadSettingsPatch) error {
		a.dlSaving = group
		return a.savePersonalDownloadSettings(p)
	}
	toast := func(err error) {
		if err != nil {
			c.Toast(err.Error())
		}
	}

	// 普通账号读不到共用的下载设置（服务端不给），只留说明
	ui.Row(c).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() { head("服务端下载", true) })
		softButton(c, "查看下载队列").Margin(30, 0, 0, 0).OnClick(func() { a.section = sectionDownload })
	})
	g := s.global
	if g == nil && s.globalErr != nil {
		problemLine(c, s.globalErr.Error(), func() { a.loadDownloadSettings() })
	}
	if g != nil {
		off := busy || !s.access.CanManageGlobal
		a.settingText(c, "dl-path", "下载目录", "服务端电脑上的路径，留空用数据目录下的 downloads", g.Path,
			textOpts{wide: true, placeholder: "默认", off: off}, func(v string) error {
				return saveG("服务端下载", api.GlobalDownloadSettingsPatch{Path: &v})
			})
		if settingSwitch(c, "存成 CBZ 压缩包", "每话打包成一个 .cbz 文件，方便导入别的阅读器", g.CBZ, off) {
			v := !g.CBZ
			toast(saveG("服务端下载", api.GlobalDownloadSettingsPatch{CBZ: &v}))
		}
	}

	p := s.personal
	if p == nil {
		if s.personalErr != nil {
			sectionHead(c, "自动下载新章节", "", nil).Margin(30, 0, 6, 0)
			problemLine(c, s.personalErr.Error(), func() { a.loadDownloadSettings() })
		}
	} else {
		const auto = "自动下载新章节"
		head(auto, false)
		if settingSwitch(c, "自动下载新章节", "检查更新发现新章节时自动下载", p.Auto, busy) {
			v := !p.Auto
			toast(saveP(auto, api.PersonalDownloadSettingsPatch{Auto: &v}))
		}
		a.settingText(c, "dl-limit", "每部最多自动下载", "一次发现多话时的上限，0 为不限", strconv.Itoa(p.Limit),
			textOpts{number: true, unit: "话", off: busy || !p.Auto}, func(v string) error {
				n, err := parseCount(v, "上限")
				if err != nil {
					return err
				}
				return saveP(auto, api.PersonalDownloadSettingsPatch{Limit: &n})
			})
		if settingSwitch(c, "跳过有未读章节的漫画", "", p.SkipUnread, busy || !p.Auto) {
			v := !p.SkipUnread
			toast(saveP(auto, api.PersonalDownloadSettingsPatch{SkipUnread: &v}))
		}
		if settingSwitch(c, "忽略重新上传的章节", "", p.IgnoreReuploads, busy || !p.Auto) {
			v := !p.IgnoreReuploads
			toast(saveP(auto, api.PersonalDownloadSettingsPatch{IgnoreReuploads: &v}))
		}
	}

	if g != nil {
		const title = "下载时转换图片"
		head(title, true)
		a.conversionRules(c, "dlconv", "写进磁盘时转换", g.Conversions, busy || !s.access.CanManageGlobal, func(rules []api.DownloadConversion) {
			toast(saveG(title, api.GlobalDownloadSettingsPatch{Conversions: &rules}))
		})
	}
	if p != nil {
		const title = "阅读时转换图片"
		head(title, false)
		a.conversionRules(c, "serveconv", "读的时候实时转，不改已下载的文件", p.Conversions, busy, func(rules []api.DownloadConversion) {
			toast(saveP(title, api.PersonalDownloadSettingsPatch{Conversions: &rules}))
		})
	}
}

// 源格式和目标格式，取值照 download_settings.go 的 prepareDownloadRules。
var (
	convSources = [][2]string{{"image/png", "PNG"}, {"image/jpeg", "JPEG"}, {"image/webp", "WebP"}, {"image/avif", "AVIF"},
		{"image/heif", "HEIF"}, {"image/gif", "GIF"}, {"default", "其他所有格式"}}
	convTargets = [][2]string{{"image/jpeg", "JPEG"}, {"image/png", "PNG"}, {"image/webp", "WebP"}}
)

func formatName(opts [][2]string, mime string) string {
	for _, o := range opts {
		if o[0] == mime {
			return o[1]
		}
	}
	return strings.TrimPrefix(mime, "image/")
}

// conversionRules 一条规则一行：左边源格式，右边目标格式、质量和删除。改哪一处都把整份规则交上去。
// 服务端规则带超时、请求头这类高级选项时，这里只看不改，免得把它们抹掉。
func (a *app) conversionRules(c *ui.Context, key, hint string, list api.DownloadConversionList, off bool, save func([]api.DownloadConversion)) {
	t := c.Theme()
	if list.HasAdvancedOptions {
		settingHint(c, "有规则带超时或请求头等高级选项，这里只看不改，请到网页版修改。")
		off = true
	}
	if len(list.Rules) == 0 {
		settingHint(c, "现在不转换，图片保持来源给的格式")
	}
	with := func(i int, edit func(*api.DownloadConversion)) []api.DownloadConversion {
		rules := cloneDownloadRules(list.Rules)
		if edit == nil {
			return append(rules[:i], rules[i+1:]...)
		}
		edit(&rules[i])
		return rules
	}
	for i, r := range list.Rules {
		rk := key + "-" + r.MIMEType
		src := formatName(convSources, r.MIMEType)
		settingRow(c, src, hint, func() {
			ui.Row(c.Key(rk)).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, "转成").FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0)
				a.formatPick(c, rk+"-to", src+" 转成的格式", formatName(convTargets, r.Target), off, func() []menuItem {
					items := make([]menuItem, 0, len(convTargets))
					for _, o := range convTargets {
						l := o[1]
						if o[0] == r.Target {
							l = "✓ " + l
						}
						items = append(items, menuItem{label: l, do: func() {
							if o[0] != r.Target {
								save(with(i, func(x *api.DownloadConversion) { x.Target = o[0] }))
							}
						}})
					}
					return items
				})
				if r.Target != "image/png" { // PNG 无损，没有质量可调
					q := ""
					if r.Quality != nil {
						q = strconv.Itoa(int(*r.Quality*100 + 0.5))
					}
					d := a.draftText(rk+"-q", q)
					commit := func() {
						if off || d.text == d.base {
							return
						}
						v := strings.TrimSpace(d.text)
						var qv *float64
						if v != "" {
							n, err := strconv.Atoi(v)
							if err != nil || n < 1 || n > 100 {
								c.Toast("质量要填 1 到 100，留空用默认")
								return
							}
							f := float64(n) / 100
							qv = &f
						}
						save(with(i, func(x *api.DownloadConversion) { x.Quality = qv }))
					}
					in := ui.TextInput(c.Key("q"), &d.text).Label(src + " 转换质量").Placeholder("默认").Width(64).Height(32).Radius(16).
						FontSize(fontBody).Disabled(off).OnSubmit(commit)
					if off {
						in.Opacity(0.45)
					}
					ui.Text(c, "%").FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0)
					if d.text != d.base && !off {
						solidButton(c, "保存", false, commit)
					}
				}
				toolButton(c, "del", "删除「"+src+"」这条转换", iconTrash, off, func() { save(with(i, nil)) })
			})
		})
	}
	if off {
		return
	}
	var left [][2]string
	for _, o := range convSources {
		used := false
		for _, r := range list.Rules {
			used = used || r.MIMEType == o[0]
		}
		if !used {
			left = append(left, o)
		}
	}
	if len(left) == 0 {
		return
	}
	add := ui.ButtonBase(c.Key(key+"-add")).Label("添加一种源格式…").Height(32).Padding(0, 14).Gap(6).Radius(16).
		AlignItems(ui.Center).AlignSelf(ui.Start).Margin(6, 0, 0, 0).Children(func() {
		ui.Icon(c, iconPlus).Size(14, 14).Opacity(0.75)
		ui.Text(c, "添加一种源格式…").FontSize(fontBody).SingleLine()
	})
	if add.Hovered() {
		add.Background(fillColor(t))
	}
	if add.Clicked() {
		items := make([]menuItem, 0, len(left))
		for _, o := range left {
			items = append(items, menuItem{label: o[1], do: func() {
				// 新加的默认转 WebP、质量用默认，和网页版一致
				save(append(cloneDownloadRules(list.Rules), api.DownloadConversion{MIMEType: o[0], Target: "image/webp"}))
			}})
		}
		a.openMenuBelow(add, key+"-add", "添加一种源格式", items)
	}
}

// formatPick 是转换规则里的格式下拉，样子和 settingPick 的一样，只是不占一整行。
func (a *app) formatPick(c *ui.Context, key, label, shown string, off bool, items func() []menuItem) {
	t := c.Theme()
	b := glassButton(ui.ButtonBase(c.Key(key)).Label(label+"："+shown).Height(32).Padding(0, 10, 0, 14).Gap(6).Radius(16).Shrink(0).
		AlignItems(ui.Center), t, false).Disabled(off).Children(func() {
		ui.Text(c, shown).FontSize(fontBody).SingleLine()
		ui.Icon(c, iconChevronDown).Size(12, 12).Opacity(0.7)
	})
	if off {
		b.Opacity(0.45)
	}
	if b.Clicked() && !off {
		a.openMenuBelow(b, key, label, items())
	}
}

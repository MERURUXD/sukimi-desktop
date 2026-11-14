package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// 自建标签：和网页版共用服务端全局元数据，一部作品一个键，规则见 internal/marks/tags.go。
// 详情页的标签行显示合并后的标签，点「编辑标签」改；书库搜索和筛选也用合并后的；
// 设置 › 书库里统一改名、合并或删除自己加的标签。

var iconPencil = lucide(`<path d="M21.2 6.8a2.8 2.8 0 0 0-4-4L3.8 16.2a2 2 0 0 0-.5.8l-1.3 4.4a.5.5 0 0 0 .6.6l4.4-1.3a2 2 0 0 0 .8-.5z"/><path d="m15 5 4 4"/>`)

// tagSuggestMax 是「用过的标签」最多列几个，再多就靠输入筛。
const tagSuggestMax = 12

// tagEdits 是当前账号所有作品的标签改动，没读到时是空的。跟着 markState.rev 重算。
func (a *app) tagEdits() map[int]marks.TagEdit {
	m := &a.marks
	if m.tags != nil && m.tagsRev == m.rev {
		return m.tags
	}
	m.tags, m.tagsRev = map[int]marks.TagEdit{}, m.rev
	if m.user != nil {
		m.tags = marks.ParseTags(*m.user, m.values)
	}
	return m.tags
}

func (a *app) tagEdit(id int) marks.TagEdit { return a.tagEdits()[id] }

// shownTags 是一部作品显示的标签：来源标签去掉隐藏的，再加自己加的。标签还没读到时只有来源标签。
func (a *app) shownTags(id int, genre []string) []string {
	return marks.TagsOf(genre, a.tagEdit(id))
}

// indexTags 把合并后的标签放进书库作品的搜索文本里：原名和归一后的名字都能搜到，隐藏的来源标签不参与。
// 书库或标签变了时调；改了 search 要让书库重算。
func (a *app) indexTags() {
	edits := a.tagEdits()
	// 稍后再看里不在书库的那几部也用同一套搜索和筛选
	for _, m := range append(slices.Clone(a.mangas), a.laterList.items...) {
		e := edits[m.id]
		parts := append([]string{m.title, m.author, m.sourceName}, marks.TagsOf(m.genre, e)...)
		m.filterTags = marks.FilterTags(m.genre, e)
		parts = append(parts, m.filterTags...)
		m.search = strings.ToLower(strings.Join(parts, "\n"))
	}
	a.libraryRev++
}

// tagWrite 是排队等发的一批标签写入：键 → 新值，nil 是删。
type tagWrite map[string]*string

// saveTags 写一批作品的标签：作品 id → 新的值（"" 是删键）。先改本机再按顺序发请求：
// 连点几下时下一次读到的已经是上一次的结果，请求也不会后发先至把新值盖回旧值。失败时重读，纠正本机。
func (a *app) saveTags(changes map[int]string) {
	m := &a.marks
	if m.user == nil || !a.marksReady(marks.Tags) || len(changes) == 0 {
		return
	}
	w := tagWrite{}
	m.seq++
	if m.values == nil {
		m.values = map[string]string{}
	}
	if m.wrote == nil {
		m.wrote = map[string]int{}
	}
	if m.inflight == nil {
		m.inflight = map[string]int{}
	}
	for id, v := range changes {
		key := marks.Key(marks.Tags, *m.user, id)
		m.wrote[key] = m.seq
		m.inflight[key]++
		if v == "" {
			delete(m.values, key)
			w[key] = nil
		} else {
			m.values[key] = v
			w[key] = &v
		}
	}
	m.rev++
	a.marksChanged(marks.Tags, false)
	a.tagQueue = append(a.tagQueue, w)
	a.message = ""
	a.flushTags()
}

// flushTags 一次只发一批，发完再发下一批。
func (a *app) flushTags() {
	if a.tagBusy || len(a.tagQueue) == 0 {
		return
	}
	w := a.tagQueue[0]
	a.tagQueue = a.tagQueue[1:]
	a.tagBusy = true
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		var set []api.MetaInput
		var drop []string
		for _, key := range slices.Sorted(func(yield func(string) bool) {
			for k := range w {
				if !yield(k) {
					return
				}
			}
		}) {
			if v := w[key]; v != nil {
				set = append(set, api.MetaInput{Key: key, Value: *v})
			} else {
				drop = append(drop, key)
			}
		}
		var err error
		switch {
		case len(set) == 1:
			_, err = api.SetGlobalMeta(ctx, s, set[0].Key, set[0].Value)
		case len(set) > 1:
			_, err = api.SetGlobalMetas(ctx, s, set)
		}
		if err == nil && len(drop) > 0 {
			_, err = api.DeleteGlobalMetas(ctx, s, drop)
		}
		return func() {
			a.tagBusy = false
			// 写完了：之前发出的重读不能再拿旧值盖它，之后发出的照常以服务端为准
			m := &a.marks
			m.seq++
			if m.wrote == nil { // 写的途中换了会话，markState 已经清空
				m.wrote = map[string]int{}
			}
			for key := range w {
				if m.inflight[key] > 1 {
					m.inflight[key]--
				} else {
					delete(m.inflight, key)
				}
				m.wrote[key] = m.seq
			}
			if err != nil {
				a.message = "保存标签失败：" + err.Error()
				a.loadMarks(marks.Tags)
			}
			a.flushTags()
		}
	})
}

// editTags 改一部作品的标签。
func (a *app) editTags(id int, change func(marks.TagEdit) marks.TagEdit) {
	old := a.tagEdit(id)
	if v := marks.SerializeTags(change(old)); v != marks.SerializeTags(old) {
		a.saveTags(map[int]string{id: v})
	}
}

// tagEditor 是详情页「编辑标签」的状态。
type tagEditor struct {
	open  bool
	input string
}

// tagSheet 是详情页的标签编辑面板：来源标签点一下隐藏或恢复，自己的标签可加可删，每次改动立即保存。
func (a *app) tagSheet(c *ui.Context, d *detail) {
	t := c.Theme()
	ui.DialogBase(c, &d.tags.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(460).MaxHeight(560).Padding(20, 20, 24, 24).Gap(18).Radius(sheetR)).Label("编辑标签")
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "编辑标签").FontSize(fontTitle).Bold().Grow(1).MinWidth(0)
			close := glassButton(ui.ButtonBase(c).Label("关闭编辑标签").Size(30, 30).Radius(15).Center(), t, false).
				Children(func() { ui.Icon(c, iconClose).Size(12, 12) })
			if close.Clicked() {
				d.tags.open = false
			}
		})
		if !a.marksReady(marks.Tags) {
			msg := "正在加载标签…"
			if l := a.marks.loads[marks.Tags]; l != nil && l.err != "" && !l.busy || a.marks.noUser {
				msg = "标签加载失败，关掉再打开会重试"
			}
			ui.Text(c, msg).FontSize(fontBody).TextColor(t.TextMuted)
			return
		}
		id := d.m.id
		edit := a.tagEdit(id)
		source, _ := marks.SourceTags(d.genres, marks.TagEdit{})
		ui.Scroll(c).Shrink(1).Children(func() {
			ui.Column(c).Gap(18).Children(func() {
				if len(source) > 0 {
					tagGroup(c, "来源标签", "点一下隐藏", func() {
						for _, name := range source {
							off := slices.ContainsFunc(edit.Hide, func(x string) bool { return strings.EqualFold(x, name) })
							label := "隐藏来源标签「" + name + "」"
							if off {
								label = "恢复来源标签「" + name + "」"
							}
							if tagChip(c, "src"+name, name, label, off, !off).Clicked() {
								a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.HideSource(e, name, !off) })
							}
						}
					})
				}
				tagGroup(c, "我的标签", "", func() {
					if len(edit.Add) == 0 {
						ui.Text(c, "还没有自己加的标签").FontSize(fontBody).TextColor(t.TextMuted)
					}
					for _, name := range edit.Add {
						if tagChip(c, "mine"+name, name, "移除标签「"+name+"」", false, true).Clicked() {
							a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.RemoveTag(e, name) })
						}
					}
				})
				add := func(name string) {
					a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, name) })
					d.tags.input = ""
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c.Key("newtag"), &d.tags.input).Label("添加标签").Placeholder("添加标签").Grow(1).MinWidth(0).
						Height(36).Radius(18).FontSize(fontBody).OnSubmit(func() {
						if marks.CleanTag(d.tags.input) != "" {
							add(d.tags.input)
						}
					})
					b := softButton(c, "添加")
					if marks.CleanTag(d.tags.input) == "" {
						b.Disabled(true).Opacity(0.4)
					} else if b.Clicked() {
						add(d.tags.input)
					}
				})
				q := strings.ToLower(marks.CleanTag(d.tags.input))
				var suggest []string
				for _, u := range marks.TagUsage(a.tagEdits()) {
					if len(suggest) < tagSuggestMax && !marks.HasTag(d.genres, edit, u.Name) && (q == "" || strings.Contains(strings.ToLower(u.Name), q)) {
						suggest = append(suggest, u.Name)
					}
				}
				if len(suggest) > 0 {
					tagGroup(c, "用过的标签", "", func() {
						for _, name := range suggest {
							if tagChip(c, "use"+name, "+ "+name, "把「"+name+"」加入我的标签", false, false).Clicked() {
								add(name)
							}
						}
					})
				}
			})
		})
	})
}

// tagGroup 是面板里的一组标签：标题、右边的小字提示、能换行的胶囊。
func tagGroup(c *ui.Context, title, hint string, body func()) {
	t := c.Theme()
	ui.Column(c.Key(title)).Gap(10).Children(func() {
		ui.Row(c).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, title).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted).Grow(1)
			if hint != "" {
				ui.Text(c, hint).FontSize(fontSmall).TextColor(t.TextMuted).Opacity(0.7)
			}
		})
		ui.Row(c).Gap(6).Wrap().Children(body)
	})
}

// tagChip 是标签胶囊：off 是被隐藏的来源标签（带划掉的眼睛、字变淡），strong 是实底。
func tagChip(c *ui.Context, key, text, label string, off, strong bool) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(key)).Label(label).Height(30).Padding(0, 12).Gap(5).Radius(15).AlignItems(ui.Center)
	bg := ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	if strong {
		bg = ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.32, 0.18))
	}
	if b.Hovered() {
		bg = ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.42, 0.26))
	}
	b.Background(bg).Children(func() {
		if off {
			ui.Icon(c, iconEyeOff).Size(12, 12).Opacity(0.7)
		}
		txt := ui.Text(c, text).FontSize(fontBody).SingleLine()
		if off {
			txt.TextColor(t.TextMuted)
		}
		if strong && strings.HasPrefix(key, "mine") {
			ui.Icon(c, iconClose).Size(9, 9).Opacity(0.6) // 自己的标签点了是移除
		}
	})
	return b
}

// tagManager 是设置 › 书库里的「标签」：自己加过的标签和各用在几部上，可以统一改名（改成已有的就合并）或从所有作品删除。
// 来源标签按作品隐藏，不在这里管；新加标签在详情页。
func (a *app) tagManager(c *ui.Context) {
	t := c.Theme()
	if a.settingsFresh {
		a.loadMarks(marks.Tags) // 网页版那边改过的，进来时取到
	}
	sectionHead(c, "标签", "统一改名或删除自己加的标签；改成已有的名字会合并", nil).Margin(30, 0, 6, 0)
	if !a.marksReady(marks.Tags) {
		msg := "正在加载标签…"
		if a.marks.noUser {
			msg = "取不到当前账号，标签用不了"
		}
		settingHint(c, msg).Margin(8, 0, 0, 0)
		return
	}
	usage := marks.TagUsage(a.tagEdits())
	if len(usage) == 0 {
		settingHint(c, "还没有自己加的标签。在作品详情页的标签行可以添加。").Margin(8, 0, 0, 0)
		return
	}
	tm := &a.tagManage
	for _, u := range usage {
		name := u.Name
		ui.Row(c.Key("tag" + name)).Height(52).Gap(8).AlignItems(ui.Center).Children(func() {
			if tm.editing == name {
				commit := func() {
					to := marks.CleanTag(tm.text)
					tm.editing = ""
					if to == "" || to == name {
						return
					}
					a.saveTags(marks.ChangedTags(a.tagEdits(), func(e marks.TagEdit) marks.TagEdit { return marks.RenameTag(e, name, to) }))
				}
				ui.TextInput(c.Key("rename"), &tm.text).Label("重命名标签「" + name + "」").AutoFocus().Grow(1).MinWidth(0).
					Height(34).Radius(17).FontSize(fontBody).OnSubmit(commit)
				if softButton(c, "保存").Clicked() {
					commit()
				}
				if softButton(c, "取消").Clicked() {
					tm.editing = ""
				}
				return
			}
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, name).FontSize(fontBody).FontWeight(600).SingleLine()
				ui.Text(c, strconv.Itoa(u.Count)+" 部").FontSize(fontSmall).TextColor(t.TextMuted)
			})
			if iconPill(c.Key("edit"), "重命名标签「"+name+"」", iconPencil).Clicked() {
				tm.editing, tm.text, tm.confirm = name, name, ""
			}
			del := "删除"
			if tm.confirm == name {
				del = "再点一次删除"
			}
			b := softButton(c, del).Label("从所有作品删除标签「" + name + "」")
			if tm.confirm == name {
				b.TextColor(dangerText(t))
			}
			if b.Clicked() {
				if tm.confirm != name {
					tm.confirm = name
					return
				}
				tm.confirm = ""
				a.saveTags(marks.ChangedTags(a.tagEdits(), func(e marks.TagEdit) marks.TagEdit { return marks.RemoveTag(e, name) }))
			}
		})
	}
}

// tagManage 是设置里标签管理的状态：正在改名的、等再点一次确认删除的。
type tagManage struct {
	editing, text, confirm string
}

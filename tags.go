package main

import (
	"errors"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 自建标签按作品存服务端全局元数据（与网页版互通，规则见 internal/marks/tags.go）。

var iconPencil = lucide(`<path d="M21.2 6.8a2.8 2.8 0 0 0-4-4L3.8 16.2a2 2 0 0 0-.5.8l-1.3 4.4a.5.5 0 0 0 .6.6l4.4-1.3a2 2 0 0 0 .8-.5z"/><path d="m15 5 4 4"/>`)

const tagSuggestMax = 12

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

func (a *app) shownTags(id int, genre []string) []string {
	return marks.TagsOf(genre, a.tagEdit(id))
}

// 将可见来源标签与自建标签（含归一名称）写入 search；隐藏来源标签不参与。
func (a *app) indexTags() {
	edits := a.tagEdits()
	index := func(m *manga) []string {
		e := edits[m.id]
		originals := marks.TagsOf(m.genre, e)
		parts := append([]string{m.title, m.author, m.sourceName}, originals...)
		m.filterTags = marks.FilterTags(m.genre, e)
		parts = append(parts, m.filterTags...)
		m.search = strings.ToLower(strings.Join(parts, "\n"))
		return originals
	}
	a.tagOriginals = make(map[string]bool)
	for _, m := range a.mangas {
		for _, name := range index(m) {
			if shelfGenreMessages[name] != nil {
				a.tagOriginals[name] = true
			}
		}
	}
	// 稍后再看里不在书库的那几部也用同一套搜索和筛选
	for _, m := range a.laterList.items {
		index(m)
	}
	a.libraryRev++
}

// nil 值表示删除该键。
type tagWrite map[string]*string

// 乐观更新本机后入队串行发送，防止连续点击时读取旧值或请求乱序覆盖；失败则重读服务端纠正。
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
	a.flushTags()
}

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
		// 写与删是两个独立请求，各记各的失败：一半失败时只纠正失败的那一半
		written, removed := make(tagWrite), make(tagWrite)
		var err error
		if len(set) > 0 {
			var writeErr error
			switch {
			case len(set) == 1:
				_, writeErr = api.SetGlobalMeta(ctx, s, set[0].Key, set[0].Value)
			default:
				_, writeErr = api.SetGlobalMetas(ctx, s, set)
			}
			if writeErr != nil {
				err = writeErr
				for _, item := range set {
					written[item.Key] = w[item.Key]
				}
			}
		}
		if len(drop) > 0 {
			if _, dropErr := api.DeleteGlobalMetas(ctx, s, drop); dropErr != nil {
				err = errors.Join(err, dropErr)
				for _, key := range drop {
					removed[key] = nil
				}
			}
		}
		return func() {
			a.tagBusy = false
			// 写完了：之前发出的重读不能再拿旧值盖它，之后发出的照常以服务端为准
			m := &a.marks
			m.seq++
			if m.wrote == nil { // 写入途中切换了会话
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
				a.fail(a.messages().LibrarySaveTagsFailed(errorDetail(a.messages(), err)))
				// 失败的键撤掉「刚写过」的记号，重读才会用服务端的值纠正乐观更新
				failed := w
				if len(written)+len(removed) > 0 && len(written)+len(removed) < len(w) {
					failed = make(tagWrite, len(written)+len(removed))
					for key := range written {
						failed[key] = w[key]
					}
					for key := range removed {
						failed[key] = nil
					}
				}
				for key := range failed {
					if m.inflight[key] == 0 {
						delete(m.wrote, key)
					}
				}
				a.rereadMarkKeys(marks.Tags, slices.Sorted(func(yield func(string) bool) {
					for key := range failed {
						if !yield(key) {
							return
						}
					}
				}))
			}
			a.flushTags()
		}
	})
}

func (a *app) editTags(id int, change func(marks.TagEdit) marks.TagEdit) {
	old := a.tagEdit(id)
	if v := marks.SerializeTags(change(old)); v != marks.SerializeTags(old) {
		a.saveTags(map[int]string{id: v})
	}
}

type tagEditor struct {
	open  bool
	input string
}

func (a *app) tagSheet(c *ui.Context, d *detail) {
	t := c.Theme()
	m := locales.In(c.Locale())
	ui.DialogBase(c, &d.tags.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(460).MaxHeight(560).Padding(20, 20, 24, 24).Gap(18).Radius(sheetR)).Label(m.LibraryEditTags())
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.LibraryEditTags()).FontSize(fontTitle).Bold().Grow(1).MinWidth(0)
			close := glassButton(ui.ButtonBase(c).Label(m.LibraryCloseTagEditor()).Size(30, 30).Radius(15).Center(), t, false).
				Children(func() { ui.Icon(c, iconClose).Size(12, 12) })
			if close.Clicked() {
				d.tags.open = false
			}
		})
		if !a.marksReady(marks.Tags) {
			msg := m.LibraryLoadingTags()
			if l := a.marks.loads[marks.Tags]; l != nil && l.err != "" && !l.busy || a.marks.noUser {
				msg = m.LibraryTagsLoadFailed()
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
					tagGroup(c, m.LibrarySourceTags(), m.LibraryTapToHide(), func() {
						for _, name := range source {
							off := slices.ContainsFunc(edit.Hide, func(x string) bool { return strings.EqualFold(x, name) })
							label := m.LibraryHideSourceTag(name)
							if off {
								label = m.LibraryRestoreSourceTag(name)
							}
							if tagChip(c, "src"+name, name, label, off, !off).Clicked() {
								a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.HideSource(e, name, !off) })
							}
						}
					})
				}
				tagGroup(c, m.LibraryMyTags(), "", func() {
					if len(edit.Add) == 0 {
						ui.Text(c, m.LibraryNoCustomTags()).FontSize(fontBody).TextColor(t.TextMuted)
					}
					for _, name := range edit.Add {
						if tagChip(c, "mine"+name, name, m.LibraryRemoveTag(name), false, true).Clicked() {
							a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.RemoveTag(e, name) })
						}
					}
				})
				add := func(name string) {
					a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, name) })
					d.tags.input = ""
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c.Key("newtag"), &d.tags.input).Label(m.LibraryAddTag()).Placeholder(m.LibraryAddTag()).Grow(1).MinWidth(0).
						Height(36).Radius(18).FontSize(fontBody).OnSubmit(func() {
						if marks.CleanTag(d.tags.input) != "" {
							add(d.tags.input)
						}
					})
					b := softButton(c, m.LibraryAdd())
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
					tagGroup(c, m.LibraryUsedTags(), "", func() {
						for _, name := range suggest {
							if tagChip(c, "use"+name, "+ "+name, m.LibraryAddTagToMine(name), false, false).Clicked() {
								add(name)
							}
						}
					})
				}
			})
		})
	})
}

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
			ui.Icon(c, iconClose).Size(9, 9).Opacity(0.6)
		}
	})
	return b
}

func (a *app) tagManager(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	if a.settingsFresh {
		a.loadMarks(marks.Tags)
	}
	sectionHead(c, m.LibraryTags(), m.LibraryTagsHint(), nil).Margin(30, 0, 6, 0)
	if !a.marksReady(marks.Tags) {
		msg := m.LibraryLoadingTags()
		if a.marks.noUser {
			msg = m.LibraryTagsNoUser()
		}
		settingHint(c, msg).Margin(8, 0, 0, 0)
		return
	}
	usage := marks.TagUsage(a.tagEdits())
	if len(usage) == 0 {
		settingHint(c, m.LibraryTagsEmpty()).Margin(8, 0, 0, 0)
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
				ui.TextInput(c.Key("rename"), &tm.text).Label(m.LibraryRenameTag(name)).AutoFocus().Grow(1).MinWidth(0).
					Height(34).Radius(17).FontSize(fontBody).OnSubmit(commit)
				if softButton(c, m.LibrarySave()).Clicked() {
					commit()
				}
				if softButton(c, m.LibraryCancel()).Clicked() {
					tm.editing = ""
				}
				return
			}
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, name).FontSize(fontBody).FontWeight(600).SingleLine()
				ui.Text(c, m.LibraryTagCount(u.Count)).FontSize(fontSmall).TextColor(t.TextMuted)
			})
			if iconPill(c.Key("edit"), m.LibraryRenameTag(name), iconPencil).Clicked() {
				tm.editing, tm.text, tm.confirm = name, name, ""
			}
			del := m.LibraryDelete()
			if tm.confirm == name {
				del = m.LibraryDeleteAgain()
			}
			b := softButton(c, del).Label(m.LibraryDeleteTagEverywhere(name))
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

type tagManage struct {
	editing, text, confirm string
}

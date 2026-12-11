package main

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 自建标签按作品存服务端全局元数据（与网页版互通，规则见 internal/marks/tags.go）。

const tagSuggestMax = 12

func (a *app) tagEdits() map[int]marks.TagEdit {
	m := &a.marks
	if m.tags != nil && m.tagsRev == m.rev {
		return m.tags
	}
	m.tags, m.tagsRev = map[int]marks.TagEdit{}, m.rev
	if m.user != nil {
		m.tags = marks.ParseTags(m.values)
	}
	return m.tags
}

func (a *app) managedTagEdits() map[int]marks.TagEdit {
	edits := a.tagEdits()
	if len(a.marks.personal.groups) == 0 {
		return edits
	}
	out := make(map[int]marks.TagEdit)
	for id, edit := range edits {
		if id == a.personalRepresentative(id) {
			out[id] = edit
		}
	}
	return out
}

func (a *app) tagEdit(id int) marks.TagEdit { return a.tagEdits()[id] }

func (a *app) shownTags(id int, genre []string) []string {
	return marks.TagsOf(genre, a.tagEdit(id))
}

// 将可见来源标签与自建标签（含归一名称）写入 search；隐藏来源标签不参与。
func (a *app) indexTags() {
	edits := a.tagEdits()
	a.tagOriginals = make(map[string]bool)
	index := func(m *manga, inLibrary bool) {
		e := edits[m.id]
		originals := marks.TagsOf(m.genre, e)
		parts := append([]string{m.title, m.author, m.sourceName}, originals...)
		m.filterTags = marks.FilterTags(m.genre, e)
		parts = append(parts, m.filterTags...)
		m.search = strings.ToLower(strings.Join(parts, "\n"))
		if !inLibrary {
			return
		}
		for _, name := range originals {
			if shelfGenreMessages[name] != nil {
				a.tagOriginals[name] = true
			}
		}
	}
	for _, m := range a.mangas {
		index(m, true)
	}
	for id, card := range a.shelfWorks {
		if id == card.id {
			index(card, true)
		}
	}
	// 稍后再看里不在书库的那几部也用同一套搜索和筛选
	for _, m := range a.laterList.items {
		index(m, false)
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
	if a.personalMarksActive() {
		a.writePersonalMarks(marks.Tags, changes, func(err error) {
			if err != nil {
				a.fail(a.messages().LibrarySaveTagsFailed(errorDetail(a.messages(), err)))
			}
		})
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
		key := marks.Key(marks.Tags, id)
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
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		var set []backend.MetaEntry
		var drop []string
		for _, key := range slices.Sorted(func(yield func(string) bool) {
			for k := range w {
				if !yield(k) {
					return
				}
			}
		}) {
			if v := w[key]; v != nil {
				set = append(set, backend.MetaEntry{Key: key, Value: *v})
			} else {
				drop = append(drop, key)
			}
		}
		// 写与删是两个独立请求，各记各的失败：一半失败时只纠正失败的那一半
		written, removed := make(tagWrite), make(tagWrite)
		var err error
		if len(set) > 0 {
			if writeErr := s.SetGlobalMeta(ctx, set); writeErr != nil {
				err = writeErr
				for _, item := range set {
					written[item.Key] = w[item.Key]
				}
			}
		}
		if len(drop) > 0 {
			if dropErr := s.DeleteGlobalMeta(ctx, drop); dropErr != nil {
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
				// 只重读失败的那一批。wrote 记号保留：rereadMarkKeys 取的是当前 seq，照样能纠正；
				// 撤掉它反而让更早发出的整段重读晚到时把这些键盖回写入前的旧值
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
				a.rereadMarkKeys(marks.Tags, slices.Sorted(func(yield func(string) bool) {
					for key := range failed {
						if !yield(key) {
							return
						}
					}
				}))
			}
			a.flushTags()
			a.finishTrackingQuit()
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

func (a *app) tagSheet(d *detail) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	openDialog(&d.tags.open, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Style(style.Width(480), style.MaxHeight(560), style.Padding(20, 20, 22, 20), style.Gap(16), style.Radius(sheetR))).Label(m.DetailEditTags())
		ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Text(m.DetailEditTags()).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
			closeBtn := glassButton(ui.ButtonBase().Label(m.LibraryCloseSheet()).Style(
				style.Width(30), style.Height(30), style.Radius(15), style.Align(style.Center), style.Justify(style.Center),
			), t, false)
			closeBtn.Children(func() { ui.Icon(iconClose).Style(style.Width(12), style.Height(12)) })
			closeBtn.OnClick(act(func() { d.tags.open = false }))
		})
		// 只按加载状态切换骨架；就绪后保持 ScrollView 与输入框不随击键重建，避免丢焦点和跳回顶部。
		ui.DynamicOn(live(func() int {
			if a.marksReady(marks.Tags) {
				return 2
			}
			if l := a.marks.loads[marks.Tags]; l != nil && l.err != nil && !l.busy || a.marks.noUser {
				return 1
			}
			return 0
		}), func(state int) {
			if state != 2 {
				msg := m.LibraryLoadingTags()
				if state == 1 {
					msg = m.LibraryTagsLoadFailed()
				}
				ui.Text(msg).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
				return
			}
			id := d.m.id
			add := func(name string) {
				a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, name) })
				d.tags.input = ""
			}
			ui.ScrollView().Style(style.Shrink(1)).Children(func() {
				ui.Column().Style(style.Gap(18)).Children(func() {
					ui.DynamicOn(live(func() string {
						source, _ := marks.SourceTags(d.genres, marks.TagEdit{})
						edit := a.tagEdit(id)
						return strings.Join(source, "\x00") + "\x01" + strings.Join(edit.Hide, "\x00")
					}), func(string) {
						source, _ := marks.SourceTags(d.genres, marks.TagEdit{})
						if len(source) == 0 {
							return
						}
						edit := a.tagEdit(id)
						tagGroup(m.LibrarySourceTags(), m.LibraryTapToHide(), func() {
							for _, name := range source {
								name := name
								off := slices.ContainsFunc(edit.Hide, func(x string) bool { return strings.EqualFold(x, name) })
								label := m.LibraryHideSourceTag(name)
								if off {
									label = m.LibraryRestoreSourceTag(name)
								}
								tagChip("src"+name, name, label, off, !off).OnClick(act(func() {
									a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.HideSource(e, name, !off) })
								}))
							}
						})
					})
					ui.DynamicOn(live(func() string {
						return strings.Join(a.tagEdit(id).Add, "\x00")
					}), func(string) {
						edit := a.tagEdit(id)
						tagGroup(m.LibraryMyTags(), "", func() {
							if len(edit.Add) == 0 {
								ui.Text(m.LibraryNoCustomTags()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
							}
							for _, name := range edit.Add {
								name := name
								tagChip("mine"+name, name, m.LibraryRemoveTag(name), false, true).OnClick(act(func() {
									a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.RemoveTag(e, name) })
								}))
							}
						})
					})
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						row, in := kitTextInput(&d.tags.input, kitInputOpts{Size: sizeSM, Label: m.LibraryAddTag(), Placeholder: m.LibraryAddTag()})
						row.Style(style.Grow(1))
						in.OnSubmit(act(func() {
							if marks.CleanTag(d.tags.input) != "" {
								add(d.tags.input)
							}
						}))
						empty := live(func() bool { return marks.CleanTag(d.tags.input) == "" })
						b := softButton(m.LibraryAdd()).Disabled(empty).Style(style.Opacity(func() float32 {
							if empty() {
								return 0.4
							}
							return 1
						}))
						b.OnClick(act(func() {
							if marks.CleanTag(d.tags.input) != "" {
								add(d.tags.input)
							}
						}))
					})
					suggestKey := live(func() string {
						edit := a.tagEdit(id)
						q := strings.ToLower(marks.CleanTag(d.tags.input))
						var suggest []string
						for _, u := range marks.TagUsage(a.managedTagEdits()) {
							if len(suggest) < tagSuggestMax && !marks.HasTag(d.genres, edit, u.Name) && (q == "" || strings.Contains(strings.ToLower(u.Name), q)) {
								suggest = append(suggest, u.Name)
							}
						}
						return strings.Join(suggest, "\x00")
					})
					ui.DynamicOn(suggestKey, func(joined string) {
						if joined == "" {
							return
						}
						tagGroup(m.LibraryUsedTags(), "", func() {
							for _, name := range strings.Split(joined, "\x00") {
								name := name
								tagChip("use"+name, "+ "+name, m.LibraryAddTagToMine(name), false, false).OnClick(act(func() {
									add(name)
								}))
							}
						})
					})
				})
			})
		})
	})
}

func tagGroup(title, hint string, body func()) {
	ui.Column().Key(title).Style(style.Gap(10)).Children(func() {
		ui.Row().Style(style.Align(style.Baseline)).Children(func() {
			ui.Text(title).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Grow(1))
			if hint != "" {
				ui.Text(hint).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Opacity(0.7))
			}
		})
		ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(body)
	})
}

func tagChip(key, text, label string, off, strong bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	bg := style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	if strong {
		bg = style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.32, 0.18))
	}
	hovBg := style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.42, 0.26))
	b := ui.ButtonBase().Key(key).Label(label).Style(
		style.Height(30), style.Padding(0, 12), style.Gap(5), style.Radius(15), style.Align(style.Center),
		style.Background(bg), style.Hover(style.Background(hovBg)),
	)
	b.Children(func() {
		if off {
			ui.Icon(iconEyeOff).Style(style.Width(12), style.Height(12), style.Opacity(0.7))
		}
		txt := ui.Text(text).Style(style.FontSize(fontBody), style.SingleLine(true))
		if off {
			txt.Style(style.TextColor(style.Palette.TextMuted))
		}
		if strong && strings.HasPrefix(key, "mine") {
			ui.Icon(iconClose).Style(style.Width(9), style.Height(9), style.Opacity(0.6))
		}
	})
	return b
}

func (a *app) tagManager() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	if a.settingsFresh {
		a.loadMarks(marks.Tags)
	}
	settingsSection(m.LibraryTags(), m.LibraryTagsHint(), func() { a.tagRows(t, m) })
}

func (a *app) tagRows(t *ui.Theme, m locales.Messages) {
	// 键不包含正在编辑的输入草稿 tm.text，重命名打字时行与输入框不重建、不丢焦点。
	rowsKey := live(func() string {
		if !a.marksReady(marks.Tags) {
			if a.marks.noUser {
				return "nouser"
			}
			return "loading"
		}
		var sb strings.Builder
		sb.WriteString("ready:")
		sb.WriteString(a.tagManage.editing)
		sb.WriteByte('\x01')
		sb.WriteString(a.tagManage.confirm)
		sb.WriteByte('\x01')
		for _, u := range marks.TagUsage(a.managedTagEdits()) {
			sb.WriteString(u.Name)
			sb.WriteByte('\x00')
			sb.WriteString(strconv.Itoa(u.Count))
			sb.WriteByte('\x01')
		}
		return sb.String()
	})
	ui.DynamicOn(rowsKey, func(string) {
		if !a.marksReady(marks.Tags) {
			msg := m.LibraryLoadingTags()
			if a.marks.noUser {
				msg = m.LibraryTagsNoUser()
			}
			settingsNote(msg)
			return
		}
		usage := marks.TagUsage(a.managedTagEdits())
		if len(usage) == 0 {
			settingsNote(m.LibraryTagsEmpty())
			return
		}
		tm := &a.tagManage
		for _, u := range usage {
			u := u
			name := u.Name
			settingsListTile().Key("tag-" + name).Children(func() {
				ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
					if tm.editing == name {
						commit := act(func() {
							to := marks.CleanTag(tm.text)
							tm.editing = ""
							if to == "" || to == name {
								return
							}
							a.saveTags(marks.ChangedTags(a.managedTagEdits(), func(e marks.TagEdit) marks.TagEdit { return marks.RenameTag(e, name, to) }))
						})
						row, in := kitTextInput(&tm.text, kitInputOpts{Size: sizeSM, Label: m.LibraryRenameTag(name)})
						row.Style(style.Grow(1))
						in.AutoFocus()
						in.OnSubmit(commit)
						softButton(m.LibrarySave()).OnClick(commit)
						softButton(m.LibraryCancel()).OnClick(act(func() { tm.editing = "" }))
						return
					}
					ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
						ui.Text(name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
						ui.Text(m.LibraryTagCount(u.Count)).Style(style.FontSize(fontSmall), style.TextColor(t.TextMuted))
					})
					iconPill(m.LibraryRenameTag(name), iconPencil).OnClick(act(func() {
						tm.editing, tm.text, tm.confirm = name, name, ""
					}))
					del := m.LibraryDelete()
					if tm.confirm == name {
						del = m.LibraryDeleteAgain()
					}
					b := softButton(del).Label(m.LibraryDeleteTagEverywhere(name))
					if tm.confirm == name {
						b.Style(style.TextColor(dangerText(t)))
					}
					b.OnClick(act(func() {
						if tm.confirm != name {
							tm.confirm = name
							return
						}
						tm.confirm = ""
						a.saveTags(marks.ChangedTags(a.managedTagEdits(), func(e marks.TagEdit) marks.TagEdit { return marks.RemoveTag(e, name) }))
					}))
				})
			})
		}
	})
}

type tagManage struct {
	editing, text, confirm string
}

package main

import (
	"errors"
	"slices"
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
	t := c.Theme()
	m := locales.In(c.Locale())
	openDialog("tag-sheet", &d.tags.open, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Width(460).MaxHeight(560).Padding(20, 20, 24, 24).Gap(18).Radius(sheetR)).Label(m.LibraryEditTags())
		ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Text(m.LibraryEditTags()).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
			close := glassButton(ui.ButtonBase().Label(m.LibraryCloseTagEditor()).Size(30, 30).Style(style.Radius(15), style.Align(style.Center), style.Justify(style.Center)), t, false).
				Children(func() { ui.Icon(iconClose).Size(12, 12) })
			// TODO(mygo 1.0): this handler changes d.tags.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			close.OnClick(func() {
				d.tags.open = false
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !a.marksReady(marks.Tags) {
			msg := m.LibraryLoadingTags()
			if l := a.marks.loads[marks.Tags]; l != nil && l.err != nil && !l.busy || a.marks.noUser {
				msg = m.LibraryTagsLoadFailed()
			}
			ui.Text(msg).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
			return
		}
		id := d.m.id
		edit := a.tagEdit(id)
		source, _ := marks.SourceTags(d.genres, marks.TagEdit{})
		ui.ScrollView().Style(style.Shrink(1)).Children(func() {
			ui.Column().Style(style.Gap(18)).Children(func() {
				if len(source) > 0 {
					tagGroup(m.LibrarySourceTags(), m.LibraryTapToHide(), func() {
						for _, name := range source {
							off := slices.ContainsFunc(edit.Hide, func(x string) bool { return strings.EqualFold(x, name) })
							label := m.LibraryHideSourceTag(name)
							if off {
								label = m.LibraryRestoreSourceTag(name)
							}
							tagChip("src"+name, name, label, off, !off).OnClick(func() {
								a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.HideSource(e, name, !off) })
							})
						}
					})
				}
				tagGroup(m.LibraryMyTags(), "", func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if len(edit.Add) == 0 {
						ui.Text(m.LibraryNoCustomTags()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
					}
					for _, name := range edit.Add {
						tagChip("mine"+name, name, m.LibraryRemoveTag(name), false, true).OnClick(func() {
							a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.RemoveTag(e, name) })
						})
					}
				})
				add := func(name string) {
					a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, name) })
					d.tags.input = ""
				}
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
					row, in := kitTextInput(&d.tags.input, kitInputOpts{Size: sizeSM, Label: m.LibraryAddTag(), Placeholder: m.LibraryAddTag()})
					row.Grow(1)
					in.OnSubmit(func() {
						if marks.CleanTag(d.tags.input) != "" {
							add(d.tags.input)
						}
					})
					b := softButton(m.LibraryAdd())
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if marks.CleanTag(d.tags.input) == "" {
						// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
						b.Disabled(true).Style(ui.LiveOpacity(0.4))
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
					tagGroup(m.LibraryUsedTags(), "", func() {
						for _, name := range suggest {
							tagChip("use"+name, "+ "+name, m.LibraryAddTagToMine(name), false, false).OnClick(func() {
								add(name)
							})
						}
					})
				}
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
	t := c.Theme()
	b := ui.ButtonBase().Key(key).Label(label).Style(style.Height(30), style.Padding(0, 12), style.Gap(5), style.Radius(15), style.Align(style.Center))
	bg := style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	if strong {
		bg = style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.32, 0.18))
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		bg = style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.42, 0.26))
	}
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	b.Background(bg).Children(func() {
		if off {
			ui.Icon(iconEyeOff).Size(12, 12).Style(style.Opacity(0.7))
		}
		txt := ui.Text(text).Style(style.FontSize(fontBody), style.SingleLine(true))
		if off {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			txt.TextColor(style.Palette.TextMuted)
		}
		if strong && strings.HasPrefix(key, "mine") {
			ui.Icon(iconClose).Size(9, 9).Style(style.Opacity(0.6))
		}
	})
	return b
}

func (a *app) tagManager() {
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
	if a.settingsFresh {
		a.loadMarks(marks.Tags)
	}
	settingsSection(m.LibraryTags(), m.LibraryTagsHint(), func() { a.tagRows(t, m) })
}

func (a *app) tagRows(t *ui.Theme, m locales.Messages) {
	if !a.marksReady(marks.Tags) {
		msg := m.LibraryLoadingTags()
		if a.marks.noUser {
			msg = m.LibraryTagsNoUser()
		}
		settingsNote(msg)
		return
	}
	usage := marks.TagUsage(a.tagEdits())
	if len(usage) == 0 {
		settingsNote(m.LibraryTagsEmpty())
		return
	}
	tm := &a.tagManage
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, u := range usage {
		name := u.Name
		// TODO(mygo 1.0): settingsListTile no longer takes a context: give the key to the element it makes with .Key
		settingsListTile().Children(func() {
			ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
				if tm.editing == name {
					commit := func() {
						to := marks.CleanTag(tm.text)
						tm.editing = ""
						if to == "" || to == name {
							return
						}
						a.saveTags(marks.ChangedTags(a.tagEdits(), func(e marks.TagEdit) marks.TagEdit { return marks.RenameTag(e, name, to) }))
					}
					// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
					row, in := kitTextInput(&tm.text, kitInputOpts{Size: sizeSM, Label: m.LibraryRenameTag(name)})
					row.Grow(1)
					in.AutoFocus().OnSubmit(commit)
					softButton(m.LibrarySave()).OnClick(func() {
						commit()
					})
					softButton(m.LibraryCancel()).OnClick(func() {
						tm.editing = ""
					})
					return
				}
				ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					ui.Text(name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
					// TODO(mygo 1.0): .TextColor(t.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.LibraryTagCount(u.Count)).Style(style.FontSize(fontSmall), style.TextColor(t.TextMuted))
				})
				// TODO(mygo 1.0): this handler changes tm.editing, tm.text, tm.confirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				// TODO(mygo 1.0): iconPill no longer takes a context: give the key to the element it makes with .Key
				iconPill(m.LibraryRenameTag(name), iconPencil).OnClick(func() {
					tm.editing, tm.text, tm.confirm = name, name, ""
				})
				del := m.LibraryDelete()
				if tm.confirm == name {
					del = m.LibraryDeleteAgain()
				}
				b := softButton(del).Label(m.LibraryDeleteTagEverywhere(name))
				if tm.confirm == name {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					b.TextColor(dangerText(t))
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
				if b.Clicked() {
					if tm.confirm != name {
						tm.confirm = name
						return
					}
					tm.confirm = ""
					a.saveTags(marks.ChangedTags(a.tagEdits(), func(e marks.TagEdit) marks.TagEdit { return marks.RemoveTag(e, name) }))
				}
			})
		})
	}
}

type tagManage struct {
	editing, text, confirm string
}

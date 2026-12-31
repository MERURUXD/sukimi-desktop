package app

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Use personal work or manga marks when available. Otherwise store per-entry tags in the web-compatible global metadata format (internal/marks/tags.go).

const tagSuggestMax = 12

func (a *app) tagEdits() map[int]marks.TagEdit {
	m := &a.marks
	if m.tags != nil && m.tagsRev == m.rev {
		return m.tags
	}
	m.tags, m.tagsRev = map[int]marks.TagEdit{}, m.rev
	if m.user != nil {
		values := m.values
		if a.personalMarksActive() && len(a.tagQueue) > 0 {
			values = maps.Clone(values)
			for _, write := range a.tagQueue {
				for _, edit := range write.personal {
					a.projectTagEdit(values, edit)
				}
			}
		}
		m.tags = marks.ParseTags(values)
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

// Index visible source tags and custom tags, including normalized names. Exclude hidden source tags.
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
	// Use the same tag search and filtering for Read Later entries outside the library.
	for _, m := range a.laterList.items {
		index(m, false)
	}
	a.libraryRev++
}

type tagWrite struct {
	legacy   map[string]*string // A nil value deletes the key.
	personal []backend.WorkMarkEdit
}

// Update locally first and serialize queued writes. This avoids stale reads or out-of-order writes after rapid clicks; reread after failure.
func (a *app) saveTags(changes map[int]string) {
	m := &a.marks
	if m.user == nil || !a.marksReady(marks.Tags) || len(changes) == 0 {
		return
	}
	if a.personalMarksActive() {
		a.queuePersonalTags(changes)
		return
	}
	w := make(map[string]*string)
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
	a.tagQueue = append(a.tagQueue, tagWrite{legacy: w})
	a.flushTags()
}

func (a *app) flushTags() {
	if a.tagBusy || a.tagReconciling {
		return
	}
	a.recheckPersonalTagTargets()
	if len(a.tagQueue) == 0 {
		return
	}
	a.tagBusy = true
	write := a.tagQueue[0]
	if len(write.personal) != 0 {
		a.flushPersonalTags(write.personal)
		return
	}
	w := write.legacy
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
		// Setting and deleting use separate requests. Track their failures separately and reconcile only the failed portion.
		written, removed := make(map[string]*string), make(map[string]*string)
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
			// A read sent before write completion cannot restore an older value. Later reads can take the server value normally.
			m := &a.marks
			m.seq++
			if m.wrote == nil { // The session changed during the write.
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
				// Reread only the failed set. Keep wrote markers: rereadMarkKeys captures the current seq and can still reconcile them.
				// Removing a marker would let a bulk read sent before the write return late and restore the pre-write value.
				failed := w
				if len(written)+len(removed) > 0 && len(written)+len(removed) < len(w) {
					failed = make(map[string]*string, len(written)+len(removed))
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
			a.finishTagWrite()
		}
	})
}

func (a *app) queuePersonalTags(changes map[int]string) {
	previous := make(map[workMarkRef]string)
	for _, write := range a.tagQueue {
		for _, edit := range write.personal {
			previous[tagEditRef(edit)] = edit.Value
		}
	}
	var edits []backend.WorkMarkEdit
	seen := make(map[workMarkRef]bool)
	for _, id := range slices.Sorted(maps.Keys(changes)) {
		ref := a.personalRef(id)
		if seen[ref] {
			continue
		}
		seen[ref] = true
		old, ok := previous[ref]
		if !ok {
			old = a.personalMarkValue(marks.Tags, id)
		}
		edits = append(edits, backend.WorkMarkEdit{
			MangaID: id, WorkID: ref.workID, Feature: marks.Tags, Previous: old, Value: changes[id],
		})
	}
	a.tagQueue = append(a.tagQueue, tagWrite{personal: edits})
	a.marks.rev++
	a.indexTags()
	a.flushTags()
}

func tagEditRef(edit backend.WorkMarkEdit) workMarkRef {
	if edit.WorkID != 0 {
		return workMarkRef{workID: edit.WorkID}
	}
	return workMarkRef{mangaID: edit.MangaID}
}

func (a *app) projectTagEdit(values map[string]string, edit backend.WorkMarkEdit) {
	if a.personalRef(edit.MangaID) != tagEditRef(edit) {
		return
	}
	ids := []int{edit.MangaID}
	if group := a.personalWork(edit.MangaID); group != nil {
		ids = group.MangaIDs
	}
	for _, id := range ids {
		key := marks.PersonalKey(marks.Tags, id)
		if edit.Value == "" {
			delete(values, key)
		} else {
			values[key] = edit.Value
		}
	}
}

func (a *app) flushPersonalTags(edits []backend.WorkMarkEdit) {
	api, ctx := a.conn.(backend.WorkMarks), a.sessionCtx
	a.later(func() func() {
		err := api.SetWorkMarks(ctx, edits)
		return func() {
			if err == nil {
				for _, edit := range edits {
					a.projectTagEdit(a.marks.values, edit)
					if g := a.marks.personal.groups[edit.MangaID]; g != nil && g.ID == edit.WorkID {
						if g.Values == nil {
							g.Values = make(map[string]string)
						}
						g.Values[marks.Tags] = edit.Value
					}
				}
				// Discard older snapshots and let active edits overlay a new snapshot until their writes complete.
				a.marks.seq++
				a.marks.rev++
				a.finishTagWrite()
				a.indexTags()
				if !a.tagBusy {
					a.loadPersonalMarks()
				}
				return
			}
			a.fail(a.messages().LibrarySaveTagsFailed(errorDetail(a.messages(), err)))
			// Pop the failed head and drop queued edits built on its uncommitted values.
			// Pause further dispatches until WorkMarks reconciles the latest server snapshot.
			a.popTagWrite()
			a.dropPersonalTagEdits(edits)
			a.marks.seq++
			a.marks.rev++
			a.indexTags()
			if a.loadPersonalMarks() {
				a.tagReconciling = true
			} else {
				a.flushTags()
			}
			a.settleQuit()
		}
	})
}

func (a *app) dropPersonalTagEdits(failed []backend.WorkMarkEdit) {
	if len(a.tagQueue) == 0 || len(failed) == 0 {
		return
	}
	refs := make(map[workMarkRef]bool, len(failed))
	for _, edit := range failed {
		refs[tagEditRef(edit)] = true
	}
	n := 0
	for _, write := range a.tagQueue {
		if len(write.personal) == 0 {
			a.tagQueue[n] = write
			n++
			continue
		}
		var kept []backend.WorkMarkEdit
		for _, edit := range write.personal {
			if !refs[tagEditRef(edit)] {
				kept = append(kept, edit)
			}
		}
		if len(kept) > 0 {
			write.personal = kept
			a.tagQueue[n] = write
			n++
		}
	}
	clear(a.tagQueue[n:])
	a.tagQueue = a.tagQueue[:n]
}

// recheckPersonalTagTargets drops queued personal tag edits whose manga moved
// to a different work before being sent, matching shelfwrites.go.
func (a *app) recheckPersonalTagTargets() {
	start := 0
	if a.tagBusy {
		start = 1
	}
	if start >= len(a.tagQueue) {
		return
	}
	failed := false
	n := start
	for _, write := range a.tagQueue[start:] {
		if len(write.personal) == 0 {
			a.tagQueue[n] = write
			n++
			continue
		}
		var kept []backend.WorkMarkEdit
		for _, edit := range write.personal {
			if a.personalRef(edit.MangaID) != tagEditRef(edit) {
				failed = true
				continue
			}
			kept = append(kept, edit)
		}
		if len(kept) > 0 {
			write.personal = kept
			a.tagQueue[n] = write
			n++
		}
	}
	if !failed {
		return
	}
	clear(a.tagQueue[n:])
	a.tagQueue = a.tagQueue[:n]
	a.marks.rev++
	a.indexTags()
	a.fail(a.messages().LibrarySaveTagsFailed(errorDetail(a.messages(), errShelfWorkChanged)))
	a.settleQuit()
}

func (a *app) endTagReconcile() {
	if !a.tagReconciling {
		return
	}
	a.tagReconciling = false
	a.flushTags()
	a.settleQuit()
}

func (a *app) popTagWrite() {
	a.tagQueue[0] = tagWrite{}
	a.tagQueue = a.tagQueue[1:]
	a.tagBusy = false
}

func (a *app) finishTagWrite() {
	a.popTagWrite()
	a.flushTags()
	a.settleQuit()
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
	m := locales.In(c.Locale())
	close := act(func() { d.tags.open = false })
	openSheet(&d.tags.open, sheetSpec{
		label:     m.DetailEditTags(),
		width:     480,
		maxHeight: 560,
		padX:      20,
		padY:      20,
		gap:       16,
		header: sheetHeaderSpec{
			title:      m.DetailEditTags(),
			closeKey:   "tags-close",
			closeLabel: m.LibraryCloseSheet(),
			padX:       flushHeader,
		},
		onClose: close,
		body: func() {
			// Switch skeleton state only with loading. Keep the ScrollView and input mounted after loading so typing cannot disturb focus or scroll offset.
			type tagSheetKey struct {
				ready   bool
				noUser  bool
				errText string
			}
			ui.DynamicOn(live(func() tagSheetKey {
				if a.marksReady(marks.Tags) {
					return tagSheetKey{ready: true}
				}
				if a.marks.noUser {
					return tagSheetKey{noUser: true}
				}
				if l := a.marks.loads[marks.Tags]; l != nil && l.err != nil && !l.busy {
					return tagSheetKey{errText: l.err(m)}
				}
				return tagSheetKey{}
			}), func(state tagSheetKey) {
				if !state.ready {
					switch {
					case state.noUser:
						ui.Text(m.LibraryTagsNoUser()).Style(style.FontSize(fontBody), style.TextColor(panelMuted()))
					case state.errText != "":
						settingsBare(func() {
							settingsProblem(m.SettingsTagsLoadFailed(state.errText), func() { a.loadMarks(marks.Tags) })
						})
					default:
						ui.Text(m.LibraryLoadingTags()).Style(style.FontSize(fontBody), style.TextColor(panelMuted()))
					}
					return
				}
				id := d.m.id
				add := func(name string) {
					a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, name) })
					d.tags.input = ""
				}
				scrollEdge(ui.ScrollView().Style(style.Shrink(1), barLane(0, 20))).Children(func() {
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
									ui.Text(m.LibraryNoCustomTags()).Style(style.FontSize(fontBody), style.TextColor(panelMuted()))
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
							b := quietButton(m.LibraryAdd(), sizeSM).Disabled(empty).Style(style.Opacity(func() float32 {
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
		},
	})
}

func tagGroup(title, hint string, body func()) {
	ui.Column().Key(title).Style(style.Gap(10)).Children(func() {
		ui.Row().Style(style.Align(style.Baseline)).Children(func() {
			ui.Text(title).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(panelMuted()), style.Grow(1))
			if hint != "" {
				ui.Text(hint).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()))
			}
		})
		ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(body)
	})
}

func tagChip(key, text, label string, off, strong bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	bg := style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.14, 0.09))
	if strong {
		bg = style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.32, 0.18))
	}
	hovBg := style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.42, 0.26))
	b := ui.ButtonBase().Key(key).Label(label).Style(
		style.Height(30), style.Padding(0, 12), style.Gap(5), style.Radius(15), style.Align(style.Center),
		style.Background(bg), style.Hover(style.Background(hovBg)),
	)
	if tk.HighContrast {
		b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	hov := ui.NewSignal(false)
	b.OnHover(hov.Set)
	b.Children(func() {
		if off {
			animIcon(iconEyeOff, 12, iconAnimOpts{Hovered: hov.Get, Opacity: 0.7})
		}
		txt := ui.Text(text).Style(style.FontSize(fontBody), style.SingleLine(true))
		if off {
			txt.Style(mutedTextStyle(tk))
		}
		if strong && strings.HasPrefix(key, "mine") {
			animIcon(iconClear, 9, iconAnimOpts{Hovered: hov.Get, Opacity: 0.6})
		}
	})
	return b
}

func (a *app) tagManager() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.settingsFresh {
		a.loadMarks(marks.Tags)
	}
	settingsSection(m.LibraryTags(), "", func() { a.tagRows(m) })
}

func (a *app) tagRows(m locales.Messages) {
	// Exclude draft text tm.text from the row key so typing a rename does not rebuild the row and steal focus.
	rowsKey := live(func() string {
		if !a.marksReady(marks.Tags) {
			if a.marks.noUser {
				return "nouser"
			}
			if l := a.marks.loads[marks.Tags]; l != nil && l.err != nil && !l.busy {
				return "err:" + l.err(m)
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
			switch l := a.marks.loads[marks.Tags]; {
			case a.marks.noUser:
				settingsNote(m.LibraryTagsNoUser())
			case l != nil && l.err != nil && !l.busy:
				settingsProblem(m.SettingsTagsLoadFailed(l.err(m)), func() { a.loadMarks(marks.Tags) })
			default:
				settingsLoading()
			}
			return
		}
		usage := marks.TagUsage(a.managedTagEdits())
		if len(usage) == 0 {
			a.finishSettingsConfirmRefocus("tag-delete-", "library")
			settingsNote(m.LibraryTagsEmpty())
			return
		}
		tm := &a.tagManage
		for _, u := range usage {
			u := u
			name := u.Name
			tile := settingsListTile().Key("tag-" + name)
			hovered := ui.NewSignal(false)
			tile.OnHover(hovered.Set).Children(func() {
				if tm.confirm == name {
					key := tagDeleteKey(name)
					settingsConfirmRow(settingsConfirmOpts{
						Title:        m.LibraryDeleteTagPrompt(name),
						CancelKey:    key + "-cancel",
						ConfirmLabel: m.SettingsActionDelete(),
						ConfirmKey:   "tag-delete-confirm",
						FocusCancel:  a.takeSettingsConfirmCancelFocus(key, false),
						OnCancel: func() {
							a.settingsConfirmFocusCancel = ""
							a.armSettingsConfirmRefocus(key)
							tm.confirm = ""
						},
						OnConfirm: func() {
							a.settingsConfirmFocusCancel = ""
							tm.confirm = ""
							a.saveTags(marks.ChangedTags(a.managedTagEdits(), func(e marks.TagEdit) marks.TagEdit { return marks.RemoveTag(e, name) }))
						},
					})
					return
				}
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
						cancel := act(func() { tm.editing, tm.text = "", "" })
						row, in := kitTextInput(&tm.text, kitInputOpts{Size: sizeSM, Label: m.LibraryRenameTag(name)})
						row.Style(style.Grow(1))
						in.AutoFocus()
						in.OnSubmit(commit).OnShortcut(0, ui.KeyEscape, cancel)
						settingsQuietButton(m.LibraryCancel()).OnClick(cancel)
						settingsSolidButton("tag-rename-save", m.LibrarySave(), false, commit)
						return
					}
					ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
						ui.Text(name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
						ui.Text(m.LibraryTagCount(u.Count)).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()))
					})
					settingsRowActions(func() bool { return hovered.Get() || tile.FocusWithin() }, func() {
						toolButton("rename", m.LibraryRenameTag(name), iconRename, false, func() { tm.editing, tm.text, tm.confirm = name, name, "" })
						a.returnSettingsConfirmFocus(
							toolButton("delete", m.LibraryDeleteTagEverywhere(name), iconTrash, false, func() {
								tm.confirm = name
								a.armSettingsConfirmCancel(tagDeleteKey(name))
							}),
							tagDeleteKey(name),
							false,
						)
					})
				})
			})
		}
		if tm.confirm == "" {
			a.finishSettingsConfirmRefocus("tag-delete-", "library")
		}
	})
}

type tagManage struct {
	editing, text, confirm string
}

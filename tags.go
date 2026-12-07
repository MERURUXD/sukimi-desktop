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
	unported("tags.go:app.tagSheet")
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
	panic(unported("tags.go:tagChip"))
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
	unported("tags.go:app.tagRows")
}

type tagManage struct {
	editing, text, confirm string
}

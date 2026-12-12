package main

import (
	"maps"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 分类、来源及旧服务端的单部 NSFW 标记与网页版共用全局元数据。
// 模糊开关仅存本机，Shift + H 临时全显且不持久化。

// 放大一点再模糊，防止边缘透出底色；模糊半径对齐网页版 blur(18px)。
const (
	nsfwBlurSigma = 18
	nsfwBlurScale = 1.15
)

type nsfwWholeKind string

const (
	nsfwWholeCategory nsfwWholeKind = "category"
	nsfwWholeSource   nsfwWholeKind = "source"
)

func (k nsfwWholeKind) label(m locales.Messages) string {
	if k == nsfwWholeCategory {
		return m.LibraryNSFWCategory()
	}
	return m.LibraryNSFWSource()
}

func (a *app) nsfwMarks() marks.NSFWMarks {
	m := &a.marks
	if m.nsfw.Manga != nil && m.nsfwRev == m.rev {
		return m.nsfw
	}
	values := m.values
	if m.user == nil {
		values = nil
	}
	m.nsfw, m.nsfwRev = marks.ParseNSFW(values), m.rev
	m.nsfw.AdultSources = m.adult
	if m.personal.ready && len(m.personal.adult) > 0 {
		// 图源列表含已知的非成人来源，作品快照补足列表之外的成员。
		m.nsfw.AdultSources = maps.Clone(m.personal.adult)
		maps.Copy(m.nsfw.AdultSources, m.adult)
	}
	return m.nsfw
}

func (a *app) nsfwReason(m *manga) marks.NSFWReason {
	if !a.nsfwKnown() {
		if a.marks.noUser && a.marks.adult[a.nsfwLibraryManga(m).source] {
			return marks.NSFWSource
		}
		return marks.NotNSFW
	}
	if a.personalMarksActive() {
		switch a.personalMarkValue(marks.NSFW, m.id) {
		case "1":
			return marks.NSFWManual
		case "0":
			return marks.NotNSFW
		}
		return a.personalNSFWInherited(m)
	}
	m = a.nsfwLibraryManga(m)
	return a.nsfwMarks().Reason(m.id, m.categories, m.source)
}

func (a *app) nsfwLibraryManga(m *manga) *manga {
	if lib := a.mangaByID(m.id); lib != nil {
		return lib
	}
	return m
}

func (a *app) personalNSFWInherited(m *manga) marks.NSFWReason {
	k := a.nsfwMarks()
	if work := a.personalWork(m.id); work != nil {
		return a.workNSFWInherited(k, work)
	}
	m = a.nsfwLibraryManga(m)
	return k.Inherited(m.categories, m.source)
}

func (a *app) workNSFWInherited(k marks.NSFWMarks, work *backend.Work) marks.NSFWReason {
	reason := marks.NotNSFW
	for _, id := range work.MangaIDs {
		if m := a.mangaByID(id); m != nil {
			switch k.Inherited(m.categories, m.source) {
			case marks.NSFWCategory:
				return marks.NSFWCategory
			case marks.NSFWSource:
				reason = marks.NSFWSource
			}
		}
		if src := a.personalSource(id); k.SourceMarked(src) {
			reason = marks.NSFWSource
		}
	}
	return reason
}

func (a *app) isNSFW(m *manga) bool {
	return a.nsfwReason(m) != marks.NotNSFW
}

// nsfwKnown：可以按标记判断了。整个分类、图源标的 NSFW 要靠书库里的分类和图源，
// 首页、本周更新等处的作品对象不带这些；标记快照可能比书库先到，书库没到时还判断不全。
func (a *app) nsfwKnown() bool {
	return a.personalMarksKnown() && a.libraryLoaded && (!a.personalMarksActive() || !a.libraryStale) && a.marksShown(marks.NSFW)
}

func (a *app) nsfwPending() bool {
	return !a.personalMarksKnown() || !a.marks.noUser && !a.nsfwKnown()
}

type nsfwCoverState int

const (
	nsfwCoverClear nsfwCoverState = iota
	nsfwCoverBlur
	nsfwCoverPending
)

func (a *app) nsfwCoverState(m *manga) nsfwCoverState {
	if !a.cfg.nsfwBlur() || a.nsfwRevealed {
		return nsfwCoverClear
	}
	if a.nsfwPending() {
		return nsfwCoverPending
	}
	if a.isNSFW(m) {
		return nsfwCoverBlur
	}
	return nsfwCoverClear
}

func (a *app) nsfwBlurred(m *manga) bool { return a.nsfwCoverState(m) != nsfwCoverClear }

// homeHidden：首页里不出现的 NSFW 作品（同网页版「隐藏 NSFW 内容」，Shift + H 临时显示时也放开）。
// 统计照算，只从列出作品的地方去掉。
func (a *app) homeHidden(m *manga) bool {
	if !a.cfg.nsfwHide() || a.nsfwRevealed {
		return false
	}
	return a.homeHidePending() || a.isNSFW(m)
}

func (a *app) homeHidePending() bool {
	return a.cfg.nsfwHide() && !a.nsfwRevealed && a.nsfwPending()
}

// homeHideKey 变了，首页按作品筛过的缓存就要重算。
type homeHideKey struct {
	on, pending bool
	marks, lib  int
}

func (a *app) homeHideKey() homeHideKey {
	return homeHideKey{a.cfg.nsfwHide() && !a.nsfwRevealed, a.homeHidePending(), a.marks.rev, a.libraryRev}
}

// 看清与重新模糊同网页版的 filter 过渡（250 ms），放大跟着模糊程度一起收，边缘始终盖住底色。
var nsfwBlurAnim = ui.Animation{Duration: 250 * time.Millisecond, Ease: flightEase}

func (a *app) nsfwImage(img ui.Element, m *manga, show bool) ui.Element {
	return a.nsfwImageLive(img, m, func() bool { return show })
}

func (a *app) nsfwImageLive(img ui.Element, m *manga, show func() bool) ui.Element {
	k := a.nsfwBlurLevel(m, show)
	return img.Style(
		style.Blur(func() float32 { return nsfwBlurSigma * k.Get() }),
		style.Scale(func() float32 { return 1 + (nsfwBlurScale-1)*k.Get() }),
	)
}

// 判定尚未完成时立即模糊，悬停只在判定完成后改变动画目标。
func (a *app) nsfwBlurLevel(m *manga, show func() bool) *ui.Animated {
	type blurTarget struct {
		state nsfwCoverState
		level float32
	}
	want := live(func() blurTarget {
		state := a.nsfwCoverState(m)
		if state == nsfwCoverClear || state == nsfwCoverBlur && show != nil && show() {
			return blurTarget{state: state}
		}
		return blurTarget{state: state, level: 1}
	})
	k := ui.NewAnimated(ui.Untrack(want).level, nsfwBlurAnim)
	ui.Watch(want, func(target, prev blurTarget) {
		if target.state == nsfwCoverPending || target.level > 0 && prev.state == nsfwCoverClear {
			k.Jump(target.level)
			return
		}
		k.Set(target.level)
	})
	return k
}

// Shift + H 临时显示 NSFW。侧栏另在自身登记一次（nav）：MyGo 1.0 beta 的 Sidebar
// 把带不带 Shift 的字母键都当输入跳转吃掉，不先让给窗口快捷键。
const nsfwRevealMods, nsfwRevealKey = ui.Shift, ui.KeyH

func (a *app) toggleNSFWReveal() {
	c := ui.Current()
	m := locales.In(c.Locale())
	a.nsfwRevealed = !a.nsfwRevealed
	if a.nsfwRevealed {
		a.say(m.LibraryNSFWRevealed())
	} else {
		a.say(m.LibraryNSFWRestored())
	}
}

// 与作品的继承判定一致时删除手动键。旧成员的手动标记可能在重新关联时被合并，放行需明确持久化。
func (a *app) personalNSFWWriteValue(m *manga, want bool) string {
	if !want && a.personalWork(m.id) != nil {
		return "0"
	}
	inherited := a.personalNSFWInherited(m) != marks.NotNSFW
	switch {
	case inherited == want:
		return ""
	case want:
		return "1"
	default:
		return "0"
	}
}

func (a *app) setNSFW(ms []*manga, want bool) {
	if !a.marksReady(marks.NSFW) || !a.personalMarksKnown() {
		return
	}
	// 单部的值要和分类、图源继承来的比（Write），快照里的分类可能过时，会写成删掉
	if a.libraryStale {
		a.say(a.messages().LibraryStillRefreshing())
		return
	}
	failed := func(err error) {
		if err != nil {
			a.fail(a.messages().LibraryNSFWMarkFailed(errorDetail(a.messages(), err)))
		}
	}
	if a.personalMarksActive() {
		a.writePersonalNSFW(ms, want, failed)
		return
	}
	k := a.nsfwMarks()
	groups := map[string][]string{} // value -> keys，"" 表示删除
	for _, m := range ms {
		m = a.nsfwLibraryManga(m)
		v := k.Write(m.categories, m.source, want)
		has := ""
		if manual, ok := k.Manga[m.id]; ok {
			has = "0"
			if manual {
				has = "1"
			}
		}
		if v != has {
			groups[v] = append(groups[v], marks.NSFWMangaKey(m.id))
		}
	}
	for _, v := range []string{"1", "0", ""} {
		keys := groups[v]
		if len(keys) == 0 {
			continue
		}
		if v == "" {
			a.writeMarkKeys(marks.NSFW, keys, nil, failed)
		} else {
			a.writeMarkKeys(marks.NSFW, keys, &v, failed)
		}
	}
}

func (a *app) setNSFWCategory(id int, on bool) {
	var value *string
	if on {
		value = new("1")
	}
	a.writeNSFWWhole(marks.NSFWCategoryKey(id), value, nsfwWholeCategory)
}

func nsfwSourceValue(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

func (a *app) setNSFWSource(id string, on bool) {
	a.writeNSFWWhole(marks.NSFWSourceKey(id), new(nsfwSourceValue(on)), nsfwWholeSource)
}

func (a *app) resetNSFWSource(id string) {
	a.writeNSFWWhole(marks.NSFWSourceKey(id), nil, nsfwWholeSource)
}

func (a *app) writeNSFWWhole(key string, value *string, what nsfwWholeKind) {
	if !a.marksReady(marks.NSFW) {
		return
	}
	a.writeMarkKeys(marks.NSFW, []string{key}, value, func(err error) {
		if err != nil {
			m := a.messages()
			a.fail(m.LibraryNSFWKindMarkFailed(what.label(m), errorDetail(a.messages(), err)))
		}
	})
}

func (a *app) nsfwKeyPending(key string) bool { return a.marks.pending[key] }

// 源于分类或来源时，点击将写入作品放行覆盖。
func (a *app) nsfwMenuItem(m *manga) []menuItem {
	if !a.marksReady(marks.NSFW) || !a.nsfwKnown() {
		return nil
	}
	messages := a.messages()
	label, icon, want := messages.LibraryMarkNSFW(), iconEyeOff, true
	switch a.nsfwReason(m) {
	case marks.NSFWManual:
		label, icon, want = messages.LibraryUnmarkNSFW(), iconEye, false
	case marks.NSFWCategory:
		label, icon, want = messages.LibraryUnmarkNSFWCategory(), iconEye, false
	case marks.NSFWSource:
		label, icon, want = messages.LibraryUnmarkNSFWSource(), iconEye, false
	}
	return []menuItem{{label: label, icon: icon, do: func() { a.setNSFW([]*manga{m}, want) }}}
}

func (a *app) allNSFW(ms []*manga) bool {
	for _, m := range ms {
		if a.nsfwReason(m) == marks.NotNSFW {
			return false
		}
	}
	return len(ms) > 0
}

func (a *app) nsfwSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.settingsFresh {
		a.loadMarks(marks.NSFW)
		if a.browse == nil {
			a.openBrowse()
		}
	}
	settingsSection(m.LibraryPrivacy(), "", func() {
		settingSwitch(m.LibraryHideNSFW(), m.LibraryHideNSFWHint(), live(func() bool { return a.cfg.nsfwHide() }), nil, func(v bool) {
			a.cfg.NSFWHide = onOff(v)
			a.saveConfig()
		})
		settingSwitch(m.LibraryBlurNSFWCovers(), m.LibraryBlurNSFWHint(), live(func() bool { return a.cfg.nsfwBlur() }), nil, func(v bool) {
			a.cfg.setNSFWBlur(v)
			a.saveConfig()
		})
		settingSwitch(m.LibraryRevealTemporarily(), m.LibraryRevealTemporarilyHint(), live(func() bool { return a.nsfwRevealed }), nil, func(v bool) {
			a.nsfwRevealed = v
		})
		ui.Dynamic(func() {
			epoch.Get()
			if !a.marksReady(marks.NSFW) {
				switch l := a.marks.loads[marks.NSFW]; {
				case a.marks.noUser:
					settingsNote(m.LibraryNSFWNoUser())
				case l != nil && l.err != nil && !l.busy:
					settingsProblem(m.LibraryNSFWLoadFailed(l.err(m)), func() { a.loadMarks(marks.NSFW) })
				}
				return
			}
			cats, sources := a.nsfwTargets()
			if len(cats)+len(sources) == 0 {
				return
			}
			k := a.nsfwMarks()
			n := 0
			for _, cat := range cats {
				if k.Categories[cat.id] {
					n++
				}
			}
			for _, sr := range sources {
				if k.SourceMarked(sr.id) {
					n++
				}
			}
			value := ""
			if n > 0 {
				value = m.SettingsNSFWMarkedCount(n)
			}
			settingsLink("settings-nsfw-marks", m.SettingsNSFWMarks(), "", value, act(func() { a.openSettingsPage(pageNSFWMarks) }))
		})
	})
}

// nsfwTargets 是能整体标为 NSFW 的用户分类（不含默认分类）与非本地来源。
func (a *app) nsfwTargets() (cats []category, sources []source) {
	for _, cat := range a.categories {
		if !cat.isDefault {
			cats = append(cats, cat)
		}
	}
	if b := a.browse; b != nil {
		for _, s := range b.sources {
			if !s.local() {
				sources = append(sources, s)
			}
		}
	}
	return cats, sources
}

// nsfwMarksPage 是「外观 › NSFW 分类与来源」二级页：整个分类或来源的作品都按 NSFW 处理。
func (a *app) nsfwMarksPage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Dynamic(func() {
		epoch.Get()
		if !a.marksReady(marks.NSFW) {
			settingsSection("", "", func() { settingsLoading() })
			return
		}
		cats, sources := a.nsfwTargets()
		if len(cats) == 0 && len(sources) == 0 {
			settingsSection("", "", func() { settingsNote(m.SettingsNSFWMarksEmpty()) })
			return
		}
		if len(cats) > 0 {
			settingsSection(m.LibraryAllCategoryNSFW(), "", func() {
				for _, cat := range cats {
					cat := cat
					key := marks.NSFWCategoryKey(cat.id)
					ui.Column().Key(key).Children(func() {
						settingSwitch(cat.name, "", live(func() bool { return a.nsfwMarks().Categories[cat.id] }),
							live(func() bool { return a.nsfwKeyPending(key) }),
							func(v bool) { a.setNSFWCategory(cat.id, v) })
					})
				}
			})
		}
		if len(sources) > 0 {
			settingsSection(m.LibraryAllSourceNSFW(), m.LibraryAllSourceNSFWHint(), func() {
				for _, sr := range sources {
					sr := sr
					key := marks.NSFWSourceKey(sr.id)
					ui.Column().Key(key).Children(func() {
						a.nsfwSourceSetting(m, sr, key)
					})
				}
			})
		}
	})
}

func (a *app) nsfwSourceSetting(m locales.Messages, sr source, key string) {
	policy := m.SettingsSourceDefaultOff()
	if sr.rating == backend.Adult {
		policy = m.SettingsSourceDefaultOn()
	}
	hint := joinDot(languageName(m, langGroup(sr.lang)), ratingLabel(m, sr.rating), policy)
	opts := [][2]string{
		{"", m.SettingsSourceFollowDefault()},
		{"1", m.SettingsSourceMark()},
		{"0", m.SettingsSourceUnmark()},
	}
	value := ""
	if on, ok := a.nsfwMarks().Sources[sr.id]; ok {
		value = nsfwSourceValue(on)
	}
	a.settingPick(key, sr.name, hint, opts, value, a.nsfwKeyPending(key), func(v string) {
		if v == "" {
			a.resetNSFWSource(sr.id)
		} else {
			a.setNSFWSource(sr.id, v == "1")
		}
	})
}

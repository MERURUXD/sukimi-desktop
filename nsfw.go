package main

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 作品/分类/来源 NSFW 标记存服务端全局元数据（与网页版互通，规则见 internal/marks/nsfw.go）；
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
	return m.nsfw
}

// 书库中同名对象含完整分类与来源信息，优先以它为准。
func (a *app) nsfwReason(m *manga) marks.NSFWReason {
	if !a.nsfwKnown() {
		return marks.NotNSFW
	}
	if lib := a.mangaByID(m.id); lib != nil {
		m = lib
	}
	return a.nsfwMarks().Reason(m.id, m.categories, m.source)
}

func (a *app) isNSFW(m *manga) bool { return a.nsfwReason(m) != marks.NotNSFW }

// libNSFW 只用于 a.mangas 里的书库对象：省去 mangaByID 的线性查找，逐帧遍历整个书库时不至于变成平方级。
func (a *app) libNSFW(m *manga) bool {
	return a.nsfwKnown() && a.nsfwMarks().Reason(m.id, m.categories, m.source) != marks.NotNSFW
}

// nsfwKnown：可以按标记判断了。整个分类、图源标的 NSFW 要靠书库里的分类和图源，
// 首页、本周更新等处的作品对象不带这些；标记快照可能比书库先到，书库没到时还判断不全。
func (a *app) nsfwKnown() bool {
	return a.libraryLoaded && a.marksShown(marks.NSFW)
}

// 判断不全时（标记没读到也没有上次存下的，或书库还没到）先全部模糊，避免未遮挡封面闪现；取不到账号时跳过。
func (a *app) nsfwBlurred(m *manga) bool {
	if !a.cfg.nsfwBlur() || a.nsfwRevealed {
		return false
	}
	if !a.nsfwKnown() {
		return !a.marks.noUser
	}
	return a.isNSFW(m)
}

// homeHidden：首页里不出现的 NSFW 作品（同网页版「隐藏 NSFW 内容」，Shift + H 临时显示时也放开）。
// 统计照算，只从列出作品的地方去掉。
func (a *app) homeHidden(m *manga) bool {
	if !a.cfg.nsfwHide() || a.nsfwRevealed {
		return false
	}
	return a.homeHidePending() || a.isNSFW(m)
}

// 开着隐藏时，书库和标记都到了才判断得全（整个分类、图源标的 NSFW 要靠书库里的分类和图源，首页各查询不带这些），
// 之前一律先不列，免得敏感作品先露一下；取不到账号、标记用不了时不拦。书库载入成功后总会接着读标记。
func (a *app) homeHidePending() bool {
	return a.cfg.nsfwHide() && !a.nsfwRevealed && !a.marks.noUser && !a.nsfwKnown()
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

// nsfwBlurLevel 是随 show 渐变的模糊程度：0 清晰，1 全模糊。起始值取此刻应有的状态，
// 换一部作品即重新建立，NSFW 封面第一帧就是全模糊，不会从上一部的清晰状态渐变过去。
func (a *app) nsfwBlurLevel(m *manga, show func() bool) *ui.Animated {
	want := live(func() float32 {
		if (show != nil && show()) || !a.nsfwBlurred(m) {
			return 0
		}
		return 1
	})
	k := ui.NewAnimated(ui.Untrack(want), nsfwBlurAnim)
	// 减少动画时 Animated 自己直接跳到目标
	ui.Watch(want, func(target, _ float32) { k.Set(target) })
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

// 与分类/来源继承结果一致时删掉手动覆盖键，对齐网页版 setManga。
func (a *app) setNSFW(ms []*manga, want bool) {
	if !a.marksReady(marks.NSFW) {
		return
	}
	// 单部的值要和分类、图源继承来的比（Write），快照里的分类可能过时，会写成删掉
	if a.libraryStale {
		a.say(a.messages().LibraryStillRefreshing())
		return
	}
	k := a.nsfwMarks()
	groups := map[string][]string{} // value -> keys，"" 表示删除
	for _, m := range ms {
		if lib := a.mangaByID(m.id); lib != nil {
			m = lib
		}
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
	failed := func(err error) {
		if err != nil {
			a.fail(a.messages().LibraryNSFWMarkFailed(errorDetail(a.messages(), err)))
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
	if a.marksReady(marks.NSFW) {
		a.writeNSFWWhole(marks.NSFWCategoryKey(id), on, nsfwWholeCategory)
	}
}

func (a *app) setNSFWSource(id string, on bool) {
	if a.marksReady(marks.NSFW) {
		a.writeNSFWWhole(marks.NSFWSourceKey(id), on, nsfwWholeSource)
	}
}

func (a *app) writeNSFWWhole(key string, on bool, what nsfwWholeKind) {
	var value *string
	if on {
		one := "1"
		value = &one
	}
	a.writeMarkKeys(marks.NSFW, []string{key}, value, func(err error) {
		if err != nil {
			m := a.messages()
			a.fail(m.LibraryNSFWKindMarkFailed(what.label(m), errorDetail(a.messages(), err)))
		}
	})
}

func (a *app) nsfwKeyPending(key string) bool { return a.marks.pending[key] }

// 源于分类或来源时，点击将写入单部放行覆盖；标记未就绪时不显示。
func (a *app) nsfwMenuItem(m *manga) []menuItem {
	if !a.marksReady(marks.NSFW) {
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
		if !a.isNSFW(m) {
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
				if k.Sources[sr.id] {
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
						settingSwitch(sr.name, languageName(m, langGroup(sr.lang)), live(func() bool { return a.nsfwMarks().Sources[sr.id] }),
							live(func() bool { return a.nsfwKeyPending(key) }),
							func(v bool) { a.setNSFWSource(sr.id, v) })
					})
				}
			})
		}
	})
}

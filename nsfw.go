package main

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 作品/分类/来源 NSFW 标记存服务端全局元数据（与网页版互通，规则见 internal/marks/nsfw.go）；
// 模糊开关仅存本机，Shift + H 临时全显且不持久化。

var (
	iconEye    = lucide(`<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/>`)
	iconEyeOff = lucide(`<path d="M10.7 5.1A10 10 0 0 1 12 5c6.5 0 10 7 10 7a17 17 0 0 1-2.2 3.2"/><path d="M6.6 6.6A17 17 0 0 0 2 12s3.5 7 10 7a10 10 0 0 0 5.4-1.6"/><path d="M9.9 9.9a3 3 0 0 0 4.2 4.2"/><path d="m2 2 20 20"/>`)
)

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
	user := 0
	if m.user != nil {
		user = *m.user
	}
	values := m.values
	if m.user == nil {
		values = nil
	}
	m.nsfw, m.nsfwRev = marks.ParseNSFW(user, values), m.rev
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

// 键里带作品 id：列表按位置复用元素时，换进来的 NSFW 封面拿到新的通道、第一帧就是全模糊，
// 不会从上一部的清晰状态渐变过去而露出几帧原图。
type nsfwBlurKey struct{ id int }

func (a *app) nsfwImage(img ui.Element, m *manga, show bool) ui.Element {
	k := a.nsfwBlurLevel(img, m, show)
	if k <= 0 {
		return img
	}
	s := 1 + (nsfwBlurScale-1)*k
	return img.Blur(nsfwBlurSigma * k).Transform(ui.Scaling(s, s))
}

// nsfwBlurLevel 返回此刻的模糊程度：0 清晰，1 全模糊。
func (a *app) nsfwBlurLevel(img ui.Element, m *manga, show bool) float32 {
	var target float32
	if !show && a.nsfwBlurred(m) {
		target = 1
	}
	return img.AnimateTo(nsfwBlurKey{m.id}, target, nsfwBlurAnim)
}

func (a *app) toggleNSFWReveal(c *ui.Context) {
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
	user := *a.marks.user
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
			groups[v] = append(groups[v], marks.NSFWMangaKey(user, m.id))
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
		a.writeNSFWWhole(marks.NSFWCategoryKey(*a.marks.user, id), on, nsfwWholeCategory)
	}
}

func (a *app) setNSFWSource(id string, on bool) {
	if a.marksReady(marks.NSFW) {
		a.writeNSFWWhole(marks.NSFWSourceKey(*a.marks.user, id), on, nsfwWholeSource)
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

func (a *app) nsfwSettings(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	if a.settingsFresh {
		a.loadMarks(marks.NSFW)
		if a.browse == nil {
			a.openBrowse()
		}
	}
	sectionHead(c, m.LibraryPrivacy(), "", nil).Margin(30, 0, 6, 0)
	if settingSwitch(c, m.LibraryHideNSFW(), m.LibraryHideNSFWHint(), a.cfg.nsfwHide(), false) {
		a.cfg.NSFWHide = onOff(!a.cfg.nsfwHide())
		a.saveConfig()
	}
	if settingSwitch(c, m.LibraryBlurNSFWCovers(), m.LibraryBlurNSFWHint(), a.cfg.nsfwBlur(), false) {
		a.cfg.setNSFWBlur(!a.cfg.nsfwBlur())
		a.saveConfig()
	}
	if settingSwitch(c, m.LibraryRevealTemporarily(), m.LibraryRevealTemporarilyHint(), a.nsfwRevealed, false) {
		a.nsfwRevealed = !a.nsfwRevealed
	}
	if !a.marksReady(marks.NSFW) {
		switch l := a.marks.loads[marks.NSFW]; {
		case a.marks.noUser:
			settingHint(c, m.LibraryNSFWNoUser()).Margin(8, 0, 0, 0)
		case l != nil && l.err != "" && !l.busy:
			problemLine(c, m.LibraryNSFWLoadFailed(l.err), func() { a.loadMarks(marks.NSFW) })
		}
		return
	}
	k := a.nsfwMarks()
	var cats []category
	for _, cat := range a.categories {
		if !cat.isDefault {
			cats = append(cats, cat)
		}
	}
	if len(cats) > 0 {
		sectionHead(c, m.LibraryAllCategoryNSFW(), "", nil).Margin(24, 0, 6, 0)
		for _, cat := range cats {
			key := marks.NSFWCategoryKey(*a.marks.user, cat.id)
			// 防止分类、来源与其他设置重名导致 UI 节点 key 冲突
			ui.Column(c.Key(key)).Children(func() {
				if settingSwitch(c, cat.name, "", k.Categories[cat.id], a.nsfwKeyPending(key)) {
					a.setNSFWCategory(cat.id, !k.Categories[cat.id])
				}
			})
		}
	}
	var sources []source
	if b := a.browse; b != nil {
		for _, s := range b.sources {
			if !s.local() {
				sources = append(sources, s)
			}
		}
	}
	if len(sources) == 0 {
		return
	}
	sectionHead(c, m.LibraryAllSourceNSFW(), "", nil).Margin(24, 0, 6, 0)
	ui.Text(c, m.LibraryAllSourceNSFWHint()).FontSize(fontSmall).TextColor(t.TextMuted).Wrap().Margin(0, 0, 6, 0)
	for _, s := range sources {
		key := marks.NSFWSourceKey(*a.marks.user, s.id)
		ui.Column(c.Key(key)).Children(func() {
			if settingSwitch(c, s.name, languageName(locales.In(c.Locale()), langGroup(s.lang)), k.Sources[s.id], a.nsfwKeyPending(key)) {
				a.setNSFWSource(s.id, !k.Sources[s.id])
			}
		})
	}
}

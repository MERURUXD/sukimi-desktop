package main

import (
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// NSFW：作品、分类、来源三种标记存在服务端的全局元数据里，和网页版互通，规则见 internal/marks/nsfw.go。
// 显示开关只存在本机（同网页版只存在浏览器里）：书库、更新、历史、浏览里模糊封面，悬停看清；
// Shift + H 临时全部显示，不保存，换会话就收回。

var (
	iconEye    = lucide(`<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/>`)
	iconEyeOff = lucide(`<path d="M10.7 5.1A10 10 0 0 1 12 5c6.5 0 10 7 10 7a17 17 0 0 1-2.2 3.2"/><path d="M6.6 6.6A17 17 0 0 0 2 12s3.5 7 10 7a10 10 0 0 0 5.4-1.6"/><path d="M9.9 9.9a3 3 0 0 0 4.2 4.2"/><path d="m2 2 20 20"/>`)
)

// nsfwBlurSigma 是模糊的程度，同网页版 blur(18px)；放大一点再模糊，边上不透出底色。
const (
	nsfwBlurSigma = 18
	nsfwBlurScale = 1.15
)

// nsfwMarks 是当前账号的标记，没读到时是空的。跟着 markState.rev 重算。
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

// nsfwReason 是这部为什么算 NSFW。书库里的以书库那份为准（分类、来源最全）。
func (a *app) nsfwReason(m *manga) marks.NSFWReason {
	if !a.marksReady(marks.NSFW) {
		return marks.NotNSFW
	}
	if lib := a.mangaByID(m.id); lib != nil {
		m = lib
	}
	return a.nsfwMarks().Reason(m.id, m.categories, m.source)
}

func (a *app) isNSFW(m *manga) bool { return a.nsfwReason(m) != marks.NotNSFW }

// nsfwBlurred：这部的封面要模糊。悬停时由各格子自己放开。
// 标记还没读到（或读失败）时不知道哪部算，全部先模糊，免得先露出来再糊上；
// 取不到账号时标记用不了，不模糊。
func (a *app) nsfwBlurred(m *manga) bool {
	if !a.cfg.nsfwBlur() || a.nsfwRevealed {
		return false
	}
	if !a.marksReady(marks.NSFW) {
		return !a.marks.noUser
	}
	return a.isNSFW(m)
}

// nsfwImage 画一张可能要模糊的封面：模糊时放大一点，边上不透出底色；show 为真（悬停、聚焦）时看清。
func (a *app) nsfwImage(img ui.Element, m *manga, show bool) ui.Element {
	if show || !a.nsfwBlurred(m) {
		return img
	}
	return blurNSFWImage(img)
}

func blurNSFWImage(img ui.Element) ui.Element {
	return img.Blur(nsfwBlurSigma).Transform(ui.Scaling(nsfwBlurScale, nsfwBlurScale))
}

// toggleNSFWReveal 临时显示全部 NSFW 封面，再按一次恢复。
func (a *app) toggleNSFWReveal(c *ui.Context) {
	a.nsfwRevealed = !a.nsfwRevealed
	if a.nsfwRevealed {
		c.Toast("已临时显示 NSFW 内容，再按 Shift + H 或重启后恢复")
	} else {
		c.Toast("已恢复模糊 NSFW 内容")
	}
}

// setNSFW 把一批作品设成（或取消）NSFW：和分类、来源判定一致的删掉手动键，以后跟着它们走；
// 已经是这个值的跳过。同网页版 setManga。
func (a *app) setNSFW(ms []*manga, want bool) {
	if !a.marksReady(marks.NSFW) {
		return
	}
	user := *a.marks.user
	k := a.nsfwMarks()
	groups := map[string][]string{} // 要写的值 → 键，"" 是删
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
	a.message = ""
	failed := func(err error) {
		if err != nil {
			a.message = "没能修改 NSFW 标记：" + err.Error()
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

// setNSFWCategory、setNSFWSource 把整个分类、来源设成（或取消）NSFW。
func (a *app) setNSFWCategory(id int, on bool) {
	if a.marksReady(marks.NSFW) {
		a.writeNSFWWhole(marks.NSFWCategoryKey(*a.marks.user, id), on, "分类")
	}
}

func (a *app) setNSFWSource(id string, on bool) {
	if a.marksReady(marks.NSFW) {
		a.writeNSFWWhole(marks.NSFWSourceKey(*a.marks.user, id), on, "来源")
	}
}

func (a *app) writeNSFWWhole(key string, on bool, what string) {
	var value *string
	if on {
		one := "1"
		value = &one
	}
	a.message = ""
	a.writeMarkKeys(marks.NSFW, []string{key}, value, func(err error) {
		if err != nil {
			a.message = "没能修改" + what + "的 NSFW 标记：" + err.Error()
		}
	})
}

// nsfwKeyPending：这个键正在写，开关置灰。
func (a *app) nsfwKeyPending(key string) bool { return a.marks.pending[key] }

// nsfwMenuItem 是作品的「标为 NSFW」开关（详情页「更多」、书库右键）；因分类、来源算的注明来由，
// 点了是单独放行这一部。还没读到标记时不显示。
func (a *app) nsfwMenuItem(m *manga) []menuItem {
	if !a.marksReady(marks.NSFW) {
		return nil
	}
	label, icon, want := "标为 NSFW", iconEyeOff, true
	switch a.nsfwReason(m) {
	case marks.NSFWManual:
		label, icon, want = "取消 NSFW", iconEye, false
	case marks.NSFWCategory:
		label, icon, want = "取消 NSFW（来自分类）", iconEye, false
	case marks.NSFWSource:
		label, icon, want = "取消 NSFW（来自来源）", iconEye, false
	}
	return []menuItem{{label: label, icon: icon, do: func() { a.setNSFW([]*manga{m}, want) }}}
}

// allNSFW：选中的都已是 NSFW，多选栏的按钮该变成取消。
func (a *app) allNSFW(ms []*manga) bool {
	for _, m := range ms {
		if !a.isNSFW(m) {
			return false
		}
	}
	return len(ms) > 0
}

// nsfwSettings 是设置 › 外观里的「隐私」：显示开关只存在本机，分类和来源的标记存在服务端，同网页版 NsfwSettings。
func (a *app) nsfwSettings(c *ui.Context) {
	t := c.Theme()
	if a.settingsFresh {
		a.loadMarks(marks.NSFW) // 网页版那边改过的，进来时取到
		if a.browse == nil {
			a.openBrowse() // 来源列表借浏览页的
		}
	}
	sectionHead(c, "隐私", "NSFW 内容的显示方式", nil).Margin(30, 0, 6, 0)
	if settingSwitch(c, "列表里模糊 NSFW 封面", "书库、更新、历史和浏览里模糊，鼠标指上去看清；开关只存在这台电脑", a.cfg.nsfwBlur(), false) {
		a.cfg.setNSFWBlur(!a.cfg.nsfwBlur())
		a.saveConfig()
	}
	if settingSwitch(c, "临时显示全部", "任意页面按 Shift + H 切换；重启后恢复", a.nsfwRevealed, false) {
		a.nsfwRevealed = !a.nsfwRevealed
	}
	if !a.marksReady(marks.NSFW) {
		if a.marks.noUser {
			settingHint(c, "取不到当前账号，分类和来源的 NSFW 标记用不了").Margin(8, 0, 0, 0)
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
		sectionHead(c, "整个分类视为 NSFW", "", nil).Margin(24, 0, 6, 0)
		for _, cat := range cats {
			key := marks.NSFWCategoryKey(*a.marks.user, cat.id)
			// 分类、来源可能和别的设置重名，按键隔开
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
	sectionHead(c, "整个来源视为 NSFW", "", nil).Margin(24, 0, 6, 0)
	ui.Text(c, "其中的作品全部视为 NSFW；个别作品可以在详情页的「更多」里单独取消").FontSize(fontSmall).TextColor(t.TextMuted).Wrap().Margin(0, 0, 6, 0)
	for _, s := range sources {
		key := marks.NSFWSourceKey(*a.marks.user, s.id)
		ui.Column(c.Key(key)).Children(func() {
			if settingSwitch(c, s.name, langName(langGroup(s.lang)), k.Sources[s.id], a.nsfwKeyPending(key)) {
				a.setNSFWSource(s.id, !k.Sources[s.id])
			}
		})
	}
}

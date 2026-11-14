package main

import (
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// favoriteCategory 是书库「特别关心」标签的 shelf.category，排在分类后面、稍后再看前面，同网页版。
// 服务端只检查书库里作品的更新，所以特别关心只在书库里显示：标记留着的作品移出书库后不列，加回来就恢复。
const favoriteCategory = -3

// 离开不到这么久回来不提示，免得切出去一下就弹一次；提示停留的时间。同网页版 AWAY_MIN_SEC、SHOW_MS
const (
	awayMinSec = 30 * 60
	awayShow   = 8 * time.Second
)

// isFavorite：这部作品标着特别关心。
func (a *app) isFavorite(id int) bool {
	_, ok := a.markTimes(marks.Favorite)[id]
	return ok
}

// favoriteItems 是书库里标着特别关心的作品，书库的顺序。
func (a *app) favoriteItems() []*manga {
	if !a.marksReady(marks.Favorite) {
		return nil
	}
	times := a.markTimes(marks.Favorite)
	var out []*manga
	for _, m := range a.mangas {
		if _, ok := times[m.id]; ok {
			out = append(out, m)
		}
	}
	return out
}

// favoritesFirst 把特别关心挪到排好序的列表最前，两组内部保持原来的顺序。同网页版 favoritesFirst。
func favoritesFirst(list []*manga, favorites map[int]int64) []*manga {
	if len(favorites) == 0 {
		return list
	}
	top := make([]*manga, 0, len(list))
	var rest []*manga
	for _, m := range list {
		if _, ok := favorites[m.id]; ok {
			top = append(top, m)
		} else {
			rest = append(rest, m)
		}
	}
	return append(top, rest...)
}

// setFavorites 一次标记或取消一批（详情页开关、右键、多选共用）。值是标记时间（秒），同网页版。
// 只对书库里的作品生效：稍后再看里混着不在书库的，多选时跳过它们。
func (a *app) setFavorites(ids []int, on bool) {
	if !a.marksReady(marks.Favorite) {
		return
	}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id int) bool {
		return a.mangaByID(id) == nil || a.markPending(marks.Favorite, id)
	})
	if len(ids) == 0 {
		return
	}
	a.message = ""
	if !on {
		a.deleteMarks(marks.Favorite, ids, func(err error) {
			if err != nil {
				a.message = "没能取消特别关心：" + err.Error()
			}
		})
		return
	}
	now := a.now
	if now.IsZero() {
		now = time.Now()
	}
	a.setMarks(marks.Favorite, ids, strconv.FormatInt(now.Unix(), 10), func(err error) {
		if err != nil {
			a.message = "没能设为特别关心：" + err.Error()
		}
	})
}

// allFavorite：选中的书库作品都已是特别关心，多选栏的按钮该变成取消。
func (a *app) allFavorite(ids []int) bool {
	n := 0
	for _, id := range ids {
		if a.mangaByID(id) == nil {
			continue
		}
		if !a.isFavorite(id) {
			return false
		}
		n++
	}
	return n > 0
}

// favoriteMenuItem 是书库封面右键菜单里的特别关心开关；不在书库或还没读到标记时不显示。
func (a *app) favoriteMenuItem(id int) []menuItem {
	if !a.marksReady(marks.Favorite) || a.mangaByID(id) == nil {
		return nil
	}
	on := a.isFavorite(id)
	label := "特别关心"
	if on {
		label = "取消特别关心"
	}
	return []menuItem{{label: label, do: func() { a.setFavorites([]int{id}, !on) }}}
}

// favoritePill 是详情页的特别关心开关，标了染灰；不在书库、还没读到标记时不显示。
func (a *app) favoritePill(c *ui.Context, m *manga) {
	if !a.marksReady(marks.Favorite) || !a.inLibrary(m) {
		return
	}
	on := a.isFavorite(m.id)
	icon, label, tip := iconStar, "特别关心", "特别关心"
	if on {
		icon, label, tip = iconStarFill, "取消特别关心", "已特别关心，点了取消"
	}
	b := glassButton(iconPill(c.Key("favorite"), label, icon).Tooltip(tip).Size(36, 36).Radius(18).Shrink(0).Checked(on), c.Theme(), on)
	if a.markPending(marks.Favorite, m.id) {
		b.Disabled(true)
	}
	if b.Clicked() {
		a.setFavorites([]int{m.id}, !on)
	}
}

// awayState 是「离开期间 N 部特别关心更新了」的提示。
// 离开指窗口藏到托盘、最小化或退出，和网页版的切走标签页对应；只切到别的窗口不算。
type awayState struct {
	away    bool  // 现在算离开着，离开时间已经记下，重复的离开事件不再改
	since   int64 // 要比较的离开时间（秒），0 表示没有要比较的；比较一次就清掉
	shown   int   // 正在提示的部数，0 不提示
	showSeq int   // 每次提示加一，自动收起时对得上才收
}

// leaveWindow 在窗口藏起、最小化、退出时记下离开时间，存在配置里，关掉程序再打开也能比较。
// 带上账号：换了账号回来不拿别人的离开时间比。
func (a *app) leaveWindow() {
	w := &a.awayState
	if w.away || a.screen != screenMain || a.marks.user == nil {
		return
	}
	w.away = true
	a.cfg.LeftAt, a.cfg.LeftUser = time.Now().Unix(), *a.marks.user
	a.saveConfig()
}

// backToWindow 在窗口重新出现时调：离开够久、有特别关心，就重新载入书库再比较，
// 内存里的书库是离开前的，可能没收到离开期间的更新。
func (a *app) backToWindow() {
	w := &a.awayState
	if !w.away {
		return
	}
	w.away = false
	if a.screen != screenMain {
		return
	}
	w.since = a.cfg.LeftAt
	if time.Now().Unix()-w.since < awayMinSec || len(a.favoriteItems()) == 0 {
		w.since = 0
		return
	}
	a.loadLibrary() // 载完会重读标记，标记读到后 checkAway
}

// startAway 在进入主界面时调：拿上次离开（多半是退出程序）的时间，等书库和标记载入后比较。
func (a *app) startAway() {
	a.awayState = awayState{since: a.cfg.LeftAt}
}

// checkAway 在书库和特别关心都是最新的时候比较一次：离开之后抓到新章节、现在还没读完的特别关心。
// 书库还在载入时先不比，等载完重读标记再来。
func (a *app) checkAway() {
	w := &a.awayState
	if w.since == 0 || a.busy || !a.marksReady(marks.Favorite) || a.marks.loads[marks.Favorite].busy {
		return
	}
	since := w.since
	w.since = 0
	if *a.marks.user != a.cfg.LeftUser || time.Now().Unix()-since < awayMinSec {
		return
	}
	n := len(awayUpdates(a.favoriteItems(), since))
	if n == 0 {
		return
	}
	w.shown = n
	w.showSeq++
	seq := w.showSeq
	time.AfterFunc(awayShow, func() {
		a.post(func() {
			if w.showSeq == seq {
				w.shown = 0
			}
		})
	})
}

// awayUpdates 是离开（leftAt，秒）之后抓到新章节、还有没读的特别关心。同网页版 awayUpdates，
// 用最新一话的抓取时间比，不用发布时间：旧章节刚抓到也是离开期间出现的。
func awayUpdates(favorites []*manga, leftAt int64) []*manga {
	var out []*manga
	for _, m := range favorites {
		if m.unread > 0 && m.fetched > leftAt {
			out = append(out, m)
		}
	}
	return out
}

// openFavorites 从离开提示去书库的「特别关心」标签。
func (a *app) openFavorites() {
	a.awayState.shown = 0
	if a.reader != nil {
		return
	}
	a.section, a.detail, a.picking = sectionLib, nil, false
	a.shelf.category = favoriteCategory
	a.shelfList.ScrollTo(0, ui.Start)
}

// awayView 是浮在内容区底部的离开提示：点了去特别关心，叉掉关闭，过一会自己收起。
// 放在「最近在读」条上面，不挡住它。w 是窗口上一帧的宽度。
func (a *app) awayView(c *ui.Context, w float32) {
	n := a.awayState.shown
	if n == 0 || a.screen != screenMain {
		return
	}
	t := c.Theme()
	text := "离开期间 " + strconv.Itoa(n) + " 部特别关心更新了"
	barW := min(420, w-sideRoom-2*edge)
	left := sideRoom + max(0, (w-sideRoom-barW)/2)
	bar := ui.Row(c.Key("away")).Absolute().Left(left).Bottom(20 + barH + 12).Width(barW).Height(barH).Padding(barPad).Gap(4).
		AlignItems(ui.Center).Radius(barH / 2).Label(text)
	navGlass(bar).Children(func() {
		open := ui.ButtonBase(c.Key("away-open")).Label(text+"，去看看").Height(barBtn).Grow(1).MinWidth(0).Padding(0, 10, 0, 12).Gap(8).
			Radius(barBtn / 2).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconStarFill).Size(16, 16).Shrink(0)
			ui.Text(c, text).FontSize(fontBody).FontWeight(600).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			ui.Spacer(c)
			ui.Icon(c, iconChevronRight).Size(14, 14).Shrink(0).TextColor(t.TextMuted)
		})
		if open.Hovered() {
			open.Background(rowHover)
		}
		open.OnClick(a.openFavorites)
		closeB := ui.ButtonBase(c.Key("away-close")).Label("关闭提示").Tooltip("关闭提示").Size(barBtn, barBtn).Radius(barBtn / 2).Center().
			Shrink(0).TextColor(t.TextMuted).Children(func() { ui.Icon(c, iconClose).Size(13, 13) })
		if closeB.Hovered() {
			closeB.Background(rowHover)
		}
		closeB.OnClick(func() { a.awayState.shown = 0 })
	})
}

package main

import (
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 仅作用于书库内作品（服务端只检查书库作品的更新），移出书库时保留标记但不列出，加回即恢复。
const favoriteCategory = -3

// 离开阈值与提示停留时间，对齐网页版 AWAY_MIN_SEC、SHOW_MS。
const (
	awayMinSec = 30 * 60
	awayShow   = 8 * time.Second
)

func (a *app) isFavorite(id int) bool {
	_, ok := a.markTimes(marks.Favorite)[id]
	return ok
}

// favoriteItems 用来显示，可以按上次存下的标记列；离开提醒另外等最新的（checkAway）。
func (a *app) favoriteItems() []*manga {
	if !a.marksShown(marks.Favorite) {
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

// 标记值为 Unix 秒（对齐网页版），非书库作品跳过。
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
	if !on {
		a.deleteMarks(marks.Favorite, ids, func(err error) {
			if err != nil {
				a.fail(a.messages().LibraryUnfavoriteFailed(errorDetail(a.messages(), err)))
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
			a.fail(a.messages().LibraryFavoriteFailed(errorDetail(a.messages(), err)))
		}
	})
}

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

func (a *app) favoriteMenuItem(id int) []menuItem {
	if !a.marksReady(marks.Favorite) || a.mangaByID(id) == nil {
		return nil
	}
	on := a.isFavorite(id)
	messages := a.messages()
	label := messages.LibraryFavorite()
	if on {
		label = messages.LibraryUnfavorite()
	}
	return []menuItem{{label: label, do: func() { a.setFavorites([]int{id}, !on) }}}
}

// markMenuItems 是更新、历史这类列表右键里的作品标记：特别关心（仅书库内）和稍后再看，前面带一条分隔线。
func (a *app) markMenuItems(id int) []menuItem {
	items := append(a.favoriteMenuItem(id), a.laterMenuItem(id)...)
	if len(items) == 0 {
		return nil
	}
	return append([]menuItem{{separator: true}}, items...)
}

func (a *app) favoritePill(c *ui.Context, m *manga) {
	if !a.marksReady(marks.Favorite) || !a.inLibrary(m) {
		return
	}
	on := a.isFavorite(m.id)
	messages := locales.In(c.Locale())
	icon, label, tip := iconStar, messages.LibraryFavorite(), messages.LibraryFavoriteTip()
	if on {
		icon, label, tip = iconStarFill, messages.LibraryUnfavorite(), messages.LibraryFavoritedTip()
	}
	b := glassButton(iconPill(c.Key("favorite"), label, icon).Tooltip(tip).Size(36, 36).Radius(18).Shrink(0).Checked(on), c.Theme(), on)
	if a.markPending(marks.Favorite, m.id) {
		b.Disabled(true)
	}
	if b.Clicked() {
		a.setFavorites([]int{m.id}, !on)
	}
}

// 离开指窗口藏到托盘、最小化或退出（对应网页版切走标签页）；仅切到别的窗口不算。
type awayState struct {
	away    bool
	since   int64 // 待比较的离开时间（秒），比较一次后清零
	shown   int
	showSeq int // 每次弹窗递增，定时自动收起时需匹配才关闭
}

func (a *app) leaveWindow() {
	a.windowAway = true
	a.syncAwake()
	w := &a.awayState
	if w.away || a.screen != screenMain || a.marks.user == nil {
		return
	}
	w.away = true
	a.cfg.LeftAt, a.cfg.LeftUser = time.Now().Unix(), *a.marks.user
	a.saveConfig()
}

// 内存书库仍为离开前快照，需重载后再触发 checkAway 比较离开期间的更新。
func (a *app) backToWindow() {
	a.windowAway = false
	a.syncAwake()
	a.quickenDownloads()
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
	a.loadLibrary() // 载完重读标记后触发 checkAway
}

func (a *app) startAway() {
	a.awayState = awayState{since: a.cfg.LeftAt}
}

// 需等书库和特别关心标记都就绪后再比较。
func (a *app) checkAway() {
	w := &a.awayState
	// 快照里的更新时间是上次的，拿它比会把离开期间的更新算漏；刷新失败时 busy 已清，所以另看 libraryStale
	if w.since == 0 || a.busy || a.libraryStale || !a.marksReady(marks.Favorite) || a.marks.loads[marks.Favorite].busy {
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

// 按抓取时间 fetched 而非发布时间比较：旧章节刚被抓取也算离开期间的新更新，对齐网页版。
func awayUpdates(favorites []*manga, leftAt int64) []*manga {
	var out []*manga
	for _, m := range favorites {
		if m.unread > 0 && m.fetched > leftAt {
			out = append(out, m)
		}
	}
	return out
}

func (a *app) openFavorites() {
	a.awayState.shown = 0
	if a.reader != nil {
		return
	}
	a.section, a.detail, a.picking = sectionLib, nil, false
	a.shelf.category = favoriteCategory
	a.shelfList.ScrollTo(0, ui.Start)
}

// 有其他底部浮条时叠在其上方，避免遮挡。
func (a *app) awayView(c *ui.Context, w float32) {
	n := a.awayState.shown
	if n == 0 || a.screen != screenMain {
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	text := m.LibraryFavoriteUpdates(n)
	openText := m.LibraryFavoriteUpdatesOpen(n)
	barW := min(420, w-sideRoom-2*edge)
	left := sideRoom + max(0, (w-sideRoom-barW)/2)
	bottom := float32(20)
	if a.floor > 0 {
		bottom = a.floor + 12
	}
	a.raiseFloor(bottom + barH)
	bar := ui.Row(c.Key("away")).Absolute().Left(left).Bottom(bottom).Width(barW).Height(barH).Padding(barPad).Gap(4).
		AlignItems(ui.Center).Radius(barH / 2).Label(text)
	navGlass(bar).Children(func() {
		open := ui.ButtonBase(c.Key("away-open")).Label(openText).Height(barBtn).Grow(1).MinWidth(0).Padding(0, 10, 0, 12).Gap(8).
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
		closeB := ui.ButtonBase(c.Key("away-close")).Label(m.LibraryCloseNotice()).Tooltip(m.LibraryCloseNotice()).Size(barBtn, barBtn).Radius(barBtn / 2).Center().
			Shrink(0).TextColor(t.TextMuted).Children(func() { ui.Icon(c, iconClose).Size(13, 13) })
		if closeB.Hovered() {
			closeB.Background(rowHover)
		}
		closeB.OnClick(func() { a.awayState.shown = 0 })
	})
}

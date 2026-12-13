package app

import (
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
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

func (a *app) favoriteInLibrary(id int) bool {
	if a.mangaByID(id) != nil {
		return true
	}
	w := a.personalWork(id)
	return w != nil && slices.ContainsFunc(w.MangaIDs, func(member int) bool {
		return a.mangaByID(member) != nil
	})
}

// favoriteItems 用来显示，可以按上次存下的标记列；离开提醒另外等最新的（checkAway）。
func (a *app) favoriteItems() []*manga {
	if !a.marksShown(marks.Favorite) {
		return nil
	}
	times := a.markTimes(marks.Favorite)
	var out []*manga
	seen := make(map[int64]bool)
	for _, m := range a.mangas {
		if _, ok := times[m.id]; !ok {
			continue
		}
		w := a.personalWork(m.id)
		if w == nil {
			out = append(out, m)
			continue
		}
		if seen[w.ID] {
			continue
		}
		seen[w.ID] = true
		if card := a.shelfWorks[w.PrimaryMangaID]; card != nil && card.id == w.PrimaryMangaID &&
			card.work.ID == w.ID && card.work.Revision == w.Revision {
			var members []*manga
			for _, id := range w.MangaIDs {
				if member := a.mangaByID(id); member != nil {
					members = append(members, member)
				}
			}
			a.countWork(card, members)
			m = card
		} else if primary := a.mangaByID(w.PrimaryMangaID); primary != nil {
			m = primary
		}
		out = append(out, m)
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
		return !a.favoriteInLibrary(id) || a.markPending(marks.Favorite, id)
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
		if !a.favoriteInLibrary(id) {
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
	if !a.marksReady(marks.Favorite) || !a.favoriteInLibrary(id) {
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

func (a *app) favoritePill(m *manga) {
	c := ui.Current()
	messages := locales.In(c.Locale())
	show := live(func() bool { return a.marksReady(marks.Favorite) && a.favoriteInLibrary(m.id) })
	ui.Show(show, func() {
		on := live(func() bool { return a.isFavorite(m.id) })
		label := live(func() string {
			if a.isFavorite(m.id) {
				return messages.LibraryUnfavorite()
			}
			return messages.LibraryFavorite()
		})
		tip := live(func() string {
			if a.isFavorite(m.id) {
				return messages.LibraryFavoritedTip()
			}
			return messages.LibraryFavoriteTip()
		})
		pending := live(func() bool { return a.markPending(marks.Favorite, m.id) })
		hov := ui.NewSignal(false)
		b := ui.ButtonBase().Label(label).Tooltip(tip).Checked(on).Disabled(pending).Style(
			s.Width(36), s.Height(36), s.Radius(18), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		)
		t := ui.Untrack(c.Theme)
		ui.Effect(func() {
			var tint s.Color
			if on() {
				tint = heroOnTint(t)
			}
			tintedGlassButton(b, tint)
		})
		b.OnHover(hov.Set)
		b.Children(func() {
			ui.Show(on, func() {
				animIcon(iconStarFill, 15, iconAnimOpts{Hovered: hov.Get})
			})
			ui.Show(func() bool { return !on() }, func() {
				animIcon(iconStar, 15, iconAnimOpts{Hovered: hov.Get})
			})
		})
		b.OnClick(act(func() {
			a.setFavorites([]int{m.id}, !a.isFavorite(m.id))
		}))
	})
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
	// 书库只带已收藏成员的更新时间，未收藏成员合成一批另取。
	var missing []int
	for _, m := range a.favoriteItems() {
		if group := a.personalWork(m.id); group != nil {
			for _, id := range group.MangaIDs {
				if a.mangaByID(id) == nil {
					missing = append(missing, id)
				}
			}
		}
	}
	if len(missing) == 0 || a.conn == nil {
		a.showAwayUpdates(a.awayUpdateCount(since, nil))
		return
	}
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		found, _ := s.MangaSummaries(ctx, missing)
		return func() {
			if w.away || a.cfg.LeftAt != since || a.marks.user == nil || a.cfg.LeftUser != *a.marks.user || a.libraryStale {
				return
			}
			byID := make(map[int]backend.Manga, len(found))
			for _, m := range found {
				byID[m.ID] = m
			}
			a.showAwayUpdates(a.awayUpdateCount(since, byID))
		}
	})
}

func (a *app) showAwayUpdates(n int) {
	if n == 0 {
		return
	}
	w := &a.awayState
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

// 按抓取时间比较。未读数与抓取时间必须来自同一个成员。
func (a *app) awayUpdateCount(leftAt int64, outside map[int]backend.Manga) int {
	n := 0
	for _, m := range a.favoriteItems() {
		if w := a.personalWork(m.id); w != nil {
			if slices.ContainsFunc(w.MangaIDs, func(id int) bool {
				if member := a.mangaByID(id); member != nil {
					return member.unread > 0 && member.fetched > leftAt
				}
				member := outside[id]
				return member.Unread > 0 && member.LatestFetchedAt > leftAt
			}) {
				n++
			}
		} else if m.unread > 0 && m.fetched > leftAt {
			n++
		}
	}
	return n
}

func (a *app) openFavorites() {
	a.awayState.shown = 0
	if a.reader != nil {
		return
	}
	a.section, a.detail, a.picking = sectionLib, nil, false
	a.shelf.category = favoriteCategory
	a.shelfList.ScrollTo(0, s.Start)
}

// 有其他底部浮条时叠在其上方，避免遮挡。
func (a *app) awayView(w float32) {
	c := ui.Current()
	winSize := c.Size()
	ui.Show(live(func() bool { return a.awayState.shown > 0 && a.screen == screenMain }), func() {
		m := locales.In(c.Locale())
		text := live(func() string { return m.LibraryFavoriteUpdates(a.awayState.shown) })
		openText := live(func() string { return m.LibraryFavoriteUpdatesOpen(a.awayState.shown) })
		bar := ui.Row().Key("away").Label(text).Style(
			s.Position(s.Absolute), s.Height(barH), s.Padding(barPad), s.Gap(4), s.Align(s.Center), s.Radius(barH/2),
			s.Dynamic(func() s.Attr {
				epoch.Get()
				ww := winSize.Get().Width
				if ww <= 0 {
					ww = w
				}
				barW := min(420, max(ww-sideRoom-2*edge, 120))
				left := sideRoom + max(0, (ww-sideRoom-barW)/2)
				bottom := float32(20)
				if f := a.bottomFloor(); f > 0 {
					bottom = f + 12
				}
				return s.Of(s.Left(left), s.Bottom(bottom), s.Width(barW))
			}),
		)
		navGlass(bar).Children(func() {
			open := ui.ButtonBase().Key("away-open").Label(openText).Style(
				s.Height(barBtn), s.Grow(1), s.MinWidth(0), s.Padding(0, 10, 0, 12), s.Gap(8),
				s.Radius(barBtn/2), s.Align(s.Center), s.Hover(s.Background(rowHover)),
			)
			open.Children(func() {
				ui.Icon(iconStarFill).Style(s.Width(16), s.Height(16), s.NoShrink(true))
				ui.Text(text).Style(s.FontSize(fontBody), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
				ui.Spacer()
				ui.Icon(iconChevronRight).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
			})
			open.OnClick(act(a.openFavorites))

			closeB := ui.ButtonBase().Key("away-close").Label(m.LibraryCloseNotice()).Tooltip(m.LibraryCloseNotice()).Style(
				s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.TextColor(s.Palette.TextMuted), s.Hover(s.Background(rowHover)),
			)
			closeB.Children(func() { ui.Icon(iconClose).Style(s.Width(13), s.Height(13)) })
			closeB.OnClick(act(func() { a.awayState.shown = 0 }))
		})
	})
}

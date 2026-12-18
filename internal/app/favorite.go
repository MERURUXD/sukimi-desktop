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

// Only collected titles are eligible: the server checks library updates. Removing a title hides it without deleting the favorite mark; adding it back restores it.
const favoriteCategory = -3

// Away threshold and notice duration, matching AWAY_MIN_SEC and SHOW_MS in the web app.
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

// favoriteItems can display previously saved marks. The away notice waits for fresh marks in checkAway.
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

// Store marks in Unix seconds, matching the web app. Skip titles outside the library.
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
	icon := iconStar
	if on {
		icon = iconStarFill
	}
	return []menuItem{{label: a.messages().LibraryFavorite(), icon: icon, on: on, do: func() { a.setFavorites([]int{id}, !on) }}}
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

// Being away means minimizing, hiding to the tray, or quitting, analogous to leaving the web tab. Merely switching windows does not count.
type awayState struct {
	away    bool
	since   int64 // Away timestamp awaiting comparison, in seconds; clear it once compared.
	shown   int
	showSeq int // Sequence for this notice; an auto-dismiss timer must match it.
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

// The in-memory library predates the absence. Reload it before checkAway compares updates since the user left.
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
	a.loadLibrary() // Reload favorites after the library refresh, then run checkAway.
}

func (a *app) startAway() {
	a.awayState = awayState{since: a.cfg.LeftAt}
}

// Wait for both the library and favorite marks before comparing.
func (a *app) checkAway() {
	w := &a.awayState
	// Snapshot timestamps can miss updates during an absence. Check libraryStale as well as busy, since busy clears after a failed refresh.
	if w.since == 0 || a.busy || a.libraryStale || !a.marksReady(marks.Favorite) || a.marks.loads[marks.Favorite].busy {
		return
	}
	since := w.since
	w.since = 0
	if *a.marks.user != a.cfg.LeftUser || time.Now().Unix()-since < awayMinSec {
		return
	}
	// Library summaries only include timestamps for collected members; fetch uncollected members in one batch.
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

// Compare fetch times. An unread count and its fetch time must come from the same member.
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

// Stack the notice above other bottom bars to avoid overlap.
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
			openHov := ui.NewSignal(false)
			open.OnHover(openHov.Set)
			open.Children(func() {
				glassGlyph(iconStarFill, 16, iconAnimOpts{Hovered: openHov.Get})
				ui.Text(text).Style(s.FontSize(fontBody), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
				ui.Spacer()
				glassGlyph(iconChevronRight, 14, iconAnimOpts{Hovered: openHov.Get, Color: s.Palette.TextMuted})
			})
			open.OnClick(act(a.openFavorites))

			closeHov := ui.NewSignal(false)
			closeB := ui.ButtonBase().Key("away-close").Label(m.LibraryCloseNotice()).Tooltip(m.LibraryCloseNotice()).Style(
				s.Width(barBtn), s.Height(barBtn), s.Radius(barBtn/2),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.TextColor(s.Palette.TextMuted), s.Hover(s.Background(rowHover)),
			)
			closeB.OnHover(closeHov.Set)
			closeB.Children(func() {
				glassGlyph(iconClose, 13, iconAnimOpts{Hovered: closeHov.Get, Color: s.Palette.TextMuted})
			})
			closeB.OnClick(act(func() { a.awayState.shown = 0 }))
		})
	})
}

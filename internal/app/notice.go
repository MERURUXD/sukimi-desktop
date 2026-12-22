package app

import (
	"bytes"
	"image"
	"image/png"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	xdraw "golang.org/x/image/draw"
)

const noticeChapters = "new-chapters"

// Combine more than this many works into one summary to avoid a burst of notifications.
const noticeEach = 3

// Cover icon's longest edge in pixels, sized for high-scale Windows notifications.
const noticeImageMax = 256

// Zero manga denotes a multi-work summary without cover art.
type chapterNotice struct {
	id, title, chapter string
	count, manga       int
	cover, source      string
	series             [noticeEach]string
}

// rows must be sorted by fetch time descending.
func (a *app) chapterNotices(rows []update, since int64) []chapterNotice {
	type group struct {
		id    string
		first update
		n     int
	}
	var groups []*group
	at := map[string]*group{}
	for _, r := range rows {
		if r.fetched <= since || r.read {
			continue
		}
		id := noticeChapters + "-" + strconv.Itoa(r.manga)
		if w := a.personalWork(r.manga); w != nil {
			id = noticeChapters + "-work-" + strconv.FormatInt(w.ID, 10)
		}
		g := at[id]
		if g == nil {
			g = &group{id: id, first: r}
			at[id] = g
			groups = append(groups, g)
		}
		g.n++
	}
	if len(groups) > noticeEach {
		n := chapterNotice{id: noticeChapters, count: len(groups)}
		for i, g := range groups[:noticeEach] {
			n.series[i] = g.first.title
		}
		return []chapterNotice{n}
	}
	var out []chapterNotice
	for _, g := range groups {
		f := g.first
		out = append(out, chapterNotice{
			id: g.id, title: f.title, chapter: f.name,
			count: g.n, manga: f.manga, cover: f.cover, source: f.sourceID,
		})
	}
	return out
}

func (n chapterNotice) text(m locales.Messages) (title, body string) {
	if n.manga == 0 {
		return m.NoticeSeriesCount(n.count), m.NoticeSeriesList(n.series[0], n.series[1], n.series[2])
	}
	if n.count > 1 {
		return n.title, m.NoticeChapters(n.chapter, n.count)
	}
	return n.title, m.NoticeChapter(n.chapter)
}

// Only call after a full feed refresh, including startup, check completion, and reconnect. newest is a Unix timestamp in seconds.
func (a *app) noticeFeed(rows []update, newest int64) {
	// Do not evaluate notifications mid-check. The refresh after completion handles the full batch.
	if a.job != nil && a.job.running {
		return
	}
	since := a.cfg.NoticeSince
	// Record a baseline even for an empty feed so the first later batch is not mistaken for initial setup.
	newest = max(newest, 1)
	if newest <= since {
		return
	}
	// Advance the baseline even when notifications are disabled or the window is active, so old chapters do not get sent in bulk later.
	a.cfg.NoticeSince = newest
	a.saveConfig()
	// When since is zero, establish a baseline without notifying for preexisting updates on this server.
	if since == 0 || !a.cfg.chapterNotice() || a.shell.notify == nil {
		return
	}
	if a.shell.focused != nil && a.shell.focused() {
		return
	}
	a.feedNotices(rows, since)
}

// Favorite-only notifications wait for current favorite marks. Queue startup catch-up while marks are loading; see flushNotices.
// Filter before grouping so combined notifications also count only favorites.
func (a *app) feedNotices(rows []update, since int64) {
	if !a.cfg.NoticeFavorites && a.personalMarksKnown() {
		a.sendNotices(a.chapterNotices(rows, since))
		return
	}
	a.heldFeeds = append(a.heldFeeds, func() {
		if a.cfg.NoticeFavorites {
			rows = a.favoriteRows(rows)
		}
		if ns := a.chapterNotices(rows, since); len(ns) > 0 {
			a.sendNotices(ns)
		}
	})
	a.flushNotices()
}

// favoriteRows keeps favorite updates only. If account or mark loading fails, none can be safely included.
func (a *app) favoriteRows(rows []update) []update {
	if !a.marksReady(marks.Favorite) {
		return nil
	}
	favorites := a.markTimes(marks.Favorite)
	var out []update
	for _, r := range rows {
		if _, ok := favorites[r.manga]; ok {
			out = append(out, r)
		}
	}
	return out
}

// Fetch covers off the UI thread and then send together in feed order. Send without a cover if a fetch fails.
// Wait for NSFW marks before choosing cover art. Queue startup catch-up while marks are loading; see flushNotices.
func (a *app) sendNotices(ns []chapterNotice) {
	ms := make([]*manga, len(ns))
	any := false
	for i, n := range ns {
		if n.manga == 0 {
			continue
		}
		// During startup catch-up, library metadata may not yet be available; use cover and source information from the feed.
		if m := a.strayFrom(a.mangaRef(n.manga, n.title, n.cover), n.source); m.path != "" {
			ms[i], any = m, true
		}
	}
	send := func(images [][]byte) {
		// Recheck eligibility before delivery: the user may have focused the window or disabled notifications while data was pending.
		if !a.cfg.chapterNotice() || a.shell.notify == nil || a.shell.focused != nil && a.shell.focused() {
			return
		}
		for i, n := range ns {
			var img []byte
			if ms[i] != nil && a.noticeCoverShown(ms[i]) {
				img = images[i]
			}
			title, body := n.text(a.messages())
			a.shell.notify(n.id, title, body, img)
		}
	}
	if !any || a.conn == nil {
		send(make([][]byte, len(ns)))
		return
	}
	// The background task reads a copy because the UI thread can update the original manga in place from a library snapshot.
	srcs := make([]coverSrc, len(ms))
	for i, m := range ms {
		if m != nil {
			srcs[i] = m.coverSrc()
		}
	}
	s, ctx, disk := a.conn, a.sessionCtx, a.coverCache()
	a.later(func() func() {
		images := make([][]byte, len(ns))
		for i, src := range srcs {
			if src.path == "" {
				continue
			}
			// An image unsupported by notifications may still work in the app (for example AVIF). Omit the cover without treating its file as broken.
			images[i], _ = readCover(ctx, s, disk, src, func(data []byte) ([]byte, error) { return noticeImage(data), nil })
		}
		return func() {
			a.heldNotices = append(a.heldNotices, func() { send(images) })
			a.flushNotices()
		}
	})
}

// Run after library failure, mark completion or failure, or account lookup failure. Mark loading begins after a successful library load, so categories are ready when marks arrive.
// If no request is pending and marks remain unavailable, send without uncertain covers, or suppress favorite-only notifications entirely.
func (a *app) flushNotices() {
	ready := a.personalMarksKnown() && (!a.cfg.NoticeFavorites || a.marksReady(marks.Favorite))
	if len(a.heldFeeds) > 0 && (a.marks.noUser || ready || !a.busy && !a.marksLoading(marks.Favorite)) {
		feeds := a.heldFeeds
		a.heldFeeds = nil
		for _, f := range feeds {
			f()
		}
	}
	if len(a.heldNotices) == 0 {
		return
	}
	if a.nsfwBlurs() && !a.marks.noUser && !a.marksReady(marks.NSFW) && (a.busy || a.marksLoading(marks.NSFW)) {
		return
	}
	held := a.heldNotices
	a.heldNotices = nil
	for _, send := range held {
		send()
	}
}

// Notifications persist outside the app and ignore Shift+H reveal. With blur enabled, omit covers for NSFW works or when marks are not ready.
func (a *app) noticeCoverShown(m *manga) bool {
	if a.shelfDisplayPending() || a.onAnyShelf(a.shelfDisplay().blur, m.id) {
		return false
	}
	if !a.nsfwBlurs() {
		return true
	}
	// Unavailable account marks make the decision uncertain. Omit covers even though the in-app view does not blur at that point.
	if !a.marksReady(marks.NSFW) {
		return false
	}
	// Category-wide NSFW status requires a library entry with its category membership.
	return a.nsfwKnown() && a.mangaByID(m.id) != nil && !a.isNSFW(m)
}

// noticeImage downscales cover art and encodes PNG for system notifications, which may not accept formats such as WebP. Return nil on decode failure.
func noticeImage(data []byte) []byte {
	img, err := decodeImage(data)
	if err != nil {
		return nil
	}
	b := img.Bounds()
	k := min(1, float64(noticeImageMax)/float64(max(b.Dx(), b.Dy())))
	w, h := max(1, int(float64(b.Dx())*k+0.5)), max(1, int(float64(b.Dy())*k+0.5))
	thumb := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(thumb, thumb.Bounds(), img, b, xdraw.Src, nil)
	var buf bytes.Buffer
	if png.Encode(&buf, thumb) != nil {
		return nil
	}
	return buf.Bytes()
}

// noticeClicked handles notification taps, including a cold launch from Notification Center. New chapters open Updates; other notifications just show the window.
func (a *app) noticeClicked(id string) {
	if strings.HasPrefix(id, noticeChapters) {
		a.openLink(deepLink{kind: deepUpdates, back: sectionHome})
	} else if a.shell.show != nil {
		a.shell.show()
	}
}

// After reconnecting, compare check timestamps to catch an update check that may have completed while push was disconnected.
func (a *app) catchUp() {
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		j, err := s.UpdateStatus(ctx)
		if err != nil {
			return nil
		}
		at, err := s.LastUpdate(ctx)
		if err != nil {
			return nil
		}
		return func() {
			was := a.job != nil && a.job.running
			a.jobChanged(jobOf(j))
			// Let running checks finish normally and do not repeat completion already handled by jobChanged.
			if u := a.updates; u != nil && !was && !j.Running && at != u.lastCheck {
				a.roundEnded()
			}
		}
	})
}

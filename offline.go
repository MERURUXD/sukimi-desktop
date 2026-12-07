package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 本机离线缓存文案统一用「存到本机」「本机副本」，与服务端下载（downloadcommands.go）区分。
type offlineState struct {
	store   *offline.Store
	jobs    []offlineJob
	running bool
	done    int
	total   int

	shelf []offlineWork
	open  *detail
	note  catalogError
}

type offlineJob struct {
	manga, chapter int
	title, name    string
	cover          coverSrc
	snapshot       *offline.Manga // 仅同批首话携带快照，避免重复写入清单。
}

type offlineWork struct {
	m     *manga
	saved int
}

var errOfflineFull = errors.New("offline storage full")

type offlinePageError struct {
	page  int
	cause error
}

func (e offlinePageError) Error() string {
	return fmt.Sprintf("offline page %d: %v", e.page, e.cause)
}

func (e offlinePageError) Unwrap() error { return e.cause }

func offlineErrorText(m locales.Messages, err error) string {
	if errors.Is(err, errOfflineFull) {
		return m.OfflineStorageFull()
	}
	var page offlinePageError
	if errors.As(err, &page) {
		return m.OfflinePageFailed(page.page, offlineErrorText(m, page.cause))
	}
	return errorDetail(m, err)
}

func offlineStoreErrorDetail(m locales.Messages, err error) (string, bool) {
	var index *offline.IndexDecodeError
	switch {
	case errors.As(err, &index):
		return m.OfflineStoreIndexDecodeFailed(errorDetail(m, index.Unwrap())), true
	case errors.Is(err, offline.ErrNoLocation):
		return m.OfflineStoreNoLocation(), true
	case errors.Is(err, offline.ErrMangaNotListed):
		return m.OfflineStoreMangaNotListed(), true
	case errors.Is(err, offline.ErrChapterNotListed):
		return m.OfflineStoreChapterNotListed(), true
	case errors.Is(err, offline.ErrChapterNotSaved):
		return m.OfflineStoreChapterNotSaved(), true
	case errors.Is(err, offline.ErrEmptyPage):
		return m.OfflineStoreEmptyPage(), true
	case errors.Is(err, offline.ErrNoPages):
		return m.ReaderNoPages(), true
	case errors.Is(err, offline.ErrMoveTargetOccupied):
		return m.OfflineStoreMoveTargetOccupied(), true
	case errors.Is(err, offline.ErrMoveTargetBlocked):
		return m.OfflineStoreMoveTargetBlocked(), true
	case errors.Is(err, offline.ErrMoveStageBlocked):
		return m.OfflineStoreMoveStageBlocked(), true
	case errors.Is(err, offline.ErrMoveIntoSelf):
		return m.OfflineStoreMoveIntoSelf(), true
	}
	return "", false
}

// offlineOwner 是本机副本该属于的账号：连着时是会话的，离线书架上是书架的。
func (a *app) offlineOwner() backend.Account {
	if a.conn != nil {
		return a.account
	}
	if st := a.offStore(); st != nil {
		return st.Owner()
	}
	return backend.Account{}
}

// serverInstance 是本机公共缓存（封面、页图、超分）现在用哪台服务端的：连着的是会话的，离线书架上是书架所属的。
func (a *app) serverInstance() backend.Instance {
	if a.conn != nil {
		return a.info.Instance
	}
	if st := a.offStore(); st != nil {
		return st.Owner().Instance
	}
	return backend.Instance{}
}

func (a *app) offStore() *offline.Store {
	if a.off == nil {
		return nil
	}
	return a.off.store
}

func (a *app) offlineHas(chapter int) bool {
	st := a.offStore()
	return st != nil && st.Has(chapter)
}

func (a *app) offlineQueued(chapter int) bool {
	return a.off != nil && slices.ContainsFunc(a.off.jobs, func(j offlineJob) bool { return j.chapter == chapter })
}

func offlineManga(d *detail) offline.Manga {
	m := offline.Manga{ID: d.m.id, Title: d.m.title, Author: d.author, LastRead: d.lastRead}
	for _, c := range d.chapters {
		m.Chapters = append(m.Chapters, offline.Chapter{
			ID: c.id, Order: c.order, Name: c.name, Uploaded: c.uploaded,
			LastPage: c.lastPage, Read: c.read, LastReadAt: c.lastReadAt,
		})
	}
	return m
}

func (a *app) saveOffline(d *detail, idx []int) {
	o := a.off
	if a.offlineMoving {
		a.fail(a.messages().OfflineMoving())
		return
	}
	if o == nil || a.conn == nil {
		a.fail(a.messages().OfflineNoStorage())
		return
	}
	var add []offlineJob
	for _, i := range idx {
		ch := d.chapters[i]
		if !o.store.Has(ch.id) && !a.offlineQueued(ch.id) {
			add = append(add, offlineJob{manga: d.m.id, chapter: ch.id, title: d.m.title, name: ch.name, cover: d.m.coverSrc()})
		}
	}
	if len(add) == 0 {
		a.say(a.messages().OfflineAlreadySaved())
		return
	}
	snap := offlineManga(d)
	add[0].snapshot = &snap
	o.jobs = append(o.jobs, add...)
	a.pumpOffline()
}

// 串行保存：取页面列表可能触发服务端向图源抓取，一次只存一话。
func (a *app) pumpOffline() {
	o := a.off
	if o == nil || o.running || len(o.jobs) == 0 || a.conn == nil {
		return
	}
	o.running, o.done, o.total = true, 0, 0
	job, st, s, ctx, gen, limit, disk := o.jobs[0], o.store, a.conn, a.sessionCtx, a.gen, a.cfg.offlineLimit(), a.coverCache()
	step := func(done, total int) {
		a.post(func() {
			if gen == a.gen && a.off == o {
				o.done, o.total = done, total
			}
		})
	}
	a.later(func() func() {
		err := storeChapter(ctx, s, disk, st, job, limit, step)
		return func() {
			if a.off != o {
				return
			}
			o.running, o.jobs = false, o.jobs[1:]
			if err != nil {
				m := a.messages()
				a.fail(m.OfflineSaveFailed(job.title, job.name, offlineErrorText(m, err)))
				if errors.Is(err, errOfflineFull) {
					o.jobs = nil // 空间已满时清空后续队列，避免逐话报错
				} else if len(o.jobs) > 0 && o.jobs[0].snapshot == nil {
					o.jobs[0].snapshot = job.snapshot // 清单可能还没记上，交给下一话
				}
			}
			a.pumpOffline()
		}
	})
}

func storeChapter(ctx context.Context, s backend.Conn, disk *diskcache.Cache, st *offline.Store, job offlineJob, limit int64, step func(done, total int)) error {
	if job.snapshot != nil {
		if err := st.PutManga(*job.snapshot, time.Now().Unix()); err != nil {
			return err
		}
	}
	if st.Usage() >= limit && !st.Trim(limit-1, 0) {
		return errOfflineFull
	}
	if job.cover.path != "" && !st.HasCover(job.manga) {
		// 封面只是断网书架上好看，存不上不算失败
		if data, err := readCover(ctx, s, disk, job.cover, func(b []byte) ([]byte, error) { return b, nil }); err == nil {
			st.SaveCover(job.manga, data)
		}
	}
	paths, err := chapterPages(ctx, s, job.chapter)
	if err != nil {
		return err
	}
	w, err := st.Begin(job.manga, job.chapter)
	if err != nil {
		return err
	}
	for i, p := range paths {
		data, err := s.Fetch(ctx, p)
		if err == nil {
			err = w.Add(data)
		}
		if err != nil {
			w.Abort()
			return offlinePageError{page: i + 1, cause: err}
		}
		step(i+1, len(paths))
	}
	if err := w.Commit(time.Now().Unix()); err != nil {
		return err
	}
	if !st.Trim(limit, job.chapter) {
		st.Delete(job.chapter)
		return errOfflineFull
	}
	return nil
}

func (a *app) askDeleteOffline(ids []int) {
	if a.offStore() == nil || len(ids) == 0 {
		return
	}
	if !a.offlineDeleteConfirmed(ids) {
		a.offlineDeleteConfirm = slices.Clone(ids)
		a.offlineDeleteUntil = a.now.Add(removeArm)
		a.sayFor(a.messages().DetailDeleteLocalCopyConfirmation(), removeArm)
		return
	}
	a.deleteOffline(ids)
}

func (a *app) offlineDeleteConfirmed(ids []int) bool {
	return len(ids) > 0 && slices.Equal(a.offlineDeleteConfirm, ids) && a.now.Before(a.offlineDeleteUntil)
}

func (a *app) deleteOffline(ids []int) {
	a.offlineDeleteConfirm = nil
	st := a.offStore()
	if st == nil || len(ids) == 0 {
		return
	}
	a.later(func() func() {
		err := st.Delete(ids...)
		return func() {
			if err != nil {
				m := a.messages()
				a.fail(m.OfflineDeleteFailed(offlineErrorText(m, err)))
			}
		}
	})
}

// 若本机已存该作品，刷新清单中的章节和进度，保证断网时目录是最新的。
func (a *app) offlineSeen(d *detail) {
	st := a.offStore()
	if st == nil || !st.Tracks(d.m.id) {
		return
	}
	m := offlineManga(d)
	a.later(func() func() {
		if err := st.PutManga(m, time.Now().Unix()); err != nil {
			return func() {
				m := a.messages()
				a.fail(m.OfflineManifestUpdateFailed(offlineErrorText(m, err)))
			}
		}
		return nil
	})
}

func (a *app) offlineExpire() {
	st, days := a.offStore(), a.cfg.OfflineExpireDays
	if st == nil || days <= 0 {
		return
	}
	before := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	a.later(func() func() {
		// 后台清理不弹提示，失败只记日志
		if _, err := st.Expire(before); err != nil {
			log.Printf("离线副本清理过期章节失败：%v", err)
		}
		return nil
	})
}

// local 为 true 时 paths 仅以长度表示总页数，实际图片从本机读取。
type pageList struct {
	paths []string
	local bool
}

func (a *app) pageLoader() func(ctx context.Context, chapter int) (pageList, error) {
	s, st := a.conn, a.offStore()
	return func(ctx context.Context, chapter int) (pageList, error) {
		if st != nil {
			if n := st.Pages(chapter); n > 0 {
				return pageList{paths: make([]string, n), local: true}, nil
			}
		}
		if s == nil {
			return pageList{}, catalogError(locales.Messages.OfflineNoCopyReader)
		}
		paths, err := chapterPages(ctx, s, chapter)
		return pageList{paths: paths}, err
	}
}

// pageFetcher 取页面原始图片；解码和处理在 processPage。
func (a *app) pageFetcher() func(ctx context.Context, p page, chapter int) ([]byte, error) {
	s, st := a.conn, a.offStore()
	return func(ctx context.Context, p page, chapter int) ([]byte, error) {
		if !p.local {
			return s.Fetch(ctx, p.path)
		}
		data, err := st.Page(chapter, p.num)
		if err != nil {
			return nil, catalogErrorWithCause{func(msg locales.Messages) string {
				return msg.OfflineCopyReadFailed(offlineErrorText(msg, err))
			}, err}
		}
		return data, nil
	}
}

func (a *app) keepProgress(st *offline.Store, w progress.Write) {
	p := offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: time.Now().Unix()}
	if err := st.Record(p, true); err != nil {
		a.progressFailed(err)
		return
	}
	ds := []*detail{a.detail, a.readerDetail()}
	if a.off != nil {
		ds = append(ds, a.off.open)
	}
	for k, d := range ds {
		if d == nil || slices.Index(ds[:k], d) >= 0 {
			continue
		}
		for i := range d.chapters {
			if c := &d.chapters[i]; c.id == w.Chapter {
				c.lastPage, c.read, c.lastReadAt = w.Page, c.read || w.Read, p.At
				d.lastRead = c.id
			}
		}
	}
}

// 合并规则：服务端已读则跳过，否则只前进不回退进度。
func replay(p offline.Progress, serverRead bool, serverPage int) (progress.Write, bool) {
	switch {
	case serverRead:
		return progress.Write{}, false
	case p.Read:
		return progress.Write{Chapter: p.Chapter, Page: p.Page, Read: true}, true
	case p.Page > serverPage:
		return progress.Write{Chapter: p.Chapter, Page: p.Page}, true
	}
	return progress.Write{}, false
}

func (a *app) syncOffline() {
	st, s, ctx := a.offStore(), a.conn, a.sessionCtx
	// 待回传的进度只发给记下它的账号：同一地址换了后端、换了账号，章节号对的是别人的书
	if st == nil || s == nil || st.Owner() != a.account {
		return
	}
	a.later(func() func() {
		type sent struct {
			w progress.Write
			u backend.Unread
		}
		var done []sent
		byManga := map[int][]offline.Progress{}
		for _, p := range st.Pending() {
			id := st.MangaOf(p.Chapter)
			byManga[id] = append(byManga[id], p)
		}
		for manga, ps := range byManga {
			if manga == 0 { // 清单已无此话记录，无法匹配作品，直接清理待同步项
				for _, p := range ps {
					st.Settle(p)
				}
				continue
			}
			r, err := s.MangaDetail(ctx, manga, false)
			if err != nil {
				continue
			}
			for _, p := range ps {
				k := slices.IndexFunc(r.Chapters, func(n backend.Chapter) bool { return n.ID == p.Chapter })
				if k < 0 {
					st.Settle(p)
					continue
				}
				n := r.Chapters[k]
				if w, ok := replay(p, n.Read, n.LastPage); ok {
					// Suwayomi 没数过页数的话，写进度前要先让它载入页面；Shiki 写进度不看页数
					if n.Pages == 0 && s.Kind() == backend.Suwayomi {
						if _, err := chapterPages(ctx, s, p.Chapter); err != nil {
							continue
						}
					}
					u, err := s.SaveProgress(ctx, backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
					if err != nil {
						continue
					}
					done = append(done, sent{w, u})
				}
				st.Settle(p)
			}
		}
		return func() {
			var finished []int
			at := a.now.Unix()
			for _, d := range done {
				a.saved(d.u, []int{d.w.Chapter}, func(c *chapter) {
					c.lastPage, c.lastReadAt = d.w.Page, at
					c.read = c.read || d.w.Read
				})
				if d.w.Read && !slices.Contains(finished, d.u.Manga) {
					finished = append(finished, d.u.Manga)
				}
			}
			if len(finished) > 0 {
				a.syncTrackProgressMany(finished)
			}
		}
	})
}

func (a *app) home() screen {
	if a.conn == nil {
		return screenOffline
	}
	return screenMain
}

func (a *app) showOffline(st *offline.Store, why catalogError) {
	o := &offlineState{store: st, note: why}
	for _, m := range st.Mangas() {
		w := offlineWork{m: &manga{id: m.ID, title: m.Title, author: m.Author}}
		for _, c := range m.Chapters {
			if c.Saved() {
				w.saved++
			}
		}
		o.shelf = append(o.shelf, w)
	}
	a.conn, a.off = nil, o
	a.screen, a.authProblem = screenOffline, nil
	a.offlineExpire()
	px := a.thumbPx()
	// 与在线封面一样最多 coverWorkers 张同时解码，整架几百部不会同时把原图读进内存
	slots := make(chan struct{}, coverWorkers)
	for _, w := range o.shelf {
		if !st.HasCover(w.m.id) {
			continue
		}
		a.later(func() func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			data, err := st.Cover(w.m.id)
			if err != nil {
				return nil
			}
			bmp, size, hue, sat, tinted, pal, err := makeCover(data, px)
			if err != nil {
				return nil
			}
			return func() {
				w.m.image, w.m.requested = bmp, true
				w.m.hue, w.m.sat, w.m.tinted, w.m.palette = hue, sat, tinted, pal
				a.coverLanded(bmp, size)
			}
		})
	}
}

func (a *app) openOfflineWork(w offlineWork) {
	o := a.off
	for _, m := range o.store.Mangas() {
		if m.ID != w.m.id {
			continue
		}
		d := &detail{m: w.m, author: m.Author, lastRead: m.LastRead}
		for _, c := range m.Chapters {
			d.chapters = append(d.chapters, chapter{
				id: c.ID, order: c.Order, name: c.Name, uploaded: c.Uploaded, pages: c.Pages,
				lastPage: c.LastPage, read: c.Read, lastReadAt: c.LastReadAt,
			})
		}
		o.open, a.authProblem = d, nil
	}
}

func (a *app) offlineNext(d *detail) (int, detailReadAction) {
	i, action := nextToReadAction(d.chapters, d.lastRead)
	if i < 0 || a.offlineHas(d.chapters[i].id) {
		return i, action
	}
	for k := i + 1; k < len(d.chapters); k++ {
		if a.offlineHas(d.chapters[k].id) {
			return k, action
		}
	}
	for k := i - 1; k >= 0; k-- {
		if a.offlineHas(d.chapters[k].id) {
			return k, detailReadActionRestart
		}
	}
	return -1, detailReadActionNone
}

func sizeText(m locales.Messages, n int64) string {
	switch {
	case n >= 1<<30:
		return m.OfflineSizeGB(strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64))
	case n >= 1<<20:
		return m.OfflineSizeMB(strconv.FormatFloat(float64(n)/(1<<20), 'f', 0, 64))
	case n > 0:
		return m.OfflineSizeUnderMB()
	}
	return m.OfflineSizeMB("0")
}

func (a *app) offlineView() {
	c := ui.Current()
	o, t := a.off, c.Theme()
	if o.open != nil {
		// TODO(mygo 1.0): c.OnShortcut is gone: ui.Shortcut(mods, key, fn), for as long as the component is shown; for the keys while the focus is inside an element, el.OnShortcut(mods, key, fn)
		c.OnShortcut(0, ui.KeyEscape, func() { o.open = nil })
		onBack(func() { o.open = nil })
	}
	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background))
	w := root.LayoutBounds().W
	root.Children(func() {
		ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Key("offline").Style(style.Padding(dragH+16, 40, 56, 40)).Children(func() {
				if o.open != nil {
					a.offlineWorkView(o.open)
				} else {
					a.offlineShelf(w - 80)
				}
			})
		})
		a.windowChrome()
		a.closePromptView()
	})
}

func (a *app) offlineShelf(w float32) {
	c := ui.Current()
	o, t := a.off, c.Theme()
	m := locales.In(c.Locale())
	saved := 0
	for _, x := range o.shelf {
		saved += x.saved
	}
	ui.Text(m.OfflineShelfTitle()).Style(style.FontSize(fontPage), style.FontWeight(style.Bold))
	ui.Text(m.OfflineShelfSummary(serverHost(m, a.server), len(o.shelf), saved)).
		Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.Margin(6, 0, 0, 0))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if o.note != nil {
		ui.Text(o.note(m)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Margin(4, 0, 0, 0))
	}
	ui.Row().Style(style.Gap(8), style.Margin(18, 0, 0, 0), style.Align(style.Center)).Children(func() {
		label := m.OfflineReconnect()
		if a.busy {
			label = m.OfflineConnecting()
		}
		// TODO(mygo 1.0): pill no longer takes a context: give the key to the element it makes with .Key
		pill(label, iconServer).Label(label).Disabled(a.busy).OnClick(a.submitConnect)
		softButton(m.OfflineChangeServer()).Style(style.Height(36), style.Radius(18)).Disabled(a.busy).OnClick(a.changeServer)
		if a.hasLanguagePicker() {
			a.languagePicker(style.AnchorTopStart)
		}
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if message, _ := a.authMessage(m); message != "" {
		ui.Text(message).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.Margin(12, 0, 0, 0))
	}
	cols := tileCols(w)
	ui.Column().Style(style.Gap(tileGapY), style.Margin(30, 0, 0, 0)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for at := 0; at < len(o.shelf); at += cols {
			ui.Row().Key(at).Style(style.Gap(tileGapX), style.Align(style.Start)).Children(func() {
				for k := at; k < at+cols; k++ {
					if k >= len(o.shelf) {
						ui.Box().Style(style.Grow(1), style.Basis(0))
						continue
					}
					a.offlineTile(o.shelf[k])
				}
			})
		}
	})
}

func (a *app) offlineTile(w offlineWork) {
	c := ui.Current()
	m := locales.In(c.Locale())
	tile := ui.Column().Key(w.m.id).Style(style.Gap(8), style.Grow(1), style.Basis(0), style.MinWidth(0)).Focusable().
		Label(m.OfflineWorkLabel(w.m.title, w.saved))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hover := tile.Hovered()
	tile.Children(func() {
		cover := ui.Box().Style(style.AspectRatio(3.0/4), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if img := a.cover(w.m); img != nil {
				ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill)).Label(m.OfflineCoverLabel(w.m.title))
			}
		})
		liftCover(cover, hover)
		ui.Text(w.m.title).Style(style.SingleLine(true), style.FontSize(fontBody), style.FontWeight(500))
		ui.Text(m.OfflineSavedChapterCount(w.saved)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	})
	tile.OnClick(func() { a.openOfflineWork(w) })
}

func (a *app) offlineWorkView(d *detail) {
	c := ui.Current()
	o, t := a.off, c.Theme()
	m := locales.In(c.Locale())
	back := glassButton(ui.ButtonBase().Key("back").Label(m.OfflineBackToShelf()).
		Tooltip(m.OfflineBackToShelfShortcut()).Size(barH, barH).Style(style.Radius(barH/2), style.Align(style.Center), style.Justify(style.Center)), t, false)
	back.Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(iconBack, 18, iconAnimOpts{Hovered: back.Hovered()})
	})
	back.OnClick(func() { o.open = nil })
	var rows []int
	for i := len(d.chapters) - 1; i >= 0; i-- {
		if a.offlineHas(d.chapters[i].id) {
			rows = append(rows, i)
		}
	}
	accent, on := coverAccent(d.m, t)
	ui.Row().Style(style.Gap(28), style.Margin(20, 0, 0, 0), style.Align(style.End)).Children(func() {
		ui.Box().Size(150, 200).Style(style.NoShrink(true), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if img := a.cover(d.m); img != nil {
				ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill)).Label(m.OfflineCoverLabel(d.m.title))
			}
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
			ui.Text(m.OfflineLocalCopy()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			ui.Text(d.m.title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true)).Tooltip(d.m.title)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.author != "" {
				// TODO(mygo 1.0): .TextColor(accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(d.author).Style(style.FontSize(fontTitle), style.FontWeight(500), style.TextColor(accent), style.SingleLine(true))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if i, action := a.offlineNext(d); i >= 0 {
				verb := detailReadLabel(m, action)
				ch := d.chapters[i]
				readBtn := solidFace(ui.ButtonBase().Key("read").Label(m.OfflineReadAction(verb, ch.name)).Style(style.Height(36), style.Padding(0, 18, 0, 16), style.Gap(8), style.Radius(18), style.Margin(14, 0, 0, 0), style.AlignSelf(style.Start)), accent, 18)
				readBtn.Children(func() {
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					animIcon(iconPlay, 13, iconAnimOpts{Hovered: readBtn.Hovered(), Color: on})
					// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(verb).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on))
					// TODO(mygo 1.0): .TextColor(on) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(ch.name).Style(style.FontSize(fontBody), style.TextColor(on), style.Opacity(0.7), style.SingleLine(true), style.MaxWidth(220))
				}).OnClick(func() { a.openChapter(d, i, "") })
			}
		})
	})
	sectionHead(m.OfflineLocalChapters(), m.OfflineChaptersStored(len(rows), len(d.chapters)), nil).Style(style.Margin(36, 0, 12, 12))
	now := c.Now()
	for _, i := range rows {
		ch := d.chapters[i]
		prog := ""
		switch {
		case ch.inProgress() && ch.pages > 0:
			prog = m.OfflineReadPages(ch.lastPage+1, ch.pages)
		case ch.read:
			prog = m.OfflineRead()
		}
		label := m.OfflineChapterUnread(ch.name)
		if prog != "" {
			label = m.OfflineChapterStatus(ch.name, prog)
		}
		r := ui.ButtonBase().Key(ch.id).Label(label).Style(style.Height(48), style.Padding(0, 12), style.Gap(10), style.Radius(rowR), style.Justify(style.Start), style.Align(style.Center))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if r.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			r.Background(rowHover)
		}
		r.OnClick(func() { a.openChapter(d, i, "") }).Children(func() {
			ui.Box().Style(style.Width(chMarkW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !ch.read {
					ui.Box().Size(6, 6).Style(style.Radius(3), style.Background(style.Palette.Text))
				}
			})
			name := ui.Text(ch.name).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			if ch.read {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				name.TextColor(style.Palette.TextMuted)
			} else {
				// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
				name.FontWeight(600)
			}
			ui.Text(prog).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Width(chProgW))
			ui.Text(chapterDate(m, ch.uploaded, now)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(chDateW), style.TextAlign(style.End))
		})
	}
}

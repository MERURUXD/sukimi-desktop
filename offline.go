package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/egoist/mygo/ui"
)

// 离线阅读：把整话存到这台电脑上（internal/offline），之后读这一话不再找服务端；
// 连不上服务端时进「离线书架」，只看得到存过的。界面上叫「存到本机」「本机副本」，
// 「下载」留给服务端那头的下载（downloadcommands.go）。

// offlineState 是当前这台服务端的离线副本在界面这头的状态。
type offlineState struct {
	store   *offline.Store
	jobs    []offlineJob // 排着队要存的话；running 时 jobs[0] 正在存
	running bool
	done    int // 正在存的那一话到了几页，共 total 页（还不知道是 0）
	total   int

	// 断网书架（screenOffline）
	shelf []offlineWork
	open  *detail // 点开的那一部，nil 是在看书架
	note  string  // 为什么在这里：连不上服务端的原因
}

type offlineJob struct {
	manga, chapter int
	title, name    string
	cover          string         // 封面地址，清单里还没有封面时顺手存
	snapshot       *offline.Manga // 一批里第一话带着作品和整份章节，存之前先记进清单
}

// offlineWork 是断网书架上的一部：本机存了 saved 话。
type offlineWork struct {
	m     *manga
	saved int
}

var errOfflineFull = errors.New("本机离线空间到上限了，读完的也删光了；到设置 › 下载里调大上限，或删掉一些本机副本")

var iconOffline = lucide(`<path d="M12 2v8"/><path d="m16 6-4 4-4-4"/><rect width="20" height="8" x="2" y="14" rx="2"/><path d="M6 18h.01"/><path d="M10 18h.01"/>`)

func (a *app) offStore() *offline.Store {
	if a.off == nil {
		return nil
	}
	return a.off.store
}

// offlineHas：本机有这一话的整话。
func (a *app) offlineHas(chapter int) bool {
	st := a.offStore()
	return st != nil && st.Has(chapter)
}

// offlineQueued：这一话排着队或正在存。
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

// saveOffline 把详情页里这些话排进队，一话一话存到本机。
func (a *app) saveOffline(d *detail, idx []int) {
	o := a.off
	if o == nil || a.session == nil {
		a.message = "没有离线保存位置，存不了"
		return
	}
	var add []offlineJob
	for _, i := range idx {
		ch := d.chapters[i]
		if !o.store.Has(ch.id) && !a.offlineQueued(ch.id) {
			add = append(add, offlineJob{manga: d.m.id, chapter: ch.id, title: d.m.title, name: ch.name, cover: d.m.path})
		}
	}
	if len(add) == 0 {
		a.message = "所选章节都已经在本机了"
		return
	}
	snap := offlineManga(d)
	add[0].snapshot = &snap
	o.jobs, a.message = append(o.jobs, add...), ""
	a.pumpOffline()
}

// pumpOffline 存队首的那一话，存完接着下一话。一次只存一话：取页面列表可能让服务端出网去抓。
func (a *app) pumpOffline() {
	o := a.off
	if o == nil || o.running || len(o.jobs) == 0 || a.session == nil {
		return
	}
	o.running, o.done, o.total = true, 0, 0
	job, st, s, ctx, gen, limit := o.jobs[0], o.store, a.session, a.sessionCtx, a.gen, a.cfg.offlineLimit()
	step := func(done, total int) {
		a.post(func() {
			if gen == a.gen && a.off == o {
				o.done, o.total = done, total
			}
		})
	}
	a.later(func() func() {
		err := storeChapter(ctx, s, st, job, limit, step)
		return func() {
			if a.off != o {
				return
			}
			o.running, o.jobs = false, o.jobs[1:]
			if err != nil {
				a.message = fmt.Sprintf("《%s》%s 没存到本机：%v", job.title, job.name, err)
				if errors.Is(err, errOfflineFull) {
					o.jobs = nil // 后面的也存不下，不一话话地报
				} else if len(o.jobs) > 0 && o.jobs[0].snapshot == nil {
					o.jobs[0].snapshot = job.snapshot // 清单可能还没记上，交给下一话
				}
			}
			a.pumpOffline()
		}
	})
}

// storeChapter 在后台把一话整话存到本机：页全到齐才算（offline.Writer）。占用到了上限先删最早读完的。
func storeChapter(ctx context.Context, s *api.Session, st *offline.Store, job offlineJob, limit int64, step func(done, total int)) error {
	if job.snapshot != nil {
		if err := st.PutManga(*job.snapshot, time.Now().Unix()); err != nil {
			return err
		}
	}
	if st.Usage() >= limit && !st.Trim(limit-1, 0) {
		return errOfflineFull
	}
	if job.cover != "" && !st.HasCover(job.manga) {
		// 封面只是断网书架上好看，存不上不算失败
		if data, err := s.Fetch(ctx, job.cover); err == nil {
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
			return fmt.Errorf("第 %d 页：%w", i+1, err)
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

// deleteOffline 删掉这些话的本机副本。
func (a *app) deleteOffline(ids []int) {
	st := a.offStore()
	if st == nil || len(ids) == 0 {
		return
	}
	a.later(func() func() {
		err := st.Delete(ids...)
		return func() {
			if err != nil {
				a.message = "本机副本没删干净：" + err.Error()
			}
		}
	})
}

// offlineSeen 在详情载入后调用：这部作品本机存着，就把服务端刚给的章节和进度记进清单，断网时看到的才是新的。
func (a *app) offlineSeen(d *detail) {
	st := a.offStore()
	if st == nil || !st.Tracks(d.m.id) {
		return
	}
	m := offlineManga(d)
	a.later(func() func() {
		if err := st.PutManga(m, time.Now().Unix()); err != nil {
			return func() { a.message = "离线清单没更新：" + err.Error() }
		}
		return nil
	})
}

// offlineExpire 按设置删掉读完超过 N 天的本机副本。
func (a *app) offlineExpire() {
	st, days := a.offStore(), a.cfg.OfflineExpireDays
	if st == nil || days <= 0 {
		return
	}
	before := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	a.later(func() func() {
		st.Expire(before)
		return nil
	})
}

// pageList 是一话的页：local 时在本机，paths 只是占着页数。
type pageList struct {
	paths []string
	local bool
}

// pageLoader 返回取一话页面列表的函数（在后台调用）：本机有整话就用本机的，不找服务端；
// 没有会话（断网书架）又没存的话读不了。
func (a *app) pageLoader() func(ctx context.Context, chapter int) (pageList, error) {
	s, st := a.session, a.offStore()
	return func(ctx context.Context, chapter int) (pageList, error) {
		if st != nil {
			if n := st.Pages(chapter); n > 0 {
				return pageList{paths: make([]string, n), local: true}, nil
			}
		}
		if s == nil {
			return pageList{}, errors.New("这一话没有存到本机，连上服务端才能看")
		}
		paths, err := chapterPages(ctx, s, chapter)
		return pageList{paths: paths}, err
	}
}

// pageFetcher 返回取一页图的函数（在后台调用），chapter 是章节 id。
func (a *app) pageFetcher() func(ctx context.Context, p page, chapter int) (*ui.Bitmap, error) {
	s, st := a.session, a.offStore()
	return func(ctx context.Context, p page, chapter int) (*ui.Bitmap, error) {
		if !p.local {
			return fetchPage(ctx, s, p.path)
		}
		data, err := st.Page(chapter, p.num)
		if err != nil {
			return nil, fmt.Errorf("本机副本读不出：%w", err)
		}
		return decodePage(data)
	}
}

// keepProgress 把读本机副本时没写上服务端的进度记在本机（断网，或写失败），连上后回传（syncOffline）。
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

// replay 是离线记下的进度 p 对上服务端现在的状态后要写的：取读得更远的，已读的不动、不改回未读。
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

// syncOffline 在连上服务端后把离线记下的进度传回去。先读服务端现在的状态再比（replay）；
// 这次没传上的留着，下次连上再传。
func (a *app) syncOffline() {
	st, s, ctx := a.offStore(), a.session, a.sessionCtx
	if st == nil || s == nil {
		return
	}
	a.later(func() func() {
		type sent struct {
			w progress.Write
			u unreadCount
		}
		var done []sent
		byManga := map[int][]offline.Progress{}
		for _, p := range st.Pending() {
			id := st.MangaOf(p.Chapter)
			byManga[id] = append(byManga[id], p)
		}
		for manga, ps := range byManga {
			if manga == 0 { // 清单里已经没有这一话，传不了也用不着留
				for _, p := range ps {
					st.Settle(p)
				}
				continue
			}
			r, err := api.MangaDetail(ctx, s, manga)
			if err != nil {
				continue
			}
			for _, p := range ps {
				k := slices.IndexFunc(r.Chapters.Nodes, func(n api.MangaDetailChaptersChapterNodeListNodesChapterType) bool { return n.Id == p.Chapter })
				if k < 0 {
					st.Settle(p) // 服务端已经没有这一话
					continue
				}
				n := r.Chapters.Nodes[k]
				if w, ok := replay(p, n.User.IsRead, n.User.LastPageRead); ok {
					// 服务端没数过页数的话，写进度前要先让它载入页面
					if n.PageCount == 0 {
						if _, err := chapterPages(ctx, s, p.Chapter); err != nil {
							continue
						}
					}
					var read *bool
					if w.Read {
						read = &w.Read
					}
					res, err := api.SaveProgress(ctx, s, w.Chapter, w.Page, read)
					if err != nil {
						continue
					}
					m := res.UpdateChapter.Chapter.Manga
					done = append(done, sent{w, unreadCount{m.Id, m.User.UnreadCount}})
				}
				st.Settle(p)
			}
		}
		return func() {
			var finished []int
			for _, d := range done {
				a.saved(d.u, []int{d.w.Chapter}, func(c *chapter) {
					c.lastPage = d.w.Page
					c.read = c.read || d.w.Read
				})
				if d.w.Read && !slices.Contains(finished, d.u.manga) {
					finished = append(finished, d.u.manga)
				}
			}
			if len(finished) > 0 {
				a.syncTrackProgressMany(finished)
			}
		}
	})
}

// home 是离开阅读器后回去的界面：断网书架里打开的回书架。
func (a *app) home() screen {
	if a.session == nil {
		return screenOffline
	}
	return screenMain
}

// showOffline 在连不上服务端、本机又存着东西时进断网书架。why 是连不上的原因。
func (a *app) showOffline(st *offline.Store, why string) {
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
	a.session, a.off = nil, o
	a.screen, a.message = screenOffline, ""
	a.offlineExpire()
	px := a.thumbPx()
	for _, w := range o.shelf {
		if !st.HasCover(w.m.id) {
			continue
		}
		a.later(func() func() {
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

// openOfflineWork 点开断网书架上的一部：章节和进度照清单现在的。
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
				lastPage: c.LastPage, read: c.Read, lastReadAt: c.LastReadAt, meta: map[string]string{},
			})
		}
		o.open, a.message = d, ""
	}
}

// offlineNext 是断网时「继续阅读」指向的那一话：按平常的规则找，没存的就往后找第一话存了的，再不行找最后一话存了的。
func (a *app) offlineNext(d *detail) (int, string) {
	i, verb := nextToRead(d.chapters, d.lastRead)
	if i < 0 || a.offlineHas(d.chapters[i].id) {
		return i, verb
	}
	for k := i + 1; k < len(d.chapters); k++ {
		if a.offlineHas(d.chapters[k].id) {
			return k, verb
		}
	}
	for k := i - 1; k >= 0; k-- {
		if a.offlineHas(d.chapters[k].id) {
			return k, "重新阅读"
		}
	}
	return -1, ""
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64) + " GB"
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 0, 64) + " MB"
	case n > 0:
		return "不到 1 MB"
	}
	return "0 MB"
}

// offlineView 是断网书架：连不上服务端时只看得到存在本机的，能读、能重新连接。
func (a *app) offlineView(c *ui.Context) {
	o, t := a.off, c.Theme()
	if o.open != nil {
		c.OnShortcut(0, ui.KeyEscape, func() { o.open = nil })
		c.OnShortcut(0, ui.KeyBack, func() { o.open = nil })
		c.OnShortcut(ui.Alt, ui.KeyLeft, func() { o.open = nil })
	}
	root := ui.Box(c).Fill().Background(t.Background)
	w := root.LayoutBounds().W
	root.Children(func() {
		ui.Scroll(c).Fill().Children(func() {
			ui.Column(c.Key("offline")).Padding(dragH+16, 40, 56, 40).Children(func() {
				if o.open != nil {
					a.offlineWorkView(c, o.open)
				} else {
					a.offlineShelf(c, w-80)
				}
			})
		})
		a.windowChrome(c)
		a.closePromptView(c) // 第一次点关闭时的提示，这里也要能答
	})
}

func (a *app) offlineShelf(c *ui.Context, w float32) {
	o, t := a.off, c.Theme()
	saved := 0
	for _, x := range o.shelf {
		saved += x.saved
	}
	ui.Text(c, "离线书架").FontSize(fontPage).Bold()
	ui.Text(c, fmt.Sprintf("连不上 %s，这里是存在这台电脑上的 %d 部 %d 话。读到哪先记在本机，连上后传回服务端。",
		serverHost(a.server), len(o.shelf), saved)).FontSize(fontBody).LineHeight(1.5).TextColor(t.TextMuted).Wrap().Margin(6, 0, 0, 0)
	if o.note != "" {
		ui.Text(c, o.note).FontSize(fontSmall).TextColor(t.TextMuted).Wrap().Margin(4, 0, 0, 0)
	}
	ui.Row(c).Gap(8).Margin(18, 0, 0, 0).AlignItems(ui.Center).Children(func() {
		label := "重新连接"
		if a.busy {
			label = "正在连接…"
		}
		pill(c.Key("reconnect"), label, iconServer).Label(label).Disabled(a.busy).OnClick(a.submitConnect)
		softButton(c, "换一个服务端").Height(36).Radius(18).Disabled(a.busy).OnClick(a.changeServer)
	})
	if a.message != "" {
		ui.Text(c, a.message).FontSize(fontBody).TextColor(t.Danger).Wrap().Margin(12, 0, 0, 0)
	}
	cols := tileCols(w)
	ui.Column(c).Gap(tileGapY).Margin(30, 0, 0, 0).Children(func() {
		for at := 0; at < len(o.shelf); at += cols {
			ui.Row(c.Key(at)).Gap(tileGapX).AlignItems(ui.Start).Children(func() {
				for k := at; k < at+cols; k++ {
					if k >= len(o.shelf) {
						ui.Box(c).Grow(1).Basis(0) // 最后一排补空，格子才一样宽
						continue
					}
					a.offlineTile(c, o.shelf[k])
				}
			})
		}
	})
}

func (a *app) offlineTile(c *ui.Context, w offlineWork) {
	t := c.Theme()
	tile := ui.Column(c.Key(w.m.id)).Gap(8).Grow(1).Basis(0).MinWidth(0).Focusable()
	hover := tile.Hovered()
	tile.Children(func() {
		cover := ui.Box(c).AspectRatio(3.0 / 4).Radius(coverR).Clip().Background(t.Surface).Children(func() {
			if img := a.cover(w.m); img != nil {
				ui.Image(c, img).Fill().Fit(ui.Cover)
			}
		})
		if hover {
			cover.Transform(ui.Translation(0, -3)).Shadow(0, 10, 24, 0, ui.RGBA(0, 0, 0, 0.25))
		}
		ui.Text(c, w.m.title).SingleLine().FontSize(fontBody).FontWeight(500)
		ui.Text(c, "本机 "+strconv.Itoa(w.saved)+" 话").FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
	})
	tile.OnClick(func() { a.openOfflineWork(w) })
}

// offlineWorkView 是断网书架里点开的一部：封面、书名、继续阅读，下面只列本机存了的话。
func (a *app) offlineWorkView(c *ui.Context, d *detail) {
	o, t := a.off, c.Theme()
	back := glassButton(ui.ButtonBase(c.Key("back")).Label("返回离线书架").Tooltip("返回离线书架（Esc）").Size(barH, barH).Radius(barH/2).Center(), t, false).
		Children(func() { ui.Icon(c, iconBack).Size(18, 18) })
	back.OnClick(func() { o.open = nil })
	var rows []int
	for i := len(d.chapters) - 1; i >= 0; i-- { // 新的在上面，和详情页一样
		if a.offlineHas(d.chapters[i].id) {
			rows = append(rows, i)
		}
	}
	accent, on := coverAccent(d.m, t)
	ui.Row(c).Gap(28).Margin(20, 0, 0, 0).AlignItems(ui.End).Children(func() {
		ui.Box(c).Size(150, 200).Shrink(0).Radius(coverR).Clip().Background(t.Surface).Children(func() {
			if img := a.cover(d.m); img != nil {
				ui.Image(c, img).Fill().Fit(ui.Cover).Label(d.m.title + " 的封面")
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, "漫画 · 本机副本").FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted).SingleLine()
			ui.Text(c, d.m.title).FontSize(fontPage).Bold().SingleLine().Tooltip(d.m.title)
			if d.author != "" {
				ui.Text(c, d.author).FontSize(fontTitle).FontWeight(500).TextColor(accent).SingleLine()
			}
			if i, verb := a.offlineNext(d); i >= 0 {
				ch := d.chapters[i]
				ui.ButtonBase(c.Key("read")).Label(verb+" · "+ch.name).Height(36).Padding(0, 18, 0, 16).Gap(8).Radius(18).Margin(14, 0, 0, 0).
					AlignSelf(ui.Start).Background(accent).Children(func() {
					ui.Icon(c, iconPlay).Size(13, 13).TextColor(on)
					ui.Text(c, verb).FontSize(fontBody).FontWeight(600).TextColor(on)
					ui.Text(c, ch.name).FontSize(fontBody).TextColor(on).Opacity(0.7).SingleLine().MaxWidth(220)
				}).OnClick(func() { a.openChapter(d, i, "") })
			}
		})
	})
	if a.message != "" {
		ui.Text(c, a.message).FontSize(fontBody).TextColor(t.Danger).Wrap().Margin(16, 0, 0, 0)
	}
	sectionHead(c, "本机章节", "存了 "+strconv.Itoa(len(rows))+" 话 · 共 "+strconv.Itoa(len(d.chapters))+" 话", nil).Margin(36, 0, 12, 12)
	now := c.Now()
	for _, i := range rows {
		ch := d.chapters[i]
		prog := ""
		switch {
		case ch.inProgress() && ch.pages > 0:
			prog = "读到 " + strconv.Itoa(ch.lastPage+1) + " / " + strconv.Itoa(ch.pages) + " 页"
		case ch.read:
			prog = "已读"
		}
		label := ch.name + " · 未读"
		if prog != "" {
			label = ch.name + " · " + prog
		}
		r := ui.ButtonBase(c.Key(ch.id)).Label(label).Height(48).Padding(0, 12).Gap(10).Radius(rowR).Justify(ui.Start).AlignItems(ui.Center)
		if r.Hovered() {
			r.Background(rowHover)
		}
		r.OnClick(func() { a.openChapter(d, i, "") }).Children(func() {
			ui.Box(c).Width(chMarkW).Center().Children(func() {
				if !ch.read {
					ui.Box(c).Size(6, 6).Radius(3).Background(t.Text)
				}
			})
			n := ui.Text(c, strconv.Itoa(ch.order)).FontSize(fontSmall).FontFeatures("tnum").Width(chNumW).TextAlign(ui.End)
			name := ui.Text(c, ch.name).FontSize(fontBody).SingleLine().Grow(1).MinWidth(0)
			if ch.read {
				n.TextColor(t.TextMuted)
				name.TextColor(t.TextMuted)
			} else {
				n.FontWeight(600)
				name.FontWeight(600)
			}
			ui.Text(c, prog).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine().Width(chProgW)
			ui.Text(c, shortDate(ch.uploaded, now)).FontSize(fontSmall).TextColor(t.TextMuted).Width(chDateW).TextAlign(ui.End)
		})
	}
}

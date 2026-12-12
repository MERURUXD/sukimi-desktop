package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// 桌面小组件（macOS）：主程序把要显示的写成快照（internal/widgetsnap），再请系统重取时间线（a.shell.reloadWidget）。
// a.widgets 为 nil（Windows、演示、没有数据目录）时一概跳过。
//
// 「继续阅读」与首页的继续阅读同源：首页数据每次算好（fillHome）就写一份；离开阅读器、读完一话、进主界面时
// 让过期的首页数据重取（没过期就什么也不做），不按翻页写。

// syncWidgets 让首页数据跟上：还没有或过期了就取，取到后 fillHome 写快照。
// 不经 openHome：那里要读首页模块表，表里的模块又经阅读器引用回这里，成初始化环。
func (a *app) syncWidgets() {
	if a.widgets == nil {
		return
	}
	a.syncWidgetStatus()
	if a.conn == nil {
		return
	}
	switch p := a.homePage; {
	case p == nil:
		a.newHomePage(false)
	case p.stale && !p.loading && !p.week.loading:
		a.loadHome(p)
	}
	if p := a.homePage; p.stats.gen != p.gen {
		a.loadStats(p) // 首页的阅读统计等卡片露出才取，小组件不等
	}
}

// clearWidgets 应退出登录、换服务端或账号：小组件回到未登录，等新账号的写进来；还在备封面的旧快照不再落盘。
func (a *app) clearWidgets() {
	if a.widgets == nil {
		return
	}
	a.widgetLast, a.updatesLast, a.statsLast, a.randomLast, a.randomData = widgetWritten{}, "", "", "", ""
	a.randomFor = widgetInputs{}
	if err := a.widgets.Clear(); err != nil {
		log.Printf("小组件快照删不掉：%v", err)
	}
	a.reloadWidgets(widgetKinds...)
}

// syncWidgetStatus 应连接状态变化（掉线、恢复、进离线书架、登录过期、连上进主界面）：连不上或要重新登录时
// 小组件留着上次的内容，标出未连接。
func (a *app) syncWidgetStatus() {
	if a.widgets == nil {
		return
	}
	status := widgetsnap.OK
	if a.conn == nil || a.outage || a.screen == screenLogin {
		status = widgetsnap.Offline
	}
	changed, err := a.widgets.SetStatus(status)
	if err != nil {
		log.Printf("小组件快照改不了状态：%v", err)
	}
	if changed {
		a.reloadWidgets(widgetKinds...)
	}
}

// widgetsBeforeQuit：读着退出时阅读器没离开，小组件还停在进阅读器时；重取一次首页数据再写，退出等它（widgetsPending）。
// 还没落盘的进度存好后 readprogress 会再触发一次，在途的这次随 homeStale 作废。
func (a *app) widgetsBeforeQuit() {
	if a.widgets != nil && a.screen == screenReader {
		a.homeStale()
		a.syncWidgets()
	}
}

// widgetsPending：小组件要用的首页数据还在取，或快照还在写。
func (a *app) widgetsPending() bool {
	return a.widgets != nil && (a.widgetWrites > 0 || a.homePage != nil && (a.homePage.loading || a.homePage.week.loading || a.homePage.stats.loading))
}

var widgetKinds = []widgetsnap.Kind{widgetsnap.Continue, widgetsnap.Updates, widgetsnap.Stats, widgetsnap.Random}

func (a *app) reloadWidgets(kinds ...widgetsnap.Kind) {
	if a.shell.reloadWidget == nil {
		return
	}
	for _, k := range kinds {
		a.shell.reloadWidget(string(k))
	}
}

type continueWrite struct {
	item widgetsnap.ContinueItem
	src  coverSrc
	blur bool
}

// widgetWritten 是上次写下的「继续阅读」：内容（未取封面前）与它出自哪一次首页取数。
// 两者都没变就不再取封面、写盘、请系统重取——阅读器里每存一页都会动书库版本、触发 widgetsFeedback，
// 但最近阅读要到离开阅读器或退出时才重取，这期间算出来的内容不变。换了一次取数仍要写，快照的更新时间才跟得上。
type widgetWritten struct {
	home  *homePage
	rev   int
	acct  string
	lang  string
	empty string
	works []continueWrite
}

func (w widgetWritten) same(o widgetWritten) bool {
	return w.home == o.home && w.rev == o.rev && w.acct == o.acct && w.lang == o.lang && w.empty == o.empty &&
		slices.Equal(w.works, o.works)
}

// widgetInputs 是快照里除首页数据外还取决于的东西：它们变了，即使首页没重取也要重写。
// day 与 bgm 只「随机推荐」用：过了零点换一批，详情页改了 Bangumi 匹配跟着重写。
type widgetInputs struct {
	hide, blur  bool
	marks, libr int
	lang, day   string
	bgm         int
}

func (a *app) widgetInputs() widgetInputs {
	return widgetInputs{a.cfg.nsfwHide(), a.cfg.nsfwBlur(), a.marks.rev, a.libraryRev, a.widgetLang(), a.now.Format(time.DateOnly), a.bangumiRev}
}

// widgetsFeedback 每次状态变化与界面语言变化时对一次：隐私设置、NSFW 标记、书库或语言变了就按已取到的首页数据重写。
func (a *app) widgetsFeedback() {
	p := a.homePage
	if a.widgets == nil {
		return
	}
	// 「随机推荐」只取决于书库，不等首页数据，也不跟首页那几个共用检查点：首页重取后写「继续阅读」会推进 widgetsFor，
	// 读过一部（书库变了）就会被跳过
	if a.randomFor != a.widgetInputs() {
		a.writeRandomWidget()
	}
	if p == nil {
		return
	}
	// 首页数据过期（删了阅读历史、服务端有变）而人不在首页：小组件不能等打开首页，先重取，取到后 fillHome 写快照。
	// 阅读器里每存一页都会标过期，那里不取，离开阅读器时 syncWidgets 再跟
	if p.stale && a.screen == screenMain {
		a.syncWidgets()
		return
	}
	if a.widgetsFor != a.widgetInputs() {
		a.writeContinueWidget(p)
		a.writeUpdatesWidget(p)
		a.writeStatsWidget(p)
	}
}

// writeContinueWidget 按首页取到的最近阅读写「继续阅读」快照，挑法同首页（fill），只是不认本次会话的「显示」：
// 首页隐藏敏感作品时它们不写进去，由后面的补上；模糊时只写模糊后的封面。NSFW 标记还没读到时先不写。
// 封面在后台取（本机有就不联网）、缩小后落盘。
func (a *app) writeContinueWidget(p *homePage) {
	if a.widgets == nil || a.account.Key() == "" || p.recent == nil {
		return
	}
	in := a.widgetInputs()
	if (in.hide || in.blur) && a.nsfwPending() {
		return
	}
	a.widgetsFor = in
	var nodes []backend.Read
	for _, n := range p.recent {
		if !in.hide || !a.isNSFW(a.strayFrom(a.mangaRef(n.Manga.ID, n.Manga.Title, n.Manga.Cover), n.Manga.SourceID)) {
			nodes = append(nodes, n)
		}
	}
	picked := &homePage{}
	picked.fill(nodes, len(p.recent) >= backend.RecentReadsLimit, a.now.Unix(), a.personalRepresentative)
	msgs := locales.In(in.lang)
	var works []continueWrite
	for _, r := range picked.reads {
		m := a.homeManga(r)
		pr := progressOf(r)
		blur := in.blur && a.isNSFW(m)
		works = append(works, continueWrite{
			item: widgetsnap.ContinueItem{
				Manga: r.Manga, Chapter: r.Target.Chapter.ID, Title: r.title, ChapterName: r.Target.Chapter.Name,
				Next: r.Target.Next, Page: pr.page, Pages: pr.pages, Unread: r.unread, ReadAt: r.at,
				Meta: joinDot(r.author, r.sourceName, homeMangaStatus(msgs, r.status)), Sensitive: blur,
			},
			src:  m.coverSrc(),
			blur: blur,
		})
	}
	data := widgetsnap.ContinueData{Items: make([]widgetsnap.ContinueItem, 0, len(works))}
	if len(works) == 0 {
		data.Empty = widgetsnap.AllRead
		if !picked.anyRead {
			data.Empty = widgetsnap.NeverRead
		}
	}
	next := widgetWritten{home: p, rev: p.recentRev, acct: linkAccount(a.account), lang: in.lang, empty: data.Empty, works: works}
	if next.same(a.widgetLast) {
		return
	}
	a.widgetLast = next
	covers := make([]widgetCover, len(works))
	for i, w := range works {
		covers[i] = widgetCover{w.item.Manga, w.src, w.blur}
	}
	a.writeWidget(widgetsnap.Continue, covers, func(got []coverGot) any {
		for i, w := range works {
			it := w.item
			it.Cover, it.Tint = got[i].name, got[i].tint
			it.Sensitive = it.Sensitive && it.Cover != ""
			data.Items = append(data.Items, it)
		}
		return data
	})
}

type widgetCover struct {
	manga int
	src   coverSrc
	blur  bool
}

// coverGot 是一张封面落盘后的文件名与主色（#rrggbb，太淡为空）；没有封面或取不到时都为空。
type coverGot struct{ name, tint string }

// writeWidget 在后台取好封面（本机有就不联网）再写 kind 的快照：fill 按每张封面的结果填好数据交回来。
// 写进去了才请系统重取；退出时等它写完（widgetWrites）。
func (a *app) writeWidget(kind widgetsnap.Kind, covers []widgetCover, fill func([]coverGot) any) {
	head := widgetsnap.Head{Account: linkAccount(a.account), UpdatedAt: a.now.Unix(), Lang: a.widgetLang()}
	store, s, ctx, disk := a.widgets, a.conn, a.sessionCtx, a.coverCache()
	stamp := store.Stamp(kind)
	a.widgetWrites++
	reload := a.shell.reloadWidget
	go func() {
		got := make([]coverGot, len(covers))
		var pics []widgetsnap.Picture
		for i, c := range covers {
			if c.src.path == "" {
				continue
			}
			img, err := readCover(ctx, s, disk, c.src, func(b []byte) (image.Image, error) { return decodeImage(b) })
			if err != nil {
				continue
			}
			got[i].name = widgetCoverName(c.manga, c.src, c.blur)
			pics = append(pics, widgetsnap.Picture{Name: got[i].name, Image: img, Blur: c.blur})
			if hue, sat, ok := coverTint(img); ok {
				col := hsl(hue, sat, 0.5)
				got[i].tint = fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B)
			}
		}
		written, err := store.Write(kind, stamp, head, fill(got), pics)
		if err != nil {
			log.Printf("小组件快照（%s）写不了：%v", kind, err)
		}
		if written && reload != nil {
			reload(string(kind))
		}
		a.post(func() {
			a.widgetWrites--
			a.finishTrackingQuit()
		})
	}()
}

// widgetCoverName：同一张封面同一个名字，没换就不重写；地址不变、封面换了（stamp 变）也换名字。
// 模糊版另起名字，切换模糊设置后不会拿到旧的那张。
func widgetCoverName(manga int, src coverSrc, blur bool) string {
	sum := sha256.Sum256([]byte(src.path + "\x00" + src.stamp))
	name := fmt.Sprintf("%d-%s", manga, hex.EncodeToString(sum[:6]))
	if blur {
		name += "-b"
	}
	return name + ".jpg"
}

// widgetLang 是界面当前用的语言（跟随系统时是系统的），小组件跟它。
func (a *app) widgetLang() string {
	if a.shell.locale != nil && strings.HasPrefix(a.shell.locale(), "en") {
		return "en"
	}
	return "zh-Hans"
}

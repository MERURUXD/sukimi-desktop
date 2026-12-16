package app

import (
	"log"
	"net/url"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// deepLink 是应用外的入口要去的地方：小组件经系统转来的 sukimi:// 链接（mygo.App.OnOpenURL）、
// 通知点按、菜单栏与 Dock 菜单都换成它，经 openLink 走，冷启动、未连上与阅读中的处理只在这一处。
// 链接只从本机小组件来，不带凭据；acct 是写快照时的账号（linkAccount），与当前账号不同就不直接打开那部作品。
//
//	sukimi://home                                 首页（未登录时停在连接 / 登录页，登录后到首页）
//	sukimi://home/month?day=2006-01-02&acct=…     「追更新」大号月历的格子；先落到首页，月历展开那天另补
//	sukimi://connect                              同 home：小组件未登录时的入口
//	sukimi://library  sukimi://updates            书库、更新
//	sukimi://downloads  sukimi://settings         下载、设置（菜单栏与 Dock 的入口）
//	sukimi://manga?id=…&acct=…[&sheet=bangumi|bangumi-match]
//	                                              作品详情，返回回首页；sheet 是「随机推荐」大号的评分分布，
//	                                              评分取到后打开 Bangumi 信息，没有条目时改开手动匹配
//	sukimi://read?manga=…&chapter=…&acct=…[&back=updates]
//	                                              直接读那一话（上次读到的那页），返回回首页或 back
type deepKind int

const (
	deepHome deepKind = iota
	deepLibrary
	deepUpdates
	deepDownloads
	deepSettings
	deepWork
	deepRead
)

type deepLink struct {
	kind    deepKind
	manga   int
	chapter int
	back    string // 阅读器、详情返回到的栏
	acct    string
	sheet   string
}

const (
	sheetBangumi      = "bangumi"
	sheetBangumiMatch = "bangumi-match"
)

const entryWidget = "widget"

// parseDeepLink 只认上面列出的写法，其余（含缺参数、id 非正）一律不认。
func parseDeepLink(raw string) (deepLink, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "sukimi" {
		return deepLink{}, false
	}
	q := u.Query()
	id := func(key string) int {
		n, err := strconv.Atoi(q.Get(key))
		if err != nil || n <= 0 {
			return 0
		}
		return n
	}
	l := deepLink{back: sectionHome, acct: q.Get("acct")}
	switch u.Host {
	case "home", "connect":
		l.kind = deepHome
	case "library":
		l.kind = deepLibrary
	case "updates":
		l.kind = deepUpdates
	case "downloads":
		l.kind = deepDownloads
	case "settings":
		l.kind = deepSettings
	case "manga":
		l.kind, l.manga = deepWork, id("id")
		if s := q.Get("sheet"); s == sheetBangumi || s == sheetBangumiMatch {
			l.sheet = s
		}
	case "read":
		l.kind, l.manga, l.chapter = deepRead, id("manga"), id("chapter")
		if q.Get("back") == sectionUpdate {
			l.back = sectionUpdate
		}
	default:
		return deepLink{}, false
	}
	if l.kind == deepWork && l.manga == 0 || l.kind == deepRead && (l.manga == 0 || l.chapter == 0) {
		return deepLink{}, false
	}
	return l, true
}

// linkAccount 是写进小组件快照与链接的账号名：账号键摘成的短名，不含地址；没查到账号时为空。
func linkAccount(acct backend.Account) string {
	if k := acct.Key(); k != "" {
		return backend.DirName(k)
	}
	return ""
}

func (a *app) openURL(raw string) {
	l, ok := parseDeepLink(raw)
	if !ok {
		log.Printf("不认识的链接，忽略")
		return
	}
	a.openLink(l)
}

// openLink 先把窗口叫出来；没连着服务端（含离线书架里的阅读器）就记下，进了主界面再走（只留最后一条）。
func (a *app) openLink(l deepLink) {
	if a.shell.show != nil {
		a.shell.show()
	}
	if a.conn != nil && (a.screen == screenMain || a.screen == screenReader) {
		a.followLink(l)
	} else {
		a.pendingLink = &l
	}
}

func (a *app) followPendingLink() {
	if l := a.pendingLink; l != nil {
		a.pendingLink = nil
		a.followLink(*l)
	}
}

func (a *app) followLink(l deepLink) {
	// 新链接作废还在取章节、等着开阅读器的请求（含上一条链接的）
	a.readerRequest++
	if a.screen == screenReader {
		a.leaveReader()
	}
	switch l.kind {
	case deepHome:
		a.goTo(sectionHome)
		return
	case deepLibrary:
		a.goTo(sectionLib)
		return
	case deepUpdates:
		a.goTo(sectionUpdate)
		return
	case deepDownloads:
		a.goTo(sectionDownload)
		return
	case deepSettings:
		a.goTo(sectionSettings)
		return
	}
	a.goTo(l.back)
	if l.acct != linkAccount(a.account) {
		a.say(a.messages().LinkOtherServer())
		return
	}
	m := a.mangaRef(l.manga, "", "")
	if l.kind == deepWork {
		a.openDetailFromThen(m, l.back, func(d *detail) {
			if d.m == m {
				d.bgmSheet = l.sheet
			}
		})
		return
	}
	from := entryKey(entryWidget, m.id)
	var request int
	a.detailForReading(m, l.chapter, from, func() {
		// 那一话已删掉或换了编号、取不到章节列表：落到详情页，详情页自己报连不上。
		// 被更新的操作作废时 failed 也会来，此时不动
		if request == a.readerRequest && a.screen == screenMain && !a.libraryWriting {
			a.openDetailFrom(m, l.back)
		}
	}, func(d *detail) {
		a.openChapterAlone(d, d.indexOf(l.chapter), from)
	})
	request = a.readerRequest
}

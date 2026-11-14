package main

import (
	"context"
	"log"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// screen 是窗口当前显示的界面。
type screen int

const (
	screenConnect screen = iota // 填服务端地址；连接中或连接失败也停在这里
	screenLogin
	screenMain // 带侧栏的主界面，显示哪一栏看 section
	screenReader
	screenOffline // 连不上服务端时的离线书架，只看得到存在本机的，见 offline.go
)

// 侧栏的几栏
const (
	sectionHome     = "home"
	sectionLib      = "library"
	sectionUpdate   = "updates"
	sectionHistory  = "history"
	sectionBrowse   = "browse"
	sectionDownload = "downloads"
	sectionSettings = "settings"
)

type app struct {
	// post 把后台 goroutine 的结果送回界面线程：正式运行时是 Window.Update，测试里由测试排队执行。
	post  func(func())
	store api.TokenStore
	cfg   *config
	// setAppearance 切换浅色 / 深色；正式运行时是 mygo.Theme.SetSource，测试里只记下来
	setAppearance func(mygo.ThemeSource)
	shell         shell
	quitting      quitState
	atLogin       bool // 开机启动开没开，以系统里的为准，见 start

	screen  screen
	server  string
	busy    bool
	message string // 当前界面的提示或错误

	info    api.ServerInfo
	session *api.Session
	// gen 在换会话、退出时加一；后台任务带着发起时的 gen，回来时对不上就丢弃结果
	gen        int
	sessionCtx context.Context
	stop       context.CancelFunc

	username, password string

	section        string
	landing        string // 连上以后先进哪一栏，见 enterMain
	mangas         []*manga
	categories     []category
	shelf          shelf
	libraryRev     int // 书库数据换了就加一，见 shelfCache
	libraryWriting bool
	libraryAdd     *libraryAddition
	catSheet       *categorySheet
	closeAsk       *closeAsk
	trackSheet     *trackSheet
	unbindShown    *trackRemoval
	unbindOpen     bool
	categoryWrite  categoryWrite
	libraryQuery   int
	removeConfirm  []int
	removedLibrary map[int]bool
	removeUntil    time.Time
	cache          shelfCache
	visible        []*manga // 书库显示的作品，按 shelfCols 一排排放进 shelfList
	shelfList      ui.ListState
	shelfCols      int     // 书库一排几格，按上一帧的宽度算
	shelfCtrlY     float32 // 书库控件那一行上一帧在窗口里的高度，见 libraryBar
	coverJobs      chan<- coverJob
	covers         map[*ui.Bitmap]*coverUse // 内存里的封面小图各占多少、最近哪帧用过，见 cover.go
	coverBytes     int
	now            time.Time // 这一帧的时间
	scale          float32   // 屏幕缩放，画过一帧才知道，见 mainView
	live           bool
	wasLive        bool // 这个会话里推送连上过：再连上就是断过，要补查
	job            *updateJob
	updates        *updates
	history        *history
	homePage       *homePage
	browse         *browse
	search         *search
	downloads      *downloads
	searchInput    string                 // 侧栏搜索框里的字
	icons          map[string]*manga      // 图源、扩展的图标，按地址共用
	strays         map[int]*manga         // 不在书库里的作品（历史、浏览、下载里的），按 id 共用一份封面
	menu           *popMenu               // 开着的右键菜单，见 menu.go
	menus          map[string]*choiceMenu // 从按钮里长出来的选项菜单（排序、设置里的下拉），见 morphmenu.go
	filterOpen     bool                   // 书库筛选面板开着；改的是 filterDraft，点应用才写进 shelf
	filterMotion   popMotion              // 筛选面板从按钮里长出来、缩回去的进度
	filterDraft    shelfFilter
	picking        bool         // 书库在多选
	picked         map[int]bool // 多选选中的作品 id
	sysLangs       []string     // 系统的显示语言，扩展语言筛选的默认值用；测试里是空的

	extensionStores *extensionStores
	sourcePrefs     *sourcePreferences
	prefsOpen       bool
	categoryManager *categoryManager
	migration       *migrationState
	migrationSearch *migrationSearch
	migSheet        *migrationSheet

	// 设置页：选中的分栏（见 settingsTabs）、进设置前所在的那一栏（返回时回去）
	downloadSettings          *downloadSettingsState
	libSrc                    *libSrcSettings
	dlSaving                  string                // 下载设置正在写或写失败的那一组，错误行跟着它
	settingTexts              map[string]*textDraft // 设置里输入框还没保存的字，见 settingText
	clientUpdate              *aboutUpdate
	syncView                  *syncView
	backupView                *backupView
	syncBackend               syncSettingsBackend // 测试换成假的；nil 时走服务端
	licensesOpen              bool
	settingsTab, settingsBack string
	glassTunerOpen            bool   // 设置 › 外观 › 玻璃的调参展开着
	settingsSeen              string // 上一帧显示的设置分栏
	settingsFresh             bool   // 这一帧刚切到当前分栏
	drafts                    settingsDrafts
	askOut                    bool // 设置里点了「退出登录」，等确认

	detail          *detail     // 书库里打开的作品详情，nil 表示在看封面
	flight          *flight     // 正在飞的封面，见 flight.go
	shift           *themeShift // 正在进行的深浅色过渡，见 themeshift.go
	themeOverride   string      // 「跟随系统」时用侧栏按钮临时换的外观（light / dark），只在这次运行里有效
	syncer          *progress.Syncer
	reader          *reader
	entry           readerEntry   // 阅读器是从哪个入口点开的，见 readermotion.go
	motion          *readerMotion // 正在进行的进出阅读器的过渡
	reduceMotion    bool          // 系统要求减少动画，每帧记下：点击回调里拿不到
	readerRequest   int
	bookmarks       bookmarkState
	marks           markState // 稍后再看等作品标记，见 globalmeta.go
	laterList       laterList
	awayState       awayState  // 离开期间特别关心更新了的提示，见 favorite.go
	nsfwRevealed    bool       // Shift + H 临时显示全部 NSFW，不保存，见 nsfw.go
	toastNext       string     // 后台写完要弹的提示，下一帧弹出（见 shelve.go）
	tagQueue        []tagWrite // 排队等发的标签写入，见 tags.go
	tagBusy         bool
	tagManage       tagManage
	downloadChanges downloadChanges
	progressChanges progressChanges
	tracking        *trackingState
	bangumi         *bangumiState
	bangumiStore    *bangumi.Store
	bangumiClient   *bangumi.Client

	// 离线阅读：offlineRoot 是保存位置（空着就没有离线功能，测试里指到临时目录），
	// off 是当前这台服务端的本机副本，连上或进了离线书架才有
	offlineRoot   string
	off           *offlineState
	offlineMoving bool // 正在把离线副本搬到新的保存位置
}

func newApp(cfg *config, store api.TokenStore, post func(func())) *app {
	a := &app{post: post, store: store, cfg: cfg, server: cfg.Server, section: sectionHome, landing: sectionHome, settingsTab: tabGeneral,
		setAppearance: func(mygo.ThemeSource) {}}
	a.shelf.category = allCategories
	a.shelf.sort, a.shelf.desc = parseSort(cfg.LibrarySort)
	applyGlassConfig(cfg)
	a.resetSession()
	return a
}

// start 在窗口建好后调用：存过地址就直接连。
func (a *app) start() {
	if a.shell.openAtLogin != nil {
		a.atLogin = a.shell.openAtLogin()
	}
	if a.server != "" {
		a.connect()
	}
}

// later 在后台跑 fn，结果经 post 送回；期间换了会话就丢弃。
func (a *app) later(fn func() func()) {
	gen := a.gen
	go func() {
		apply := fn()
		a.post(func() {
			if gen == a.gen && apply != nil {
				apply()
			}
		})
	}()
}

// resetSession 停掉上一个会话的后台任务（封面下载、订阅），清空它的数据。
func (a *app) resetSession() {
	if a.stop != nil {
		a.stop()
	}
	a.gen++
	a.sessionCtx, a.stop = context.WithCancel(context.Background())
	a.mangas, a.categories, a.visible, a.coverJobs, a.cache = nil, nil, nil, nil, shelfCache{}
	a.detail, a.reader, a.syncer, a.job, a.updates, a.live, a.busy = nil, nil, nil, nil, nil, false, false
	a.wasLive = false
	a.entry, a.motion = readerEntry{}, nil
	a.history, a.strays, a.menu, a.browse, a.icons = nil, nil, nil, nil, nil
	a.homePage = nil
	a.search, a.searchInput, a.downloads = nil, "", nil
	a.covers, a.coverBytes = nil, 0
	a.shelf.filter, a.filterOpen, a.filterMotion, a.picking, a.picked = shelfFilter{}, false, popMotion{}, false, nil
	a.libraryWriting = false
	a.libraryAdd = nil
	a.categoryManager = nil
	a.migration, a.migrationSearch, a.migSheet = nil, nil, nil
	a.downloadSettings, a.libSrc, a.settingTexts, a.syncView, a.backupView = nil, nil, nil, nil, nil
	a.extensionStores = nil
	a.sourcePrefs = nil
	a.removeConfirm = nil
	a.removedLibrary = nil
	a.downloadChanges = downloadChanges{}
	a.marks, a.laterList, a.awayState, a.nsfwRevealed = markState{}, laterList{}, awayState{}, false
	a.tagQueue, a.tagBusy, a.tagManage = nil, false, tagManage{}
	a.progressChanges = progressChanges{}
	a.tracking = nil
	a.bangumi = nil
	// 本机副本跟着服务端走，不跟会话：登录过期再登上还是它。排着队的随旧会话作废
	if a.off != nil {
		a.off = &offlineState{store: a.off.store}
	}
}

// saveConfig 存设置；存不进去只记日志，界面照常用内存里的值。
func (a *app) saveConfig() {
	if err := a.cfg.save(); err != nil {
		log.Printf("设置没存上：%v", err)
	}
}

func (a *app) enterMain() {
	a.screen, a.section, a.message = screenMain, a.landing, ""
	if a.cfg.OfflineLocked {
		a.cfg.OfflineLocked = false
		a.saveConfig()
	}
	a.syncOffline()
	a.offlineExpire()
	a.startAway()
	a.loadLibrary()
	a.subscribe()
	a.openUpdates() // 侧栏的未读角标要用，不等进更新页再取
}

// 设计约定：强调色深色模式用白、浅色模式用墨，不用 mygo 默认的蓝。
var (
	lightTheme = monochrome(ui.LightTheme())
	darkTheme  = monochrome(ui.DarkTheme())
)

func monochrome(t *ui.Theme) *ui.Theme {
	if t.Dark {
		t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = ui.Hex("#f5f5f5"), ui.Hex("#ffffff"), ui.Hex("#d4d4d4"), ui.Hex("#171717")
	} else {
		t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = ui.Hex("#171717"), ui.Hex("#262626"), ui.Hex("#000000"), ui.Hex("#ffffff")
		// 浅色底不用纯白：玻璃不带阴影（11-09 起），白玻璃浮在浅灰上才分得出来
		t.Background = ui.Hex("#efefef")
	}
	t.Focus = t.Accent
	return t
}

func (a *app) view(c *ui.Context) {
	a.now, a.reduceMotion = c.Now(), c.Preferences().ReduceMotion
	a.motionTick(c)
	// 帧开始时的主题是程序当前的外观（跟随系统，或设置里强制的浅色 / 深色）；
	// 刚切换时还要按旧外观再画一帧给过渡拍下来（shiftTick）
	if a.shiftTick(c, c.Theme().Dark) {
		c.SetTheme(darkTheme)
	} else {
		c.SetTheme(lightTheme)
	}
	switch a.screen {
	case screenConnect:
		a.connectView(c)
	case screenLogin:
		a.loginView(c)
	case screenMain:
		a.mainView(c)
	case screenOffline:
		if a.off == nil { // 书架没了就回连接页，不留空壳
			a.screen = screenConnect
			a.connectView(c)
			break
		}
		a.offlineView(c)
	case screenReader:
		// 刚进阅读器时还要按主界面再画一帧，给展开的过渡拍下来垫在底下
		if m := a.motion; m != nil && !m.exit && !m.run {
			a.mainView(c)
		} else {
			a.readerView(c)
		}
	}
}

// mainView 是铺满窗口的当前那一栏，上面浮着侧栏和窗口按钮。
// 各栏占满整个窗口、自己留出侧栏的位置，详情页封面取色的背景才能铺到侧栏底下。
func (a *app) mainView(c *ui.Context) {
	t := c.Theme()
	// 侧栏的 ui.Sidebar 直接改 a.section，换栏时没有地方能拿到原来那一栏，所以每帧记下；
	// 返回的快捷键在窗口一级，焦点在设置侧栏里时也能用。退出登录的确认离开服务端分栏就作废。
	if a.section == sectionSettings {
		c.OnShortcut(0, ui.KeyEscape, a.leaveSettings)
		c.OnShortcut(0, ui.KeyBack, a.leaveSettings)
		c.OnShortcut(ui.Alt, ui.KeyLeft, a.leaveSettings)
	} else {
		a.settingsBack = a.section
		a.settingsSeen = ""
	}
	if a.section != sectionSettings || a.settingsTab != tabServer {
		a.askOut = false
	}
	// 编辑首页只在这一次停在首页时有：切走（含点开详情）就收起；进阅读器在 homeContinue 收
	if p := a.homePage; p != nil && a.section != sectionHome {
		p.editing = false
	}
	// 详情页的 Esc 放在窗口一级：从别的栏的右键菜单打开时，焦点留在已经没了的那一行上，
	// 挂在页面里收不到。简介面板开着时 Esc 先关面板。
	if d := a.detail; a.section == sectionLib && d != nil && !d.sheet && !d.zoom {
		c.OnShortcut(0, ui.KeyEscape, a.detailEscape)
	} else if a.section == sectionLib && d == nil && a.picking {
		c.OnShortcut(0, ui.KeyEscape, a.togglePicking)
	} else if p := a.homePage; a.section == sectionHome && p != nil && p.week.trayOpen() {
		// 这一周的托盘：焦点多半留在点开它的那一格上，不在托盘里，放在窗口一级
		c.OnShortcut(0, ui.KeyEscape, p.week.closeTray)
	}
	// 图源页返回浏览：鼠标侧键、Alt+←，和设置页一样放在窗口一级
	if b := a.browse; a.section == sectionBrowse && b != nil && b.open != nil {
		c.OnShortcut(0, ui.KeyBack, a.closeSource)
		c.OnShortcut(ui.Alt, ui.KeyLeft, a.closeSource)
	}
	// 临时显示全部 NSFW，同网页版的 Shift + H
	c.OnShortcut(ui.Shift, ui.KeyH, func() { a.toggleNSFWReveal(c) })
	a.showQueuedToast(c)
	a.flightTick(c)
	a.entry.rect = ui.Rect{} // 阅读器的入口每次构建重新报位置，这次没建的就是不在了
	root := ui.Box(c).Fill().Background(t.Background)
	if s := a.shift; s != nil && s.stage == shiftShoot {
		root.Effect(shotCamera{&s.screenShot})
	} else if m := a.motion; m != nil && !m.exit && !m.run {
		root.Effect(shotCamera{&m.screenShot})
	}
	root.Children(func() {
		// 屏幕缩放只有画的时候拿得到：封面小图按它定缩到多大（thumbPx）
		ui.Box(c).Absolute().Size(1, 1).IgnoreInput(true).Draw(func(p *ui.Painter, _ ui.Rect) { a.scale = p.Scale() })
		switch a.section {
		case sectionLib:
			a.detailBackdrop(c, root.LayoutBounds().H)
		case sectionHome:
			a.homeBackdrop(c, root.LayoutBounds().W)
		}
		ui.Column(c.Key("content")).Fill().Children(func() {
			a.downloadFeedback(c)
			if a.message != "" {
				ui.Text(c, a.message).TextColor(t.Danger).Wrap().Padding(dragH, 40, 0, pageLeft)
			}
			switch a.section {
			case sectionHome:
				a.homeView(c)
			case sectionUpdate:
				a.updatesView(c)
			case sectionSettings:
				a.settingsView(c)
			case sectionHistory:
				a.historyView(c)
			case sectionBrowse:
				a.browseView(c)
			case sectionSearch:
				a.searchView(c)
			case sectionDownload:
				a.downloadsView(c)
			default:
				if a.detail != nil {
					a.detailView(c)
				} else {
					a.libraryView(c)
				}
			}
		})
		// 飞着的封面是内容，盖住格子，但在侧栏、窗口按钮和各页顶栏这些玻璃底下
		a.flightView(c)
		a.windowChrome(c)
		a.sidebar(c) // 盖在拖动条上面，设置页侧栏顶上的返回才点得到；侧栏自己的空白照样能拖窗口
		if a.section == sectionLib && a.detail != nil {
			a.detailBar(c) // 盖在拖动条上面才点得到
		}
		if a.section == sectionLib && a.detail == nil {
			a.libraryBar(c)
			a.libraryFloat(c, root.LayoutBounds().W)
		}
		switch a.section {
		case sectionUpdate:
			a.updatesBar(c)
		case sectionHistory:
			a.historyBar(c)
		case sectionBrowse:
			a.browseBar(c)
		case sectionSearch:
			a.searchBar(c)
		case sectionDownload:
			a.downloadsBar(c)
		}
		a.sameTitleSheet(c)
		a.categorySheetView(c)
		a.closePromptView(c)
		a.trackSheetsView(c)
		a.sourcePrefsSheet(c)
		a.migrationSheetView(c)
		b := root.LayoutBounds()
		a.awayView(c, b.W)
		a.menuView(c, b.W, b.H)
		a.sweepMenus()
		a.readerCover(c, b.W, b.H)
		a.shiftCover(c)
	})
}

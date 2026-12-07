package main

import (
	"context"
	"log"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/localsnap"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type screen int

const (
	screenConnect screen = iota // 连接中或失败也停在这里
	screenLogin
	screenMain
	screenReader
	screenOffline
	// screenSetup 是还没有账号的 Shiki 的初始化页
	screenSetup
)

const (
	sectionHome     = "home"
	sectionLib      = "library"
	sectionUpdate   = "updates"
	sectionHistory  = "history"
	sectionBrowse   = "browse"
	sectionDownload = "downloads"
	sectionSettings = "settings"
)

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type app struct {
	// post 把后台结果送回界面线程（正式版为 Window.Update，测试排队执行）。
	post          func(func())
	keys          backend.Keyring // 续期令牌，按服务端分槽
	cfg           *config
	setAppearance func(mygo.ThemeSource)
	shell         shell
	quitting      quitState
	atLogin       bool

	screen  screen
	server  string
	busy    bool
	message string

	info backend.ServerInfo
	conn backend.Conn
	// gen 在换会话、退出时加一；后台任务带着发起时的 gen，回来时对不上就丢弃结果
	gen        int
	sessionCtx context.Context
	stop       context.CancelFunc

	username, password string
	// 初始化页的令牌与第二遍密码，同密码一样发出即清
	setupToken, password2 string
	// authNotice 是登录页上不算出错的说明（如改了密码要重新登录），authProblem 优先
	authNotice  catalogError
	authProblem catalogError

	section        string
	mainNav        ui.Handle // 主侧栏，侧栏图标按它有没有焦点取色
	landing        string
	mangas         []*manga
	categories     []category
	shelf          shelf
	libraryRev     int
	atLoginErr     error        // 系统没设上开机启动；画在设置项下，随界面语言重排
	libraryLoaded  bool         // 这次连接里书库至少载入成功过一次
	libraryErr     catalogError // 最近一次载入书库失败；成功后清空
	byID           mangaIndex
	libraryWriting bool
	// libraryPending 记下书库写期间被挡下的重载，写结束后补跑一次（见 endLibraryWrite）
	libraryPending       bool
	libraryAdd           *libraryAddition
	catSheet             *categorySheet
	closeAsk             *closeAsk
	trackSheet           *trackSheet
	unbindShown          *trackRemoval
	unbindOpen           bool
	categoryWrite        categoryWrite
	libraryQuery         int
	removeConfirm        []int
	removedLibrary       map[int]bool
	removeUntil          time.Time
	offlineDeleteConfirm []int
	offlineDeleteUntil   time.Time
	cache                shelfCache
	visible              []*manga
	shelfList            ui.ListState
	shelfCols            int
	shelfCtrlY           float32
	shelfCtrlSeen        bool
	shelfSearch          ui.Handle
	coverJobs            chan<- coverJob
	heldNotices          []func() // 封面已取好、等 NSFW 标记读到再发的通知
	heldFeeds            []func() // 只提醒特别关心时，等特别关心标记读到再筛的新章节
	covers               map[*ui.Bitmap]*coverUse
	coverBytes           int
	now                  time.Time
	scale                float32 // 仅 Draw 阶段能读取，供封面尺寸计算
	live                 bool
	wasLive              bool // 会话内推送曾连上：再连上表示断过线，需补查
	// outage 是推送断开后探测也不通（见 outage.go）；outageShown 是提示条是否已按它增删过
	outage, probingOutage, outageShown bool
	job                                *updateJob
	updates                            *updates
	history                            *history
	homePage                           *homePage
	browse                             *browse
	search                             *search
	downloads                          *downloads
	searchInput                        string
	icons                              map[string]*manga // 图源与扩展图标（按地址共用）
	strays                             map[int]*manga    // 非书库作品按 id 共用封面缓存
	menu                               *popMenu
	menus                              map[string]*choiceMenu
	filterOpen                         bool
	filterFromIsland                   bool
	filterMotion                       popMotion
	filterDraft                        shelfFilter
	picking                            bool
	picked                             map[int]bool
	sysLangs                           []string // 系统首选语言，作扩展筛选默认值（测试为空）

	extensionStores *extensionStores
	sourcePrefs     *sourcePreferences
	prefsOpen       bool
	categoryManager *categoryManager
	migration       *migrationState
	migrationSearch *migrationSearch
	migSheet        *migrationSheet
	batchMig        *batchMigration

	downloadSettings *downloadSettingsState
	libSrc           *libSrcSettings
	dlSaving         string // 正在写入或写入失败的下载设置组
	settingTexts     map[string]*textDraft
	clientUpdate     *aboutUpdate
	syncView         *syncView
	backupView       *backupView
	suwayomiImport   *suwayomiImport
	serverConf       *serverConf
	// dial 认地址、开会话，也管内置 Shiki
	dial                      *connect.Dialer
	syncBackend               backend.Sync // nil 时走服务端；测试可替换
	licensesOpen              bool
	settingsTab, settingsBack string
	settingsPage              string // 当前栏下打开着的二级页（settingsPages 的键），空为栏本身
	glassTunerOpen            bool
	settingsSeen              string
	settingsFresh             bool
	drafts                    settingsDrafts
	askOut                    bool

	detail          *detail
	flight          *flight
	shift           *themeShift
	themeOverride   string // 「跟随系统」时的临时外观覆盖，仅本次运行有效
	syncer          *progress.Syncer
	updatePoll      int // 更新检查轮询链的编号，见 pollUpdates
	reader          *reader
	awakeRelease    func() // 阅读时屏幕常亮的解除函数
	readerFull      bool   // 全屏是阅读器开的，退出时还原
	windowAway      bool   // 窗口藏到托盘或最小化了
	entry           readerEntry
	motion          *readerMotion
	reduceMotion    bool         // 点击回调内无法读取 Context，每帧缓存
	afterClick      func(func()) // 测试里扣住等双击判定的翻页；nil 时按双击间隔定时
	readerRequest   int
	metaWrites      metaWriter // 按作品记住的阅读方式，写往服务端的队列
	layoutIndex     *layoutIndex
	bookmarks       bookmarkState
	marks           markState
	laterList       laterList
	awayState       awayState
	nsfwRevealed    bool       // Shift + H 临时显示全部 NSFW，不持久化
	toasts          []ui.Toast // 等下一帧交给窗口的提示，见 feedback.go
	toastAt         map[string]time.Time
	floor           float32 // 本帧底部浮条的最高处，提示条叠在上面
	toastsReset     bool    // 换了会话，下一帧关掉正显示的提示
	tagQueue        []tagWrite
	tagBusy         bool
	tagOriginals    map[string]bool
	tagManage       tagManage
	downloadChanges downloadChanges
	progressChanges progressChanges
	tracking        *trackingState
	changes         pendingChanges
	accountSettings *accountSettings
	accounts        *accountsView
	trackerLogin    *trackerLogin
	bangumi         *bangumiState
	bangumiStore    *bangumi.Store
	bangumiClient   *bangumi.Client

	// offlineRoot 为空时禁用离线功能；off 为当前账号的本机副本状态（离线书架上是书架所属账号的）
	offlineRoot string
	off         *offlineState
	// account 是按账号存的本机数据（off、快照）现在属于谁：会话恢复或登录后查出并换上（useAccount），
	// 没查到时为零值、这些都不开
	account       backend.Account
	offlineMoving bool
	// offlineOpenErr 是离线副本上次没能打开的原因，打开成功即清空
	offlineOpenErr error
	offlineOrphans offlineOrphans
	// cacheRoot 为空时书库封面、页图不落盘（测试与演示）；snaps 为 nil 时不用本机快照
	cacheRoot string
	pageCache pageCache
	snaps     *localsnap.Store
	// libraryStale：书库显示的还是上次存下的快照，最新的还没取回，期间不改书库
	libraryStale bool
	upscale      upscaleState
}

func newApp(cfg *config, keys backend.Keyring, post func(func())) *app {
	a := &app{post: post, keys: keys, cfg: cfg, server: cfg.Server, dial: connect.NewDialer(""), section: sectionHome, landing: sectionHome, settingsTab: tabGeneral,
		setAppearance: func(mygo.ThemeSource) {}}
	a.shelf.category = allCategories
	a.shelf.sort, a.shelf.desc = parseSort(cfg.LibrarySort)
	applyGlassConfig(cfg)
	a.resetSession()
	return a
}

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

// gql 给还没换到 backend 接口的代码用（白名单见 api_guard_test.go）；没连上或连的不是 Suwayomi 时为 nil。
func (a *app) resetSession() {
	a.authProblem, a.authNotice = nil, nil
	a.atLoginErr = nil
	// 提示里的重试带着旧会话的作品、章节编号，换会话一并作废
	a.toasts, a.toastsReset = nil, true
	if a.stop != nil {
		a.stop()
	}
	a.gen++
	ctx, cancel := context.WithCancel(context.Background())
	a.sessionCtx = ctx
	a.stop = func() {
		cancel()
		a.closeUpscale()
	}
	a.resetUpscaleSession()
	a.mangas, a.categories, a.visible, a.coverJobs, a.cache = nil, nil, nil, nil, shelfCache{}
	a.detail, a.reader, a.syncer, a.job, a.updates, a.live, a.busy = nil, nil, nil, nil, nil, false, false
	a.wasLive, a.libraryLoaded, a.libraryErr, a.heldNotices, a.heldFeeds = false, false, nil, nil, nil
	a.outage, a.probingOutage = false, false
	a.libraryStale = false
	a.entry, a.motion = readerEntry{}, nil
	// 登录过期、退出登录也会从阅读器直接离开，阅读器开的常亮和全屏一并还原
	a.syncAwake()
	a.leaveFullScreen()
	a.history, a.strays, a.menu, a.browse, a.icons = nil, nil, nil, nil, nil
	a.homePage = nil
	a.search, a.searchInput, a.downloads = nil, "", nil
	a.covers, a.coverBytes = nil, 0
	a.shelf.filter, a.filterOpen, a.filterFromIsland, a.filterMotion, a.picking, a.picked = shelfFilter{}, false, false, popMotion{}, false, nil
	a.shelfCtrlY, a.shelfCtrlSeen = 0, false
	a.libraryWriting, a.libraryPending = false, false
	a.libraryAdd = nil
	a.categoryManager = nil
	// 设置页的输入草稿与分类面板属于旧服务端：留着会把草稿写到新服务端
	a.drafts, a.catSheet, a.categoryWrite = settingsDrafts{}, nil, categoryWrite{}
	a.migration, a.migrationSearch, a.migSheet, a.batchMig = nil, nil, nil, nil
	a.downloadSettings, a.libSrc, a.settingTexts, a.syncView, a.backupView = nil, nil, nil, nil, nil
	a.suwayomiImport, a.serverConf, a.accountSettings, a.accounts = nil, nil, nil, nil
	a.extensionStores = nil
	// 列的是旧服务端地址上的目录；正在数、删的那次（busy）照样跑完再放开
	a.offlineOrphans.items, a.offlineOrphans.confirm = nil, nil
	a.sourcePrefs = nil
	a.removeConfirm = nil
	a.offlineDeleteConfirm = nil
	a.removedLibrary = nil
	a.downloadChanges = downloadChanges{}
	a.marks, a.laterList, a.awayState, a.nsfwRevealed = markState{}, laterList{}, awayState{}, false
	a.tagQueue, a.tagBusy, a.tagManage = nil, false, tagManage{}
	a.tagOriginals = nil
	a.progressChanges = progressChanges{}
	a.metaWrites, a.layoutIndex = metaWriter{}, nil
	a.tracking = nil
	a.closeTrackerLogin()
	a.changes = pendingChanges{}
	a.bangumi = nil
	// 本机副本与它的账号先留着，再登上时是同一个账号就接着用、换了人就换掉（openAccount、useAccount）。
	// 排着队的随旧会话作废
	if a.off != nil {
		a.off = &offlineState{store: a.off.store}
	}
}

// 写盘失败时界面继续使用内存配置，并提示这次改动没存上。
func (a *app) saveConfig() {
	if err := a.cfg.save(); err != nil {
		log.Printf("设置没存上：%v", err)
		m := a.messages()
		a.fail(m.SettingsConfigSaveFailed(errorDetail(m, err)))
	}
}

// resumed：带着已存的令牌恢复的会话，这时才先显示本机的书库快照；刚登录的可能换了账号，不用。
func (a *app) enterMain(resumed bool) {
	a.screen, a.section = screenMain, a.landing
	if a.cfg.OfflineLocked {
		a.cfg.OfflineLocked = false
		a.saveConfig()
	}
	a.syncOffline()
	a.offlineExpire()
	a.startAway()
	// 封面 worker 跟着会话起，不等书库：书库载入失败时首页、更新、历史的封面照样要取
	a.startCoverWorkers()
	a.loadLibrary()
	if resumed {
		a.showLibrarySnap()
		a.showMarksSnap()
	}
	a.subscribe()
	a.openUpdates() // 侧栏的未读角标要用，不等进更新页再取
}

// 强调色使用黑白单色系，覆盖 mygo 默认蓝色。
var (
	lightTheme = monochrome(ui.LightTheme())
	darkTheme  = monochrome(ui.DarkTheme())
	// 高对比度下焦点框用实色
	lightThemeHC = solidFocus(lightTheme)
	darkThemeHC  = solidFocus(darkTheme)
)

func appTheme(dark, highContrast bool) *ui.Theme {
	switch {
	case dark && highContrast:
		return darkThemeHC
	case dark:
		return darkTheme
	case highContrast:
		return lightThemeHC
	}
	return lightTheme
}

func solidFocus(t *ui.Theme) *ui.Theme {
	n := *t
	n.Focus = t.Accent
	return &n
}

func monochrome(t *ui.Theme) *ui.Theme {
	if t.Dark {
		t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = style.Hex("#f5f5f5"), style.Hex("#ffffff"), style.Hex("#d4d4d4"), style.Hex("#171717")
	} else {
		t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = style.Hex("#171717"), style.Hex("#262626"), style.Hex("#000000"), style.Hex("#ffffff")
		// 浅色底不用纯白，否则无阴影的白玻璃无法与背景区分
		t.Background = style.Hex("#efefef")
	}
	// 焦点框：半透明强调色加宽到 3，玻璃与实底上都看得清，又不像一道实线描边
	t.Focus = t.Accent.Alpha(0.5)
	t.FocusRingWidth, t.FocusRingOffset = focusRingW, focusRingOffset
	t.Font = appFont
	return t
}

const (
	focusRingW      = 3
	focusRingOffset = 1
	// focusRoom 是焦点框伸出控件外的宽度，裁剪的容器要给它留出来
	focusRoom = focusRingW + focusRingOffset
)

func (a *app) view() {
	c := ui.Current()
	a.now, a.reduceMotion = c.Now(), c.Preferences().ReduceMotion
	a.floor = 0
	a.motionTick()
	// 刚切换主题时需先按旧外观画一帧供 shiftTick 截图过渡
	c.SetTheme(appTheme(a.shiftTick(c.Theme().Dark), c.Preferences().HighContrast))
	switch a.screen {
	case screenConnect:
		a.connectView()
	case screenLogin:
		a.loginView()
	case screenSetup:
		a.setupView()
	case screenMain:
		a.mainView()
	case screenOffline:
		if a.off == nil {
			a.screen = screenConnect
			a.connectView()
			break
		}
		a.offlineView()
	case screenReader:
		// 刚进阅读器时还要按主界面再画一帧，给展开的过渡拍下来垫在底下
		if m := a.motion; m != nil && !m.exit && !m.run {
			a.mainView()
		} else {
			a.readerView()
		}
	}
	a.downloadFeedback() // 各屏都跑：阅读器开着时下载命令结束也要换掉进度
	a.outageFeedback()
	a.toastView()
	// 连接、登录和离线书架上也有下拉（界面语言），放在这里各屏都清理
	a.sweepMenus()
}

// 各栏占满整个窗口并自行留出侧栏位置，详情页封面取色背景才能铺到侧栏底下。
func (a *app) mainView() {
	// ui.Sidebar 直接修改 a.section 而不触发回调，只能每帧记录；
	// 返回快捷键挂在窗口一级，焦点在设置侧栏时也可触发。
	c := ui.Current()
	if a.section == sectionSettings {
		// TODO(mygo 1.0): c.OnShortcut is gone: ui.Shortcut(mods, key, fn), for as long as the component is shown; for the keys while the focus is inside an element, el.OnShortcut(mods, key, fn)
		c.OnShortcut(0, ui.KeyEscape, a.settingsBackStep)
		onBack(a.settingsBackStep)
	} else {
		a.settingsBack = a.section
		a.settingsSeen = ""
	}
	if a.section != sectionSettings || a.settingsTab != tabServer {
		a.askOut = false
	}
	shown := a.shownDetail()
	// 编辑首页仅在停留在首页期间有效；进阅读器在 homeContinue 收起
	if p := a.homePage; p != nil && (a.section != sectionHome || shown != nil) {
		p.editing, p.sheet = false, ""
	}
	// 详情页快捷键挂在窗口一级：从别栏右键打开时焦点留在已销毁的行上，挂在页内收不到
	if d := shown; d != nil {
		if !d.sheet && !d.zoom {
			c.OnShortcut(0, ui.KeyEscape, a.detailEscape)
			onBack(a.closeDetail)
		}
	} else if a.section == sectionLib && a.picking {
		c.OnShortcut(0, ui.KeyEscape, a.togglePicking)
	} else if p := a.homePage; a.section == sectionHome && p != nil && p.editing && !p.adding && p.sheet == "" {
		c.OnShortcut(0, ui.KeyEscape, p.toggleHomeEdit)
	} else if p := a.homePage; a.section == sectionHome && p != nil && p.week.trayOpen() {
		// 焦点多半留在触发格上而非托盘内，挂在窗口一级
		c.OnShortcut(0, ui.KeyEscape, p.week.closeTray)
	} else if b := a.browse; a.section == sectionBrowse && b != nil && b.open != nil {
		onBack(a.closeSource)
	}
	c.OnShortcut(ui.Shift, ui.KeyH, func() { a.toggleNSFWReveal() })
	a.flightTick()
	a.entry.rect = ui.Rect{} // 阅读器入口每帧重报位置，未重建即视为消失
	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background))
	if s := a.shift; s != nil && s.stage == shiftShoot {
		root.Effect(shotCamera{&s.screenShot})
	} else if m := a.motion; m != nil && !m.exit && !m.run {
		root.Effect(shotCamera{&m.screenShot})
	}
	root.Children(func() {
		// 仅 Draw 阶段能读取缩放比，供封面尺寸计算
		ui.Box().Style(style.Position(style.Absolute)).Size(1, 1).IgnoreInput(true).Draw(func(p *ui.Painter, _ ui.Rect) { a.scale = p.Scale() })
		if shown != nil {
			a.detailBackdrop(root.LayoutBounds().H)
		}
		ui.Column().Key("content").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			if shown != nil {
				a.detailView()
				return
			}
			switch a.section {
			case sectionHome:
				a.homeView()
			case sectionUpdate:
				a.updatesView()
			case sectionSettings:
				a.settingsView()
			case sectionHistory:
				a.historyView()
			case sectionBrowse:
				a.browseView()
			case sectionSearch:
				a.searchView()
			case sectionDownload:
				a.downloadsView()
			default:
				a.libraryView()
			}
		})
		// 飞行封面位于内容之上，但必须在侧栏、窗口按钮和顶栏玻璃之下
		a.flightView()
		a.windowChrome()
		a.sidebar() // 盖在拖动条之上，设置页侧栏顶部的返回才可点击；空白区仍可拖窗口
		// 侧栏在本帧可能已换栏或关掉详情，重新判断
		if a.shownDetail() != nil {
			a.detailBar() // 盖在拖动条之上以接收点击
		} else {
			switch a.section {
			case sectionLib:
				a.libraryBar()
				a.libraryFloat(root.LayoutBounds().W)
			case sectionHome:
				a.homeBar()
			case sectionUpdate:
				a.updatesBar()
			case sectionHistory:
				a.historyBar()
			case sectionBrowse:
				a.browseBar()
			case sectionSearch:
				a.searchBar()
			case sectionDownload:
				a.downloadsBar()
			}
		}
		a.sameTitleSheet()
		a.categorySheetView()
		a.closePromptView()
		a.trackSheetsView()
		a.sourcePrefsSheet()
		a.migrationSheetView()
		a.batchMigrationView()
		b := root.LayoutBounds()
		a.awayView(b.W)
		a.menuView(b.W, b.H)
		a.readerCover(b.W, b.H)
		a.shiftCover()
	})
}

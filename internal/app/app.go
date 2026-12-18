package app

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/localsnap"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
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
	sectionStats    = "stats"
	sectionBrowse   = "browse"
	sectionDownload = "downloads"
	sectionSettings = "settings"
)

type app struct {
	// post 把后台结果送回界面线程（正式版为 Window.Update，测试排队执行）。
	post          func(func())
	keys          backend.Keyring // 续期令牌，按服务端分槽
	cfg           *config
	setAppearance func(mygo.ThemeSource)
	shell         shell
	fpsHUD        bool // SUKIMI_FPS: show the frame rate overlay (fpsmeter.go)
	quitting      quitState
	atLogin       bool

	screen  screen
	server  string
	busy    bool
	message string

	info backend.ServerInfo
	conn backend.Conn
	// gen advances on session reset, including sign-out. Background results
	// apply only to the generation that launched them.
	gen        int
	sessionCtx context.Context
	stop       context.CancelFunc

	username, password string
	// 初始化页的令牌与第二遍密码，同密码一样发出即清
	setupToken, password2 string
	// authNotice is informational, for example when a password change requires
	// signing in again. authProblem takes precedence on the sign-in form.
	authNotice  catalogError
	authProblem catalogError
	// authEdited 记出错以后用户有没有改过输入，改过就不再把这次错误摆在书页和输入框上
	authEdited bool
	authBook   *bookMotion // 当前认证页的书页动态，换页时换掉

	section        string
	mainNav        ui.Element // 主侧栏，侧栏图标按它有没有焦点取色
	navFocused     bool
	landing        string
	pendingLink    *deepLink // 进主界面前收到的 sukimi:// 链接
	mbOpen         bool      // 菜单栏面板开着：窗口不在前台时下载队列也按活跃间隔取
	mbBusy         bool      // 菜单栏图标此刻画着下载中的点
	shortcutsKey   string    // 上次给出的入口按什么算的，没变不重给
	widgets        *widgetsnap.Store
	widgetsFor     widgetInputs // 上次写快照时的隐私设置与标记版本
	widgetWrites   int          // 后台还没写完的小组件快照，退出时等它们
	widgetLast     widgetWritten
	updatesLast    string       // 上次写下的「追更新」（未取封面前），没变就不再写
	statsLast      string       // 同上，「阅读统计」
	randomFor      widgetInputs // 上次写「随机推荐」时的输入，与 widgetsFor 分开
	randomLast     string       // 同上，「随机推荐」的候选池（未取评分前）
	randomData     string       // 上次写下的「随机推荐」（取好评分后、未取封面前）
	randomGen      int          // 每挑一次池子加一，晚到的评分作废
	bangumiRev     int          // 详情页每取到一次 Bangumi 匹配加一
	mangas         []*manga
	shelfWorks     map[int]*manga
	workEditor     backend.WorkLibraryEditor
	tallies        map[int64]workTally // 本次运行算过的多来源作品统一视图计数，按作品号（noteTally）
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
	categoryWrite        categoryWrite
	libraryQuery         int
	removeConfirm        *librarySelection
	removedLibrary       map[int]bool
	removeUntil          time.Time
	offlineDeleteConfirm []int
	offlineDeleteUntil   time.Time
	cache                shelfCache
	visible              []*manga
	shelfList            legacyListState
	shelfCols            int
	shelfBar             pageBar
	shelfSearch          ui.Element
	coverJobs            chan<- coverJob
	heldNotices          []func() // 封面已取好、等 NSFW 标记读到再发的通知
	heldFeeds            []func() // 只提醒特别关心时，等特别关心标记读到再筛的新章节
	covers               map[*ui.Bitmap]*coverUse
	coverBytes           int
	now                  time.Time
	front                bool // 窗口在前台（有焦点且没藏起来），阅读会话据此停表、接着记
	reading              readingState
	scale                float32 // 仅 Draw 阶段能读取，供封面尺寸计算
	live                 bool
	wasLive              bool // 会话内推送曾连上：再连上表示断过线，需补查
	// outage 是推送断开后探测也不通（见 outage.go）；outageShown 是提示条是否已按它增删过
	outage, probingOutage, outageShown bool
	job                                *updateJob
	updates                            *updates
	history                            *history
	stats                              *readStatsPage
	homePage                           *homePage
	browse                             *browse
	search                             *search
	downloads                          *downloads
	searchInput                        string
	icons                              map[string]*manga // 图源与扩展图标（按地址共用）
	strays                             map[int]*manga    // 非书库作品按 id 共用封面缓存
	menu                               *popMenu
	menus                              map[string]*choiceMenu
	menuSweep                          *ui.FrameLoop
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
	settingsSeen              string
	settingsFresh             bool
	drafts                    settingsDrafts
	askOut                    bool

	detail        *detail
	flight        *flight
	shift         *themeShift
	themeOverride string // 「跟随系统」时的临时外观覆盖，仅本次运行有效
	syncer        *progress.Syncer
	updatePoll    int // 更新检查轮询链的编号，见 pollUpdates
	reader        *reader
	awakeRelease  func() // 阅读时屏幕常亮的解除函数
	readerFull    bool   // 全屏是阅读器开的，退出时还原
	readerTab     int    // 阅读设置停在哪一栏，下次打开仍在这一栏
	windowAway    bool   // 窗口藏到托盘或最小化了
	touchBar      *touchBarLink
	barHomeID     int
	barChapterID  int
	barBlocked    bool
	barPreview    *ui.Signal[string]
	barSearch     *ui.Signal[bool]
	entry         string // 进阅读器时点的入口
	doors         map[string]readerDoor
	motion        *readerMotion
	reduceMotion  bool         // 点击回调内无法读取 Context，每帧缓存
	afterClick    func(func()) // 测试里扣住等双击判定的翻页；nil 时按双击间隔定时
	// inflight 是 later 派出去、结果还没回到界面线程的任务数。测试按它定虚拟时钟走多快：
	// 等后台结果时时钟不能比真实时间快，否则界面上到点就变的状态（顶栏收起、提示过期）会抢在结果前面。
	inflight        atomic.Int32
	readerRequest   int
	resuming        *resume    // 续读时在等作品各成员的章节、好规划下一话
	metaWrites      metaWriter // 按作品记住的阅读方式，写往服务端的队列
	layoutIndex     *layoutIndex
	bookmarks       bookmarkState
	marks           markState
	laterList       laterList
	awayState       awayState
	nsfwRevealed    bool                // Shift + H 临时显示全部 NSFW，不持久化
	toasts          []ui.Toast          // 等下一帧交给窗口的提示，见 feedback.go
	floorMarks      []*float32          // 挂着的底部浮条各自离底边的高度，见 raiseFloor
	floorTop        *ui.Signal[float32] // floorMarks 里的最高处，提示条叠在上面
	toastsReset     bool                // 换了会话，下一帧关掉正显示的提示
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
	// bangumiWork 记在途的公开评分后台任务。它们写 bangumi.json，换会话后界面状态即丢弃，要等写完只能看这里
	bangumiWork sync.WaitGroup

	// An empty offlineRoot disables offline storage. off belongs to the current
	// account, or to the owner of the open offline shelf.
	offlineRoot string
	off         *offlineState
	// account identifies the owner of offline copies and snapshots. useAccount
	// sets it after session restore or sign-in. Do not open those stores for an
	// unresolved account.
	account       backend.Account
	offlineMoving bool
	// offlineOpenErr 是离线副本上次没能打开的原因，打开成功即清空
	offlineOpenErr error
	offlineOrphans offlineOrphans
	// cacheRoot 为空时书库封面、页图不落盘（测试与演示）；snaps 为 nil 时不用本机快照
	cacheRoot string
	storage   storageView
	pageCache pageCache
	snaps     *localsnap.Store
	// libraryStale：书库显示的还是上次存下的快照，最新的还没取回，期间不改书库
	libraryStale bool
	upscale      upscaleState
}

func newApp(cfg *config, keys backend.Keyring, post func(func())) *app {
	a := &app{post: post, keys: keys, cfg: cfg, server: cfg.Server, dial: connect.NewDialer(""), section: sectionHome, landing: sectionHome, settingsTab: tabGeneral,
		setAppearance: func(mygo.ThemeSource) {}}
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

// later runs fn in the background and posts its apply callback to the UI.
// It discards the result if the session generation changed in the meantime.
func (a *app) later(fn func() func()) {
	gen := a.gen
	a.inflight.Add(1)
	go func() {
		apply := fn()
		a.post(func() {
			a.inflight.Add(-1)
			if gen == a.gen && apply != nil {
				apply()
			}
		})
	}()
}

// resetSession cancels the old session context and discards session-owned UI
// state. The caller handles the connection and the next account.
func (a *app) resetSession() {
	a.authProblem, a.authNotice = nil, nil
	a.atLoginErr = nil
	// Retry actions in toasts carry work and chapter IDs from the old session.
	a.toasts, a.toastsReset = nil, true
	touch()
	a.resetReading()
	if a.stop != nil {
		a.stop()
	}
	a.gen++
	ctx, cancel := context.WithCancel(context.Background())
	a.sessionCtx = ctx
	a.stop = func() {
		cancel()
		// 停子进程最长要等几秒，放到后台：旧调度器关闭后不再回调，在途结果按阅读器和代数丢弃
		a.retireUpscale()
	}
	a.resetUpscaleSession()
	a.mangas, a.categories, a.visible, a.coverJobs, a.cache = nil, nil, nil, nil, shelfCache{}
	a.shelfWorks, a.tallies, a.workEditor = nil, nil, nil
	a.detail, a.reader, a.syncer, a.job, a.updates, a.live, a.busy = nil, nil, nil, nil, nil, false, false
	// 阅读器随会话关了，开着的话不再留着
	a.holdOpenChapters()
	a.resuming = nil // 等着的作品详情属于旧会话：不能再算开着的（liveDetails），在途的已随会话取消
	a.wasLive, a.libraryLoaded, a.libraryErr, a.heldNotices, a.heldFeeds = false, false, nil, nil, nil
	a.outage, a.probingOutage = false, false
	a.libraryStale = false
	a.dropMotion()
	a.entry, a.doors = "", nil
	// 登录过期、退出登录也会从阅读器直接离开，阅读器开的常亮和全屏一并还原
	a.syncAwake()
	a.leaveFullScreen()
	a.history, a.strays, a.menu, a.browse, a.icons = nil, nil, nil, nil, nil
	a.stats = nil
	a.homePage = nil
	a.barHomeID, a.barChapterID = 0, 0
	a.search, a.searchInput, a.downloads = nil, "", nil
	a.covers, a.coverBytes = nil, 0
	// Clear private search text and category IDs before showing the next library.
	a.shelf.query, a.shelf.category = "", allCategories
	a.shelf.filter, a.filterOpen, a.filterFromIsland, a.filterMotion, a.picking, a.picked = shelfFilter{}, false, false, popMotion{}, false, nil
	a.shelfBar = pageBar{}
	a.libraryWriting, a.libraryPending = false, false
	a.libraryAdd = nil
	a.categoryManager = nil
	// Settings drafts and category editors belong to the old server. Do not
	// let a later save submit those values to the new server.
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
	// Keep the offline store for possible reuse after sign-in. openAccount
	// and useAccount check ownership before reusing it. Queued work is discarded.
	if a.off != nil {
		a.off = &offlineState{store: a.off.store}
	}
}

// 写盘失败时界面继续使用内存配置，并提示这次改动没存上。
// 返回是否存上了：要等配置落盘才能做的事（如删掉搬走的旧离线目录）据此决定做不做。
func (a *app) saveConfig() bool {
	if err := a.cfg.save(); err != nil {
		log.Printf("设置没存上：%v", err)
		m := a.messages()
		a.fail(m.SettingsConfigSaveFailed(errorDetail(m, err)))
		return false
	}
	return true
}

// enterMain can show the local library snapshot when restoring a saved
// session. A fresh sign-in may be for another account and skips the snapshot.
func (a *app) enterMain(resumed bool) {
	a.screen, a.section = screenMain, a.landing
	defer a.followPendingLink()
	if a.cfg.OfflineLocked {
		a.cfg.OfflineLocked = false
		a.saveConfig()
	}
	a.syncOffline()
	a.loadReading()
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
	a.syncWidgets()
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
	a.menuSweep = ui.OnFrame(func(ui.Frame) bool {
		a.sweepMenus()
		return false
	})
	c := ui.Current()
	a.now = c.Now()
	tick = func() { a.now = c.Now() }
	a.reduceMotion = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
	// 用 SetThemes 而不是 SetTheme：后者固定主题，不再跟随系统深浅色
	// 玻璃换样式或调参（glassRev）后也换一份主题：材质在绘制时读全局参数，没动过的元素不会自己重画，
	// mygo 又没有整窗重画的接口。
	type palette struct {
		highContrast bool
		glass        int
	}
	ui.Watch(live(func() palette { return palette{c.Preferences().HighContrast, glassRev} }), func(p, _ palette) {
		light, dark := *appTheme(false, p.highContrast), *appTheme(true, p.highContrast)
		c.SetThemes(&light, &dark)
	})
	a.shiftDriver()
	ui.Watch(func() bool { return c.Preferences().ReduceMotion }, func(v, _ bool) {
		a.reduceMotion = v
	})
	active, hidden := c.WindowActive(), c.WindowHidden()
	ui.Watch(func() bool { return active.Get() && !hidden.Get() }, func(front, _ bool) {
		a.readingFront(front)
	})
	ui.Watch(epoch.Get, func(_, _ int) {
		a.now = c.Now()
		a.downloadFeedback()
		a.outageFeedback()
		a.widgetsFeedback()
		a.menuBarFeedback()
		a.shortcutsFeedback(c.Locale())
	})
	// 过零点刷新一次：按天分组、「今天 / 昨天」与首页周起点都在依赖版本号的绑定里读 a.now，
	// 不刷新的话页面一直开着时日期停在挂载那天。
	var dayTurn func()
	dayTurn = func() { c.After(localDay(c.Now()).AddDate(0, 0, 1).Sub(c.Now()), act(dayTurn)) }
	dayTurn()
	// 移出书库的确认到期自己失效：按钮文案随之变回，不等下一次无关的刷新。
	var disarm func()
	ui.Watch(live(func() time.Time { return a.removeUntil }), func(until, _ time.Time) {
		if disarm != nil {
			disarm()
			disarm = nil
		}
		if until.IsZero() {
			return
		}
		disarm = c.After(max(until.Sub(c.Now()), 0), act(func() {
			if a.removeUntil.Equal(until) {
				a.removeConfirm, a.removeUntil = nil, time.Time{}
			}
		}))
	})
	motionLoop := ui.OnFrame(func(_ ui.Frame) bool {
		if a.motion == nil {
			return false
		}
		prevRun, prevScreen := a.motion.run, a.screen
		more := a.motionTick()
		if a.motion == nil || a.motion.run != prevRun || a.screen != prevScreen {
			touch()
		}
		return more
	})
	ui.Watch(live(func() *readerMotion { return a.motion }), func(m, _ *readerMotion) {
		if m != nil {
			motionLoop.Start()
		}
	})

	themeScope(func() {
		// 主题、偏好一变整页重建，键盘焦点在侧栏上的要接回来；此时旧侧栏还在
		a.navFocused = a.mainNav.Valid() && a.mainNav.Focused()
		// Main pages capture session objects such as Home and the download queue.
		// Rebuild them on reconnect even if the screen has not changed. Do not
		// rebuild other screens on a session change: it would steal input focus.
		type screenKey struct {
			sc      screen
			session int
		}
		ui.DynamicOn(live(func() screenKey {
			if a.screen == screenOffline && a.off == nil {
				return screenKey{sc: screenConnect}
			}
			// 刚进阅读器时先按主界面再画一帧，给展开过渡截存底图
			sc := a.screen
			if m := a.motion; sc == screenReader && m != nil && !m.exit && !m.run {
				sc = screenMain
			}
			if sc == screenMain {
				return screenKey{sc, a.gen}
			}
			return screenKey{sc: sc}
		}), func(k screenKey) {
			sc := k.sc
			switch sc {
			case screenConnect:
				a.connectView()
			case screenLogin:
				a.loginView()
			case screenSetup:
				a.setupView()
			case screenMain:
				a.mainView()
			case screenOffline:
				a.offlineView()
			case screenReader:
				a.readerView()
			}
		})
		// Mounted above every screen: the window can be closed from the reader or connect screens too.
		a.closePromptView()
		a.toastView()
		a.fpsView()
		ui.Watch(epoch.Get, func(_, _ int) {
			if a.screen != screenMain && a.shell.touchBar != nil {
				a.syncTouchBar()
			}
		})
	})
}

// 各栏占满整个窗口并自行留出侧栏位置，详情页封面取色背景才能铺到侧栏底下。
func (a *app) mainView() {
	watchBar := a.prepareBrowseBar()
	type navState struct {
		section    string
		tab        string
		detailOpen bool
	}
	ui.Watch(live(func() navState {
		return navState{section: a.section, tab: a.settingsTab, detailOpen: a.shownDetail() != nil}
	}), func(st, _ navState) {
		if st.section != sectionSettings {
			a.settingsBack = st.section
			a.settingsSeen = ""
		}
		if st.section != sectionSettings || st.tab != tabServer {
			a.askOut = false
		}
		if p := a.homePage; p != nil && (st.section != sectionHome || st.detailOpen) {
			p.editing, p.sheet = false, ""
		}
	})

	ui.Shortcut(nsfwRevealMods, nsfwRevealKey, act(a.toggleNSFWReveal))
	ui.Shortcut(0, ui.KeyEscape, act(a.mainEscape))
	onBack(func() {
		switch {
		case a.section == sectionSettings:
			a.settingsBackStep()
		case a.shownDetail() != nil:
			if d := a.shownDetail(); !d.sheet && !d.zoom {
				a.closeDetail()
			}
		case a.section == sectionBrowse && a.browse != nil && a.browse.open != nil:
			a.closeSource()
		case a.statsWorksOpen():
			a.closeStatsWorks()
		}
	})

	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background))
	ui.Effect(func() {
		epoch.Get()
		switch m, s := a.motion, a.shift; {
		case m != nil && !m.exit && !m.run:
			root.Effect(shotCamera{&m.screenShot})
		case s != nil && s.stage == shiftShoot:
			root.Effect(shotCamera{&s.screenShot})
		default:
			root.Effect(nil)
		}
	})
	rootSize := root.Size()
	var contentFrom, barFrom pageFrom
	root.Children(func() {
		// 仅 Draw 阶段能读取缩放比，供封面尺寸计算
		ui.Box().IgnoreInput(true).Style(style.Position(style.Absolute), style.Width(1), style.Height(1)).Draw(func(p *ui.Painter, _ ui.Rect) { a.scale = p.Scale() })

		pane := live(func() paneKey {
			if d := a.shownDetail(); d != nil {
				return paneKey{detail: d}
			}
			return paneKey{section: a.section}
		})

		ui.DynamicOn(pane, func(p paneKey) {
			if p.detail != nil {
				a.detailBackdrop(ui.Untrack(rootSize.Get).Height)
			}
		})
		ui.Column().Key("content").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.DynamicOn(pane, func(p paneKey) {
				from := contentFrom.next(p)
				if p.detail != nil {
					a.detailView()
					return
				}
				ui.Column().Key(p.section).Style(style.Width(style.Fill), style.Height(style.Fill), pageEnter(from, p.section, true)).Children(func() {
					a.sectionView(p.section)
				})
			})
		})
		// Covers in flight and in lists share one top fade; the navigation glass is not masked.
		a.flightView()
		ui.DynamicOn(pane, func(p paneKey) {
			if p.detail == nil {
				a.pageScrim(p.section)
			}
		})
		a.windowChrome()
		a.sidebar() // 盖在拖动条之上，设置页侧栏顶部的返回才可点击；空白区仍可拖窗口
		ui.DynamicOn(pane, func(p paneKey) {
			from := barFrom.next(p)
			if p.detail != nil {
				a.detailBar()
				return
			}
			ui.Box().Key(p.section).PassThrough(true).Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
				pageEnter(from, p.section, false),
			).Children(func() {
				a.sectionBar(p.section, ui.Untrack(rootSize.Get).Width)
			})
		})
		a.sameTitleSheet()
		a.categorySheetView()
		a.trackSheetsView()
		a.sourcePrefsSheet()
		a.migrationSheetView()
		a.batchMigrationView()
		a.awayView(ui.Untrack(rootSize.Get).Width)
		a.menuView(0, 0)
		a.readerCover(0, 0)
		a.shiftCover()
		if a.shell.touchBar != nil {
			barScrubOverlay(func() bool { return a.barPreview.Get() != "" }, a.barPreview.Get)
		}
	})
	if watchBar != nil {
		watchBar()
	}
}

func (a *app) sectionView(section string) {
	switch section {
	case sectionHome:
		a.homeView()
	case sectionUpdate:
		a.updatesView()
	case sectionSettings:
		a.settingsView()
	case sectionHistory:
		a.historyView()
	case sectionStats:
		a.readStatsView()
	case sectionBrowse:
		a.browseView()
	case sectionSearch:
		a.searchView()
	case sectionDownload:
		a.downloadsView()
	default:
		a.libraryView()
	}
}

func (a *app) sectionBar(section string, width float32) {
	switch section {
	case sectionLib:
		a.libraryBar()
		a.libraryFloat(width)
	case sectionHome:
		a.homeBar()
	case sectionUpdate:
		a.updatesBar()
	case sectionHistory:
		a.historyBar()
	case sectionStats:
		a.readStatsBar()
	case sectionBrowse:
		a.browseBar()
	case sectionSearch:
		a.searchBar()
	case sectionDownload:
		a.downloadsBar()
	}
}

func (a *app) mainEscape() {
	if a.section == sectionSettings {
		a.settingsBackStep()
		return
	}
	if d := a.shownDetail(); d != nil {
		if !d.sheet && !d.zoom {
			a.detailEscape()
		}
		return
	}
	switch {
	case a.section == sectionLib && a.picking:
		a.togglePicking()
	case a.section == sectionHome && a.homePage != nil && a.homePage.drag.gesture == homeLifted:
		a.homePage.drag.gesture = homeSpent // 拎着时 Esc 只放回原位
	case a.section == sectionHome && a.homePage != nil && a.homePage.editing && !a.homePage.adding && a.homePage.sheet == "":
		a.homePage.toggleHomeEdit()
	case a.section == sectionHome && a.homePage != nil && a.homePage.week.trayOpen():
		a.homePage.week.closeTray()
	case a.statsWorksOpen():
		a.closeStatsWorks()
	}
}

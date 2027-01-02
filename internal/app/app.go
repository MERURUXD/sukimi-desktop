package app

import (
	"context"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/localsnap"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/internal/readerprefs"
	"github.com/MERURUXD/sukimi-desktop/internal/rewind"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type screen int

const (
	screenConnect screen = iota // Connecting and failed connections both stay on this screen.
	screenLogin
	screenMain
	screenReader
	screenOffline
	// screenSetup initializes a Shiki instance with no accounts.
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
	// post returns background results to the UI thread. The app uses Window.Update; tests queue callbacks.
	post func(func())
	// postCover is post for covers alone, which arrive in bursts and do not touch contentEpoch.
	postCover     func(func())
	keys          backend.Keyring // Refresh tokens are scoped to the server.
	cfg           *config
	setAppearance func(mygo.ThemeSource)
	shell         shell
	win           *ui.Context
	fpsHUD        bool // SUKIMI_FPS: show the frame rate overlay (fpsmeter.go)
	quitting      quitState
	quitWaiting   atomic.Bool
	quitDeadline  bool // A timer is running that ends the wait for ordinary writes.
	atLogin       bool

	screen screen
	server string
	busy   bool

	info backend.ServerInfo
	conn backend.Conn
	// gen advances on session reset, including sign-out. Background results
	// apply only to the generation that launched them.
	gen        int
	rewinds    *rewind.Store // look-back places, opened on first use
	pace       paceState     // reading-pace handle for the open reader
	readTime   readTimeStore // account-scoped reading-speed index and sample state
	sessionCtx context.Context
	stopMu     sync.Mutex
	stop       context.CancelFunc

	username, password string
	// Clear the setup token and password confirmation on submission, just like the password.
	setupToken, password2 string
	// authNotice is informational, for example when a password change requires
	// signing in again. authProblem takes precedence on the sign-in form.
	authNotice  catalogError
	authProblem catalogError
	// authEdited suppresses the form and book's error state once the user edits the input again.
	authEdited bool
	// connectAddr shows the address form on the connection screen instead of the welcome step. It follows the server being connected to,
	// so a failure appears on the step that started the attempt.
	connectAddr bool
	// connectSwitched marks a step change the user made, until the new step is mounted.
	connectSwitched bool
	authBook        *bookMotion // Book animation for the current authentication form, replaced whenever the form changes.

	section        string
	mainNav        ui.Element // Sidebar icons choose their colors from the sidebar focus state.
	navFocused     bool
	sidePose       *ui.Animated  // The sidebar between folded and open; see sidefold.go.
	sidePeek       bool          // Open while the search field is in use, though folded.
	sideHover      func(in bool) // The pointer over the sidebar, for peekToSearch.
	sideTyping     func() bool   // The sidebar's search field has the focus.
	sideSearch     latestView    // Owns the three above.
	landing        string
	pendingLink    *deepLink // A sukimi:// link received before entering the main screen.
	mbOpen         bool      // While the menu panel is open, keep polling downloads at the active rate even if the window is in the background.
	mbBusy         bool      // Whether the menu bar icon is showing the download indicator.
	shortcutsKey   string    // Inputs used to publish the last shortcuts; unchanged inputs need no update.
	widgets        *widgetsnap.Store
	widgetsFor     widgetInputs // Privacy settings and mark revisions used to write the last widget snapshot.
	widgetWrites   int          // Pending widget snapshot writes that shutdown must wait for.
	widgetLast     widgetWritten
	updatesLast    string       // The last Followed Updates payload before cover fetches; skip rewriting an unchanged payload.
	statsLast      string       // Same as updatesLast, for Reading Statistics.
	randomFor      widgetInputs // Last Random Recommendations inputs, tracked separately from widgetsFor.
	randomLast     string       // The last Random Recommendations candidate pool, before fetching ratings.
	randomData     string       // The last Random Recommendations payload, with ratings but before fetching covers.
	randomGen      int          // Advance per candidate pool to discard stale rating results.
	bangumiRev     int          // Advances when the detail view receives a Bangumi match.
	mangas         []*manga
	shelfWorks     map[int]*manga
	workEditor     backend.WorkLibraryEditor
	tallies        map[int64]workTally // Unified multi-source counts computed this run, keyed by work ID (see noteTally).
	categories     []category
	shelf          shelf
	libraryRev     int
	atLoginErr     error        // Failure to set launch at login. Render it under the setting in the current locale.
	libraryLoaded  bool         // Whether loading the library has succeeded at least once in this connection.
	libraryErr     catalogError // The last library load failure; cleared on success.
	byID           mangaIndex
	libraryWriting bool
	workWrites     int // Grouping changes in flight. Quitting waits for them.
	// libraryPending records a refresh deferred by a library write. endLibraryWrite runs it once afterward.
	libraryPending       bool
	libraryAdd           *libraryAddition
	closeAsk             *closeAsk
	modalCount           int
	backHinted           backHintState
	stripsUnder          *ui.Signal[int] // Cover strips scrolled under the sidebar.
	trackSheet           *trackSheet
	libraryQuery         int
	libraryCancel        context.CancelFunc
	libraryListed        int // The libraryQuery whose snapshot was last accepted.
	removeConfirm        *librarySelection
	removedLibrary       map[int]bool
	removeUntil          time.Time
	offlineDeleteConfirm []int
	offlineDeleteUntil   time.Time
	cache                shelfCache
	coverMoves           coverMoves
	filterMeta           shelfFilterCache
	visible              []*manga
	shelfList            legacyListState
	shelfCols            int
	shelfPlace           gridPlace
	shelfBar             pageBar
	sideShelf            sideShelfState
	tabCache             tabCache
	shelfSearch          ui.Element
	coverJobs            chan<- coverJob
	offlineCoverJobs     chan<- offlineCoverJob
	heldNotices          []func() // Notifications with covers ready, held until NSFW marks load.
	heldFeeds            []func() // When alerts are limited to followed titles, wait for those marks before filtering new chapters.
	covers               map[*ui.Bitmap]*coverUse
	coverBytes           int
	bmThumbs             *bmThumbCache
	bmMediaStores        map[string]weak.Pointer[bookmarkmedia.Store]
	bmMediaRebuilding    map[string]bool
	bmMediaAutoTried     map[string]bool
	bmPendingDeletes     map[bmPendingDeleteKey]chan struct{}
	bmMediaWork          sync.WaitGroup
	coverWork            sync.WaitGroup // Cover workers of all sessions. A canceled one may still be writing to disk.
	pageWork             sync.WaitGroup // Page loads of all sessions, for the same reason.
	now                  time.Time
	front                bool // The window is active and visible; reading sessions pause or resume on this signal.
	reading              readingState
	scale                float32 // Draw-only scale used to size covers.
	live                 bool
	libraryRead          *atomic.Bool // Whether this session's library request has returned. The push goroutine reads it on connecting.
	wasLive              bool         // A second successful push connection in this session means reconnecting after a gap; reconcile missed updates.
	// outage means push is disconnected and a probe also failed; outageShown tracks whether the banner reflects that state.
	outage, probingOutage, outageShown bool
	job                                *updateJob
	updates                            *updates
	updateForecasts                    *updateForecastsState
	history                            *history
	timeline                           *readingTimelineState
	stats                              *readStatsPage
	homePage                           *homePage
	browse                             *browse
	search                             *search
	downloads                          *downloads
	dlPolicy                           *downloadPolicyState
	searchInput                        string
	icons                              map[string]*manga // Source and extension icons shared by URL.
	strays                             map[int]*manga    // Non-library entries share cached covers by manga ID.
	menu                               *popMenu
	menus                              map[string]*choiceMenu
	menuSweep                          *ui.FrameLoop
	filterOpen                         bool
	filterFromIsland                   bool
	filterMotion                       popMotion
	filterDraft                        shelfFilter
	picking                            bool
	picked                             map[int]bool
	pickRoll                           digitRoll
	sysLangs                           []string // Preferred system languages seed the extension filter; empty in tests.

	extensionStores *extensionStores
	sourcePrefs     *sourcePreferences
	prefsOpen       bool
	categoryManager *categoryManager
	smartShelves    *smartShelvesState
	shelfDefs       shelfDefs
	shelfManage     shelfManage
	shelfEditor     *shelfEditor // Nil while its dialog is closed.
	shelfWrites     shelfWrites
	migration       *migrationState
	migrationSearch *migrationSearch
	migSheet        *migrationSheet
	batchMig        *batchMigration

	downloadSettings *downloadSettingsState
	libSrc           *libSrcSettings
	dlSaving         string // Download settings group being saved or whose save failed.
	settingTexts     map[string]*textDraft
	settingSteps     map[string]*stepDraft
	clientUpdate     *aboutUpdate
	selfUpdate       *selfUpdate
	relaunchOnQuit   bool // Restart to Update asked for a relaunch once the quit flush ends.
	syncView         *syncView
	localSync        *localSyncView
	localComics      *localComicsState
	syncAuto         *autoSync
	backupView       *backupView
	fileDialogs      fileDialogGate
	suwayomiImport   *suwayomiImport
	serverConf       *serverConf
	serverBackups    *serverBackups
	// dial identifies servers and opens sessions, including embedded Shiki.
	dial                           *connect.Dialer
	syncBackend                    backend.Sync // nil uses the server's implementation; tests can inject one.
	settingsTab, settingsBack      string
	settingsPage                   string                // Key in settingsPages for the open subpage; empty shows the section itself.
	settingsPageOpener             string                // settingsLinkRow key on the parent tab to restore focus to when leaving settingsPage.
	settingsPageFresh              bool                  // Focus settings-page-back once when entering a subpage.
	settingsPageRefocus            bool                  // Restore focus to settingsPageOpener once when returning from a subpage.
	settingsConfirmFocusCancel     string                // Confirmation key whose Cancel button should AutoFocus once when opened.
	settingsConfirmRefocus         string                // Trigger button key to focus once after dismissing a settings inline confirmation.
	settingsConfirmRefocusDeferred bool                  // True once returnSettingsConfirmFocus saw a disabled target and deferred restoration.
	settingsNavEl                  map[string]ui.Element // Mounted settings sidebar items for fallback focus restoration.
	settingsBackEl                 ui.Element            // Mounted top-left settings back button for fallback focus restoration.
	settingsPageBackEl             ui.Element            // Mounted subpage back button for fallback focus restoration.
	settingsSeen                   string
	settingsFresh                  bool
	lookDetail                     *detail          // What the preview in Settings › Appearance shows when no detail page is open.
	lookSliding                    *ui.Signal[bool] // The preview of the glass is scrolling, so the one of the detail page holds still.
	drafts                         settingsDrafts
	askOut                         bool

	detail            *detail
	flight            *flight
	zoom              *sourceZoom
	zoomEnds          zoomEnds
	shift             *themeShift
	themeOverride     string // Run-only appearance override when the preference is to follow the system.
	syncer            *progress.Syncer
	progressTurn      progressTurn
	replayTrack       *replayTracker
	offlineSyncing    bool
	offlineSyncAgain  bool
	offlineSyncMu     sync.Mutex
	offlineSyncGuards map[backend.Account]*offlineSyncAccountGuard
	// Directory moves drain progress replay and listing writes across session resets.
	offlineSyncWG     sync.WaitGroup
	downloadJournal   downloadJournal
	unsaved           unsavedProgress // Progress writes that failed and are not superseded.
	updateStarting    bool
	updatePoll        int // Update-check polling generation; see pollUpdates.
	reader            *reader
	awakeRelease      func() // Releases the keep-awake request made by the reader.
	readerEnteredFull bool   // Fullscreen was entered via a reader entry point and should be exited when leaving the reader.
	readerTab         int    // Last open reader settings tab, restored when the panel reopens.
	// Per-work reader settings on this device; readerScope selects what reader edits change (scopeWork or scopeGlobal).
	prefs             *readerprefs.Store
	readerScope       int
	prefsConfirm      bool   // Asking to make this work's settings the global defaults.
	prefsDone         string // The last bulk action's result, shown in the panel footer until the next edit.
	prefsUndoRec      *readerprefs.Record
	prefsUndo         map[string]string // What the last "reset all" dropped from prefsUndoRec.
	windowAway        bool              // The window is minimized or hidden to the tray.
	windowHidden      bool              // The window is hidden or occluded (e.g. macOS Cmd+H or another Space).
	systemLocked      bool              // The system screen is locked.
	systemSuspended   bool              // The system is suspending or asleep.
	resetDayTurn      func()
	watchWake         chan struct{}
	lastWakeReconnect time.Time
	clock             func() time.Time // Optional test wall-clock override; nil uses the real/tester clock.
	touchBar          *touchBarLink
	barHomeID         int
	barChapterID      int
	barBlocked        bool
	barPreview        *ui.Signal[string]
	topPass           *ui.Signal[*topPass] // Set by mainView.
	barSearch         *ui.Signal[bool]
	entry             string // Entry point used to open the reader.
	entryOrder        int
	entryPos          ui.Point
	entryHasPos       bool
	doors             map[string]readerDoor
	focusTargets      map[string]focusEntry
	focusSeq          map[string]int
	pendingFocus      *focusRequest
	motion            *readerMotion
	lead              *readerLead
	reduceMotion      bool         // Cache the preference each frame because click handlers cannot read Context.
	afterClick        func(func()) // Tests hold page turns pending double-click detection; nil uses the normal double-click timer.
	// inflight counts tasks started by later whose result has not yet returned to the UI thread.
	// Tests cannot advance the virtual clock faster than real time while waiting for those results, or toolbar and toast timers can fire first.
	inflight        atomic.Int32
	readerRequest   int
	readerReqCancel context.CancelFunc
	readerReqDetail *detail
	resuming        *resume    // Resume waits for each source's chapter list before planning the next chapter.
	metaWrites      metaWriter // Queued writes for per-work reading settings.
	layoutIndex     *layoutIndex
	bookmarks       bookmarkState
	bookmarkGallery *bookmarkGallery
	marks           markState
	laterList       laterList
	awayState       awayState
	shelfShows      shelfDisplay
	nsfwRevealed    bool                // Shift+H temporarily reveals all NSFW entries without persisting the choice.
	toasts          []ui.Toast          // Toasts to hand to the window on the next frame; see feedback.go.
	floorMarks      []*float32          // Bottom offsets of active floating bars; see raiseFloor.
	floorTop        *ui.Signal[float32] // Highest offset in floorMarks, above which toasts stack.
	toastsReset     bool                // Dismiss active toasts next frame after the session changes.
	tagQueue        []tagWrite
	tagBusy         bool
	tagReconciling  bool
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
	// trackCoverClient downloads covers of tracker search results; nil creates the default client on first use.
	trackCoverClient *http.Client
	// anilistClient reads public recommendations; nil creates the default client on first use.
	anilistClient *anilist.Client
	similar       *similarPage
	similarInfo   *similarData
	// bangumiWork tracks in-flight public-rating jobs that write bangumi.json. The group survives session switches so callers can still wait for those writes.
	bangumiWork sync.WaitGroup

	// An empty offlineRoot disables offline storage. off belongs to the current
	// account, or to the owner of the open offline shelf.
	offlineRoot string
	off         *offlineState
	// account identifies the owner of offline copies and snapshots. useAccount
	// sets it after session restore or sign-in. Do not open those stores for an
	// unresolved account.
	account         backend.Account
	offlinePicking  bool
	offlineMoving   bool
	offlineCleaning bool
	// offlineOpenErr records the last failure to open local copies and is cleared on success.
	offlineOpenErr error
	// offlineDamageNoted is the store whose damaged files were already reported.
	offlineDamageNoted weak.Pointer[offline.Store]
	offlineParked      parkedOffline
	offlineOrphans     offlineOrphans
	// An empty cacheRoot keeps covers and page images off disk (tests and demos); nil snaps disables local snapshots.
	cacheRoot string
	// releaseMemory returns freed memory to the system shortly; nil in tests.
	releaseMemory func()
	storage       storageView
	pageCache     pageCache
	snaps         *localsnap.Store
	// libraryStale means the library still shows its saved snapshot and cannot be edited until fresh data arrives.
	libraryStale bool
	upscale      upscaleState
}

func newApp(cfg *config, keys backend.Keyring, post func(func())) *app {
	a := &app{post: post, postCover: post, stripsUnder: ui.NewSignal(0), lookSliding: ui.NewSignal(false), keys: keys, cfg: cfg, server: cfg.Server, connectAddr: cfg.Server != "" && cfg.Server != connect.LocalAddr, dial: connect.NewDialer(""), section: sectionHome, landing: sectionHome, settingsTab: tabGeneral,
		setAppearance: func(mygo.ThemeSource) {}}
	if post != nil {
		a.pageCache.setOnIdle(func() {
			if a.quitWaiting.Load() {
				a.post(a.settleQuit)
			}
		})
	}
	a.shelf.sort, a.shelf.desc = parseSort(cfg.LibrarySort)
	a.prefs = openPrefs(cfg)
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

// cancelReaderRequest cancels any in-flight reader open request and clears its tracked handle.
func (a *app) cancelReaderRequest() {
	if a.readerReqCancel != nil {
		a.readerReqCancel()
		a.readerReqCancel = nil
	}
	a.readerReqDetail = nil
}

// cancelLibraryLoad cancels any in-flight library load request and clears its tracked handle.
// It reports whether an active load was canceled.
func (a *app) cancelLibraryLoad() bool {
	if a.libraryCancel == nil {
		return false
	}
	a.libraryCancel()
	a.libraryCancel = nil
	return true
}

// stopSession cancels the active session context and retires session-owned upscale workers.
// Safe to call when no session has been initialized, repeatedly, or from quit fallback paths.
func (a *app) stopSession() {
	if a == nil {
		return
	}
	a.stopMu.Lock()
	fn := a.stop
	a.stopMu.Unlock()
	if fn != nil {
		fn()
	}
}

// resetSession cancels the old session context and discards session-owned UI
// state. The caller handles the connection and the next account.
func (a *app) resetSession() {
	a.cancelReaderRequest()
	a.cancelLibraryLoad()
	if a.smartShelves != nil {
		a.smartShelves.cancelLoad()
	}
	if a.browse != nil {
		a.browse.open.cancelRequest()
	}
	if a.search != nil && a.search.cancel != nil {
		a.search.cancel()
		a.search.cancel = nil
	}
	if a.detail != nil {
		a.detail.strip.clearEntryCovers()
		a.detail.cancelLoad()
		a.detail.cancelWorkDetail()
	}
	a.authProblem, a.authNotice = nil, nil
	a.atLoginErr = nil
	// Retry actions in toasts carry work and chapter IDs from the old session.
	a.toasts, a.toastsReset = nil, true
	touch()
	a.resetReading()
	a.resetReadTime()
	a.keepUnsentProgress()
	a.stopSession()
	a.gen++
	ctx, cancel := context.WithCancel(context.Background())
	a.sessionCtx = ctx
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			cancel()
			// Stop the subprocess off the UI thread: it can take seconds. Retiring the scheduler stops callbacks, and reader/generation checks reject in-flight results.
			a.retireUpscale()
		})
	}
	a.stopMu.Lock()
	a.stop = stop
	a.stopMu.Unlock()
	a.resetUpscaleSession()
	a.mangas, a.byID, a.categories, a.visible, a.coverJobs, a.offlineCoverJobs, a.cache = nil, mangaIndex{}, nil, nil, nil, nil, shelfCache{}
	a.coverMoves.came, a.coverMoves.gone = nil, nil
	a.filterMeta = shelfFilterCache{}
	a.shelfWorks, a.tallies, a.workEditor = nil, nil, nil
	a.unsaved = unsavedProgress{}
	a.progressTurn = nil // An old write may still hold it; the new session starts its own.
	a.replayTrack = nil
	a.offlineSyncing, a.offlineSyncAgain = false, false
	a.updateStarting = false
	a.detail, a.flight, a.zoom, a.reader, a.syncer, a.job, a.updates, a.live, a.busy = nil, nil, nil, nil, nil, nil, nil, false, false
	a.prefsConfirm, a.prefsDone, a.prefsUndoRec, a.prefsUndo = false, "", nil, nil
	a.resetUpdateForecasts()
	// Release the reader's chapter holds when the session closes the reader.
	a.holdOpenChapters()
	a.resuming = nil // The pending detail belongs to the old session: drop it from liveDetails. Session cancellation already stops its requests.
	a.wasLive, a.libraryLoaded, a.libraryErr, a.heldNotices, a.heldFeeds = false, false, nil, nil, nil
	a.watchWake, a.lastWakeReconnect = nil, time.Time{}
	a.outage, a.probingOutage = false, false
	a.libraryStale = false
	a.dropMotion()
	a.lead = nil // It holds a picture of the old session, and its layer goes before a frame could drop it.
	a.entry, a.doors = "", nil
	a.entryOrder, a.entryPos, a.entryHasPos = 0, ui.Point{}, false
	a.focusTargets, a.focusSeq, a.pendingFocus = nil, nil, nil
	// Session expiry and sign-out can exit the reader directly. Release its keep-awake request and undo reader-owned fullscreen here too.
	a.syncAwake()
	a.leaveFullScreen()
	a.history, a.strays, a.menu, a.menus, a.browse, a.icons = nil, nil, nil, nil, nil, nil
	a.bmMediaRebuilding, a.bmMediaAutoTried = nil, nil
	if a.timeline != nil {
		a.timeline.cancelInFlight()
		a.timeline = nil
	}
	if a.stats != nil {
		a.stats.cancelSlice()
		a.stats = nil
	}
	a.homePage = nil
	a.barHomeID, a.barChapterID = 0, 0
	a.search, a.searchInput, a.downloads = nil, "", nil
	a.downloadJournal.reopening = nil
	a.resetDownloadPolicy()
	a.covers, a.coverBytes = nil, 0
	// Clear private search text and category IDs before showing the next library.
	a.shelf.query, a.shelf.key = "", allShelves
	a.shelf.filter, a.filterOpen, a.filterFromIsland, a.filterMotion, a.picking, a.picked = shelfFilter{}, false, false, popMotion{}, false, nil
	a.shelfBar = pageBar{}
	a.sideShelf, a.tabCache = sideShelfState{}, tabCache{}
	a.libraryWriting, a.libraryPending, a.workWrites = false, false, 0
	a.libraryAdd = nil
	a.categoryManager = nil
	a.smartShelves = nil
	a.shelfDefs, a.shelfShows, a.shelfWrites, a.shelfManage, a.shelfEditor = shelfDefs{}, shelfDisplay{}, shelfWrites{}, shelfManage{}, nil
	// Settings drafts and category editors belong to the old server. Do not
	// let a later save submit those values to the new server.
	a.drafts = settingsDrafts{}
	a.migration, a.migrationSearch, a.migSheet, a.batchMig = nil, nil, nil, nil
	a.localSync = nil
	a.resetLocalComics()
	a.stopSyncRunner()
	a.downloadSettings, a.libSrc, a.settingTexts, a.settingSteps, a.syncView, a.backupView = nil, nil, nil, nil, nil, nil
	a.suwayomiImport, a.serverConf, a.accountSettings, a.accounts, a.serverBackups = nil, nil, nil, nil, nil
	a.extensionStores = nil
	// The rows belong to the old server. Any active count or delete keeps the busy lock until it finishes.
	a.offlineOrphans.items, a.offlineOrphans.confirm = nil, nil
	a.sourcePrefs, a.lookDetail = nil, nil
	a.removeConfirm = nil
	a.offlineDeleteConfirm = nil
	a.removedLibrary = nil
	a.downloadChanges = downloadChanges{}
	a.marks, a.laterList, a.awayState, a.nsfwRevealed = markState{}, laterList{}, awayState{}, false
	a.bookmarks = bookmarkState{}
	a.resetBookmarkGallery()
	a.resetBookmarkThumbs()
	a.resetStorage()
	a.tagQueue, a.tagBusy, a.tagReconciling, a.tagManage = nil, false, false, tagManage{}
	a.tagOriginals = nil
	a.progressChanges = progressChanges{}
	a.metaWrites, a.layoutIndex = metaWriter{}, nil
	a.resetTracking()
	a.closeTrackerLogin()
	a.changes = pendingChanges{}
	a.bangumi = nil
	a.similar.stop()
	if a.similarInfo != nil {
		a.similarInfo.covers.clear()
	}
	a.similar, a.similarInfo = nil, nil
	// Keep the offline store for possible reuse after sign-in. openAccount
	// and useAccount check ownership before reusing it. Queued work is discarded.
	if a.off != nil {
		a.setOfflineState(&offlineState{store: a.off.store})
	}
	if a.off == nil || a.offlineDamageNoted.Value() != a.off.store {
		a.offlineDamageNoted = weak.Pointer[offline.Store]{}
	}
	// later drops the callbacks of work this reset abandoned, including those that would have resumed a waiting quit.
	if a.quitting == quitFlushing {
		a.post(a.settleQuit)
	}
}

// If saving fails, the UI keeps the in-memory configuration and warns that the change was not saved.
// Callers that require a committed setting must check the result, for example before removing a relocated offline directory.
func (a *app) saveConfig() bool {
	a.syncReaderPrefs() // Global changes reach the reader unless this work overrides them.
	if err := a.cfg.save(); err != nil {
		log.Printf("Could not save settings: %v", err)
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
	if a.cfg.OfflineLocked && a.account.Resolved() {
		a.cfg.OfflineLocked = false
		a.saveConfig()
	}
	a.syncOffline()
	a.resumeLayoutClear()
	a.loadReading()
	a.offlineExpire()
	a.startAway()
	// Start cover workers with the session so Home, Updates, and History still get images if loading the library fails.
	a.startCoverWorkers()
	a.libraryRead = new(atomic.Bool)
	if st := a.offStore(); st != nil && st.HasPendingDownloads() {
		a.watchQueue()
		a.downloads.collection.again = true
	}
	a.loadLibrary()
	if resumed {
		a.showLibrarySnap()
		a.showMarksSnap()
	}
	a.subscribe()
	a.openUpdates() // The sidebar needs its unread badge before the user opens Updates.
	a.syncWidgets()
	a.syncRunner()
	a.startReadAhead()
}

// Use monochrome accents instead of MyGo's default blue.
var (
	lightTheme = monochrome(ui.LightTheme())
	darkTheme  = monochrome(ui.DarkTheme())
	// Use a fully opaque focus ring and bolder scroll bars for high contrast.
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
	n.ScrollbarStyle = themeScrollbar(t.Dark, true)
	return &n
}

func monochrome(t *ui.Theme) *ui.Theme {
	if t.Dark {
		t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = style.Hex("#f5f5f5"), style.Hex("#ffffff"), style.Hex("#d4d4d4"), style.Hex("#171717")
	} else {
		t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = style.Hex("#171717"), style.Hex("#262626"), style.Hex("#000000"), style.Hex("#ffffff")
		// Off-white keeps unshadowed white glass distinct from the light background.
		t.Background = style.Hex("#efefef")
	}
	// A wider, translucent accent ring stays visible on glass and solid surfaces without a hard outline.
	t.Focus = t.Accent.Alpha(0.5)
	t.FocusRingWidth, t.FocusRingOffset = focusRingW, focusRingOffset
	t.Font = appFont
	t.ScrollbarStyle = themeScrollbar(t.Dark, false)
	return t
}

const (
	focusRingW      = 3
	focusRingOffset = 1
	// focusRoom is how far the ring extends beyond the control; clipping containers must leave this much room.
	focusRoom = focusRingW + focusRingOffset
)

func (a *app) view() {
	a.menuSweep = ui.OnFrame(func(ui.Frame) bool {
		a.sweepMenus()
		return false
	})
	c := ui.Current()
	a.win = c
	modalCount := ui.NewSignal(0)
	modalCounters[c] = modalCount
	ui.Watch(modalCount.Get, func(n, _ int) { a.modalCount = n })
	ui.OnCleanup(func() {
		delete(modalCounters, c)
		a.modalCount = 0
		if a.win == c {
			a.win = nil
		}
	})
	currentNow := func() time.Time {
		if a.clock != nil {
			return a.clock()
		}
		return c.Now()
	}
	a.now = currentNow()
	tick = func() { a.now = currentNow() }
	a.reduceMotion = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
	// SetThemes continues to track system light/dark mode; SetTheme would pin one theme.
	// Replace the themes when glassRev changes to repaint untouched elements. Glass reads global settings at draw time,
	// but MyGo has no whole-window repaint API.
	type palette struct {
		highContrast bool
		glass        int
	}
	ui.Watch(live(func() palette {
		_ = c.Preferences()
		return palette{kitPrefs().HighContrast, glassRev}
	}), func(p, _ palette) {
		light, dark := *appTheme(false, p.highContrast), *appTheme(true, p.highContrast)
		c.SetThemes(&light, &dark)
	})
	a.shiftDriver()
	ui.Watch(func() bool { return c.Preferences().ReduceMotion }, func(v, _ bool) {
		a.reduceMotion = v
	})
	active, hidden := c.WindowActive(), c.WindowHidden()
	ui.Watch(hidden.Get, func(h, _ bool) {
		a.setWindowHidden(h)
	})
	ui.Watch(func() bool { return active.Get() && !hidden.Get() }, func(front, _ bool) {
		a.readingFront(front)
	})
	ui.Watch(epoch.Get, func(_, _ int) {
		a.now = currentNow()
		a.downloadFeedback()
		a.outageFeedback()
		a.serverBackupFeedback()
		a.widgetsFeedback()
		a.menuBarFeedback()
		a.shortcutsFeedback(c.Locale())
	})
	// Refresh at midnight: relative day labels, date groups, and the Home week start read a.now through revision-based bindings.
	// Without the refresh, an open page would keep using the date on which it was mounted.
	var cancelDayTurn func()
	var dayTurn func()
	dayTurn = func() {
		if cancelDayTurn != nil {
			cancelDayTurn()
			cancelDayTurn = nil
		}
		now := currentNow()
		a.now = now
		wait := localDay(now).AddDate(0, 0, 1).Sub(now)
		if wait <= 0 {
			wait = time.Second
		}
		cancelDayTurn = c.After(wait, act(dayTurn))
	}
	a.resetDayTurn = dayTurn
	ui.OnCleanup(func() {
		if cancelDayTurn != nil {
			cancelDayTurn()
			cancelDayTurn = nil
		}
		a.resetDayTurn = nil
	})
	dayTurn()
	// Revert the library removal prompt at its deadline without waiting for an unrelated redraw.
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
	focusLoop := ui.OnFrame(func(_ ui.Frame) bool {
		return a.applyPendingFocus()
	})
	ui.Watch(live(func() *focusRequest { return a.pendingFocus }), func(req, _ *focusRequest) {
		if req != nil {
			focusLoop.Start()
		}
	})

	a.startSidePose()
	ui.Effect(func() {
		epoch.Get()
		a.syncWindowLights()
	})

	themeScope(func() {
		// On non-macOS platforms, F11 provides a global escape out of fullscreen across every screen.
		ui.Show(live(func() bool { return !macUI }), func() {
			ui.Shortcut(0, ui.KeyF11, act(a.exitFullScreen))
		})
		// A theme or preference change rebuilds the view. Read keyboard focus from the old sidebar while it still exists and restore it afterward.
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
			// On entering the reader, draw one more main-screen frame to capture the backdrop for the opening transition.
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
		// Capture the draw-only display scale once at the root so every screen (including offline) stays in sync.
		ui.Box().IgnoreInput(true).Style(style.Position(style.Absolute), style.Width(1), style.Height(1)).Draw(func(p *ui.Painter, _ ui.Rect) { a.noteScale(p.Scale()) })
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

// exitFullScreen leaves any active fullscreen state and clears reader fullscreen ownership.
func (a *app) exitFullScreen() {
	if !a.isFullScreen() {
		return
	}
	if a.shell.setFullScreen != nil {
		a.shell.setFullScreen(false)
	}
	a.readerEnteredFull = false
}

// noteScale records the display scale reported during Draw and notifies the reactive view asynchronously on change.
// Ignore non-positive or NaN values and avoid synchronous signal writes inside Draw.
func (a *app) noteScale(s float32) {
	if !(s > 0) || s == a.scale {
		return
	}
	a.scale = s
	if a.post != nil {
		a.post(func() {})
	}
}

// hasActiveModal reports whether an in-app modal dialog, close prompt, or native file dialog is active.
func (a *app) hasActiveModal() bool {
	return a.closeAsk != nil || a.modalCount > 0 || a.fileDialogs.busy()
}

// Sections fill the window and make their own room for the sidebar so the cover-tinted detail backdrop can extend behind it.
func (a *app) mainView() {
	a.topPass = ui.NewSignal[*topPass](nil).OwnedWrite() // Written as the views that pass come and go.
	watchBar := a.prepareBrowseBar()
	type navState struct {
		section       string
		tab           string
		page          string
		detail        *detail
		bookmarksOpen bool
	}
	ui.Watch(live(func() navState {
		page := ""
		if _, ok := a.shownSettingsPage(); ok {
			page = a.settingsPage
		}
		return navState{
			section:       a.section,
			tab:           a.shownSettingsTab().id,
			page:          page,
			detail:        a.shownDetail(),
			bookmarksOpen: a.bookmarksOpen(),
		}
	}), func(st, prev navState) {
		if prev.section == sectionSettings {
			switch {
			case st.section != sectionSettings || st.tab != prev.tab:
				a.clearSettingsInline()
			case prev.page != "" && st.page != prev.page:
				a.clearSettingsPageInline(prev.page)
			}
		}
		if a.similar != nil && !a.similarKept(st.section) {
			a.clearSimilar()
		}
		if st.section != sectionSettings {
			a.settingsBack = st.section
			a.settingsSeen = ""
		}
		if st.section != sectionSettings || st.tab != tabServer {
			a.askOut = false
		}
		if prev.detail != nil && prev.detail != st.detail {
			prev.detail.strip.clearEntryCovers()
		}
		if p := a.homePage; p != nil && (st.section != sectionHome || st.detail != nil) {
			p.editing, p.sheet = false, ""
		}
		if prev.bookmarksOpen && !st.bookmarksOpen {
			a.releaseBookmarkSpreads()
		}
	})

	ui.Shortcut(nsfwRevealMods, nsfwRevealKey, act(a.toggleNSFWReveal))
	ui.Shortcut(0, ui.KeyEscape, act(a.mainEscape))
	ui.DynamicOn(live(func() bool { return macUI }), func(bool) {
		mods, key, _ := sideFoldKey()
		ui.Shortcut(mods, key, act(func() {
			if !a.hasActiveModal() && !a.anyMenuOpen() {
				a.toggleSidebar()
			}
		}))
	})
	onBack(func() { run(a.backTarget()) })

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
		pane := live(func() paneKey {
			if d := a.shownDetail(); d != nil {
				return paneKey{detail: d}
			}
			return paneKey{section: a.section}
		})

		ui.DynamicOn(pane, func(p paneKey) {
			if p.detail != nil {
				a.detailBackdrop()
			}
		})
		ui.Column().Key("content").Role(ui.RoleMain).Label(locales.In(ui.Current().Locale()).NavMainContent()).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.DynamicOn(pane, func(p paneKey) {
				from := contentFrom.next(p)
				enter := pageEnter(from, p.section, true)
				if x := a.similarDrill(&contentFrom, from, p); x != 0 {
					enter = drillEnter(x, true)
					if p.detail != nil {
						ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), enter).Children(a.detailView)
						return
					}
				}
				if p.detail != nil {
					a.detailView()
					return
				}
				ui.Column().Key(p.section).Style(style.Width(style.Fill), style.Height(style.Fill), enter).Children(func() {
					a.sectionView(p.section)
				})
			})
		})
		// Covers in flight and in lists share one top fade; the navigation glass is not masked.
		a.flightView()
		a.sourceZoomView()
		a.topPassView()
		ui.DynamicOn(pane, func(p paneKey) {
			if p.detail == nil {
				a.pageScrim(p.section)
			}
		})
		a.windowChrome()
		root.OnScroll(a.backHint(a.sideRoom, a.backTarget, a.shownDetail)) // Slides out from under the sidebar.
		a.sidebar()                                                        // Keep the sidebar above the drag strip so Settings Back remains clickable; empty space can still drag the window.
		ui.DynamicOn(pane, func(p paneKey) {
			from := barFrom.next(p)
			enter := pageEnter(from, p.section, false)
			if x := a.similarDrill(&barFrom, from, p); x != 0 {
				enter = drillEnter(x, false)
			} else if p.detail != nil {
				a.detailBar()
				return
			}
			layer := ui.Box().PassThrough(true).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), enter)
			if p.detail != nil {
				layer.Children(a.detailBar)
				return
			}
			layer.Key(p.section).Children(func() {
				a.sectionBar(p.section, ui.Untrack(rootSize.Get).Width)
			})
		})
		a.sameTitleSheet()
		a.shelfEditorSheet()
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

// backTarget returns what going back does on the main screen now, or nil when there is nothing to go back to.
func (a *app) backTarget() func() {
	if a.anyOverlayMenuOpen() {
		return nil
	}
	d := a.shownDetail()
	switch {
	case a.section == sectionSettings:
		return a.settingsBackStep
	case d != nil && d.anyInfoSheet():
		return d.closeInfoSheets
	case d != nil:
		if d.sheet || d.zoom {
			return nil
		}
		return a.closeDetail
	case a.section == sectionBrowse && a.browse != nil && a.browse.open != nil:
		return a.closeSource
	case a.statsWorksOpen():
		return a.closeStatsWorks
	case a.section == sectionSimilar:
		return a.similarBack
	}
	return nil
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
	case sectionSimilar:
		a.similarView()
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
		a.bookmarkPickBar(a.history, width)
	case sectionStats:
		a.readStatsBar()
	case sectionBrowse:
		a.browseBar()
	case sectionSearch:
		a.searchBar()
	case sectionSimilar:
		a.similarBar()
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
		if !d.sheet && !d.zoom && !d.anyInfoSheet() {
			a.detailEscape()
		}
		return
	}
	switch {
	case a.section == sectionLib && a.picking:
		a.togglePicking()
	case a.bookmarksShown() && a.history.marks.pick != nil:
		a.bookmarkPickBack(a.history)
	case a.section == sectionUpdate && a.updates != nil && a.updates.sheets != nil && a.updates.sheets.anyOpen():
		a.updates.sheets.shut()
	case a.section == sectionHome && a.homePage != nil && a.homePage.drag.gesture == homeLifted:
		a.homePage.drag.gesture = homeSpent // Esc returns the currently dragged item to its original position.
	case a.section == sectionHome && a.homePage != nil && a.homePage.editing && !a.homePage.adding && a.homePage.sheet == "":
		a.homePage.toggleHomeEdit()
	case a.section == sectionHome && a.homePage != nil && a.homePage.week.trayOpen():
		a.homePage.week.closeTray()
	case a.statsWorksOpen():
		a.closeStatsWorks()
	case a.section == sectionSimilar:
		a.similarBack()
	}
}

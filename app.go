package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// screen 是窗口当前显示的界面。
type screen int

const (
	screenConnect screen = iota // 填服务端地址；连接中或连接失败也停在这里
	screenLogin
	screenLibrary
	screenReader
)

type cover struct {
	id          int
	title, path string
	image       *ui.Bitmap // nil 表示还没载入
}

// reader 是打开的一话。images 只留当前页附近几张，翻远了就丢掉，免得长章节占满内存。
type reader struct {
	title   string
	pages   []string
	images  []*ui.Bitmap
	loading []bool
	errs    []string // 每页的失败原因；有原因就不自动重试，等用户点「重试」
	index   int

	// 顶栏在鼠标停下 barIdle 后隐藏，鼠标一动就出来
	barSince   time.Time
	barHovered bool
	px, py     float32
}

const barIdle = 3 * time.Second

const (
	preloadAhead  = 3 // 往后预载几页
	keepBehind    = 2 // 往前留几页
	coverWorkers  = 4
	libraryLimit  = 500
	sectionLib    = "library"
	sectionUpdate = "updates"
)

type app struct {
	// post 把后台 goroutine 的结果送回界面线程：正式运行时是 Window.Update，测试里由测试排队执行。
	post  func(func())
	store api.TokenStore
	cfg   *config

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

	section string
	covers  []cover
	grid    ui.GridState
	live    bool
	job     *api.LibraryUpdateStatusLibraryUpdateStatusChangedUpdaterUpdatesJobsInfoUpdaterJobsInfoType

	reader *reader
}

func newApp(cfg *config, store api.TokenStore, post func(func())) *app {
	a := &app{post: post, store: store, cfg: cfg, server: cfg.Server, section: sectionLib}
	a.grid.Key = func(i int) any { return a.covers[i].id }
	a.resetSession()
	return a
}

// start 在窗口建好后调用：存过地址就直接连。
func (a *app) start() {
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
	a.covers, a.reader, a.job, a.live, a.busy = nil, nil, nil, false, false
}

func normalizeServer(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s != "" && !strings.Contains(s, "://") {
		s = "https://" + s
	}
	return s
}

func (a *app) connect() {
	addr := normalizeServer(a.server)
	if addr == "" {
		a.message = "请填写服务端地址"
		return
	}
	a.resetSession()
	a.server, a.busy, a.message = addr, true, ""
	ctx, store := a.sessionCtx, a.store
	// 本机只存一台服务端的令牌；换了地址就删掉旧的，免得把 A 的令牌发给 B
	switched := a.cfg.Server != addr
	a.later(func() func() {
		info, err := api.Probe(ctx, addr)
		if err != nil {
			return func() { a.busy, a.message = false, connectError(err) }
		}
		if switched {
			store.Clear()
		}
		var s *api.Session
		s = api.NewSession(addr, info.Auth, store, func() { a.post(func() { a.expired(s) }) })
		err = s.Restore(ctx)
		return func() {
			a.busy, a.info, a.session = false, info, s
			if a.cfg.Server != addr {
				a.cfg.Server = addr
				a.cfg.save()
			}
			switch {
			case err == nil:
				a.enterLibrary()
			case errors.Is(err, api.ErrNoToken):
				a.screen = screenLogin
			default:
				a.message = connectError(err)
			}
		}
	})
}

func connectError(err error) string {
	if errors.Is(err, api.ErrUnsupportedAuth) {
		return err.Error()
	}
	return "连不上服务端：" + err.Error()
}

func (a *app) login() {
	// 密码只在这次请求里用，马上从界面状态里清掉
	user, pw := strings.TrimSpace(a.username), a.password
	a.password = ""
	if user == "" || pw == "" {
		a.message = "请填写用户名和密码"
		return
	}
	a.busy, a.message = true, ""
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		err := s.Login(ctx, user, pw)
		return func() {
			a.busy = false
			switch {
			case err == nil:
				a.enterLibrary()
			case errors.Is(err, api.ErrBadLogin), errors.Is(err, api.ErrUnsupportedAuth):
				a.message = err.Error()
			default:
				a.message = "登录失败：" + err.Error()
			}
		}
	})
}

// expired 在续期令牌失效时调用，回到登录页。
func (a *app) expired(s *api.Session) {
	if s != a.session || a.screen == screenLogin {
		return
	}
	a.resetSession()
	a.screen, a.message = screenLogin, "登录已过期，请重新登录"
}

func (a *app) signOut() {
	a.resetSession()
	a.session.SignOut()
	a.screen, a.message = screenLogin, ""
}

func (a *app) changeServer() {
	a.resetSession()
	a.session = nil
	a.screen, a.message = screenConnect, ""
}

func (a *app) enterLibrary() {
	a.screen, a.section, a.message = screenLibrary, sectionLib, ""
	a.loadLibrary()
	a.subscribe()
}

func (a *app) loadLibrary() {
	s, ctx := a.session, a.sessionCtx
	a.busy = true
	a.later(func() func() {
		r, err := api.LibraryCovers(ctx, s, libraryLimit)
		if err != nil {
			return func() { a.busy, a.message = false, "书库载入失败："+err.Error() }
		}
		covers := make([]cover, len(r.Mangas.Nodes))
		for i, m := range r.Mangas.Nodes {
			covers[i] = cover{id: m.Id, title: m.Title}
			if m.ThumbnailUrl != nil {
				covers[i].path = *m.ThumbnailUrl
			}
		}
		return func() {
			a.busy, a.covers = false, covers
			a.loadCovers()
		}
	})
}

// loadCovers 带令牌下载封面并在后台解码，同时最多 coverWorkers 个。
func (a *app) loadCovers() {
	s, ctx := a.session, a.sessionCtx
	jobs := make(chan cover)
	for range coverWorkers {
		a.later(func() func() {
			for c := range jobs {
				data, err := s.Fetch(ctx, c.path)
				if err != nil {
					continue
				}
				bmp, err := ui.DecodeBitmap(data)
				if err != nil {
					continue
				}
				id := c.id
				a.post(func() {
					if i := slices.IndexFunc(a.covers, func(c cover) bool { return c.id == id }); i >= 0 {
						a.covers[i].image = bmp
					}
				})
			}
			return nil
		})
	}
	covers := slices.Clone(a.covers)
	go func() {
		defer close(jobs)
		for _, c := range covers {
			if c.path == "" {
				continue
			}
			select {
			case jobs <- c:
			case <-ctx.Done():
				return
			}
		}
	}()
}

// subscribe 订阅书库更新进度，用来验证实时推送连得上。
func (a *app) subscribe() {
	live := a.session.Live()
	gen, ctx := a.gen, a.sessionCtx
	live.OnState = func(up bool) {
		a.post(func() {
			if gen == a.gen {
				a.live = up
			}
		})
	}
	go live.Subscribe(ctx, api.LibraryUpdateStatus_Operation, nil, func(data json.RawMessage) {
		var r api.LibraryUpdateStatusResponse
		if json.Unmarshal(data, &r) != nil {
			return
		}
		job := r.LibraryUpdateStatusChanged.JobsInfo
		a.post(func() {
			if gen == a.gen {
				a.job = &job
			}
		})
	})
}

func (a *app) openManga(c cover) {
	s, ctx := a.session, a.sessionCtx
	a.busy, a.message = true, ""
	a.later(func() func() {
		chapters, err := api.MangaChapters(ctx, s, c.id)
		if err != nil {
			return func() { a.busy, a.message = false, "章节载入失败："+err.Error() }
		}
		nodes := chapters.Chapters.Nodes
		if len(nodes) == 0 {
			return func() { a.busy, a.message = false, "这部作品还没有章节" }
		}
		first := slices.MinFunc(nodes, func(x, y api.MangaChaptersChaptersChapterNodeListNodesChapterType) int {
			return x.SourceOrder - y.SourceOrder
		})
		pages, err := api.ChapterPages(ctx, s, first.Id)
		if err != nil {
			return func() { a.busy, a.message = false, "页面载入失败："+err.Error() }
		}
		p := pages.FetchChapterPages.Pages
		if len(p) == 0 {
			return func() { a.busy, a.message = false, "这一话没有页面" }
		}
		return func() {
			a.busy = false
			a.reader = &reader{
				title:   c.title + " · " + first.Name,
				pages:   p,
				images:  make([]*ui.Bitmap, len(p)),
				loading: make([]bool, len(p)),
				errs:    make([]string, len(p)),
			}
			a.screen = screenReader
			a.loadPages()
		}
	})
}

// loadPages 预载当前页前后几张，丢掉翻远了的。
func (a *app) loadPages() {
	r, s, ctx := a.reader, a.session, a.sessionCtx
	for i := range r.pages {
		if i < r.index-keepBehind || i > r.index+preloadAhead {
			r.images[i] = nil
			continue
		}
		if r.images[i] != nil || r.loading[i] || r.errs[i] != "" {
			continue
		}
		r.loading[i] = true
		path, i := r.pages[i], i
		a.later(func() func() {
			bmp, err := fetchPage(ctx, s, path)
			if err != nil {
				log.Printf("第 %d 页载入失败：%v", i+1, err)
			}
			return func() {
				if a.reader != r {
					return
				}
				r.loading[i] = false
				if err != nil {
					r.errs[i] = err.Error()
				} else if i >= r.index-keepBehind && i <= r.index+preloadAhead {
					r.images[i] = bmp
				}
			}
		})
	}
}

// fetchPage 下载并解码一页。大图解码放在后台，界面线程只接现成的位图，翻页才不卡。
func fetchPage(ctx context.Context, s *api.Session, path string) (*ui.Bitmap, error) {
	data, err := s.Fetch(ctx, path)
	if err != nil {
		return nil, err
	}
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		// 带上实际格式，分得清是坏图还是 mygo 不支持的格式（如 AVIF）
		return nil, fmt.Errorf("图片解不开（%s，%d 字节）：%w", sniff(data), len(data), err)
	}
	return bmp, nil
}

func sniff(data []byte) string {
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		return "ISO 媒体，品牌 " + string(data[8:12]) // AVIF / HEIC
	}
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0x0a {
		return "JPEG XL"
	}
	return http.DetectContentType(data)
}

func (a *app) retryPage() {
	r := a.reader
	r.errs[r.index] = ""
	a.loadPages()
}

func (a *app) turn(delta int) {
	r := a.reader
	if r == nil {
		return
	}
	r.index = max(0, min(len(r.pages)-1, r.index+delta))
	a.loadPages()
}

func (a *app) closeReader() {
	a.reader, a.screen = nil, screenLibrary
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
	}
	t.Focus = t.Accent
	return t
}

func (a *app) view(c *ui.Context) {
	if c.Theme().Dark {
		c.SetTheme(darkTheme)
	} else {
		c.SetTheme(lightTheme)
	}
	switch a.screen {
	case screenConnect:
		a.connectView(c)
	case screenLogin:
		a.loginView(c)
	case screenLibrary:
		a.libraryView(c)
	case screenReader:
		a.readerView(c)
	}
}

func (a *app) formFrame(c *ui.Context, body func()) {
	t := c.Theme()
	ui.Column(c).Fill().Center().Background(t.Background).Children(func() {
		ui.Column(c).Width(300).Gap(12).Children(func() {
			ui.Text(c, "Sukimi").FontSize(24).Bold()
			body()
			if a.message != "" {
				ui.Text(c, a.message).TextColor(t.Danger).Wrap()
			}
		})
	})
}

// 正在连接或登录时回车不重复提交
func (a *app) submitConnect() {
	if !a.busy {
		a.connect()
	}
}

func (a *app) submitLogin() {
	if !a.busy {
		a.login()
	}
}

func (a *app) connectView(c *ui.Context) {
	a.formFrame(c, func() {
		ui.Text(c, "连接到你的 Suwayomi 服务端").TextColor(c.Theme().TextMuted)
		ui.TextInput(c.Key("server"), &a.server).Label("服务端地址").Placeholder("https://suwayomi.example.com").AutoFocus().OnSubmit(a.submitConnect)
		if a.busy {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "正在连接…")
			})
			return
		}
		ui.PrimaryButton(c, "连接").OnClick(a.connect)
	})
}

func (a *app) loginView(c *ui.Context) {
	a.formFrame(c, func() {
		ui.Text(c, fmt.Sprintf("%s %s", a.info.Name, a.info.Version)).TextColor(c.Theme().TextMuted)
		ui.TextInput(c.Key("username"), &a.username).Label("用户名").Placeholder("用户名").AutoFocus()
		ui.TextInput(c.Key("password"), &a.password).Label("密码").Placeholder("密码").Password().OnSubmit(a.submitLogin)
		if a.busy {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "正在登录…")
			})
			return
		}
		ui.PrimaryButton(c, "登录").OnClick(a.login)
		ui.Button(c, "换一个服务端").OnClick(a.changeServer)
	})
}

func (a *app) libraryView(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Fill().Background(t.Background).Children(func() {
		ui.Column(c).Width(200).FillHeight().Padding(12, 8).Gap(8).Background(t.Surface).Children(func() {
			ui.Text(c, "Sukimi").Bold().Padding(4, 8)
			ui.Sidebar(c, &a.section, func() {
				ui.SidebarItem(c, sectionLib, nil, "书库")
				ui.SidebarItem(c, sectionUpdate, nil, "更新")
			}).Grow(1)
			status := "实时推送未连接"
			if a.live {
				status = "实时推送已连接"
			}
			ui.Text(c, status).FontSize(12).TextColor(t.TextMuted).Padding(0, 8)
			if a.info.Auth == api.AuthLogin {
				ui.Button(c, "退出登录").OnClick(a.signOut)
			}
		})
		ui.Column(c).Grow(1).FillHeight().Padding(16).Gap(12).Children(func() {
			if a.message != "" {
				ui.Text(c, a.message).TextColor(t.Danger).Wrap()
			}
			if a.section == sectionUpdate {
				a.updatesView(c)
				return
			}
			if a.busy && len(a.covers) == 0 {
				ui.Spinner(c)
				return
			}
			if len(a.covers) == 0 {
				ui.Text(c, "书库里还没有作品").TextColor(t.TextMuted)
				return
			}
			ui.GridView(c, &a.grid, len(a.covers), 140, 250, func(i int) {
				cv := a.covers[i]
				ui.Column(c).Gap(6).Grow(1).Children(func() {
					if cv.image != nil {
						ui.Image(c, cv.image).Fit(ui.Cover).AspectRatio(3.0 / 4).Radius(6).Label(cv.title)
					} else {
						ui.Box(c).AspectRatio(3.0 / 4).Radius(6).Background(t.Surface)
					}
					ui.Text(c, cv.title).SingleLine().FontSize(13)
				}).OnClick(func() { a.openManga(cv) })
			}).Grow(1)
		})
	})
}

func (a *app) updatesView(c *ui.Context) {
	t := c.Theme()
	switch {
	case a.job == nil:
		ui.Text(c, "还没有收到书库更新的推送").TextColor(t.TextMuted)
	case a.job.IsRunning:
		ui.Textf(c, "书库更新中：%d / %d", a.job.FinishedJobs, a.job.TotalJobs)
	default:
		ui.Text(c, "书库更新已结束")
	}
}

func (a *app) readerView(c *ui.Context) {
	r := a.reader
	c.OnShortcut(0, ui.KeyRight, func() { a.turn(1) })
	c.OnShortcut(0, ui.KeyPageDown, func() { a.turn(1) })
	c.OnShortcut(0, ui.KeySpace, func() { a.turn(1) })
	c.OnShortcut(0, ui.KeyLeft, func() { a.turn(-1) })
	c.OnShortcut(0, ui.KeyPageUp, func() { a.turn(-1) })
	c.OnShortcut(0, ui.KeyEscape, a.closeReader)
	now := c.Now()
	if r.barSince.IsZero() {
		r.barSince = now
	}
	idle := now.Sub(r.barSince)
	showBar := idle < barIdle || r.barHovered
	if showBar && idle < barIdle {
		c.After(barIdle - idle)
	}
	page := ui.Box(c).Fill().Background(ui.RGB(20, 20, 20)).Children(func() {
		if img := r.images[r.index]; img != nil {
			ui.Image(c, img).Fill().Fit(ui.Contain).Label(fmt.Sprintf("第 %d 页", r.index+1))
		} else if msg := r.errs[r.index]; msg != "" {
			ui.Column(c).Fill().Center().Gap(12).Padding(80, 24).Children(func() {
				ui.Text(c, "这一页载入失败").TextColor(ui.RGB(240, 240, 240))
				ui.Text(c, msg).TextColor(ui.RGB(170, 170, 170)).Wrap().MaxWidth(560).TextAlign(ui.Center)
				ui.Button(c, "重试").OnClick(a.retryPage)
			})
		} else {
			ui.Column(c).Fill().Center().Children(func() { ui.Spinner(c) })
		}
		// 点左右两边翻页
		ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).WidthPercent(30).OnClick(func() { a.turn(-1) })
		ui.Box(c).Absolute().Right(0).Top(0).Bottom(0).WidthPercent(30).OnClick(func() { a.turn(1) })
		r.barHovered = false
		if !showBar {
			return
		}
		// 只有浮在图上的顶栏用玻璃
		bar := ui.Row(c).Absolute().Top(12).Left(12).Right(12).Padding(6, 12).Gap(12).Radius(20).AlignItems(ui.Center).
			Material(glass.Glass{Style: glass.Clear}).Children(func() {
			ui.Button(c, "返回").OnClick(a.closeReader)
			ui.Text(c, r.title).SingleLine().Grow(1)
			ui.Textf(c, "%d / %d", r.index+1, len(r.pages))
		})
		r.barHovered = bar.Hovered()
	})
	if x, y, over := page.PointerPosition(); over && (x != r.px || y != r.py) {
		r.px, r.py, r.barSince = x, y, now
		if !showBar {
			c.Invalidate()
		}
	}
}

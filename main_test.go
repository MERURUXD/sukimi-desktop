package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// harness 在测试里代替窗口：后台结果先排队，由 until 在测试线程里执行，和 Window.Update 一样回到界面线程。
type harness struct {
	t     *testing.T
	a     *app
	tt    *ui.Tester
	fake  *apitest.Server
	url   string
	store *api.MemoryTokens

	mu      sync.Mutex
	pending []func()
	wake    chan struct{}

	down atomic.Bool // 为真时假服务端不接连接，像断了网
}

func newHarness(t *testing.T, auth string, store *api.MemoryTokens, server string) *harness {
	t.Helper()
	h := &harness{t: t, fake: apitest.New(auth), store: store, wake: make(chan struct{}, 1)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.down.Load() {
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				conn.Close()
			}
			return
		}
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	if h.store == nil {
		h.store = &api.MemoryTokens{}
	}
	cfg := loadConfig(t.TempDir())
	if server == "self" {
		cfg.Server = h.url
	}
	h.a = newApp(cfg, h.store, h.post)
	h.a.offlineRoot = t.TempDir() // 离线副本只写进测试的临时目录
	// 连上后正式版先进首页；多数界面测试是从书库点进去的，这里让它们照旧从书库开始，首页的测试自己改回来
	h.a.landing, h.a.section = sectionLib, sectionLib
	t.Cleanup(func() { h.a.stop() })
	h.a.bangumiClient = offlineBangumi(t)
	h.tt = newTester(h.a.view)
	return h
}

// offlineBangumi 是测试默认用的公开评分：搜什么都没有。详情页一打开就会去查，
// 不接这个就会连到真的 bgm.tv；要评分的测试用 fakePublicBangumi 换掉。
func offlineBangumi(t *testing.T) *bangumi.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	t.Cleanup(srv.Close)
	client, err := bangumi.NewClient(srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// newTester 开一个 1000×700 的测试窗口，按「减少动画」跑：测试工具每帧都用 CPU 整画一遍，
// 详情页打开那一秒的动画要画六十来帧，一个测试就多两三秒。测动画本身的测试自己把它关掉。
func newTester(view func(*ui.Context)) *ui.Tester {
	tt := ui.NewTester(view, 1000, 700)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	return tt
}

func (h *harness) post(fn func()) {
	h.mu.Lock()
	h.pending = append(h.pending, fn)
	h.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// until 执行排队的后台结果，直到 cond 成立。
func (h *harness) until(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		h.mu.Lock()
		fns := h.pending
		h.pending = nil
		h.mu.Unlock()
		for _, fn := range fns {
			fn()
		}
		h.tt.Frame()
		if cond() {
			return
		}
		select {
		case <-h.wake:
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			h.t.Fatalf("等不到%s；界面文字 %q", what, h.tt.Texts())
		}
	}
}

func (h *harness) typeInto(label, text string) {
	h.t.Helper()
	if err := h.tt.Click(label); err != nil {
		h.t.Fatal(err)
	}
	h.tt.Type(text)
}

func (h *harness) click(label string) {
	h.t.Helper()
	if err := h.tt.Click(label); err != nil {
		h.t.Fatalf("%v；界面文字 %q", err, h.tt.Texts())
	}
}

func (h *harness) connect() {
	h.typeInto("服务端地址", h.url)
	h.click("连接")
}

func (h *harness) login(password string) {
	h.typeInto("用户名", apitest.Username)
	h.typeInto("密码", password)
	h.clickLoginButton()
}

// clickLoginButton 点登录页的「登录」按钮。这两个字先找到的是大标题，按钮在「换一个服务端」正上方。
func (h *harness) clickLoginButton() {
	h.t.Helper()
	r, ok := h.tt.Find("换一个服务端")
	if !ok {
		h.t.Fatalf("不在登录页；界面文字 %q", h.tt.Texts())
	}
	h.tt.ClickAt(r.X+r.W/2, r.Y-12-24) // 中间隔 12，按钮高 48
}

// clickSettingControl 点设置里 name 那一行右边的控件。名称和控件常常同名（「退出登录」「开机时启动」），
// 先找到的是左边的名称；控件靠这一行最右边（内容最宽 settingsW）。
func (h *harness) clickSettingControl(name string) {
	h.t.Helper()
	r, ok := h.tt.Find(name)
	if !ok {
		h.t.Fatalf("设置里没有 %q；界面文字 %q", name, h.tt.Texts())
	}
	h.tt.ClickAt(pageLeft+settingsW-20, r.Y+18)
	h.tt.Frame()
}

// openSettings 从侧栏进设置，换到 tab 那一分栏。
func (h *harness) openSettings(tab string) {
	h.t.Helper()
	h.click("设置")
	h.until("设置页", func() bool { return h.a.section == sectionSettings && h.tt.HasText("设置分栏") })
	// 已经在这一栏时，先找到的同名文字是页面大标题，压在拖动条下面点不到，不用再点
	if currentSettingsTab(h.a.settingsTab).label != tab {
		h.click(tab)
	}
	h.until(tab+"分栏", func() bool { return currentSettingsTab(h.a.settingsTab).label == tab })
}

// coversLoaded：屏幕上的封面都载入了。
// openReader 点开作品详情，再点一话。
func (h *harness) openReader(title, row string) {
	h.t.Helper()
	h.until("书库", func() bool { return h.tt.HasText(title) })
	h.click(title)
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading && h.tt.HasText(row) })
	h.settle()
	h.click(row)
}

// settle 让详情页上移淡入的动画走完：测试时钟不走，内容就一直是透明的，点不到。
func (h *harness) settle() {
	h.tt.Advance(time.Second)
	h.tt.Frame()
}

func (h *harness) coversLoaded() bool {
	for _, m := range h.a.visible {
		if m.image == nil {
			return false
		}
	}
	return len(h.a.visible) > 0
}

func TestLoginShowsLibraryWithCovers(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("登录页", func() bool { return h.tt.HasText("登录") && h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.until("封面", h.coversLoaded)

	if h.a.password != "" {
		t.Error("登录后界面状态里还留着密码")
	}
	if saved, _ := h.store.Load(); saved != h.fake.RefreshToken() {
		t.Errorf("保存的令牌 %q", saved)
	}
	if h.a.cfg.Server != h.url {
		t.Errorf("没有记住服务端地址：%q", h.a.cfg.Server)
	}
	reloaded := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json"))
	if reloaded.Server != h.url {
		t.Errorf("服务端地址没写进配置文件：%q", reloaded.Server)
	}
}

func TestWrongPasswordStaysOnLogin(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	// 这次用回车提交
	h.typeInto("用户名", apitest.Username)
	h.typeInto("密码", "wrong")
	h.tt.Key(0, ui.KeyEnter)
	h.until("错误提示", func() bool { return h.tt.HasText(api.ErrBadLogin.Error()) })
	if h.a.screen != screenLogin {
		t.Error("密码错了却离开了登录页")
	}
}

func TestNoLoginServerSkipsLogin(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings("服务端")
	if !h.tt.HasText("无需登录：这台服务端不要账号密码") || h.tt.HasText("退出登录") {
		t.Error("无登录的服务端也显示了退出登录")
	}
}

func TestSavedLoginRestoresOnStart(t *testing.T) {
	first := newHarness(t, "UI_LOGIN", nil, "")
	s := api.NewSession(first.url, api.AuthLogin, first.store, nil)
	if err := s.Login(context.Background(), apitest.Username, apitest.Password); err != nil {
		t.Fatal(err)
	}
	// 同一个假服务端和令牌，模拟重启后自动连接
	h := &harness{t: t, fake: first.fake, url: first.url, store: first.store, wake: make(chan struct{}, 1)}
	cfg := loadConfig(t.TempDir())
	cfg.Server = h.url
	h.a = newApp(cfg, h.store, h.post)
	h.a.offlineRoot = t.TempDir() // 离线副本只写进测试的临时目录
	t.Cleanup(func() { h.a.stop() })
	h.tt = newTester(h.a.view)
	h.a.start()
	// 正式的默认：连上后进首页
	h.until("首页", func() bool {
		return h.a.section == sectionHome && h.tt.HasText("继续阅读") && h.tt.HasText("虚构作品 1")
	})
}

func TestExpiredLoginReturnsToLogin(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })

	h.fake.RevokeRefresh()
	h.fake.ExpireAll()
	h.a.loadLibrary()
	h.until("回到登录页", func() bool { return h.tt.HasText("登录已过期，请重新登录") })
	if _, err := h.store.Load(); err == nil {
		t.Error("失效的令牌还留在本机")
	}
}

func TestReaderPaging(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Pages = 8
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 8") })
	if !h.tt.HasText("虚构作品 2 · 第 1 话") {
		t.Errorf("没有打开第 1 话：%q", h.tt.Texts())
	}
	r := h.a.reader
	h.until("预载", func() bool { return r.pages[0].image != nil && r.pages[preloadAhead].image != nil })

	for range 4 {
		h.tt.Key(0, ui.KeyRight)
	}
	h.until("翻到第 5 页", func() bool { return h.tt.HasText("5 / 8") && r.pages[4].image != nil })
	if r.pages[0].image != nil || r.pages[1].image != nil {
		t.Error("翻远了的页没有丢掉")
	}
	h.tt.Key(0, ui.KeyLeft)
	h.until("退回第 4 页", func() bool { return h.tt.HasText("4 / 8") })

	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain && h.tt.HasText("返回书库") })
}

func TestSwitchingServerDropsOldToken(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })

	other := apitest.New("UI_LOGIN")
	srv := httptest.NewServer(other)
	defer srv.Close()
	h.openSettings("服务端")
	h.clickSettingControl("退出登录")
	h.click("确定退出")
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	// 退出会删令牌；为了测换服务端这条路，再放一个 A 的令牌进去
	h.store.Save(h.fake.RefreshToken())
	h.click("换一个服务端")
	h.until("地址页", func() bool { return h.a.screen == screenConnect })
	h.a.server = srv.URL
	h.click("连接")
	h.until("B 的登录页", func() bool { return h.a.screen == screenLogin && h.a.cfg.Server == srv.URL })
	if n := other.Refreshes(); n != 0 {
		t.Errorf("把 A 的令牌拿去 B 续期了 %d 次", n)
	}
	if _, err := h.store.Load(); err == nil {
		t.Error("换服务端后旧令牌还在")
	}
}

func TestEmptyChapterDoesNotCrash(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Pages = 0
	h.connect()
	h.openReader("虚构作品 1", "第 1 话 · 已读")
	h.until("提示", func() bool { return h.tt.HasText("这一话没有页面") })
	if h.a.screen != screenMain {
		t.Error("没有页面也进了阅读器")
	}
}

func TestReaderBarHidesWhenIdle(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.openReader("虚构作品 1", "第 1 话 · 已读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("返回") })
	h.tt.Advance(barIdle + time.Second)
	if h.tt.HasText("返回") {
		t.Error("鼠标不动，顶栏没有隐藏")
	}
	h.tt.Move(500, 400)
	if !h.tt.HasText("返回") {
		t.Error("鼠标一动，顶栏没有出来")
	}
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText("返回") {
		t.Error("顶栏出来后很快又消失了")
	}
}

func TestReaderShowsPageErrorAndRetries(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.BadPages = map[int]bool{0: true}
	h.connect()
	h.openReader("虚构作品 1", "第 1 话 · 已读")
	h.until("失败提示", func() bool { return h.tt.HasText("这一页载入失败") })
	if !h.tt.HasText("图片解不开（text/plain; charset=utf-8，15 字节）：") && !strings.Contains(strings.Join(h.tt.Texts(), " "), "text/plain") {
		t.Errorf("失败原因没写出实际格式：%q", h.tt.Texts())
	}
	h.fake.BadPages = nil
	h.click("重试")
	h.until("重试后显示", func() bool { return h.a.reader.pages[0].image != nil && !h.tt.HasText("这一页载入失败") })
}

func TestSidebarSwitchesSections(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("更新")
	h.until("更新页", func() bool { return h.tt.HasText("检查更新") })
	h.click("设置")
	h.until("设置页", func() bool { return h.tt.HasText("开机时启动") })
	// 设置页里侧栏换成了分栏，「书库」是设置的一个分栏，不是回书库
	h.click("书库")
	h.until("书库分栏", func() bool { return h.tt.HasText("新分类名") })
	if h.a.section != sectionSettings {
		t.Fatalf("点设置里的「书库」分栏离开了设置：%q", h.a.section)
	}
	h.click("返回")
	h.until("回到更新页", func() bool { return h.a.section == sectionUpdate && h.tt.HasText("检查更新") })
}

// 设置页里返回、Esc、鼠标侧键、Alt+← 都回到进设置前的那一栏；焦点在设置侧栏里也一样
func TestSettingsBackKeys(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	for _, back := range []struct {
		name string
		mods ui.Modifiers
		key  ui.Key
	}{{"Esc", 0, ui.KeyEscape}, {"鼠标侧键", 0, ui.KeyBack}, {"Alt+←", ui.Alt, ui.KeyLeft}} {
		// 已在更新页时先找到的「更新」是大标题，压在拖动条下面点不到
		if h.a.section != sectionUpdate {
			h.click("更新")
		}
		h.until("更新页", func() bool { return h.tt.HasText("检查更新") })
		h.openSettings("外观")
		h.tt.Key(back.mods, back.key)
		h.until(back.name+"回到更新页", func() bool { return h.a.section == sectionUpdate })
	}
	// 从详情页进设置，回来还是那部作品
	h.click("书库")
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.openSettings("阅读")
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.section == sectionLib && h.a.detail != nil })
}

// 还没做的分栏列出之后放什么，不画假控件
func TestSettingsTodoTabsListItems(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("设置")
	for _, tab := range settingsTabs {
		if tab.view != nil {
			continue
		}
		h.click(tab.label)
		h.until(tab.label+"分栏", func() bool { return h.a.settingsTab == tab.id })
		for _, want := range append([]string{"还没做", "之后放在这里", "还没做，之后补上", tab.desc}, tab.items...) {
			if !h.tt.HasText(want) {
				t.Errorf("%s 分栏没有 %q；界面文字 %q", tab.label, want, h.tt.Texts())
			}
		}
	}
}

// 退出登录要再点一次「确定退出」；取消、换分栏都不退出
func TestSignOutNeedsConfirm(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings("服务端")
	h.clickSettingControl("退出登录")
	h.until("确认", func() bool { return h.tt.HasText("确定退出") })
	h.click("取消")
	h.until("取消后", func() bool { return h.tt.HasText("退出登录") && !h.tt.HasText("确定退出") })
	h.clickSettingControl("退出登录")
	h.click("关于")
	h.click("服务端")
	h.until("换分栏后", func() bool { return h.tt.HasText("退出登录") && !h.tt.HasText("确定退出") })
	if h.a.screen != screenMain {
		t.Fatal("没确认就退出了")
	}
	if _, err := h.store.Load(); err != nil {
		t.Fatalf("没确认就删了登录凭据：%v", err)
	}
	h.clickSettingControl("退出登录")
	h.click("确定退出")
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	if _, err := h.store.Load(); err == nil {
		t.Error("退出登录后凭据还在")
	}
}

func TestReaderReturnsToSection(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.openReader("虚构作品 1", "第 1 话 · 已读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.click("返回")
	h.until("回到详情", func() bool { return h.a.screen == screenMain && h.tt.HasText("返回书库") })
	if h.a.section != sectionLib {
		t.Errorf("返回后停在 %q", h.a.section)
	}
	// 从阅读器回来的第一帧还点不到「返回书库」（详情页整页是列表，可能是行位置下一帧才定），多走一帧
	h.tt.Frame()
	h.click("返回书库")
	h.until("回到书库", func() bool { return h.a.detail == nil && h.tt.HasText("虚构作品 3") })
}

func TestDetailContinuesWhereLeftOff(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	// 假书库第 1 部：第 1 话读完，第 2 话读到第 3 页，第 3 话没读
	h.openReader("虚构作品 1", "继续阅读 · 第 2 话")
	h.until("从第 3 页接着看", func() bool { return h.a.screen == screenReader && h.tt.HasText("3 / 5") })
	if !h.tt.HasText("虚构作品 1 · 第 2 话") {
		t.Errorf("打开的不是第 2 话：%q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	// 简介三行放不下才有「更多」，要排过一次版才知道
	h.until("回到详情", func() bool { return h.a.screen == screenMain && h.tt.HasText("更多") })
	for _, want := range []string{"第 3 话", "第 2 话 · 读到第 3 页", "第 1 话 · 已读", "共 3 话 · 未读 2", "乙作者", "漫画 · 连载中", "奇幻", "日常", "来自"} {
		if !h.tt.HasText(want) {
			t.Errorf("详情页没有 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	h.click("更多")
	h.until("简介面板", func() bool { return h.tt.HasText("关闭简介") })
	// 面板开着时 Esc 先关面板，再按一次才回书库
	h.tt.Key(0, ui.KeyEscape)
	h.until("Esc 关面板", func() bool { return !h.tt.HasText("关闭简介") })
	if h.a.detail == nil {
		t.Fatal("Esc 关面板时把详情页也关了")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("Esc 回到书库", func() bool { return h.a.detail == nil })
}

func TestSettingsAreSaved(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	var got []string
	h.a.setAppearance = func(s mygo.ThemeSource) { got = append(got, string(s)) }
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings("阅读")
	h.click("左到右")
	h.click("长条")
	h.until("长条", func() bool { return h.tt.HasText("长条从上往下读，没有翻页方向") })
	// 长条时翻页方向点了不变
	h.click("右到左")
	h.tt.Frame()
	if h.a.cfg.Reading != "strip" || h.a.cfg.PagedDir != "ltr" {
		t.Errorf("长条时点了翻页方向：阅读 %q 方向 %q", h.a.cfg.Reading, h.a.cfg.PagedDir)
	}
	h.click("分页")
	h.until("回到分页", func() bool { return h.a.cfg.Reading == "ltr" })
	h.click("长条")
	h.tt.Frame()
	h.openSettings("外观")
	h.click("深色")
	h.openSettings("通用")
	h.click("退出")
	h.tt.Frame()

	reloaded := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json"))
	if reloaded.Reading != "strip" || reloaded.Appearance != "dark" || reloaded.OnClose != "quit" {
		t.Errorf("设置没存对：阅读 %q 外观 %q 关闭 %q", reloaded.Reading, reloaded.Appearance, reloaded.OnClose)
	}
	if len(got) != 1 || got[0] != "dark" {
		t.Errorf("外观切换调用 %q", got)
	}
	if reloaded.Server != h.url {
		t.Errorf("存设置时把服务端地址弄丢了：%q", reloaded.Server)
	}
}

func TestSettingsDefaults(t *testing.T) {
	c := &config{Reading: "bogus"}
	if readingModes[pick(readingModes, c.Reading)].value != "rtl" {
		t.Error("认不出的阅读方式没有回到默认的右到左")
	}
	if closeActions[pick(closeActions, c.OnClose)].value != "tray" {
		t.Error("没选过的关闭行为不是缩到托盘")
	}
}

// 阅读方式拆成分页 / 长条和翻页方向：换到长条再换回分页，还是原来的方向
func TestReadingRule(t *testing.T) {
	for _, step := range []struct {
		from        config
		set         string
		mode, paged string
	}{
		{config{Reading: "bogus"}, "", "rtl", "rtl"},
		{config{Reading: "ltr"}, "", "ltr", "ltr"}, // 只存过方向，没存过 PagedDir
		{config{Reading: "strip"}, "", "strip", "rtl"},
		{config{Reading: "ltr"}, "strip", "strip", "ltr"},
		{config{Reading: "strip", PagedDir: "ltr"}, "rtl", "rtl", "rtl"},
		{config{Reading: "strip", PagedDir: "ltr"}, "strip", "strip", "ltr"},
	} {
		c := step.from
		if step.set != "" {
			c.setReading(step.set)
		}
		if c.reading() != step.mode || c.pagedDir() != step.paged {
			t.Errorf("%+v 换成 %q：阅读方式 %q 分页方向 %q，应是 %q %q", step.from, step.set, c.reading(), c.pagedDir(), step.mode, step.paged)
		}
	}
	c := config{Reading: "ltr"}
	c.setReading("strip")
	c.setReading(c.pagedDir())
	if c.Reading != "ltr" {
		t.Errorf("长条换回分页成了 %q", c.Reading)
	}
}

// search 把书库搜索框换成 text。
func (h *harness) search(text string) {
	h.t.Helper()
	h.click("搜索")
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type(text)
}

func shownTitles(h *harness) []string { return titles(h.a.visible) }

func TestLibraryCategoriesAndSearch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 12
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 12 })
	// 假书库：编号 %3 是分类（0 没分类归默认），%4 是未读数
	for _, tab := range []string{"全部 12", "默认 4", "在追 4", "完结 4"} {
		if !h.tt.HasText(tab) {
			t.Errorf("没有分类 %q；界面文字 %q", tab, h.tt.Texts())
		}
	}
	if !h.tt.HasText("3 话未读") {
		t.Error("书名下面没有显示未读数")
	}
	h.click("在追 4")
	h.until("在追", func() bool { return len(h.a.visible) == 4 })
	for _, m := range h.a.visible {
		if m.id%3 != 1 {
			t.Errorf("在追里出现了 %s", m.title)
		}
	}
	h.click("全部 12")
	h.until("全部", func() bool { return len(h.a.visible) == 12 })
	h.search("乙作者")
	h.until("搜作者", func() bool { return len(h.a.visible) == 4 }) // 1、4、7、10
	h.search("没有这部")
	h.until("没结果", func() bool { return h.tt.HasText("没有符合条件的作品") })
	// 没结果时切分类会把列表滚回顶，不能因为上一帧是空的就崩
	h.search("虚构")
	h.click("在追 4")
	h.until("切到在追", func() bool { return len(h.a.visible) == 4 })
	h.search("没有这部")
	h.until("又没结果", func() bool { return len(h.a.visible) == 0 })
	h.click("完结 4")
	h.until("没结果时切分类", func() bool { return h.a.shelf.category == 2 })
}

func TestReloadKeepsCoverWorkers(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 3 })
	jobs := h.a.coverJobs
	h.a.loadLibrary()
	h.until("重新载入", func() bool { return !h.a.busy })
	if h.a.coverJobs != jobs {
		t.Error("重新载入书库又起了一批下载封面的，旧的会一直挂着")
	}
	h.until("封面", h.coversLoaded)
}

func TestLibrarySortIsRemembered(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 12
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 12 })
	// 默认最近更新、降序：假书库编号越小越近更新
	if got := shownTitles(h)[:3]; !slices.Equal(got, []string{"虚构作品 1", "虚构作品 2", "虚构作品 3"}) {
		t.Errorf("默认排序开头是 %q", got)
	}
	h.click("排序")
	h.click("书名")
	h.until("按书名", func() bool { return h.a.shelf.sort == "title" })
	h.tt.Frame()
	if got := shownTitles(h)[:3]; !slices.Equal(got, []string{"虚构作品 1", "虚构作品 2", "虚构作品 3"}) {
		t.Errorf("按书名升序开头是 %q（应按数字排，2 在 10 前）", got)
	}
	h.click("排序")
	h.click("降序")
	h.until("降序", func() bool { return h.a.shelf.desc })
	h.tt.Frame()
	if got := shownTitles(h)[0]; got != "虚构作品 12" {
		t.Errorf("按书名降序第一个是 %q", got)
	}
	reloaded := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json"))
	if reloaded.LibrarySort != "title:desc" {
		t.Errorf("排序没记住：%q", reloaded.LibrarySort)
	}
}

func TestCoversLoadOnlyWhenShown(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 200
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 200 })
	h.until("第一屏封面", func() bool { return h.a.visible[0].image != nil })
	requested := func() int {
		n := 0
		for _, m := range h.a.mangas {
			if m.requested {
				n++
			}
		}
		return n
	}
	first := requested()
	if first == 0 || first > 100 {
		t.Fatalf("一开始排了 %d 张封面，应只排看得见的", first)
	}
	last := h.a.visible[199]
	if last.requested {
		t.Error("最后一部还没滚到就排了封面")
	}
	h.a.shelfScrollTo(199, ui.End)
	h.until("滚到底的封面", func() bool { return last.image != nil })

	if u := h.a.covers[last.image]; u == nil || u.bytes == 0 || h.a.coverBytes < u.bytes {
		t.Errorf("封面没记进内存账里：%+v，总量 %d", u, h.a.coverBytes)
	}
}

// 密码错了以后焦点还在密码框：忙时输入框禁用过，回来后不用再点就能重输、回车
func TestRetypeAfterWrongPassword(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.typeInto("用户名", apitest.Username)
	h.typeInto("密码", "wrong")
	h.tt.Key(0, ui.KeyEnter)
	h.until("错误提示", func() bool { return h.tt.HasText(api.ErrBadLogin.Error()) && !h.a.busy })
	h.tt.Frame()
	h.tt.Type(apitest.Password)
	h.tt.Key(0, ui.KeyEnter)
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
}

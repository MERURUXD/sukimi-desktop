package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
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
}

func newHarness(t *testing.T, auth string, store *api.MemoryTokens, server string) *harness {
	t.Helper()
	h := &harness{t: t, fake: apitest.New(auth), store: store, wake: make(chan struct{}, 1)}
	srv := httptest.NewServer(h.fake)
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
	t.Cleanup(func() { h.a.stop() })
	h.tt = ui.NewTester(h.a.view, 1000, 700)
	return h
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
	h.click("登录")
}

func (h *harness) coversLoaded() bool {
	for _, c := range h.a.covers {
		if c.image == nil {
			return false
		}
	}
	return len(h.a.covers) > 0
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
	h.click("设置")
	h.until("设置页", func() bool { return h.tt.HasText("更换服务端") })
	if h.tt.HasText("退出登录") {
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
	t.Cleanup(func() { h.a.stop() })
	h.tt = ui.NewTester(h.a.view, 1000, 700)
	h.a.start()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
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
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 2") })
	h.click("虚构作品 2")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 8") })
	if !h.tt.HasText("虚构作品 2 · 第 1 话") {
		t.Errorf("没有打开第 1 话：%q", h.tt.Texts())
	}
	r := h.a.reader
	h.until("预载", func() bool { return r.images[0] != nil && r.images[preloadAhead] != nil })

	for range 4 {
		h.tt.Key(0, ui.KeyRight)
	}
	h.until("翻到第 5 页", func() bool { return h.tt.HasText("5 / 8") && r.images[4] != nil })
	if r.images[0] != nil || r.images[1] != nil {
		t.Error("翻远了的页没有丢掉")
	}
	h.tt.Key(0, ui.KeyLeft)
	h.until("退回第 4 页", func() bool { return h.tt.HasText("4 / 8") })

	h.tt.Key(0, ui.KeyEscape)
	h.until("回到书库", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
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
	h.click("设置")
	h.click("退出登录")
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
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("提示", func() bool { return h.tt.HasText("这一话没有页面") })
	if h.a.screen != screenMain {
		t.Error("没有页面也进了阅读器")
	}
}

func TestReaderBarHidesWhenIdle(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("阅读器", func() bool { return h.tt.HasText("返回") })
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
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("失败提示", func() bool { return h.tt.HasText("这一页载入失败") })
	if !h.tt.HasText("图片解不开（text/plain; charset=utf-8，15 字节）：") && !strings.Contains(strings.Join(h.tt.Texts(), " "), "text/plain") {
		t.Errorf("失败原因没写出实际格式：%q", h.tt.Texts())
	}
	h.fake.BadPages = nil
	h.click("重试")
	h.until("重试后显示", func() bool { return h.a.reader.images[0] != nil && !h.tt.HasText("这一页载入失败") })
}

func TestSidebarSwitchesSections(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("更新")
	h.until("更新页", func() bool { return h.tt.HasText("还没有收到书库更新的推送") })
	h.click("设置")
	h.until("设置页", func() bool { return h.tt.HasText("阅读方式") })
	h.click("书库")
	h.until("回到书库", func() bool { return h.tt.HasText("虚构作品 1") })
}

func TestReaderReturnsToSection(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.click("返回")
	h.until("回到书库", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
	if h.a.section != sectionLib {
		t.Errorf("返回后停在 %q", h.a.section)
	}
}

func TestSettingsAreSaved(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	var got []string
	h.a.setAppearance = func(s mygo.ThemeSource) { got = append(got, string(s)) }
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("设置")
	h.until("设置页", func() bool { return h.tt.HasText("阅读方式") })
	h.click("长条")
	h.click("深色")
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

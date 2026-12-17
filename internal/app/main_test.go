package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// zh 是界面测试查找元素用的文案目录；改文案时测试跟着变。
var zh = locales.In("zh-Hans")

// harness 在测试里代替窗口：后台结果先排队，由 until 在测试线程里执行，和 Window.Update 一样回到界面线程。
type harness struct {
	t     *testing.T
	a     *app
	tt    *ui.Tester
	fake  *apitest.Server
	url   string
	store *backend.MemoryTokens

	mu      sync.Mutex
	pending []func()
	wake    chan struct{}

	down atomic.Bool // 为真时拒绝连接，模拟断网

	touching bool // 两指按在触控板上（fingers 到 lift 之间）
}

func newHarness(t *testing.T, auth string, store *backend.MemoryTokens, server string) *harness {
	t.Helper()
	return newHarnessWith(t, auth, store, server, nil)
}

// newHarnessWith 让测试在假服务端前面再挂一层（如补上 apitest 没有的接口）。
func newHarnessWith(t *testing.T, auth string, store *backend.MemoryTokens, server string, wrap func(http.Handler) http.Handler) *harness {
	t.Helper()
	return newHarnessAt(t, auth, store, server, wrap, time.Now())
}

// newHarnessAt 让界面时钟与假服务端从 now 开始，供按钟点分组的页面（历史）不随跑测试的时刻变。
func newHarnessAt(t *testing.T, auth string, store *backend.MemoryTokens, server string, wrap func(http.Handler) http.Handler, now time.Time) *harness {
	t.Helper()
	// epoch 是全局信号，之前测试留下的界面还订阅着它：不换一个的话，这里每次 touch 都连它们一起跑，
	// 越跑越慢，内存涨到数 GB。
	epoch = ui.NewSignal(0) // 不恢复：旧信号连同订阅它的界面一起丢掉
	h := &harness{t: t, fake: apitest.New(auth), store: store, wake: make(chan struct{}, 1)}
	var handler http.Handler = h.fake
	if wrap != nil {
		handler = wrap(handler)
	}
	srv := httptest.NewServer(h.downable(handler))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	if h.store == nil {
		h.store = &backend.MemoryTokens{}
	}
	cfg := loadConfig(t.TempDir())
	if server == "self" {
		cfg.Server = h.url
	}
	h.a = newApp(cfg, h.store, h.post)
	h.a.offlineRoot = t.TempDir()
	// 正式版默认先进首页；多数测试从书库入口开始，这里覆盖为书库（首页测试自行改回）
	h.a.landing, h.a.section = sectionLib, sectionLib
	t.Cleanup(func() { stopApp(h.a) })
	h.a.bangumiClient = offlineBangumi(t)
	// 和界面时钟用同一时刻。零值的 Now 会在每次请求里另取 time.Now()，和 Tester 只按帧走的时钟分开。
	h.fake.Now = now
	h.tt = newTesterAt(h.a.view, h.fake.Now)
	t.Cleanup(func() {
		if !t.Failed() {
			checkReactiveInvariants(t, h.tt)
		}
		h.tt.Close()
	})
	return h
}

// checkReactiveInvariants 校验保留模式视图在整轮交互期间未产生未追踪读取、自写信号或静态副作用。
func checkReactiveInvariants(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for name, got := range map[string][]string{
		"Untracked":     tt.Untracked(),
		"OwnedWrites":   tt.OwnedWrites(),
		"StaticEffects": tt.StaticEffects(),
	} {
		if len(got) > 0 {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// stopApp 停掉会话并等公开评分任务退出：它们在后台写缓存文件，不等完临时目录删不干净。超分执行器在后台关闭，也一并等完。
func stopApp(a *app) {
	a.stop()
	a.waitUpscale()
	a.upscale.cacheScans.Wait()
	a.bangumiWork.Wait()
}

// settleBangumi 等当前会话的公开评分请求出结果。
func (h *harness) settleBangumi() {
	running := func() bool {
		if h.a.bangumi == nil {
			return false
		}
		for _, m := range h.a.bangumi.mangas {
			if m.running {
				return true
			}
		}
		return false
	}
	deadline := time.After(5 * time.Second)
	for running() {
		h.mu.Lock()
		fns := h.pending
		h.pending = nil
		h.mu.Unlock()
		for _, fn := range fns {
			fn()
		}
		select {
		case <-h.wake:
		case <-time.After(2 * time.Millisecond):
		case <-deadline:
			return
		}
	}
}

// downable 在 h.down 为真时直接断开连接，模拟断网。
func (h *harness) downable(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.down.Load() {
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				conn.Close()
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

// offlineBangumi 的替身无状态，整个测试进程共用一个服务端与客户端，免得每个 harness 各开一个监听器。
var (
	offlineBangumiOnce   sync.Once
	offlineBangumiClient *bangumi.Client
	offlineBangumiErr    error
)

// offlineBangumi 是测试默认用的公开评分：搜什么都没有。详情页一打开就会去查，
// 不接这个就会连到真的 bgm.tv；要评分的测试用 fakePublicBangumi 换掉。
func offlineBangumi(t *testing.T) *bangumi.Client {
	t.Helper()
	offlineBangumiOnce.Do(func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			if r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[]}`)
		}))
		client, err := bangumi.NewClient(srv.URL, srv.Client())
		if err != nil {
			srv.Close()
			offlineBangumiErr = err
			return
		}
		offlineBangumiClient = client
	})
	if offlineBangumiErr != nil {
		t.Fatal(offlineBangumiErr)
	}
	return offlineBangumiClient
}

// heavyTest 标出重测试（单跑约 0.8 s 以上，多是开着动画或逐像素比对的），快速层（go test -short、testall -quick）跳过，
// 全套照跑。新测试单跑超过这个量级也要标上。
func heavyTest(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("重测试，快速层跳过")
	}
}

// setForTest 在这个测试里改一个包级开关，结束时（含中途 Fatal）复原。着色器开关漏复原时，
// 同一进程里之后的测试全在 CPU 上解释着色器，慢上百倍并连带超时。
func setForTest[T any](tb testing.TB, p *T, v T) {
	saved := *p
	*p = v
	tb.Cleanup(func() { *p = saved })
}

const testerW = 1000

// 默认关闭动画以跳过 CPU 逐帧重绘开销，测动画的测试自行启用。
// 时钟从墙钟开始：假服务端没设 Now 时用 time.Now()，书库阅读时间是 2025 年的绝对时间。
// mygo 1.0 的 Tester 默认停在 1970-01-12，相对时间和「好久没看」会整页对不上。
func newTester(view func()) *ui.Tester {
	return newTesterAt(view, time.Now())
}

func newTesterAt(view func(), now time.Time) *ui.Tester {
	return ui.NewTesterWith(view, float32(testerW), float32(700), ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
		Now:         now,
	})
}

// setPrefs 换偏好后补一帧：themeScope 会整页重建，当帧的新元素还没排版。
func setPrefs(tt *ui.Tester, p ui.Preferences) {
	tt.SetPreferences(p)
	tt.Frame()
}

// testerNow 读 Tester 的帧时钟。字段 now 未导出；测试要跟帧走，不能用 time.Now。
func testerNow(tt *ui.Tester) time.Time {
	v := reflect.ValueOf(tt).Elem().FieldByName("now")
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem().Interface().(time.Time)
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

// timerSoon 说有没有快到期的定时器，要出帧让它跑。过零点刷新（dayTurn）这类几小时后才到的不算，
// 否则等后台结果时每轮都出帧，把测试时钟推着走。
// testerRefresh 是 Tester 每帧拨快的时间（mygo 的 refresh）。
const testerRefresh = 16 * time.Millisecond

func timerSoon(tt *ui.Tester) bool {
	d, ok := tt.NextTimer()
	return ok && d < time.Hour
}

// until 跑后台回调、出帧，直到 cond 成立。有定时器或动画等着时推帧（每帧拨快 16ms）：
// 后台空闲时尽管推，好让到点的定时器触发；有 later 任务在途时，帧间至少隔同样长的真实时间，
// 虚拟时钟不跑在真实时间前面。否则机器一忙、后台慢一点，顶栏收起、提示过期之类就会抢在结果之前发生。
func (h *harness) until(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.After(5 * time.Second)
	var framed time.Time
	for iter := 0; ; iter++ {
		h.mu.Lock()
		fns := h.pending
		h.pending = nil
		h.mu.Unlock()
		if len(fns) > 0 {
			// 正式版把 post 交给 win.Update(act(fn))：整批跑完统一 touch 一次，避免每条回调重刷整棵响应式图。
			tick()
			for _, fn := range fns {
				fn()
			}
			touch()
		}
		waiting := h.tt.FrameRequested() || timerSoon(h.tt)
		paced := h.a.inflight.Load() == 0 || time.Since(framed) >= testerRefresh
		if iter == 0 || len(fns) > 0 || waiting && paced {
			h.tt.Frame()
			framed = time.Now()
		}
		if cond() {
			return
		}
		select {
		case <-h.wake:
		case <-time.After(2 * time.Millisecond):
		case <-deadline:
			h.t.Fatalf("等不到%s；界面文字 %q", what, h.tt.Texts())
		}
	}
}

// drainBatchLimit 限制一次 drain 连续处理的批数，只算真正跑了回调的批；空闲轮询不占额度。
// 回调自己再排队时不至于挂死。
const drainBatchLimit = 1000

// drain 像 until 一样跑后台回调，但不出帧。条件恒真时也要先把排着的回调跑完
// （含回调再排出的），否则“晚到结果不许覆盖当前状态”这类检查会一次回调都不跑。
func (h *harness) drain(what string, cond func() bool) {
	h.t.Helper()
	if err := h.drainWithin(what, cond, 5*time.Second); err != nil {
		h.t.Fatal(err)
	}
}

// drainWithin 是 drain 的实现，返回错误而不是直接判失败，便于单测覆盖 deadline 与批数上限。
// 先看队列再判条件：条件恒真也至少要把排着的回调跑掉。
// 紧着排队的回调也算在等待上限里：每一批之前都看 deadline，忙等不能把上限绕过去。
func (h *harness) drainWithin(what string, cond func() bool, timeout time.Duration) error {
	deadline := time.After(timeout)
	batches := 0
	for {
		h.mu.Lock()
		fns := h.pending
		h.pending = nil
		h.mu.Unlock()
		if len(fns) > 0 {
			// 只有真跑了回调的批才计入上限：没有待处理回调的空闲轮询不消耗额度。
			if batches == drainBatchLimit {
				return fmt.Errorf("后台回调反复排队，跑满 %d 批仍等不到%s", batches, what)
			}
			batches++
			tick()
			for _, fn := range fns {
				fn()
			}
			touch()
			// 回调里可能再排队；继续处理前先看真实时钟，避免一直有活就绕过 deadline。
			select {
			case <-deadline:
				return fmt.Errorf("后台回调反复排队，超过等待上限 %v 仍等不到%s", timeout, what)
			default:
			}
			continue
		}
		if cond() {
			return nil
		}
		select {
		case <-h.wake:
		case <-time.After(2 * time.Millisecond):
		case <-deadline:
			return fmt.Errorf("等不到%s", what)
		}
	}
}

// TestDrainRunsPendingCallbacksWhenConditionAlreadyTrue 是 drain 的回归测试：
// 条件一开始就为真时，已排队的回调也必须跑掉。旧实现 for !cond() 会直接返回、一次都不跑。
func TestDrainRunsPendingCallbacksWhenConditionAlreadyTrue(t *testing.T) {
	h := &harness{t: t, wake: make(chan struct{}, 1)}
	ran := 0
	h.post(func() { ran++ })
	h.drain("条件已为真", func() bool { return true })
	if ran != 1 {
		t.Fatalf("条件已为真时回调跑了 %d 次，应为 1 次", ran)
	}
}

// TestDrainWaitsForOneShotCallbacks 确认一次性回调跑完就返回，不会被 deadline 误杀。
func TestDrainWaitsForOneShotCallbacks(t *testing.T) {
	h := &harness{wake: make(chan struct{}, 1)}
	ran := 0
	h.post(func() { ran++ })
	if err := h.drainWithin("一次性回调", func() bool { return ran == 1 }, time.Second); err != nil {
		t.Fatalf("一次性回调不应超时：%v", err)
	}
	if ran != 1 {
		t.Fatalf("回调跑了 %d 次，应为 1 次", ran)
	}
}

// TestDrainIdlePollsDoNotSpendBatchQuota 确认空闲轮询不消耗批数额度：
// 先灌满 wake 制造远超上限的空闲循环，条件永假时应按 deadline 报“等不到”，
// 而不是一次回调都没跑就报“跑满 1000 批”。
func TestDrainIdlePollsDoNotSpendBatchQuota(t *testing.T) {
	idle := drainBatchLimit + 500
	h := &harness{wake: make(chan struct{}, idle)}
	for i := 0; i < idle; i++ {
		h.wake <- struct{}{}
	}
	const timeout = 50 * time.Millisecond
	err := h.drainWithin("永不满足的条件", func() bool { return false }, timeout)
	if err == nil {
		t.Fatal("条件永假且没有待处理回调时 drainWithin 应报超时")
	}
	if strings.Contains(err.Error(), "跑满") {
		t.Fatalf("空闲轮询不应消耗批数额度，错误 %q 却报跑满批数", err)
	}
	if !strings.HasPrefix(err.Error(), "等不到") {
		t.Fatalf("错误 %q 应说明等不到", err)
	}
}

// TestDrainRequeuedCallbacksHitBatchLimit 确认每批都有回调、且回调立即再排队时，
// 到 drainBatchLimit 批就报批数上限，而不是拖到 deadline。
func TestDrainRequeuedCallbacksHitBatchLimit(t *testing.T) {
	h := &harness{wake: make(chan struct{}, 1)}
	var requeue func()
	requeue = func() { h.post(requeue) }
	h.post(requeue)
	start := time.Now()
	err := h.drainWithin("永不满足的条件", func() bool { return false }, 5*time.Second)
	if err == nil {
		t.Fatal("回调一直排队时 drainWithin 应报批数上限")
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("跑满 %d 批", drainBatchLimit)) {
		t.Fatalf("错误 %q 应说明跑满 %d 批", err, drainBatchLimit)
	}
	if strings.Contains(err.Error(), "超过等待上限") {
		t.Fatalf("错误 %q 应是批数上限而不是 deadline", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("等了 %v 才失败，批数上限没有生效", elapsed)
	}
}

// TestDrainRequeuedCallbacksHitDeadline 确认回调自己反复排队时按 deadline 失败，
// 而不是先跑满 1000 批（那样忙等会绕过真实时钟上限）。
func TestDrainRequeuedCallbacksHitDeadline(t *testing.T) {
	h := &harness{wake: make(chan struct{}, 1)}
	var requeue func()
	requeue = func() {
		time.Sleep(time.Millisecond)
		h.post(requeue)
	}
	h.post(requeue)
	const timeout = 50 * time.Millisecond
	start := time.Now()
	err := h.drainWithin("永不满足的条件", func() bool { return false }, timeout)
	if err == nil {
		t.Fatal("回调一直排队时 drainWithin 应报超时")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("等了 %v 才失败，deadline 没有生效", elapsed)
	}
	if !strings.Contains(err.Error(), "超过等待上限") {
		t.Fatalf("错误 %q 应说明超过等待上限", err)
	}
}

// shownText 先把下载进度、掉线这类跟普通字段走的提示对上，再出一帧把排着的底部提示交给窗口，
// 返回界面上第一条含 sub 的文字，没有时为空。
func (h *harness) shownText(sub string) string {
	touch()
	h.tt.Frame()
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, sub) {
			return s
		}
	}
	return ""
}

// failures 数底部正显示的失败提示：每条都带一个「关闭提示」钮。
// 先 touch：下载失败写在普通字段上，只出帧不会跑 downloadFeedback。
func (h *harness) failures() int {
	return h.failuresIn(zh)
}

func (h *harness) failuresIn(m locales.Messages) int {
	touch()
	h.tt.Frame()
	n := 0
	for _, s := range h.tt.Texts() {
		if s == m.LibraryCloseNotice() {
			n++
		}
	}
	return n
}

// typeKeys 像键盘一样一个字一帧地打。整串一次送入会赶在界面重建之前，
// 抓不到「打一个字输入框就被换掉、焦点丢失」。
func typeKeys(tt *ui.Tester, text string) {
	for _, r := range text {
		tt.Type(string(r))
		tt.Frame()
	}
}

func (h *harness) typeInto(label, text string) {
	h.t.Helper()
	if err := h.tt.Click(label); err != nil {
		h.t.Fatal(err)
	}
	typeKeys(h.tt, text)
}

func (h *harness) click(label string) {
	h.t.Helper()
	if err := h.tt.Click(label); err != nil {
		h.t.Fatalf("%v；界面文字 %q", err, h.tt.Texts())
	}
}

func (h *harness) connect() {
	h.typeInto(zh.AuthServerAddress(), h.url)
	h.click(zh.AuthConnect())
}

func (h *harness) login(password string) {
	h.typeInto(zh.AuthUsername(), apitest.Username)
	h.typeInto(zh.AuthPassword(), password)
	h.clickLoginButton()
}

// clickLoginButton 点登录页的「登录」按钮。这两个字先找到的是大标题，按钮在「换一个服务端」正上方。
func (h *harness) clickLoginButton() {
	h.t.Helper()
	r, ok := h.tt.Find(zh.AuthChangeServer())
	if !ok {
		h.t.Fatalf("不在登录页；界面文字 %q", h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y - 12 - 24}) // 中间隔 12，按钮高 48
}

// clickSettingControl 点设置里 name 那一行右边的控件。名称和控件常常同名（「退出登录」「开机时启动」），
// 先找到的是左边的名称；控件靠这一行最右边（内容铺满，右边留 shelfRight）。
func (h *harness) clickSettingControl(name string) {
	h.t.Helper()
	r, ok := h.tt.Find(name)
	if !ok {
		h.t.Fatalf("设置里没有 %q；界面文字 %q", name, h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: testerW - shelfRight - 20, Y: r.Y + 18})
	h.tt.Frame()
}

func (h *harness) openSettings(tab string) {
	h.t.Helper()
	h.click(zh.NavSettings())
	h.until("设置页", func() bool { return h.a.section == sectionSettings && h.tt.HasText(zh.NavSettingsTabs()) })
	// 已经在这一栏时，先找到的同名文字是页面大标题，压在拖动条下面点不到，不用再点
	if currentSettingsTab(h.a.settingsTab).label(zh) != tab {
		h.click(tab)
	}
	h.until(tab+"分栏", func() bool { return currentSettingsTab(h.a.settingsTab).label(zh) == tab })
}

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
	h.until("登录页", func() bool { return h.tt.HasText(zh.AuthLogin()) && h.a.screen == screenLogin })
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
	h.typeInto(zh.AuthUsername(), apitest.Username)
	h.typeInto(zh.AuthPassword(), "wrong")
	h.tt.Key(0, ui.KeyEnter)
	h.until("错误提示", func() bool { return h.tt.HasText(backend.ErrBadLogin.Error()) })
	if h.a.screen != screenLogin {
		t.Error("密码错了却离开了登录页")
	}
}

func TestNoLoginServerSkipsLogin(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabServer())
	if !h.tt.HasText(zh.SettingsServerNoAuth()) || h.tt.HasText(zh.SettingsServerSignOut()) {
		t.Error("无登录的服务端也显示了退出登录")
	}
}

func TestSavedLoginRestoresOnStart(t *testing.T) {
	first := newHarness(t, "UI_LOGIN", nil, "")
	s := suwayomi.NewSession(first.url, backend.AuthLogin, first.store, nil)
	if err := s.Login(context.Background(), apitest.Username, apitest.Password); err != nil {
		t.Fatal(err)
	}
	// 复用同一服务端与令牌模拟重启
	h := &harness{t: t, fake: first.fake, url: first.url, store: first.store, wake: make(chan struct{}, 1)}
	cfg := loadConfig(t.TempDir())
	cfg.Server = h.url
	h.a = newApp(cfg, h.store, h.post)
	h.a.offlineRoot = t.TempDir()
	t.Cleanup(func() { stopApp(h.a) })
	h.tt = newTesterAt(h.a.view, h.fake.Now)
	h.a.start()
	h.until("首页", func() bool {
		return h.a.section == sectionHome && h.tt.HasText(zh.HomeModuleContinue()) && h.tt.HasText("虚构作品 1")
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
	h.until("回到登录页", func() bool { return h.tt.HasText(zh.AuthExpired()) })
	if _, err := h.store.Load(); err == nil {
		t.Error("失效的令牌还留在本机")
	}
}

func TestReaderPaging(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Pages = 8
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 8") })
	if !h.tt.HasText("虚构作品 2 · 第 1 话") {
		t.Errorf("没有打开第 1 话：%q", h.tt.Texts())
	}
	r := h.a.reader
	h.until("预载", func() bool { return r.pages[0].image != nil && r.pages[preloadDefault].image != nil })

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
	h.until("回到详情", func() bool { return h.a.screen == screenMain && h.tt.HasText(zh.DetailBackToLibrary()) })
}

// 令牌按服务端分槽：换去 B 时 A 的令牌不发给 B，切回 A 时不用重新登录。
func TestSwitchingServerKeepsEachToken(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	ring := &backend.MemoryKeyring{}
	h.a.keys = ring
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })

	other := apitest.New("UI_LOGIN")
	srv := httptest.NewServer(other)
	defer srv.Close()
	h.openSettings(zh.SettingsTabServer())
	h.clickSettingControl(zh.SettingsServerChange())
	h.until("地址页", func() bool { return h.a.screen == screenConnect })
	h.a.server = srv.URL
	h.click(zh.AuthConnect())
	h.until("B 的登录页", func() bool { return h.a.screen == screenLogin && h.a.cfg.Server == srv.URL })
	if n := other.Refreshes(); n != 0 {
		t.Errorf("把 A 的令牌拿去 B 续期了 %d 次", n)
	}

	h.click(zh.AuthChangeServer())
	h.until("地址页", func() bool { return h.a.screen == screenConnect })
	h.a.server = h.url
	h.click(zh.AuthConnect())
	h.until("切回 A 不用登录", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
}

func TestEmptyChapterDoesNotCrash(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Pages = 0
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("提示", func() bool { return h.tt.HasText(zh.ReaderNoPages()) })
	if h.a.screen != screenMain {
		t.Error("没有页面也进了阅读器")
	}
}

func TestReaderBarHidesWhenIdle(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText(zh.ReaderBack()) })
	h.tt.Advance(barIdle + time.Second)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("鼠标不动，顶栏没有隐藏")
	}
	h.tt.MoveTo(ui.Point{X: 500, Y: 400})
	h.tt.Frame()
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("鼠标在画面中间移动，顶栏出来了")
	}
	viewH := h.a.reader.viewH
	for _, y := range []float32{barWake - 1, viewH - barWake + 1} {
		h.tt.MoveTo(ui.Point{X: 500, Y: y})
		if !h.tt.HasText(zh.ReaderBack()) {
			t.Errorf("鼠标移到边缘（y=%v），顶栏没有出来", y)
		}
		h.tt.Advance(barIdle / 2)
		if !h.tt.HasText(zh.ReaderBack()) {
			t.Error("顶栏出来后很快又消失了")
		}
		h.tt.Advance(barIdle)
		if h.tt.HasText(zh.ReaderBack()) {
			t.Error("鼠标停在边缘不动，顶栏没有隐藏")
		}
	}
}

func TestReaderShowsPageErrorAndRetries(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetBadPages(map[int]bool{0: true})
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("失败提示", func() bool { return h.tt.HasText(zh.ReaderPageLoadFailed()) })
	if !h.tt.HasText(zh.ReaderImageDecodeFailed("text/plain; charset=utf-8", 15, "")) && !strings.Contains(strings.Join(h.tt.Texts(), " "), "text/plain") {
		t.Errorf("失败原因没写出实际格式：%q", h.tt.Texts())
	}
	h.fake.SetBadPages(nil)
	h.click(zh.ReaderRetry())
	h.until("重试后显示", func() bool { return h.a.reader.pages[0].image != nil && !h.tt.HasText(zh.ReaderPageLoadFailed()) })
}

func TestSidebarSwitchesSections(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click(zh.NavUpdates())
	h.until("更新页", func() bool { return h.tt.HasText(zh.UpdatesCheck()) })
	h.click(zh.NavSettings())
	h.until("设置页", func() bool { return h.tt.HasText(zh.SettingsStartAtLogin()) })
	h.click(zh.SettingsTabLibrary())
	h.until("书库分栏", func() bool { return h.tt.HasText(zh.SettingsNewCategoryName()) })
	if h.a.section != sectionSettings {
		t.Fatalf("点设置里的「书库」分栏离开了设置：%q", h.a.section)
	}
	h.click(zh.SettingsActionBack())
	h.until("回到更新页", func() bool { return h.a.section == sectionUpdate && h.tt.HasText(zh.UpdatesCheck()) })
}

func TestSettingsBackKeys(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	for _, back := range []struct {
		name string
		mods ui.Modifiers
		key  ui.Key
	}{{"Esc", 0, ui.KeyEscape}, {"鼠标侧键", 0, ui.KeyBack}, {backKeyName, backMods, backKey}} {
		// 已在更新页时先找到的「更新」是大标题，压在拖动条下面点不到
		if h.a.section != sectionUpdate {
			h.click(zh.NavUpdates())
		}
		h.until("更新页", func() bool { return h.tt.HasText(zh.UpdatesCheck()) })
		h.openSettings(zh.SettingsTabLook())
		h.tt.Key(back.mods, back.key)
		h.until(back.name+"回到更新页", func() bool { return h.a.section == sectionUpdate })
	}
	h.click(zh.NavLibrary())
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.openSettings(zh.SettingsTabRead())
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.shownDetail() != nil })
}

func TestSignOutNeedsConfirm(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabServer())
	h.clickSettingControl(zh.SettingsServerSignOut())
	h.until("确认", func() bool { return h.tt.HasText(zh.SettingsServerConfirmSignOut()) })
	h.click(zh.CommonCancel())
	h.until("取消后", func() bool {
		return h.tt.HasText(zh.SettingsServerSignOut()) && !h.tt.HasText(zh.SettingsServerConfirmSignOut())
	})
	h.clickSettingControl(zh.SettingsServerSignOut())
	h.click(zh.SettingsTabAbout())
	h.click(zh.SettingsTabServer())
	h.until("换分栏后", func() bool {
		return h.tt.HasText(zh.SettingsServerSignOut()) && !h.tt.HasText(zh.SettingsServerConfirmSignOut())
	})
	if h.a.screen != screenMain {
		t.Fatal("没确认就退出了")
	}
	if _, err := h.store.Load(); err != nil {
		t.Fatalf("没确认就删了登录凭据：%v", err)
	}
	h.clickSettingControl(zh.SettingsServerSignOut())
	h.click(zh.SettingsServerConfirmSignOut())
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	if _, err := h.store.Load(); err == nil {
		t.Error("退出登录后凭据还在")
	}
}

func TestReaderReturnsToSection(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.click(zh.ReaderBack())
	h.until("回到详情", func() bool { return h.a.screen == screenMain && h.tt.HasText(zh.DetailBackToLibrary()) })
	if h.a.section != sectionLib {
		t.Errorf("返回后停在 %q", h.a.section)
	}
	// 从阅读器回来的第一帧还点不到「返回书库」（详情页整页是列表，可能是行位置下一帧才定），多走一帧
	h.tt.Frame()
	h.click(zh.DetailBackToLibrary())
	h.until("回到书库", func() bool { return h.a.detail == nil && h.tt.HasText("虚构作品 3") })
}

func TestDetailContinuesWhereLeftOff(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	h.connect()
	// 假书库第 1 部：第 1 话读完，第 2 话读到第 3 页，第 3 话没读
	h.openReader("虚构作品 1", zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话"))
	h.until("从第 3 页接着看", func() bool { return h.a.screen == screenReader && h.tt.HasText("3 / 5") })
	if !h.tt.HasText("虚构作品 1 · 第 2 话") {
		t.Errorf("打开的不是第 2 话：%q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	// 简介三行放不下才有「更多」，要排过一次版才知道
	h.until("回到详情", func() bool { return h.a.screen == screenMain && h.tt.HasText(zh.DetailDescriptionMore()) })
	for _, want := range []string{
		"第 3 话",
		zh.DetailChapterRowProgress("第 2 话", zh.DetailPageProgressUnknownTotal(3)),
		zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()),
		zh.DetailChapterSummary(3, 2),
		"乙作者",
		zh.DetailCategoryWithStatus(zh.DetailStatusOngoing()),
		zh.LibraryGenreFantasy(),
		zh.LibraryGenreSliceOfLife(),
		zh.DetailFrom(),
	} {
		if !h.tt.HasText(want) {
			t.Errorf("详情页没有 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	h.tt.Frame() // 「更多」在正文排版后的下一帧才排好
	h.click(zh.DetailDescriptionMore())
	h.until("简介面板", func() bool { return h.tt.HasText(zh.DetailCloseDescription()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Esc 关面板", func() bool { return !h.tt.HasText(zh.DetailCloseDescription()) })
	if h.a.detail == nil {
		t.Fatal("Esc 关面板时把详情页也关了")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("Esc 回到书库", func() bool { return h.a.detail == nil })
}

func TestSettingsAreSaved(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	var got []string
	h.a.setAppearance = func(s mygo.ThemeSource) { got = append(got, string(s)) }
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabRead())
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsPageDirection(), zh.SettingsRightToLeft()), zh.SettingsLeftToRight())
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.SettingsReadingModePaged()), zh.SettingsReadingModeStrip())
	h.until("长条", func() bool { return h.tt.HasText(zh.SettingsPageDirectionHintStrip()) })
	h.click(zh.SettingsPickerAria(zh.SettingsPageDirection(), zh.SettingsLeftToRight()))
	h.tt.Frame()
	if h.a.menus["pick-settings-page-direction"] != nil || h.a.cfg.Reading != "strip" || h.a.cfg.PagedDir != "ltr" {
		t.Errorf("长条时点开了翻页方向：阅读 %q 方向 %q", h.a.cfg.Reading, h.a.cfg.PagedDir)
	}
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.SettingsReadingModeStrip()), zh.SettingsReadingModePaged())
	h.until("回到分页", func() bool { return h.a.cfg.Reading == "ltr" })
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.SettingsReadingModePaged()), zh.SettingsReadingModeStrip())
	h.openSettings(zh.SettingsTabLook())
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsAppearance(), zh.SettingsAppearanceSystem()), zh.SettingsAppearanceDark())
	h.openSettings(zh.SettingsTabGeneral())
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsChangeWindowClose(), zh.SettingsCloseToTray()), zh.SettingsCloseQuit())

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

func (h *harness) search(text string) {
	h.t.Helper()
	h.click(zh.LibrarySearch())
	h.tt.Key(ui.Cmd, ui.KeyA)
	typeKeys(h.tt, text)
}

func shownTitles(h *harness) []string { return titles(h.a.visible) }

func TestLibraryCategoriesAndSearch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 12
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 12 })
	// 假书库：编号 %3 是分类（0 没分类归默认），%4 是未读数
	following := zh.LibraryCategoryTab(4, "在追")
	completed := zh.LibraryCategoryTab(4, "完结")
	for _, tab := range []string{zh.LibraryAllTab(12), zh.LibraryCategoryTab(4, zh.LibraryDefaultCategory()), following, completed} {
		if !h.tt.HasText(tab) {
			t.Errorf("没有分类 %q；界面文字 %q", tab, h.tt.Texts())
		}
	}
	if !h.tt.HasText(zh.LibraryUnreadChapters(3)) {
		t.Error("书名下面没有显示未读数")
	}
	h.click(following)
	h.until("在追", func() bool { return len(h.a.visible) == 4 })
	for _, m := range h.a.visible {
		if m.id%3 != 1 {
			t.Errorf("在追里出现了 %s", m.title)
		}
	}
	h.click(zh.LibraryAllTab(12))
	h.until("全部", func() bool { return len(h.a.visible) == 12 })
	h.search("乙作者")
	h.until("搜作者", func() bool { return len(h.a.visible) == 4 })
	h.search("没有这部")
	h.until("没结果", func() bool { return h.tt.HasText(zh.LibraryNoMatch()) })
	// 没结果时切分类会把列表滚回顶，不能因为上一帧是空的就崩
	h.search("虚构")
	h.click(following)
	h.until("切到在追", func() bool { return len(h.a.visible) == 4 })
	h.search("没有这部")
	h.until("又没结果", func() bool { return len(h.a.visible) == 0 })
	h.click(completed)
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
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 12
	h.connect()
	h.until("书库", func() bool { return len(h.a.visible) == 12 })
	// 默认最近更新、降序：假书库编号越小越近更新
	if got := shownTitles(h)[:3]; !slices.Equal(got, []string{"虚构作品 1", "虚构作品 2", "虚构作品 3"}) {
		t.Errorf("默认排序开头是 %q", got)
	}
	h.click(zh.LibrarySort())
	h.click(zh.LibrarySortTitle())
	h.until("按书名", func() bool { return h.a.shelf.sort == "title" })
	h.tt.Frame()
	if got := shownTitles(h)[:3]; !slices.Equal(got, []string{"虚构作品 1", "虚构作品 2", "虚构作品 3"}) {
		t.Errorf("按书名升序开头是 %q（应按数字排，2 在 10 前）", got)
	}
	h.click(zh.LibrarySort())
	h.click(zh.LibrarySortDescending())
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
	h.a.shelfScrollTo(199, style.End)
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
	h.typeInto(zh.AuthUsername(), apitest.Username)
	h.typeInto(zh.AuthPassword(), "wrong")
	h.tt.Key(0, ui.KeyEnter)
	h.until("错误提示", func() bool { return h.tt.HasText(backend.ErrBadLogin.Error()) && !h.a.busy })
	h.tt.Frame()
	typeKeys(h.tt, apitest.Password)
	h.tt.Key(0, ui.KeyEnter)
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
}

// 在登录页填了用户名和密码却没提交就换服务端：表单要清空，旧凭据不能带到新服务端的登录里。
func TestChangeServerClearsLoginForm(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.typeInto(zh.AuthUsername(), apitest.Username)
	h.typeInto(zh.AuthPassword(), "只属于旧服务端的密码")
	h.click(zh.AuthChangeServer())
	h.until("连接页", func() bool { return h.a.screen == screenConnect })
	if h.a.username != "" || h.a.password != "" {
		t.Fatalf("换服务端后登录表单还留着：用户名 %q，密码非空 %v", h.a.username, h.a.password != "")
	}
}

// 书库里打的搜索词和选的分类属于上一个会话：退出登录后再登录（可能是另一个人）不能还留在搜索框里、
// 还按旧服务端的分类号筛书库。
func TestSignOutClearsShelfQueryAndCategory(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("书库", func() bool { return len(h.a.visible) == 3 })
	act(func() { h.a.shelf.query, h.a.shelf.category = "只属于上一个人的搜索", 2 })()
	h.tt.Frame()

	act(func() { h.a.signOut() })()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	act(func() { h.a.username = "" })()
	h.login(apitest.Password)
	h.until("进主界面", func() bool { return h.a.screen == screenMain && h.a.libraryLoaded })
	h.settle()
	if h.a.shelf.query != "" || h.a.shelf.category != allCategories {
		t.Fatalf("换会话后书库还留着旧的搜索 %q、分类 %d", h.a.shelf.query, h.a.shelf.category)
	}
	if got := visibleIDs(h); len(got) != 3 {
		t.Fatalf("换会话后书库只显示 %v", got)
	}
}

// gql 是测试里直接发 Suwayomi 请求用的会话；连的不是 Suwayomi 时为 nil。
func (a *app) gql() *suwayomi.Session {
	s, _ := a.conn.(*suwayomi.Session)
	return s
}

// suwayomiAccount 是假服务端在 addr 上的那个账号。
func suwayomiAccount(addr string) backend.Account {
	return backend.AccountOf(backend.SuwayomiAt(addr), apitest.UserID)
}

// owner 是连着假服务端时本机数据所属的账号。
func (h *harness) owner() backend.Account { return suwayomiAccount(h.url) }

type signOutKeepsToken struct{ backend.Conn }

func (c signOutKeepsToken) SignOut() error {
	c.Conn.SignOut()
	return errors.New("拒绝访问")
}

// 本机令牌删不掉时照样退出，但登录页要说清下次启动可能又自动登录上。
func TestSignOutReportsTokenKept(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	h.login(apitest.Password)
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.post(func() { h.a.conn = signOutKeepsToken{h.a.conn} })
	h.openSettings(zh.SettingsTabServer())
	h.clickSettingControl(zh.SettingsServerSignOut())
	h.click(zh.SettingsServerConfirmSignOut())
	h.until("登录页", func() bool { return h.a.screen == screenLogin })
	if want := zh.AuthSignOutTokenKept("拒绝访问"); !h.tt.HasText(want) {
		t.Errorf("登录页没有说令牌没删掉；界面文字 %q", h.tt.Texts())
	}
}

func TestOfflineRootDefault(t *testing.T) {
	userData := t.TempDir()
	got := offlineRoot(&config{}, false, userData)
	if runtime.GOOS == "darwin" {
		// ~/Library/Caches 会被系统清掉，待回传的进度不能放那里
		if got != userData {
			t.Errorf("默认离线位置是 %q，应在应用数据目录 %q", got, userData)
		}
	} else if got != cacheRoot() {
		t.Errorf("默认离线位置是 %q，应与缓存目录 %q 相同", got, cacheRoot())
	}
	picked := t.TempDir()
	if got := offlineRoot(&config{OfflineDir: picked}, false, userData); got != picked {
		t.Errorf("用户选的位置是 %q，实际用 %q", picked, got)
	}
}

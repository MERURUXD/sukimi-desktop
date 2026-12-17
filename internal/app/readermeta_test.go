package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestLayoutMetaMatchesWeb(t *testing.T) {
	cases := []struct {
		l    layout
		mode string
	}{
		{layout{mode: "rtl", dir: "rtl"}, "single"},
		{layout{mode: "ltr", dir: "ltr", twoUp: true}, "double"},
		{layout{mode: "strip", dir: "rtl", gap: true}, "vertical"},
		{layout{mode: "strip", dir: "ltr"}, "webtoon"},
	}
	for _, tc := range cases {
		tc.l.fit = "width"
		f := tc.l.fields()
		if f["mode"] != tc.mode || f["dir"] != tc.l.dir || f["fit"] != "width" {
			t.Errorf("%+v 换成网页版的说法不对：%v", tc.l, f)
		}
		meta := map[string]string{"sukimi.reader.mode": f["mode"], "sukimi.reader.dir": f["dir"], "sukimi.reader.fit": f["fit"]}
		if got := (layout{mode: "rtl", dir: "rtl", fit: "screen"}).withMeta(meta, false); got != tc.l {
			t.Errorf("从元数据 %v 读回来是 %+v，应为 %+v", meta, got, tc.l)
		}
	}
	def := layout{mode: "rtl", dir: "rtl", fit: "screen"}
	if got := def.withMeta(map[string]string{"sukimi.reader.mode": "manga", "sukimi.reader.fit": ""}, false); got != def {
		t.Errorf("认不出的值该忽略：%+v", got)
	}
	both := map[string]string{"sukimi.reader.mode": "webtoon", "sukimi.reader.desktop.mode": "double"}
	if got := def.withMeta(both, true); got.mode != "rtl" || !got.twoUp {
		t.Errorf("只对电脑生效时电脑自己的键优先：%+v", got)
	}
	if got := def.withMeta(both, false); got.mode != "strip" {
		t.Errorf("没开只对电脑生效时不看电脑的键：%+v", got)
	}
	if got := def.withMeta(map[string]string{"sukimi.reader.dir": "ltr"}, true); got.mode != "ltr" {
		t.Errorf("电脑没写过的键沿用通用键：%+v", got)
	}
}

func TestRememberedLayoutOpensPerManga(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	h.a.cfg.Reading, h.a.cfg.ReaderGap = "ltr", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	if r := h.a.reader; r.d.m.id != 2 || r.mode != "strip" || r.gap {
		t.Fatalf("这部作品记着无缝长条，打开却是 %+v", r.layout)
	}
	if h.a.cfg.Reading != "ltr" || !h.a.cfg.ReaderGap {
		t.Error("打开作品不该改全局默认")
	}
}

func TestReaderChangeWritesOnlyThatField(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	act(func() { h.a.setDouble(true) })()
	h.until("写进这部作品", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.mode"] == "double" })
	if got := h.fake.MangaMeta(2); len(got) != 1 {
		t.Errorf("只该写改了的那一项：%v", got)
	}
	if h.a.cfg.ReaderDouble || savedConfig(h).ReaderDouble {
		t.Error("按作品记住时不改全局默认")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	h.settle()
	act(h.a.closeDetail)()
	h.settle()
	h.openReader("虚构作品 3", zh.DetailChapterRowProgress("第 1 话", zh.DetailPageProgressUnknownTotal(3)))
	h.until("别的作品", func() bool { return h.a.screen == screenReader && h.a.reader.d.m.id == 3 })
	if h.a.reader.twoUp {
		t.Error("别的作品该沿用默认的单页")
	}
}

func TestRememberOffChangesDefaults(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading, h.a.cfg.ReaderRemember = "rtl", "off"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setDouble(true) })()
	h.until("双页", func() bool { return h.a.reader.twoUp })
	if !savedConfig(h).ReaderDouble {
		t.Error("不按作品记住时改的是全局默认")
	}
	if n := h.fake.Requests("SetReaderMeta") + h.fake.Requests("ReaderMangaMeta"); n != 0 {
		t.Errorf("不按作品记住时不该读写作品元数据：%d 次", n)
	}
}

func TestPerDeviceWritesDesktopKey(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.fit", "height")
	h.fake.SetMangaMeta(2, "sukimi.reader.desktop.fit", "width")
	h.a.cfg.Reading, h.a.cfg.ReaderPerDevice = "rtl", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	if h.a.reader.fit != "width" {
		t.Errorf("电脑自己的键优先：%q", h.a.reader.fit)
	}
	act(func() { h.a.setFit("original") })()
	h.until("写进电脑的键", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.desktop.fit"] == "original" })
	if got := h.fake.MangaMeta(2)["sukimi.reader.fit"]; got != "height" {
		t.Errorf("通用键不该动：%q", got)
	}
}

func TestQuickChangesLandInOrder(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	entered, release := bookmarkRequestGate(t, h, "SetReaderMeta")
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("width") })()
	<-entered // 第一次写入卡在服务端
	act(func() { h.a.setFit("height") })()
	act(func() { h.a.setFit("original") })()
	act(func() { h.a.setFit("width") })()
	release()
	h.until("写完", func() bool { return !h.a.metaWrites.busy() })
	if got := h.fake.MangaMeta(2)["sukimi.reader.fit"]; got != "width" {
		t.Errorf("服务端该停在最后一次的值：%q", got)
	}
	if n := h.fake.Requests("SetReaderMeta"); n != 2 {
		t.Errorf("在途时又改了三次，只该再补写一次：共 %d 次", n)
	}
}

func TestReopenWhileWriteInFlightKeepsNewValue(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	entered, release := bookmarkRequestGate(t, h, "SetReaderMeta")
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setMode("strip") })()
	<-entered
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	h.settle()
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("又进阅读器", func() bool { return h.a.screen == screenReader })
	if h.a.reader.mode != "strip" {
		t.Errorf("还没写上的改动也该算数：%q", h.a.reader.mode)
	}
	release()
	h.until("写完", func() bool { return !h.a.metaWrites.busy() })
}

func TestLayoutWriteFailureKeepsReading(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.fake.SetFailWrites(true)
	act(func() { h.a.setDouble(true) })()
	h.until("提示没存上", func() bool { return strings.Contains(h.a.reader.notice, zh.ReaderLayoutSaveFailed("")) })
	if !h.a.reader.twoUp || h.a.metaWrites.busy() {
		t.Error("写失败时照新的看，队列清空")
	}
}

func TestLayoutReadFailureStillOpens(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct{ OperationName string }
		json.Unmarshal(body, &req)
		if req.OperationName == "ReaderMangaMeta" {
			w.Write([]byte(`{"errors":[{"message":"取不到（测试）"}],"data":null}`))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("照样打开", func() bool { return h.a.screen == screenReader })
	if h.a.reader.mode != "ltr" {
		t.Errorf("取不到时用默认：%q", h.a.reader.mode)
	}
}

func TestSessionResetDropsQueuedLayout(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	entered, release := bookmarkRequestGate(t, h, "SetReaderMeta")
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	act(func() { h.a.setFit("width") })()
	<-entered
	act(func() { h.a.setFit("height") })() // 排在后面
	h.a.signOut()
	release()
	h.until("在途的那次回来", func() bool { return h.fake.MangaMeta(2)["sukimi.reader.fit"] == "width" })
	h.settle()
	if n := h.fake.Requests("SetReaderMeta"); n != 1 || h.a.metaWrites.busy() {
		t.Errorf("换账号后排着的不该再发：%d 次", n)
	}
}

func TestOfflineLayoutStaysLocal(t *testing.T) {
	a := &app{cfg: &config{Reading: "rtl"}}
	d := &detail{m: &manga{id: 2}}
	if l := a.readerLayout(d); l.mode != "rtl" {
		t.Fatalf("没连服务端用默认：%+v", l)
	}
}

// opGate 拦住指定操作，arm 之后来的请求卡住，直到 release
type opGate struct {
	mu      sync.Mutex
	armed   map[string]chan struct{}
	entered chan string
}

func gateOps(t *testing.T, h *harness) *opGate {
	t.Helper()
	g := &opGate{armed: map[string]chan struct{}{}, entered: make(chan string, 10)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct{ OperationName string }
		json.Unmarshal(body, &req)
		g.mu.Lock()
		hold := g.armed[req.OperationName]
		g.mu.Unlock()
		if hold != nil {
			g.entered <- req.OperationName
			<-hold
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		g.mu.Lock()
		for op, c := range g.armed {
			close(c)
			delete(g.armed, op)
		}
		g.mu.Unlock()
		srv.Close()
	})
	h.url = srv.URL
	return g
}

func (g *opGate) arm(op string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed[op] = make(chan struct{})
}

func (g *opGate) release(op string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c := g.armed[op]; c != nil {
		close(c)
		delete(g.armed, op)
	}
}

func (g *opGate) wait(t *testing.T, op string) {
	t.Helper()
	select {
	case got := <-g.entered:
		if got != op {
			t.Fatalf("先卡住的是 %s，不是 %s", got, op)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("等不到 %s", op)
	}
}

func TestRememberOffMidReadKeepsDefaults(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.fake.SetMangaMeta(2, "sukimi.reader.mode", "webtoon")
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("按作品打开成长条", func() bool { return h.a.screen == screenReader && h.a.reader.mode == "strip" })
	act(func() { h.a.setRemember(false) })()
	if h.a.reader.mode != "rtl" {
		t.Errorf("关掉记住后该换回默认：%q", h.a.reader.mode)
	}
	act(func() { h.a.setFit("width") })()
	if got := savedConfig(h); got.Reading != "rtl" || got.ReaderFit != "width" {
		t.Errorf("只该改缩放的默认，阅读方式不该被这部作品带走：%q %q", got.Reading, got.ReaderFit)
	}
}

// 打开途中才写完的改动：查元数据时还没写上、页面列表回来前写完，照样按新的打开
func TestWriteSettlingDuringOpenStillApplies(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	g.arm("SetReaderMeta")
	act(func() { h.a.setFit("width") })()
	g.wait(t, "SetReaderMeta")
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	h.settle()
	g.arm("ChapterPages")
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	g.wait(t, "ChapterPages") // 元数据已查回旧值
	g.release("SetReaderMeta")
	h.until("写完", func() bool { return !h.a.metaWrites.busy() })
	g.release("ChapterPages")
	h.until("又进阅读器", func() bool { return h.a.screen == screenReader })
	if h.a.reader.fit != "width" {
		t.Errorf("打开途中写完的改动被旧结果盖掉：%q", h.a.reader.fit)
	}
}

func TestQuitWaitsForLayoutWrite(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	g.arm("SetReaderMeta")
	act(func() { h.a.setFit("width") })()
	g.wait(t, "SetReaderMeta")
	quits := 0
	h.a.shell.quit = func() { quits++ }
	if h.a.readyToQuit() {
		t.Fatal("阅读方式还没写完就退出")
	}
	g.release("SetReaderMeta")
	h.until("写完后退出", func() bool { return quits == 1 })
	if h.fake.MangaMeta(2)["sukimi.reader.fit"] != "width" {
		t.Error("退出前没写上")
	}
}

func TestRememberShots(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	h.until("面板", func() bool { return h.tt.HasText(zh.ReaderDoublePage()) })
	r, _ := h.tt.Find(zh.ReaderDoublePage())
	h.tt.Wheel(ui.Point{X: r.X, Y: r.Y}, 0, 250, false, 0)
	saveShot(t, h, "remember-panel.png")
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	act(h.a.leaveReader)()
	h.settle()
	h.openSettings(zh.SettingsTabRead())
	saveShot(t, h, "remember-settings.png")
}

// 服务端连不上时，作品设置查不回来也不卡着：页面列表到了等一小会儿就按记着的打开
func TestLayoutLookupDoesNotHoldOpening(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	g := gateOps(t, h)
	h.a.cfg.Reading = "ltr"
	h.connect()
	g.arm("ReaderMangaMeta") // 一直不回
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	if err := h.drainWithin("作品设置返回前打开阅读器", func() bool {
		return h.a.screen == screenReader && len(h.a.reader.pages) > 0
	}, time.Second); err != nil {
		t.Fatal(err)
	}
	if h.a.reader.mode != "ltr" {
		t.Errorf("查不回来时用默认：%q", h.a.reader.mode)
	}
}

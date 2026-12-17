package app

import (
	"bytes"
	"encoding/json"
	"github.com/egoist/mygo/ui"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func extensionHarness(t *testing.T) *harness {
	t.Helper()
	h := browseHarness(t)
	h.openExtensions()
	return h
}

func extensionProxy(h *harness, intercept func(string, map[string]any, http.ResponseWriter) bool) {
	h.t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(body, &req)
		if intercept(req.OperationName, req.Variables, w) {
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.fake.ServeHTTP(w, r)
	}))
	h.t.Cleanup(srv.Close)
	h.a.conn = suwayomi.NewSession(srv.URL, backend.AuthNone, h.store, nil)
}

func extensionDone(h *harness) {
	h.t.Helper()
	h.until("扩展操作完成", func() bool { return h.a.browse.extAction == "" })
}

func extensionFind(t *testing.T, b *browse, pkg string) extension {
	t.Helper()
	for _, e := range b.exts {
		if e.pkg == pkg {
			return e
		}
	}
	t.Fatalf("找不到扩展 %s", pkg)
	return extension{}
}

func TestExtensionInstallUpdateUninstall(t *testing.T) {
	h := extensionHarness(t)
	b := h.a.browse
	act(func() { b.query = "星砂漫画" })()
	h.tt.Frame()
	h.click(zh.BrowseActionInstallNamed("星砂漫画"))
	extensionDone(h)
	if !extensionFind(t, b, "fake.xingsha").installed || !slices.Contains(browseShown(h), "#"+zh.BrowseGroupInstalled()) {
		t.Fatal("安装后没有进入已安装分组")
	}
	if !slices.ContainsFunc(b.sources, func(s source) bool { return s.name == "星砂漫画" }) {
		t.Fatal("安装后没有刷新图源")
	}
	h.tt.Frame()
	r, ok := h.tt.Find("星砂漫画")
	if !ok {
		t.Fatal("找不到扩展行")
	}
	h.tt.MoveTo(ui.Point{X: r.X + 10, Y: r.Y + 10})
	h.tt.Frame()
	h.click(zh.BrowseActionUninstallNamed("星砂漫画"))
	extensionDone(h)
	if extensionFind(t, b, "fake.xingsha").installed || slices.ContainsFunc(b.sources, func(s source) bool { return s.name == "星砂漫画" }) {
		t.Fatal("卸载后扩展或图源状态没有更新")
	}
	act(func() { b.query = "青空漫画" })()
	h.tt.Frame()
	h.click(zh.BrowseActionUpdateNamed("青空漫画"))
	extensionDone(h)
	e := extensionFind(t, b, "fake.qingkong")
	if e.update || e.version == "1.4.12" || b.updates() != 1 {
		t.Fatalf("更新后状态错误 %+v，角标 %d", e, b.updates())
	}
	for _, s := range b.sources {
		if s.ext == e.name && s.version != e.version {
			t.Fatal("图源的扩展版本没有刷新")
		}
	}
}

func TestExtensionUpgradeAllIgnoresFiltersAndUninstalled(t *testing.T) {
	h := extensionHarness(t)
	b := h.a.browse
	for i := range b.exts {
		if b.exts[i].pkg == "fake.xingsha" {
			b.exts[i].update = true
		}
	}
	h.fake.SetExtension(apitest.Extension{Pkg: "fake.xingsha", Name: "星砂漫画", Lang: "zh", Version: "1.0.1", Update: true})
	b.query = "青空漫画"
	h.tt.Frame()
	h.a.upgradeExtensions()
	extensionDone(h)
	if b.updates() != 0 || extensionFind(t, b, "fake.harbor").update {
		t.Fatal("全部更新被搜索筛选限制了")
	}
	if e := extensionFind(t, b, "fake.xingsha"); e.installed || !e.update {
		t.Fatal("全部更新包含了未安装的扩展")
	}
	if h.fake.Requests("UpgradeExtensions") != 1 {
		t.Fatal("没有使用一次批量更新请求")
	}
}

func TestExtensionUninstallWhileUpdateAvailable(t *testing.T) {
	h := extensionHarness(t)
	b := h.a.browse
	b.query = "青空漫画"
	h.tt.Frame()
	r, ok := h.tt.Find("青空漫画")
	if !ok {
		t.Fatal("找不到扩展行")
	}
	h.tt.MoveTo(ui.Point{X: r.X + 10, Y: r.Y + 10})
	h.tt.Frame()
	h.click(zh.BrowseActionUninstallNamed("青空漫画"))
	extensionDone(h)
	if e := extensionFind(t, b, "fake.qingkong"); e.installed || e.update || b.updates() != 1 {
		t.Fatalf("卸载后仍显示已安装或有更新 %+v", e)
	}
	if slices.ContainsFunc(b.sources, func(s source) bool { return s.name == "青空漫画" }) {
		t.Fatal("卸载后仍列出扩展的图源")
	}
}

func TestExtensionWriteFailureCanRetry(t *testing.T) {
	h := extensionHarness(t)
	var failOnce sync.Once
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "ChangeExtension" {
			return false
		}
		reject := false
		failOnce.Do(func() { reject = true })
		if reject {
			_, _ = io.WriteString(w, `{"errors":[{"message":"安装失败（测试）"}],"data":null}`)
		}
		return reject
	})
	b := h.a.browse
	b.query = "星砂漫画"
	h.tt.Frame()
	h.click(zh.BrowseActionInstallNamed("星砂漫画"))
	extensionDone(h)
	if extensionFind(t, b, "fake.xingsha").installed || !h.tt.HasText(zh.BrowseExtensionFailed(string(extensionInstall), "")) {
		t.Fatal("安装失败没有保留可安装状态或错误提示")
	}
	h.click(zh.BrowseActionInstallNamed("星砂漫画"))
	extensionDone(h)
	if !extensionFind(t, b, "fake.xingsha").installed || b.actionStatus.text(zh) != zh.BrowseExtensionDone(string(extensionInstall)) {
		t.Fatal("安装失败后不能重试")
	}
}

func TestExtensionUninstallAllowsRemovedRecordPayload(t *testing.T) {
	h := extensionHarness(t)
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "ChangeExtension" {
			return false
		}
		h.fake.SetExtension(apitest.Extension{Pkg: "fake.zhulin", Name: "竹林书屋", Lang: "zh", Version: "1.2.0"})
		_, _ = io.WriteString(w, `{"data":{"updateExtension":{"extension":null}}}`)
		return true
	})
	h.a.changeExtension("fake.zhulin", extensionUninstall)
	extensionDone(h)
	if h.a.browse.actionStatus.text(zh) != zh.BrowseExtensionDone(string(extensionUninstall)) || extensionFind(t, h.a.browse, "fake.zhulin").installed {
		t.Fatalf("卸载后空扩展被当成失败 %q", h.a.browse.actionStatus.text(zh))
	}
}

func TestExtensionBusyRejectsDuplicate(t *testing.T) {
	h := extensionHarness(t)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	extensionProxy(h, func(op string, _ map[string]any, _ http.ResponseWriter) bool {
		if op == "ChangeExtension" {
			close(started)
			<-release
		}
		return false
	})
	defer finish()
	h.a.changeExtension("fake.qingkong", extensionUpdate)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("扩展请求没有发出")
	}
	h.a.changeExtension("fake.qingkong", extensionUpdate)
	h.a.changeExtension("fake.xingsha", extensionInstall)
	h.a.upgradeExtensions()
	if h.a.browse.extAction != extensionUpdate {
		t.Fatal("忙状态丢失")
	}
	// 让请求完成后再检查请求数量，不依赖等待一段时间后没有请求的推断。
	finish()
	extensionDone(h)
	if h.fake.Requests("ChangeExtension") != 1 || h.fake.Requests("UpgradeExtensions") != 0 || extensionFind(t, h.a.browse, "fake.xingsha").installed {
		t.Fatal("忙时仍执行了重复操作")
	}
}

func TestExtensionUpgradeFailureRefreshesPartialChanges(t *testing.T) {
	h := extensionHarness(t)
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "UpgradeExtensions" {
			return false
		}
		h.fake.SetExtension(apitest.Extension{Pkg: "fake.qingkong", Name: "青空漫画", Lang: "zh", Version: "1.4.13", Installed: true})
		_, _ = io.WriteString(w, `{"errors":[{"message":"第二个扩展更新失败（测试）"}],"data":null}`)
		return true
	})
	h.click(zh.BrowseUpdateAll())
	extensionDone(h)
	b := h.a.browse
	if extensionFind(t, b, "fake.qingkong").update || !extensionFind(t, b, "fake.harbor").update || b.updates() != 1 {
		t.Fatal("部分失败后没有按服务端结果刷新")
	}
	h.tt.Frame()
	text := b.actionStatus.text(zh)
	if !strings.Contains(text, zh.BrowseExtensionFailed(string(extensionUpdate), "")) || !h.tt.HasExactText(text) || strings.Contains(text, zh.BrowseExtensionDone(string(extensionUpdate))) {
		t.Fatalf("失败提示没有显示 %q", h.tt.Texts())
	}
}

func TestExtensionNullPayloadAndRefreshFailure(t *testing.T) {
	heavyTest(t)
	for _, failure := range []string{"空结果", "扩展刷新", "图源刷新", "未完成"} {
		t.Run(failure, func(t *testing.T) {
			h := extensionHarness(t)
			extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
				if op == "ChangeExtension" && (failure == "空结果" || failure == "未完成") {
					data := `{"data":{"updateExtension":null}}`
					if failure == "未完成" {
						data = `{"data":{"updateExtension":{"extension":{"pkgName":"fake.qingkong","isInstalled":true,"hasUpdate":true}}}}`
					}
					_, _ = io.WriteString(w, data)
					return true
				}
				if failure == "扩展刷新" && op == "Extensions" || failure == "图源刷新" && op == "Sources" {
					_, _ = io.WriteString(w, `{"errors":[{"message":"刷新失败（测试）"}],"data":null}`)
					return true
				}
				return false
			})
			h.a.changeExtension("fake.qingkong", extensionUpdate)
			extensionDone(h)
			if text := h.a.browse.actionStatus.text(zh); strings.Contains(text, zh.BrowseExtensionDone(string(extensionUpdate))) && !strings.Contains(text, "未完成") || text == "" {
				t.Fatalf("错误被显示成成功 %q", text)
			}
		})
	}
}

func TestExtensionSessionChangeDropsResult(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	h.a.browse = &browse{exts: []extension{{pkg: "fake.qingkong", installed: true, update: true}}}
	old := h.a.browse
	h.a.changeExtension("fake.qingkong", extensionUpdate)
	select {
	case <-h.wake:
	case <-time.After(3 * time.Second):
		t.Fatal("等不到后台结果")
	}
	// 等完成回调排队之后再换会话，保证验证的是结果丢弃。
	h.mu.Lock()
	for len(h.pending) == 0 {
		h.mu.Unlock()
		select {
		case <-h.wake:
		case <-time.After(3 * time.Second):
			t.Fatal("等不到后台结果排队")
		}
		h.mu.Lock()
	}
	h.mu.Unlock()
	h.a.resetSession()
	h.a.browse = &browse{tab: 1, actionStatus: func(locales.Messages) string { return "新会话" }}
	h.drain("处理旧回调", func() bool { return true })
	if h.a.browse.actionStatus.text(zh) != "新会话" || len(h.a.browse.exts) != 0 || old.extAction == "" {
		t.Fatal("旧会话结果没有被丢弃")
	}
}

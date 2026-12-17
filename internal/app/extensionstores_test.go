package app

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

const (
	primaryStoreURL = "https://extensions.example.test/primary/index.min.json"
	legacyStoreURL  = "https://extensions.example.test/legacy/index.min.json"
	newStoreURL     = "https://extensions.example.test/new/index.min.json"
)

func extensionStoreHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	h.a.openExtensionStores()
	h.until("扩展仓库列表", func() bool { return h.a.extensionStores.state.loaded })
	return h
}

func extensionStoreDone(h *harness) {
	h.t.Helper()
	h.until("仓库操作结束", func() bool { return h.a.extensionStores.action == extensionStoreIdle })
}

func extensionStoreWait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("等不到测试请求")
	}
}

func extensionStoreQueued(h *harness) {
	h.t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		h.mu.Lock()
		queued := len(h.pending) > 0
		h.mu.Unlock()
		if queued {
			return
		}
		select {
		case <-h.wake:
		case <-deadline:
			h.t.Fatal("等不到后台结果排队")
		}
	}
}

func TestExtensionStoresLoadValidateAndAdd(t *testing.T) {
	h := extensionStoreHarness(t)
	e := h.a.extensionStores
	if len(e.items) != 2 || e.items[0].indexURL != primaryStoreURL || e.items[0].name != "虚构主仓库" || e.items[0].badge != "主" || e.items[0].legacy || !e.items[1].legacy || e.items[1].badge != "旧" {
		t.Fatalf("仓库字段不完整 %+v", e.items)
	}
	for _, raw := range []string{"", "  ", "ftp://extensions.example.test/a", "https:///index.json", "不是地址", "https://user:pass@extensions.example.test/a", "https://extensions.example.test/%zz"} {
		h.a.addExtensionStore(raw, "")
		if e.actionStatus.text(zh) == "" || e.action != extensionStoreIdle {
			t.Fatalf("无效地址没有反馈 %q", raw)
		}
	}
	h.a.addExtensionStore("  "+primaryStoreURL+"  ", "")
	if h.fake.Requests("AddExtensionStore") != 0 || !strings.Contains(e.actionStatus.text(zh), zh.SettingsExtensionDuplicate()) {
		t.Fatal("无效或重复地址发出了写请求")
	}
	h.a.browse = &browse{query: "保留筛选", exts: []extension{{pkg: "过期目录"}}, sources: []source{{id: "过期图源"}}}
	b := h.a.browse
	h.a.addExtensionStore(" \n"+newStoreURL+"\t ", "")
	extensionStoreDone(h)
	if !e.contains(newStoreURL) || e.actionStatus.text(zh) != zh.SettingsExtensionAdded() || h.fake.Requests("AddExtensionStore") != 1 {
		t.Fatalf("添加后状态错误 %+v %q", e.items, e.actionStatus.text(zh))
	}
	if h.a.browse != b || b.query != "保留筛选" || !b.extState.loaded || !b.srcState.loaded || len(b.exts) == 0 || b.exts[0].pkg == "过期目录" {
		t.Fatal("添加后没有刷新目录或没有保留浏览状态")
	}
	h.a.addExtensionStore("http://extensions.example.test/http/index.json", "")
	extensionStoreDone(h)
	if !e.contains("http://extensions.example.test/http/index.json") {
		t.Fatal("HTTP 仓库不能添加")
	}
}

func TestExtensionStoreRemovalRequiresConfirmation(t *testing.T) {
	h := extensionStoreHarness(t)
	e := h.a.extensionStores
	h.a.confirmExtensionStoreRemoval()
	h.a.requestExtensionStoreRemoval("不存在")
	if e.remove != nil {
		t.Fatal("不存在的仓库进入了确认状态")
	}
	h.a.requestExtensionStoreRemoval(legacyStoreURL)
	if e.remove == nil || e.remove.name != "虚构旧仓库" || h.fake.Requests("RemoveExtensionStore") != 0 {
		t.Fatal("请求确认就执行了移除，或确认信息丢失")
	}
	h.a.cancelExtensionStoreRemoval()
	h.a.confirmExtensionStoreRemoval()
	if e.remove != nil || h.fake.Requests("RemoveExtensionStore") != 0 || !e.contains(legacyStoreURL) {
		t.Fatal("取消后仍执行了移除")
	}
	h.a.requestExtensionStoreRemoval(legacyStoreURL)
	h.a.confirmExtensionStoreRemoval()
	extensionStoreDone(h)
	if e.contains(legacyStoreURL) || e.remove != nil || e.actionStatus.text(zh) != zh.SettingsExtensionRemoved() {
		t.Fatalf("确认删除失败 %+v %q", e.items, e.actionStatus.text(zh))
	}
	if h.fake.Requests("ChangeExtension") != 0 || !extensionFind(t, h.a.browse, "fake.zhulin").installed {
		t.Fatal("删除仓库影响了已安装扩展")
	}
}

func TestExtensionStoreRemovalAllowsNullRecord(t *testing.T) {
	h := extensionStoreHarness(t)
	h.fake.SetExtensionStores(nil)
	h.a.requestExtensionStoreRemoval(primaryStoreURL)
	h.a.confirmExtensionStoreRemoval()
	extensionStoreDone(h)
	if e := h.a.extensionStores; e.actionStatus.text(zh) != zh.SettingsExtensionRemoved() || len(e.items) != 0 {
		t.Fatalf("合法空删除结果被拒绝 %+v", e)
	}
}

func TestExtensionStoresLoadFailurePreservesItemsAndRetries(t *testing.T) {
	h := extensionStoreHarness(t)
	var fail atomic.Bool
	fail.Store(true)
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "ExtensionStores" || !fail.Load() {
			return false
		}
		http.Error(w, "列表失败（测试）", http.StatusBadGateway)
		return true
	})
	h.a.loadExtensionStores()
	h.until("列表载入失败", func() bool { return !h.a.extensionStores.state.loading })
	if e := h.a.extensionStores; e.state.loaded || e.state.err == nil || len(e.items) != 2 {
		t.Fatal("读取失败清空了旧列表或没有报错")
	}
	fail.Store(false)
	h.fake.SetExtensionStores(nil)
	h.a.loadExtensionStores()
	h.until("列表重试成功", func() bool { return h.a.extensionStores.state.loaded })
	if e := h.a.extensionStores; len(e.items) != 0 || e.state.err != nil {
		t.Fatal("空列表重试失败")
	}
}

func TestExtensionStoreWriteFailureCanRetry(t *testing.T) {
	for _, remove := range []bool{false, true} {
		t.Run(map[bool]string{false: "添加", true: "移除"}[remove], func(t *testing.T) {
			h := extensionStoreHarness(t)
			h.fake.SetFailWrites(true)
			write := func() { h.a.addExtensionStore(newStoreURL, "") }
			if remove {
				h.a.requestExtensionStoreRemoval(primaryStoreURL)
				write = h.a.confirmExtensionStoreRemoval
			}
			write()
			extensionStoreDone(h)
			e := h.a.extensionStores
			failure := zh.SettingsExtensionAddFailed("")
			if remove {
				failure = zh.SettingsExtensionRemoveFailed("")
			}
			if !strings.Contains(e.actionStatus.text(zh), failure) || !e.state.loaded || len(e.items) != 2 || h.fake.Requests("ExtensionStores") != 2 {
				t.Fatalf("失败后未重读或误报成功 %+v", e)
			}
			h.fake.SetFailWrites(false)
			write()
			extensionStoreDone(h)
			success := zh.SettingsExtensionAdded()
			if remove {
				success = zh.SettingsExtensionRemoved()
			}
			if remove && e.contains(primaryStoreURL) || !remove && !e.contains(newStoreURL) || !strings.HasSuffix(e.actionStatus.text(zh), success) {
				t.Fatalf("失败后无法重试 %+v", e)
			}
		})
	}
}

func TestExtensionStoreWritePartialFailureReloads(t *testing.T) {
	h := extensionStoreHarness(t)
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "AddExtensionStore" {
			return false
		}
		h.fake.SetExtensionStores([]apitest.ExtensionStore{{IndexURL: newStoreURL, Name: "部分完成的新仓库"}})
		_, _ = io.WriteString(w, `{"errors":[{"message":"操作后失败（测试）"}],"data":null}`)
		return true
	})
	h.a.addExtensionStore(newStoreURL, "")
	extensionStoreDone(h)
	if e := h.a.extensionStores; !e.contains(newStoreURL) || !strings.Contains(e.actionStatus.text(zh), zh.SettingsExtensionAddFailed("")) || strings.HasSuffix(e.actionStatus.text(zh), zh.SettingsExtensionAdded()) {
		t.Fatalf("部分完成结果丢失或误报成功 %+v", e)
	}
}

func TestExtensionStoreCanonicalURL(t *testing.T) {
	h := extensionStoreHarness(t)
	canonical := "https://extensions.example.test/canonical/index.json"
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "AddExtensionStore" {
			return false
		}
		h.fake.SetExtensionStores([]apitest.ExtensionStore{{IndexURL: canonical, Name: "规范化仓库"}})
		_, _ = io.WriteString(w, `{"data":{"addExtensionStore":{"extensionStore":{"indexUrl":"`+canonical+`","name":"规范化仓库","badgeLabel":"规","isLegacy":false}}}}`)
		return true
	})
	h.a.addExtensionStore(newStoreURL, "")
	extensionStoreDone(h)
	if e := h.a.extensionStores; !e.contains(canonical) || e.actionStatus.text(zh) != zh.SettingsExtensionAdded() {
		t.Fatalf("规范化地址被拒绝 %+v", e)
	}
}

func TestExtensionStoreBadResultsNeverReportSuccess(t *testing.T) {
	for _, failure := range []string{"HTTP", "空写结果", "空仓库结果", "未完成", "仓库刷新", "扩展刷新", "图源刷新", "空扩展列表", "空图源列表"} {
		t.Run(failure, func(t *testing.T) {
			h := extensionStoreHarness(t)
			extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
				response := ""
				switch {
				case op == "AddExtensionStore" && failure == "HTTP":
					http.Error(w, "失败（测试）", http.StatusBadGateway)
					return true
				case op == "AddExtensionStore" && failure == "空写结果":
					response = `{"data":{"addExtensionStore":null}}`
				case op == "AddExtensionStore" && failure == "未完成":
					response = `{"data":{"addExtensionStore":{"extensionStore":{"indexUrl":"` + newStoreURL + `"}}}}`
				case op == "ExtensionStores" && failure == "空仓库结果":
					response = `{"data":{"extensionStores":null}}`
				case op == "Extensions" && failure == "空扩展列表":
					response = `{"data":{"extensions":null}}`
				case op == "Sources" && failure == "空图源列表":
					response = `{"data":{"sources":null}}`
				case op == "ExtensionStores" && failure == "仓库刷新", op == "Extensions" && failure == "扩展刷新", op == "Sources" && failure == "图源刷新":
					response = `{"errors":[{"message":"刷新失败（测试）"}],"data":null}`
				}
				if response == "" {
					return false
				}
				_, _ = io.WriteString(w, response)
				return true
			})
			h.a.addExtensionStore(newStoreURL, "")
			extensionStoreDone(h)
			if e := h.a.extensionStores; e.actionStatus.text(zh) == "" || strings.HasSuffix(e.actionStatus.text(zh), zh.SettingsExtensionAdded()) {
				t.Fatalf("失败被当作成功 %+v", e)
			}
		})
	}
}

func TestExtensionStoreBusyBlocksWritesAndDirectoryLoads(t *testing.T) {
	h := extensionStoreHarness(t)
	h.a.browse = &browse{exts: []extension{{pkg: "fake.qingkong", installed: true, update: true}}}
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	extensionProxy(h, func(op string, _ map[string]any, _ http.ResponseWriter) bool {
		if op == "AddExtensionStore" {
			close(started)
			<-release
		}
		return false
	})
	defer finish()
	h.a.addExtensionStore(newStoreURL, "")
	extensionStoreWait(t, started)
	h.a.addExtensionStore(newStoreURL, "")
	h.a.requestExtensionStoreRemoval(primaryStoreURL)
	h.a.confirmExtensionStoreRemoval()
	h.a.changeExtension("fake.qingkong", extensionUpdate)
	h.a.upgradeExtensions()
	h.a.loadExtensionStores()
	h.a.loadSources()
	h.a.loadExtensions()
	if !h.a.extensionBusy() || h.a.extensionStores.remove != nil || h.fake.Requests("Extensions") != 0 || h.fake.Requests("Sources") != 0 || h.fake.Requests("ExtensionStores") != 1 {
		t.Fatal("忙时没有阻止目录查询或确认操作")
	}
	finish()
	extensionStoreDone(h)
	if h.fake.Requests("AddExtensionStore") != 1 || h.fake.Requests("RemoveExtensionStore") != 0 || h.fake.Requests("ChangeExtension") != 0 || h.fake.Requests("UpgradeExtensions") != 0 || h.a.extensionBusy() {
		t.Fatal("并发写操作没有互斥或忙状态未释放")
	}
}

func TestExtensionStoreWaitsForExistingDirectoryQuery(t *testing.T) {
	h := extensionStoreHarness(t)
	h.a.browse = &browse{}
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var releaseOnce sync.Once
	finish := func() { releaseOnce.Do(func() { close(release) }) }
	extensionProxy(h, func(op string, _ map[string]any, _ http.ResponseWriter) bool {
		if op == "Extensions" {
			once.Do(func() { close(started) })
			<-release
		}
		return false
	})
	defer finish()
	h.a.loadExtensions()
	extensionStoreWait(t, started)
	h.a.addExtensionStore(newStoreURL, "")
	if h.a.extensionStores.action != extensionStoreIdle || h.fake.Requests("AddExtensionStore") != 0 {
		t.Fatal("目录读取期间发出了仓库写入")
	}
	finish()
	h.until("旧目录载入", func() bool { return h.a.browse.extState.loaded })
	h.a.addExtensionStore(newStoreURL, "")
	extensionStoreDone(h)
	if !h.a.extensionStores.contains(newStoreURL) {
		t.Fatal("目录读取结束后无法重试")
	}
}

func TestExtensionStoreOldListCannotOverwriteWriteReload(t *testing.T) {
	h := extensionStoreHarness(t)
	started, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "ExtensionStores" || !first.CompareAndSwap(false, true) {
			return false
		}
		close(started)
		<-release
		_, _ = io.WriteString(w, `{"data":{"extensionStores":{"nodes":[]}}}`)
		return true
	})
	defer finish()
	h.a.loadExtensionStores()
	extensionStoreWait(t, started)
	h.a.addExtensionStore(newStoreURL, "")
	extensionStoreDone(h)
	finish()
	extensionStoreQueued(h)
	h.drain("处理旧列表", func() bool { return true })
	if e := h.a.extensionStores; !e.contains(newStoreURL) || len(e.items) != 3 || !e.state.loaded {
		t.Fatalf("旧列表覆盖了写后重读 %+v", e)
	}
}

func TestExtensionStoreResetSessionDropsQueuedResults(t *testing.T) {
	for _, write := range []bool{false, true} {
		t.Run(map[bool]string{false: "读取", true: "写入"}[write], func(t *testing.T) {
			h := extensionStoreHarness(t)
			if write {
				h.a.addExtensionStore(newStoreURL, "")
			} else {
				h.a.loadExtensionStores()
			}
			extensionStoreQueued(h)
			h.a.resetSession()
			if h.a.extensionStores != nil {
				t.Fatal("换会话未清空仓库状态")
			}
			h.a.extensionStores = &extensionStores{items: []extensionStore{{indexURL: "新会话"}}, actionStatus: func(locales.Messages) string { return "新会话提示" }}
			h.drain("丢弃旧结果", func() bool { return true })
			if e := h.a.extensionStores; e.actionStatus.text(zh) != "新会话提示" || len(e.items) != 1 || e.items[0].indexURL != "新会话" || h.a.browse != nil {
				t.Fatalf("旧会话结果污染了新状态 %+v", e)
			}
		})
	}
}

func TestExtensionStoreProblemsFollowLocale(t *testing.T) {
	h := extensionStoreHarness(t)
	h.a.addExtensionStore(primaryStoreURL, "")
	h.tt = newTester(h.a.extensionSettings)
	checkLocaleRoundTrip(h, "已添加此扩展仓库", "This extension repository has already been added.")
	if h.fake.Requests("AddExtensionStore") != 0 {
		t.Error("切换语言不应该重复发起请求")
	}
}

func TestExtensionStoreIncompleteResultFollowsLocale(t *testing.T) {
	var e extensionStores
	e.setItems(nil, backend.ErrIncomplete)
	problem := storeProblems(extensionStoreAdd, nil, false, e.state.err)
	e.setItems(nil, nil)
	for _, tc := range []struct{ lang, want string }{
		{"zh-Hans", "扩展仓库载入失败：服务端未返回扩展仓库列表"},
		{"en", "Could not load extension repositories: The server did not return the extension repository list."},
	} {
		if got := problem.text(locales.In(tc.lang)); got != tc.want {
			t.Errorf("重读后先前的错误应保留原因并随语言变化：得到 %q，预期 %q", got, tc.want)
		}
	}
}

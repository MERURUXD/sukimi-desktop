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
	h.until("extension repository list", func() bool { return h.a.extensionStores.state.loaded })
	return h
}

func extensionStoreDone(h *harness) {
	h.t.Helper()
	h.until("repository action completed", func() bool { return h.a.extensionStores.action == extensionStoreIdle })
}

func extensionStoreWait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("Timed out waiting for the test request")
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
			h.t.Fatal("Timed out waiting for the background result to be queued")
		}
	}
}

func TestExtensionStoresLoadValidateAndAdd(t *testing.T) {
	h := extensionStoreHarness(t)
	e := h.a.extensionStores
	if len(e.items) != 2 || e.items[0].indexURL != primaryStoreURL || e.items[0].name != "虚构主仓库" || e.items[0].badge != "主" || e.items[0].legacy || !e.items[1].legacy || e.items[1].badge != "旧" {
		t.Fatalf("Incomplete repository fields: %+v", e.items)
	}
	for _, raw := range []string{"", "  ", "ftp://extensions.example.test/a", "https:///index.json", "不是地址", "https://user:pass@extensions.example.test/a", "https://extensions.example.test/%zz"} {
		h.a.addExtensionStore(raw, "")
		if e.actionStatus.text(zh) == "" || e.action != extensionStoreIdle {
			t.Fatalf("Invalid address produced no feedback: %q", raw)
		}
	}
	h.a.addExtensionStore("  "+primaryStoreURL+"  ", "")
	if h.fake.Requests("AddExtensionStore") != 0 || !strings.Contains(e.actionStatus.text(zh), zh.SettingsExtensionDuplicate()) {
		t.Fatal("An invalid or duplicate address triggered a write request")
	}
	h.a.browse = &browse{query: "保留筛选", exts: []extension{{pkg: "过期目录"}}, sources: []source{{id: "过期图源"}}}
	b := h.a.browse
	h.a.addExtensionStore(" \n"+newStoreURL+"\t ", "")
	extensionStoreDone(h)
	if !e.contains(newStoreURL) || e.actionStatus.text(zh) != zh.SettingsExtensionAdded() || h.fake.Requests("AddExtensionStore") != 1 {
		t.Fatalf("Incorrect state after adding the repository: %+v %q", e.items, e.actionStatus.text(zh))
	}
	if h.a.browse != b || b.query != "保留筛选" || !b.extState.loaded || !b.srcState.loaded || len(b.exts) == 0 || b.exts[0].pkg == "过期目录" {
		t.Fatal("Adding the repository did not refresh the catalog or preserve the Browse state")
	}
	h.a.addExtensionStore("http://extensions.example.test/http/index.json", "")
	extensionStoreDone(h)
	if !e.contains("http://extensions.example.test/http/index.json") {
		t.Fatal("Could not add an HTTP repository")
	}
}

func TestExtensionStoreRemovalRequiresConfirmation(t *testing.T) {
	h := extensionStoreHarness(t)
	e := h.a.extensionStores
	h.a.confirmExtensionStoreRemoval()
	h.a.requestExtensionStoreRemoval("不存在")
	if e.remove != nil {
		t.Fatal("A nonexistent repository entered the confirmation state")
	}
	h.a.requestExtensionStoreRemoval(legacyStoreURL)
	if e.remove == nil || e.remove.name != "虚构旧仓库" || h.fake.Requests("RemoveExtensionStore") != 0 {
		t.Fatal("Requesting confirmation removed the repository or lost the confirmation details")
	}
	h.a.cancelExtensionStoreRemoval()
	h.a.confirmExtensionStoreRemoval()
	if e.remove != nil || h.fake.Requests("RemoveExtensionStore") != 0 || !e.contains(legacyStoreURL) {
		t.Fatal("The repository was removed after canceling")
	}
	h.a.requestExtensionStoreRemoval(legacyStoreURL)
	h.a.confirmExtensionStoreRemoval()
	extensionStoreDone(h)
	if e.contains(legacyStoreURL) || e.remove != nil || e.actionStatus.text(zh) != zh.SettingsExtensionRemoved() {
		t.Fatalf("Confirmed removal failed: %+v %q", e.items, e.actionStatus.text(zh))
	}
	if h.fake.Requests("ChangeExtension") != 0 || !extensionFind(t, h.a.browse, "fake.zhulin").installed {
		t.Fatal("Removing the repository affected installed extensions")
	}
}

func TestExtensionStoreRemovalAllowsNullRecord(t *testing.T) {
	h := extensionStoreHarness(t)
	h.fake.SetExtensionStores(nil)
	h.a.requestExtensionStoreRemoval(primaryStoreURL)
	h.a.confirmExtensionStoreRemoval()
	extensionStoreDone(h)
	if e := h.a.extensionStores; e.actionStatus.text(zh) != zh.SettingsExtensionRemoved() || len(e.items) != 0 {
		t.Fatalf("A valid null removal result was rejected: %+v", e)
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
	h.until("list load failure", func() bool { return !h.a.extensionStores.state.loading })
	if e := h.a.extensionStores; e.state.loaded || e.state.err == nil || len(e.items) != 2 {
		t.Fatal("A load failure cleared the previous list or failed to show an error")
	}
	fail.Store(false)
	h.fake.SetExtensionStores(nil)
	h.a.loadExtensionStores()
	h.until("list reload succeeds on retry", func() bool { return h.a.extensionStores.state.loaded })
	if e := h.a.extensionStores; len(e.items) != 0 || e.state.err != nil {
		t.Fatal("Retry failed with an empty list")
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
				t.Fatalf("The write failure did not trigger a reload or was reported as success: %+v", e)
			}
			h.fake.SetFailWrites(false)
			write()
			extensionStoreDone(h)
			success := zh.SettingsExtensionAdded()
			if remove {
				success = zh.SettingsExtensionRemoved()
			}
			if remove && e.contains(primaryStoreURL) || !remove && !e.contains(newStoreURL) || !strings.HasSuffix(e.actionStatus.text(zh), success) {
				t.Fatalf("Could not retry after the failure: %+v", e)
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
		t.Fatalf("The partial result was lost or reported as success: %+v", e)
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
		t.Fatalf("The normalized address was rejected: %+v", e)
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
				t.Fatalf("A failure was reported as success: %+v", e)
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
	h.a.changeExtension(extensionFind(t, h.a.browse, "fake.qingkong"), extensionUpdate)
	h.a.upgradeExtensions()
	h.a.loadExtensionStores()
	h.a.loadSources()
	h.a.loadExtensions()
	if !h.a.extensionBusy() || h.a.extensionStores.remove != nil || h.fake.Requests("Extensions") != 0 || h.fake.Requests("Sources") != 0 || h.fake.Requests("ExtensionStores") != 1 {
		t.Fatal("A directory request or confirmation action was allowed while busy")
	}
	finish()
	extensionStoreDone(h)
	if h.fake.Requests("AddExtensionStore") != 1 || h.fake.Requests("RemoveExtensionStore") != 0 || h.fake.Requests("ChangeExtension") != 0 || h.fake.Requests("UpgradeExtensions") != 0 || h.a.extensionBusy() {
		t.Fatal("Concurrent writes were not mutually exclusive or the busy state was not cleared")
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
		t.Fatal("A repository write was sent while the directory was loading")
	}
	finish()
	h.until("old list loads", func() bool { return h.a.browse.extState.loaded })
	h.a.addExtensionStore(newStoreURL, "")
	extensionStoreDone(h)
	if !h.a.extensionStores.contains(newStoreURL) {
		t.Fatal("Could not retry after the directory finished loading")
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
	h.drain("old list processed", func() bool { return true })
	if e := h.a.extensionStores; !e.contains(newStoreURL) || len(e.items) != 3 || !e.state.loaded {
		t.Fatalf("A stale list replaced the post-write reload: %+v", e)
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
				t.Fatal("Repository state was not cleared when switching sessions")
			}
			h.a.extensionStores = &extensionStores{items: []extensionStore{{indexURL: "新会话"}}, actionStatus: func(locales.Messages) string { return "新会话提示" }}
			h.drain("old result discarded", func() bool { return true })
			if e := h.a.extensionStores; e.actionStatus.text(zh) != "新会话提示" || len(e.items) != 1 || e.items[0].indexURL != "新会话" || h.a.browse != nil {
				t.Fatalf("A result from the previous session contaminated the new state: %+v", e)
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
		t.Error("Changing the language should not repeat the request")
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
			t.Errorf("After reloading, the earlier error should keep its cause and follow the current language: got %q, want %q", got, tc.want)
		}
	}
}

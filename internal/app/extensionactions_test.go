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
	h.until("extension action completed", func() bool { return h.a.browse.extAction == "" })
}

func extensionFind(t *testing.T, b *browse, pkg string) extension {
	t.Helper()
	for _, e := range b.exts {
		if e.pkg == pkg {
			return e
		}
	}
	t.Fatalf("Could not find extension %s", pkg)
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
		t.Fatal("Extension did not move into the Installed group after installation")
	}
	if !slices.ContainsFunc(b.sources, func(s source) bool { return s.name == "星砂漫画" }) {
		t.Fatal("Sources did not refresh after installation")
	}
	h.tt.Frame()
	r, ok := h.tt.Find("星砂漫画")
	if !ok {
		t.Fatal("Could not find the extension row")
	}
	h.tt.MoveTo(ui.Point{X: r.X + 10, Y: r.Y + 10})
	h.tt.Frame()
	h.click(zh.BrowseActionUninstallNamed("星砂漫画"))
	extensionDone(h)
	if extensionFind(t, b, "fake.xingsha").installed || slices.ContainsFunc(b.sources, func(s source) bool { return s.name == "星砂漫画" }) {
		t.Fatal("Extension or source state did not update after uninstall")
	}
	act(func() { b.query = "青空漫画" })()
	h.tt.Frame()
	h.click(zh.BrowseActionUpdateNamed("青空漫画"))
	extensionDone(h)
	e := extensionFind(t, b, "fake.qingkong")
	if e.update || e.version == "1.4.12" || b.updates() != 1 {
		t.Fatalf("Unexpected state after update: %+v, badge %d", e, b.updates())
	}
	for _, s := range b.sources {
		if s.ext == e.name && s.version != e.version {
			t.Fatal("Extension version for the source did not refresh")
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
		t.Fatal("Search filter limited Update All")
	}
	if e := extensionFind(t, b, "fake.xingsha"); e.installed || !e.update {
		t.Fatal("Update All included extensions that were not installed")
	}
	if h.fake.Requests("UpgradeExtensions") != 1 {
		t.Fatal("Did not use a single bulk update request")
	}
}

func TestExtensionUninstallWhileUpdateAvailable(t *testing.T) {
	h := extensionHarness(t)
	b := h.a.browse
	b.query = "青空漫画"
	h.tt.Frame()
	r, ok := h.tt.Find("青空漫画")
	if !ok {
		t.Fatal("Could not find the extension row")
	}
	h.tt.MoveTo(ui.Point{X: r.X + 10, Y: r.Y + 10})
	h.tt.Frame()
	h.click(zh.BrowseActionUninstallNamed("青空漫画"))
	extensionDone(h)
	if e := extensionFind(t, b, "fake.qingkong"); e.installed || e.update || b.updates() != 1 {
		t.Fatalf("Uninstalled extension still shown as installed or updatable: %+v", e)
	}
	if slices.ContainsFunc(b.sources, func(s source) bool { return s.name == "青空漫画" }) {
		t.Fatal("Sources for the uninstalled extension were still listed")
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
		t.Fatal("Failed installation did not preserve the install action or error feedback")
	}
	h.click(zh.BrowseActionInstallNamed("星砂漫画"))
	extensionDone(h)
	if !extensionFind(t, b, "fake.xingsha").installed || b.actionStatus.text(zh) != zh.BrowseExtensionDone(string(extensionInstall)) {
		t.Fatal("Cannot retry after failed installation")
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
	h.a.changeExtension(extensionFind(t, h.a.browse, "fake.zhulin"), extensionUninstall)
	extensionDone(h)
	if h.a.browse.actionStatus.text(zh) != zh.BrowseExtensionDone(string(extensionUninstall)) || extensionFind(t, h.a.browse, "fake.zhulin").installed {
		t.Fatalf("Empty extension record after uninstall was treated as failure: %q", h.a.browse.actionStatus.text(zh))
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
	h.a.changeExtension(extensionFind(t, h.a.browse, "fake.qingkong"), extensionUpdate)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("Extension request was not sent")
	}
	h.a.changeExtension(extensionFind(t, h.a.browse, "fake.qingkong"), extensionUpdate)
	h.a.changeExtension(extensionFind(t, h.a.browse, "fake.xingsha"), extensionInstall)
	h.a.upgradeExtensions()
	if h.a.browse.extAction != extensionUpdate {
		t.Fatal("Busy state was lost")
	}
	// Check the request count after completion rather than inferring that no request was made from a timeout.
	finish()
	extensionDone(h)
	if h.fake.Requests("ChangeExtension") != 1 || h.fake.Requests("UpgradeExtensions") != 0 || extensionFind(t, h.a.browse, "fake.xingsha").installed {
		t.Fatal("Duplicate operation ran while busy")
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
		t.Fatal("Partial failure was not followed by a refresh from the server")
	}
	h.tt.Frame()
	text := b.actionStatus.text(zh)
	if !strings.Contains(text, zh.BrowseExtensionFailed(string(extensionUpdate), "")) || !h.tt.HasExactText(text) || strings.Contains(text, zh.BrowseExtensionDone(string(extensionUpdate))) {
		t.Fatalf("Failure message did not appear: %q", h.tt.Texts())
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
			h.a.changeExtension(extensionFind(t, h.a.browse, "fake.qingkong"), extensionUpdate)
			extensionDone(h)
			if text := h.a.browse.actionStatus.text(zh); strings.Contains(text, zh.BrowseExtensionDone(string(extensionUpdate))) && !strings.Contains(text, "未完成") || text == "" {
				t.Fatalf("Error was displayed as success: %q", text)
			}
		})
	}
}

func TestExtensionSessionChangeDropsResult(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	h.a.browse = &browse{exts: []extension{{pkg: "fake.qingkong", installed: true, update: true}}}
	old := h.a.browse
	h.a.changeExtension(extensionFind(t, h.a.browse, "fake.qingkong"), extensionUpdate)
	select {
	case <-h.wake:
	case <-time.After(3 * time.Second):
		t.Fatal("Timed out waiting for the background result")
	}
	// Switch sessions after the completion callback is queued so the test verifies that the result is discarded.
	h.mu.Lock()
	for len(h.pending) == 0 {
		h.mu.Unlock()
		select {
		case <-h.wake:
		case <-time.After(3 * time.Second):
			t.Fatal("Timed out waiting for the background result to be queued")
		}
		h.mu.Lock()
	}
	h.mu.Unlock()
	h.a.resetSession()
	h.a.browse = &browse{tab: 1, actionStatus: func(locales.Messages) string { return "新会话" }}
	h.drain("old callback processed", func() bool { return true })
	if h.a.browse.actionStatus.text(zh) != "新会话" || len(h.a.browse.exts) != 0 || old.extAction == "" {
		t.Fatal("Result from the old session was not discarded")
	}
}

func TestExtensionInstallRejectsReplacedRow(t *testing.T) {
	h := extensionHarness(t)
	row := backend.Extension{ID: "fake.xingsha", Version: "1", Origin: backend.ExtensionOrigin{RepoID: 1, URL: "https://a.invalid", PublicKey: "a"}}
	selected := extensionsOf([]backend.Extension{row})[0]
	if selected.origin != row.Origin {
		t.Fatal("displayed row lost its repository")
	}
	row.Origin.RepoID = 2
	h.a.browse.exts = extensionsOf([]backend.Extension{row})
	h.a.changeExtension(selected, extensionInstall)
	if h.a.browse.extAction != "" || h.fake.Requests("ChangeExtension") != 0 {
		t.Fatal("old row installed a replacement from another repository")
	}
}

package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo"
)

// 连着 Shiki 在「浏览 › 扩展」里从文件装插件：取消不发出；过大的文件不读、不发；
// 选好文件后原样上传，装完重读列表并说装上了哪个。
func TestShikiInstallsExtensionFromFile(t *testing.T) {
	s := shikitest.Start(t)
	var mu sync.Mutex
	var uploads []string
	var installed []api.Plugin
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(v)
		}
		route := r.Method + " " + r.URL.Path
		if route != "POST /api/v1/plugins/upload" && route != "GET /api/v1/plugins" {
			s.Shiki.Handler().ServeHTTP(w, r) // 事件流一直不返回，不能拿着锁
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch route {
		case "POST /api/v1/plugins/upload":
			module, _ := io.ReadAll(r.Body)
			uploads = append(uploads, r.Header.Get("Content-Type")+" "+string(module))
			p := api.Plugin{ID: "fiction.local", Version: "0.1.0", Sources: []api.PluginSource{{Name: "星海书屋", Lang: "zh"}}}
			installed = append(installed, p)
			reply(api.InstallResult{Plugin: p})
		default:
			reply(append([]api.Plugin{}, installed...))
		}
	})))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	sent := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), uploads...)
	}
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	act(func() { h.a.section = sectionBrowse })()
	h.tt.Frame()
	h.until("扩展列表", func() bool { b := h.a.browse; return b != nil && b.extState.loaded && b.srcState.loaded })
	h.tt.Resize(860, 700)
	act(func() { h.a.browse.tab = 1 })()
	h.tt.Frame()

	var pick []string
	h.a.shell.openFile = func(o mygo.OpenDialogOptions) ([]string, error) {
		if len(o.Filters) != 1 || len(o.Filters[0].Extensions) != 1 || o.Filters[0].Extensions[0] != "wasm" {
			t.Errorf("选文件的筛选 %+v", o.Filters)
		}
		return pick, nil
	}
	b := h.a.browse
	h.click(zh.BrowseExtensionFromFile())
	h.until("取消选择", func() bool { return b.extAction == "" })
	if len(sent()) != 0 || b.actionStatus.text(zh) != "" {
		t.Fatalf("取消后发出 %q，提示 %q", sent(), b.actionStatus.text(zh))
	}

	big := filepath.Join(t.TempDir(), "big.wasm")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxExtensionFile + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	pick = []string{big}
	h.click(zh.BrowseExtensionFromFile())
	h.until("文件过大", func() bool { return b.extAction == "" && b.actionStatus.text(zh) != "" })
	if len(sent()) != 0 || b.actionStatus.text(zh) != zh.BrowseExtensionFileTooLarge() {
		t.Fatalf("过大的文件发出 %d 个，提示 %q", len(sent()), b.actionStatus.text(zh))
	}

	path := filepath.Join(t.TempDir(), "fiction.wasm")
	if err := os.WriteFile(path, []byte("\x00asm fictional module"), 0o600); err != nil {
		t.Fatal(err)
	}
	pick = []string{path}
	h.click(zh.BrowseExtensionFromFile())
	h.until("装上", func() bool { return b.extAction == "" && b.actionStatus.text(zh) != zh.BrowseExtensionFileTooLarge() })
	if got := sent(); len(got) != 1 || got[0] != "application/wasm \x00asm fictional module" {
		t.Fatalf("上传 %q", got)
	}
	if want := zh.BrowseExtensionFileInstalled("星海书屋", "0.1.0"); b.actionStatus.text(zh) != want {
		t.Fatalf("提示 %q，应为 %q", b.actionStatus.text(zh), want)
	}
	if len(b.exts) != 1 || b.exts[0].pkg != "fiction.local" || !b.exts[0].installed {
		t.Fatalf("装完的扩展列表 %+v", b.exts)
	}
}

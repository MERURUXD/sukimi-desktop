package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// loginSite 在真 Shiki 前面录好一个能登录的图源（真 Shiki 测这些要编插件）：
// 图源 7 的表单是账号加密码，登录换回的令牌存成 secret 设置 token。
type loginSite struct {
	mu      sync.Mutex
	token   bool
	writes  []string
	browses int
}

func (f *loginSite) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !f.serve(w, r) {
			next.ServeHTTP(w, r)
		}
	})
}

func (f *loginSite) serve(w http.ResponseWriter, r *http.Request) bool {
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "POST /api/v1/sources/7/browse":
		f.browses++
		reply(http.StatusOK, api.BrowsePage{})
	case "GET /api/v1/sources/7/settings":
		reply(http.StatusOK, []api.Setting{{Field: api.Field{Key: "token", Type: "secret", Name: "令牌"}, Set: f.token}})
	case "PATCH /api/v1/sources/7/settings":
		var patch map[string]*string
		json.NewDecoder(r.Body).Decode(&patch)
		b, _ := json.Marshal(patch)
		f.writes = append(f.writes, "PATCH "+string(b))
		if v, ok := patch["token"]; ok && v == nil {
			f.token = false
		}
		w.WriteHeader(http.StatusNoContent)
	case "POST /api/v1/sources/7/login":
		var req api.SourceLogin
		json.NewDecoder(r.Body).Decode(&req)
		b, _ := json.Marshal(req.Values)
		f.writes = append(f.writes, "LOGIN "+string(b))
		if req.Values["pass"] != "虚构密码" {
			reply(http.StatusBadGateway, api.Error{Code: api.CodeUpstream, Message: "星海书屋: 账号 reader 的密码 " + req.Values["pass"] + " 错误"})
			return true
		}
		f.token = true
		w.WriteHeader(http.StatusNoContent)
	case "GET /api/v1/sources":
		reply(http.StatusOK, []api.Source{{ID: 7, Key: "star", Kind: "plugin", Name: "星海书屋", Lang: "zh", Plugin: "fiction.star", Available: true,
			Login: []api.Field{{Key: "user", Type: "text", Name: "账号", Default: "reader"}, {Key: "pass", Type: "secret", Name: "密码"}}}})
	default:
		return false
	}
	return true
}

func (f *loginSite) browsed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.browses
}

func (f *loginSite) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.writes)
}

// 连着 Shiki 在图源设置里登录网站账号：没填密码不能登录；登录失败给出网站的原话、网站回显的密码抹掉；
// 发出、关上面板后密码都不留；登录上后开着的图源重新载入；清掉存着的令牌即退出登录。
func TestShikiSourceLogin(t *testing.T) {
	heavyTest(t)
	s := shikitest.Start(t)
	site := &loginSite{}
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(site.wrap(s.Shiki.Handler())))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	act(func() { h.a.openSource(source{id: "7", name: "星海书屋"}, backend.Popular) })()
	h.until("图源页", func() bool { return site.browsed() == 1 && !h.a.browse.open.loading })
	act(func() { h.a.openSourcePreferences("7") })()
	act(func() { h.a.prefsOpen = true })()
	h.until("登录表单", func() bool { return h.tt.HasText(zh.BrowseSourceAccount()) && h.tt.HasText("令牌") })
	if hasLabel(h, zh.BrowseSourcePreferenceClear()) {
		t.Fatal("没存令牌时有「清除」")
	}
	p := h.a.sourcePrefs
	h.click(zh.BrowseSourceSignIn())
	h.settle()
	if len(site.sent()) != 0 {
		t.Fatal("没填密码就发出了登录")
	}

	h.typeInto("密码", "错的密码")
	h.click(zh.BrowseSourceSignIn())
	h.until("登录失败", func() bool { return !p.writing && p.actionFailed })
	if p.login[1].draft != "" || strings.Contains(p.actionStatus.text(zh), "错的密码") || !strings.Contains(p.actionStatus.text(zh), "账号 reader 的密码 *** 错误") {
		t.Fatalf("失败后密码草稿 %q，提示 %q", p.login[1].draft, p.actionStatus.text(zh))
	}

	checkLocaleRoundTrip(h, "登录失败：图源或插件仓库出错：星海书屋: 账号 reader 的密码 *** 错误", "Sign-in failed: The source or plugin repository failed: 星海书屋: 账号 reader 的密码 *** 错误")

	h.typeInto("密码", "没发出的密码")
	h.tt.Key(0, ui.KeyEscape)
	h.until("面板关上", func() bool { return !h.a.prefsOpen })
	h.tt.Frame()
	if p.login[1].draft != "" {
		t.Fatal("关上面板后密码还留着")
	}
	act(func() { h.a.prefsOpen = true })()
	h.until("再打开", func() bool { return h.tt.HasText(zh.BrowseSourceAccount()) })

	h.typeInto("密码", "虚构密码")
	h.click(zh.BrowseSourceSignIn())
	h.until("登录上", func() bool { return !p.writing && hasLabel(h, zh.BrowseSourcePreferenceClear()) })
	if p.login[1].draft != "" || p.actionFailed || p.login[0].draft != "reader" {
		t.Fatalf("登录后表单 %+v，提示 %q", p.login, p.actionStatus.text(zh))
	}
	want := []string{`LOGIN {"pass":"错的密码","user":"reader"}`, `LOGIN {"pass":"虚构密码","user":"reader"}`}
	if got := site.sent(); !slices.Equal(got, want) {
		t.Fatalf("发出 %q", got)
	}
	h.until("登录后图源重新载入", func() bool { return site.browsed() == 2 })

	h.click(zh.BrowseSourcePreferenceClear())
	h.until("清掉令牌", func() bool { return !p.writing && !hasLabel(h, zh.BrowseSourcePreferenceClear()) })
	if got := site.sent(); got[len(got)-1] != `PATCH {"token":null}` {
		t.Fatalf("清令牌发出 %q", got)
	}
	h.until("清掉后图源重新载入", func() bool { return site.browsed() == 3 })
}

func TestSourceLoginTimeoutFollowsLocale(t *testing.T) {
	status := sourceLoginFailure(context.DeadlineExceeded, nil)
	for tag, want := range map[string]string{
		"":       "登录失败：连接超时，请稍后再试",
		"qaa-QM": "登录失败：连接超时，请稍后再试",
		"en-GB":  "Sign-in failed: Request timed out. Try again later.",
		"zh-CN":  "登录失败：连接超时，请稍后再试",
	} {
		if got := status.text(locales.In(tag)); got != want {
			t.Errorf("图源登录超时（%s）=%q，预期 %q", tag, got, want)
		}
	}
}

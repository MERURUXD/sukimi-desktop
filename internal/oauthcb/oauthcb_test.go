package oauthcb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRedirectOnlyLoopbackHTTP(t *testing.T) {
	auth := func(redirect string) string {
		return "https://bgm.example/oauth/authorize?" + url.Values{"client_id": {"x"}, "redirect_uri": {redirect}}.Encode()
	}
	for redirect, ok := range map[string]bool{
		"http://127.0.0.1:4581/tracker/bangumi": true,
		"http://[::1]:4581/cb":                  true,
		"http://localhost:4581/cb":              false, // 只认地址，不解析名字
		"https://127.0.0.1:4581/cb":             false,
		"http://example.com:4581/cb":            false,
		"http://127.0.0.1/cb":                   false,
		"":                                      false,
	} {
		if got := Redirect(auth(redirect)) != nil; got != ok {
			t.Errorf("%q：认作回环 %v，应为 %v", redirect, got, ok)
		}
	}
	if Redirect("https://anilist.example/oauth/authorize?client_id=1&response_type=token") != nil {
		t.Error("没有 redirect_uri 的不该监听")
	}
}

func authURL(redirect string) string {
	return "https://site.example/oauth/authorize?client_id=1&redirect_uri=" + url.QueryEscape(redirect)
}

// listen 在随便一个空端口上等，返回回调地址和这次的 state。
func listen(t *testing.T) (w *Waiter, cb, state string) {
	t.Helper()
	w, open, err := Listen(authURL("http://127.0.0.1:0/tracker/x"), "可以关闭这个页面")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(open)
	state = u.Query().Get("state")
	if len(state) < 32 || u.Query().Get("client_id") != "1" || u.Host != "site.example" {
		t.Fatalf("交给浏览器的地址 %q", open)
	}
	return w, "http://" + w.ln.Addr().String() + "/tracker/x", state
}

func get(t *testing.T, u string) (int, string) {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestWaitReturnsCallbackOnce(t *testing.T) {
	w, cb, state := listen(t)
	got := make(chan string, 1)
	go func() {
		u, err := w.Wait(context.Background())
		if err != nil {
			t.Error(err)
		}
		got <- u
	}()
	if code, _ := get(t, strings.TrimSuffix(cb, "/tracker/x")+"/favicon.ico"); code != http.StatusNotFound {
		t.Fatalf("别的路径应 404：%d", code)
	}
	// 别的网页送来的授权码不带这次的 state，不算数，接着等
	for _, q := range []string{"?code=evil", "?code=evil&state=0123", "?error=access_denied"} {
		if code, _ := get(t, cb+q); code != http.StatusBadRequest {
			t.Fatalf("%s 应 400：%d", q, code)
		}
	}
	code, body := get(t, cb+"?code=abc&state="+state)
	if code != http.StatusOK || !strings.Contains(body, "可以关闭这个页面") {
		t.Errorf("回给浏览器的页面 %d %q", code, body)
	}
	select {
	case u := <-got:
		// 交给服务端的是登录地址里登记的回调地址（端口 0 是测试里随便取的）
		if u != "http://127.0.0.1:0/tracker/x?code=abc&state="+state {
			t.Errorf("回调地址 %q", u)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等不到回调")
	}
	if _, err := http.Get(cb + "?code=again&state=" + state); err == nil {
		t.Error("收过一次后监听应已关掉")
	}
}

func TestWaitDeniedAndCancelled(t *testing.T) {
	w, cb, state := listen(t)
	go http.Get(cb + "?error=access_denied&state=" + state)
	if _, err := w.Wait(context.Background()); !errors.Is(err, ErrDenied) {
		t.Fatalf("拒绝授权应报 ErrDenied：%v", err)
	}
	w, _, _ = listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消应报 context.Canceled：%v", err)
	}
}

func TestListenPortTakenOrNotLoopback(t *testing.T) {
	w, cb, _ := listen(t)
	if _, _, err := Listen(authURL(cb), ""); err == nil {
		t.Fatal("端口被占用时应报错")
	}
	w.Close()
	w2, _, err := Listen(authURL(cb), "")
	if err != nil {
		t.Fatalf("Close 后端口应立即可用：%v", err)
	}
	w2.Close()
	if _, _, err := Listen("https://site.example/oauth/authorize?response_type=token", ""); !errors.Is(err, ErrNotLoopback) {
		t.Fatalf("不回本机的应报 ErrNotLoopback：%v", err)
	}
}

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
		"http://localhost:4581/cb":              false, // Accept literal addresses only; do not resolve names.
		"https://127.0.0.1:4581/cb":             false,
		"http://example.com:4581/cb":            false,
		"http://127.0.0.1/cb":                   false,
		"":                                      false,
	} {
		if got := Redirect(auth(redirect)) != nil; got != ok {
			t.Errorf("%q: recognized as loopback %v, want %v", redirect, got, ok)
		}
	}
	if Redirect("https://anilist.example/oauth/authorize?client_id=1&response_type=token") != nil {
		t.Error("Should not listen without redirect_uri")
	}
}

func authURL(redirect string) string {
	return "https://site.example/oauth/authorize?client_id=1&redirect_uri=" + url.QueryEscape(redirect)
}

// listen waits on an available port and returns the callback URL and the attempt's state.
func listen(t *testing.T) (w *Waiter, cb, state string) {
	t.Helper()
	return listenWith(t, "可以关闭这个页面", "zh-Hans")
}

func listenWith(t *testing.T, page, lang string) (w *Waiter, cb, state string) {
	t.Helper()
	w, open, err := Listen(authURL("http://127.0.0.1:0/tracker/x"), page, lang)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(open)
	state = u.Query().Get("state")
	if len(state) < 32 || u.Query().Get("client_id") != "1" || u.Host != "site.example" {
		t.Fatalf("URL handed to the browser: %q", open)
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
		t.Fatalf("Other paths should return 404; got %d", code)
	}
	// A callback without this attempt's state is ignored; keep waiting.
	for _, q := range []string{"?code=evil", "?code=evil&state=0123", "?error=access_denied"} {
		if code, _ := get(t, cb+q); code != http.StatusBadRequest {
			t.Fatalf("%s should return 400; got %d", q, code)
		}
	}
	code, body := get(t, cb+"?code=abc&state="+state)
	if code != http.StatusOK || !strings.Contains(body, "可以关闭这个页面") {
		t.Errorf("Browser response: %d %q", code, body)
	}
	for _, want := range []string{
		`<html lang="zh-Hans">`,
		`<meta name="viewport"`,
		`<meta name="color-scheme" content="light dark">`,
		`color-scheme:light dark`,
		`1rem`,
		`<main><p>可以关闭这个页面</p></main>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("Callback HTML missing %q: %q", want, body)
		}
	}
	select {
	case u := <-got:
		// Pass the server the callback registered in the login URL; port zero lets the test choose an available port.
		if u != "http://127.0.0.1:0/tracker/x?code=abc&state="+state {
			t.Errorf("Callback URL: %q", u)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Timed out waiting for the callback")
	}
	if _, err := http.Get(cb + "?code=again&state=" + state); err == nil {
		t.Error("Listener should close after accepting the callback once")
	}
}

func TestCallbackHTMLAccessibilityAndLocaleFallback(t *testing.T) {
	cases := []struct {
		name     string
		lang     string
		page     string
		wantLang string
		wantText string
	}{
		{
			name:     "english locale",
			lang:     "en",
			page:     "You can close this page.",
			wantLang: `<html lang="en">`,
			wantText: `<main><p>You can close this page.</p></main>`,
		},
		{
			name:     "empty locale falls back to zh-Hans",
			lang:     "",
			page:     "可以关闭这个页面",
			wantLang: `<html lang="zh-Hans">`,
			wantText: `<main><p>可以关闭这个页面</p></main>`,
		},
		{
			name:     "invalid locale falls back to zh-Hans and escapes page",
			lang:     `en" onload="alert(1)`,
			page:     `Done & <close> "tab"`,
			wantLang: `<html lang="zh-Hans">`,
			wantText: `<main><p>Done &amp; &lt;close&gt; &quot;tab&quot;</p></main>`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, cb, state := listenWith(t, tc.page, tc.lang)
			defer w.Close()
			code, body := get(t, cb+"?code=ok&state="+state)
			if code != http.StatusOK {
				t.Fatalf("status = %d, want 200", code)
			}
			for _, want := range []string{tc.wantLang, tc.wantText, `1rem`, `color-scheme:light dark`} {
				if !strings.Contains(body, want) {
					t.Errorf("HTML missing %q: %q", want, body)
				}
			}
		})
	}
}

func TestWaitDeniedAndCancelled(t *testing.T) {
	w, cb, state := listen(t)
	go http.Get(cb + "?error=access_denied&state=" + state)
	if _, err := w.Wait(context.Background()); !errors.Is(err, ErrDenied) {
		t.Fatalf("Denying authorization should return ErrDenied; got %v", err)
	}
	w, _, _ = listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Cancellation should return context.Canceled; got %v", err)
	}
}

func TestListenPortTakenOrNotLoopback(t *testing.T) {
	w, cb, _ := listen(t)
	if _, _, err := Listen(authURL(cb), "", ""); err == nil {
		t.Fatal("Binding an occupied port should return an error")
	}
	w.Close()
	w2, _, err := Listen(authURL(cb), "", "")
	if err != nil {
		t.Fatalf("Port should be available immediately after Close: %v", err)
	}
	w2.Close()
	if _, _, err := Listen("https://site.example/oauth/authorize?response_type=token", "", ""); !errors.Is(err, ErrNotLoopback) {
		t.Fatalf("A non-loopback address should return ErrNotLoopback; got %v", err)
	}
}

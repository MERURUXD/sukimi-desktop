// Package oauthcb 在本机回环地址上等网站把用户送回来（OAuth 授权码回调）。
// 回调地址是服务端在网站上注册应用时定的，这里只认回环的 http 地址，只收一次，收到就关。
// 送回的地址带授权码，是凭据：不进日志与错误信息。
package oauthcb

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Redirect 取登录地址里的 redirect_uri：是回环地址上的 http 才返回，别的（网站自己的页面、没有）为 nil。
func Redirect(authURL string) *url.URL {
	u, err := url.Parse(authURL)
	if err != nil {
		return nil
	}
	r, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil || r.Scheme != "http" || r.User != nil || r.Port() == "" {
		return nil
	}
	ip := net.ParseIP(r.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil
	}
	return r
}

// ErrDenied：用户在网站上拒绝了授权。
var ErrDenied = errors.New("网站上没有同意授权")

// Waiter 是开着的监听。
type Waiter struct {
	ln   net.Listener
	srv  *http.Server
	got  chan result
	once sync.Once
}

type result struct {
	url string
	err error
}

// ErrNotLoopback：登录地址的 redirect_uri 不是 Redirect 认的回环地址，收不到回调。
var ErrNotLoopback = errors.New("登录地址不会把用户送回本机")

// Listen 在 authURL 的 redirect_uri 上开监听，返回要交给浏览器的登录地址：附了随机 state，
// 只认带回同一个 state 的回调。服务端不校验 state，监听期间别的网页也能往这个地址送授权码，
// 不核对就会把别人的网站账号登进来。端口被占用等打不开时原样报错。page 是回给浏览器的一句话。
func Listen(authURL, page string) (w *Waiter, open string, err error) {
	redirect := Redirect(authURL)
	if redirect == nil {
		return nil, "", ErrNotLoopback
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, "", err
	}
	state := hex.EncodeToString(b[:])
	u, _ := url.Parse(authURL) // Redirect 已解析过
	q := u.Query()
	q.Set("state", state)
	u.RawQuery = q.Encode()
	ln, err := net.Listen("tcp", redirect.Host)
	if err != nil {
		return nil, "", err
	}
	w = &Waiter{ln: ln, got: make(chan result, 1)}
	path := redirect.EscapedPath()
	if path == "" {
		path = "/"
	}
	w.srv = &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != path {
			http.NotFound(rw, r)
			return
		}
		q := r.URL.Query()
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			// 不是这次登录送回来的：不算数，接着等
			http.Error(rw, "state mismatch", http.StatusBadRequest)
			return
		}
		var res result
		switch {
		case q.Get("error") != "":
			res.err = ErrDenied
		case q.Get("code") == "":
			http.Error(rw, "missing code", http.StatusBadRequest)
			return
		default:
			cb := *redirect
			cb.RawQuery = r.URL.RawQuery
			res.url = cb.String()
		}
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		rw.Header().Set("Cache-Control", "no-store")
		rw.Write([]byte("<!doctype html><meta charset=utf-8><title>Sukimi</title><p style=\"font:16px system-ui;margin:3em;text-align:center\">" +
			htmlEscape(page) + "</p>"))
		// 收到后监听马上关，先把页面送出去
		if f, ok := rw.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case w.got <- res:
		default:
		}
	})}
	go w.srv.Serve(ln)
	return w, u.String(), nil
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// Wait 等第一次回调，返回网站送回的完整地址；ctx 结束或拒绝授权时报错。不管怎样都关掉监听。
func (w *Waiter) Wait(ctx context.Context) (string, error) {
	defer w.Close()
	select {
	case r := <-w.got:
		return r.url, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Close 立即关掉监听和连接（界面线程上调用，不等），可重复调用。
func (w *Waiter) Close() {
	w.once.Do(func() {
		// Serve 在另一条 goroutine 里，可能还没登记监听，srv.Close 关不到它
		w.ln.Close()
		w.srv.Close()
	})
}

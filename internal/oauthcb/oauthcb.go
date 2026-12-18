// Package oauthcb waits on loopback for an OAuth authorization-code redirect.
// Accept only the registered loopback HTTP callback, and stop listening after handling one callback.
// Treat the redirect URL as a credential because it contains the authorization code; keep it out of logs and errors.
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

// Redirect extracts redirect_uri only if it is a loopback HTTP address. Missing or non-loopback redirects return nil.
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

// ErrDenied means the user denied authorization on the provider's site.
var ErrDenied = errors.New("authorization was denied on the provider's site")

// Waiter holds an active callback listener.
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

// ErrNotLoopback means redirect_uri is not an accepted loopback address and no callback can be received.
var ErrNotLoopback = errors.New("sign-in URL does not redirect to this device over loopback")

// Listen opens the loopback listener for authURL and returns the sign-in URL with a random state value.
// Only accept a callback whose state matches this sign-in attempt; the server does not perform this check.
// Return listener errors as received, such as an occupied port. page is the message shown in the browser.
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
	u, _ := url.Parse(authURL) // Redirect already parsed the URI.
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
			// Ignore a callback from another attempt and keep waiting.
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
		// Send the browser response before closing the listener.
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

// Wait returns the first valid callback's full URL, or an error on context completion or denial, and always closes the listener.
func (w *Waiter) Wait(ctx context.Context) (string, error) {
	defer w.Close()
	select {
	case r := <-w.got:
		return r.url, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Close immediately closes the listener and connections without waiting, so the UI thread can call it repeatedly.
func (w *Waiter) Close() {
	w.once.Do(func() {
		// Serve runs elsewhere and may not have registered this listener yet; close the listener directly as well as the HTTP server.
		w.ln.Close()
		w.srv.Close()
	})
}

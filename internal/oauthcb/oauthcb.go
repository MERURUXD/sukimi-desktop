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
// Return listener errors as received, such as an occupied port. page is the message shown in the browser,
// and lang is the BCP 47 language tag placed on the HTML root element (defaulting to zh-Hans when empty or invalid).
func Listen(authURL, page, lang string) (w *Waiter, open string, err error) {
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
	body := []byte(callbackHTML(page, lang))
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
		rw.Write(body)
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

const defaultLang = "zh-Hans"

func callbackHTML(page, lang string) string {
	return "<!doctype html><html lang=\"" + htmlEscape(normalizeLang(lang)) + "\">" +
		"<head><meta charset=\"utf-8\">" +
		"<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">" +
		"<meta name=\"color-scheme\" content=\"light dark\">" +
		"<title>Sukimi</title>" +
		"<style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;place-items:center;padding:2rem;box-sizing:border-box;font:1rem/1.6 system-ui,-apple-system,sans-serif}main{max-width:36rem;text-align:center}p{margin:0;overflow-wrap:anywhere}</style>" +
		"</head><body><main><p>" + htmlEscape(page) + "</p></main></body></html>"
}

// normalizeLang returns a valid BCP 47 tag or falls back to zh-Hans.
func normalizeLang(lang string) string {
	lang = strings.TrimSpace(lang)
	if lang == "" {
		return defaultLang
	}
	parts := strings.Split(lang, "-")
	for i, part := range parts {
		if i == 0 {
			if len(part) < 2 || len(part) > 3 {
				return defaultLang
			}
			for j := 0; j < len(part); j++ {
				if !isASCIIAlpha(part[j]) {
					return defaultLang
				}
			}
			continue
		}
		if len(part) < 1 || len(part) > 8 {
			return defaultLang
		}
		for j := 0; j < len(part); j++ {
			if !isASCIIAlpha(part[j]) && !isASCIIDigit(part[j]) {
				return defaultLang
			}
		}
	}
	return lang
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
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

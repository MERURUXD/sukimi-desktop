package suwayomi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// 认证响应体可能含令牌或回显的凭据。保留错误链，展示时只用状态码。
// 回复过大的不包：它不带正文，界面要显示“回复过大”那一句；状态码照样经 errors.As 取得到。
func authResponseError(err error) error {
	var status *graphql.HTTPError
	var list gqlerror.List
	switch {
	case errors.Is(err, backend.ErrResponseTooLarge):
		return err
	case errors.As(err, &status):
		return &backend.AuthResponseError{StatusCode: status.StatusCode, Err: err}
	case errors.As(err, &list):
		return &backend.AuthResponseError{Err: err}
	}
	return err
}

const (
	// 提前多久续期，和网页版一致
	refreshLeeway = time.Minute
	// 令牌里读不出过期时间时按服务端默认的 5 分钟算
	defaultAccessTTL = 5 * time.Minute
)

var _ backend.Conn = (*Session)(nil)

// Session 是和一台 Suwayomi 服务端的会话：持有内存里的 access token，过期前用 TokenStore 里的续期令牌换新。
// 它本身就是 graphql.Client，令牌失效时自动续期并重试一次。各方法可从任意 goroutine 调用。
type Session struct {
	base   string
	auth   backend.AuthKind
	store  backend.TokenStore
	http   *http.Client
	anon   graphql.Client
	now    func() time.Time
	signal func() // 续期令牌失效、需要重新登录时调用，可为 nil

	refreshMu sync.Mutex // 同一时间只发一次续期请求

	mu      sync.Mutex
	access  string
	expires time.Time
	epoch   int // 每次登录、退出加一；请求发出后会话换了就不重放

	// 当前账号（见 CurrentUser），只在 userEpoch 等于 epoch 时有效
	user      int
	userEpoch int
	userKnown bool
}

// onSignedOut 在续期令牌失效时于后台 goroutine 调用，可为 nil。
func NewSession(base string, auth backend.AuthKind, store backend.TokenStore, onSignedOut func()) *Session {
	base = strings.TrimRight(base, "/")
	hc := serverHTTPClient(30 * time.Second)
	return &Session{
		base:   base,
		auth:   auth,
		store:  store,
		http:   hc,
		anon:   gqlClient(base+"/api/graphql", bearer{hc, ""}),
		now:    time.Now,
		signal: onSignedOut,
	}
}

func serverHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || !sameOriginURL(req.URL, via[0].URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

func sameOriginURL(a, b *url.URL) bool {
	return a != nil && b != nil &&
		strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Host, b.Host) &&
		a.User == nil && b.User == nil
}

func Probe(ctx context.Context, base string) (backend.ServerInfo, error) {
	base = strings.TrimRight(base, "/")
	c := gqlClient(base+"/api/graphql", bearer{serverHTTPClient(15 * time.Second), ""})
	about, err := AboutServer(ctx, c)
	if err != nil {
		if isHTTPStatus(err, http.StatusUnauthorized) {
			// 连版本都要鉴权的只有 BASIC_AUTH
			return backend.ServerInfo{}, backend.ErrUnsupportedAuth
		}
		return backend.ServerInfo{}, authResponseError(err)
	}
	info := backend.ServerInfo{
		Name: about.AboutServer.Name, Version: about.AboutServer.Version, MinVersion: MinServerVersion,
		Instance: backend.SuwayomiAt(base),
	}
	old, known := ServerTooOld(info.Version)
	info.TooOld, info.VersionUnknown = old, !known
	mode, err := ServerAuthMode(ctx, c)
	switch {
	case err == nil && mode.Settings.AuthMode == AuthModeNone:
		info.Auth = backend.AuthNone
	case err == nil:
		return info, backend.ErrUnsupportedAuth
	case isUnauthorized(err):
		// 要求登录的服务端不肯匿名告诉我们是哪种，登录后再核对（见 Login）
		info.Auth = backend.AuthLogin
	default:
		return info, authResponseError(err)
	}
	return info, nil
}

// Login 不保存密码。
func (s *Session) Login(ctx context.Context, username, password string) error {
	epoch := s.currentEpoch()
	r, err := Login(ctx, s.anon, username, password)
	if err != nil {
		var gqlErrs gqlerror.List
		if errors.As(err, &gqlErrs) {
			return backend.ErrBadLogin
		}
		return authResponseError(err)
	}
	// 匿名时分不清 UI_LOGIN 和 SIMPLE_LOGIN；SIMPLE_LOGIN 发的令牌在 Bearer 里不认
	if s.currentEpoch() != epoch {
		return backend.ErrNoToken
	}
	mode, err := ServerAuthMode(ctx, s.graphQLClient(r.Login.AccessToken))
	if err != nil {
		if isUnauthorized(err) {
			return backend.ErrUnsupportedAuth
		}
		return authResponseError(err)
	}
	if mode.Settings.AuthMode != AuthModeUiLogin {
		return backend.ErrUnsupportedAuth
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch {
		return backend.ErrNoToken
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.store.Save(r.Login.RefreshToken); err != nil {
		return &backend.TokenSaveError{Err: err}
	}
	s.epoch++
	s.setAccess(r.Login.AccessToken)
	return nil
}

// Restore 无有效续期令牌时返回 ErrNoToken。
func (s *Session) Restore(ctx context.Context) error {
	if s.auth == backend.AuthNone {
		return nil
	}
	_, err := s.refreshAt(ctx, "", s.currentEpoch())
	return err
}

func (s *Session) SignOut() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signOutLocked()
}

func (s *Session) signOutLocked() error {
	s.epoch++
	s.access, s.expires = "", time.Time{}
	return s.store.Clear()
}

// AccessToken 在无登录的服务端返回 ""。
func (s *Session) AccessToken(ctx context.Context) (string, error) {
	tok, _, err := s.tokenAndEpoch(ctx)
	return tok, err
}

func (s *Session) Reject(token string) {
	s.rejectAt(token, s.currentEpoch())
}

func (s *Session) rejectAt(token string, epoch int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch == epoch && token != "" && s.access == token {
		s.access, s.expires = "", time.Time{}
	}
}

// refreshAt 在 stale 与当前令牌不同时直接复用后者，避免等锁后重复续期。
func (s *Session) refreshAt(ctx context.Context, stale string, epoch int) (string, error) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	s.mu.Lock()
	if s.epoch != epoch {
		s.mu.Unlock()
		return "", backend.ErrNoToken
	}
	if s.access != "" && s.access != stale && s.now().Add(refreshLeeway).Before(s.expires) {
		tok := s.access
		s.mu.Unlock()
		return tok, nil
	}
	rt, err := s.store.Load()
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	r, err := RefreshToken(ctx, s.anon, rt)
	if err != nil {
		var gqlErrs gqlerror.List
		if !errors.As(err, &gqlErrs) && !isHTTPStatus(err, http.StatusUnauthorized) {
			// 断网、服务端停机：保留登录态，下次再试
			return "", authResponseError(err)
		}
		s.mu.Lock()
		if s.epoch != epoch {
			s.mu.Unlock()
			return "", backend.ErrNoToken
		}
		s.signOutLocked()
		s.mu.Unlock()
		if s.signal != nil {
			s.signal()
		}
		return "", backend.ErrNoToken
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch {
		return "", backend.ErrNoToken
	}
	s.setAccess(r.RefreshToken.AccessToken)
	return s.access, nil
}

// setAccess 要在持有 mu 时调用。
func (s *Session) setAccess(tok string) {
	s.access = tok
	s.expires = s.now().Add(defaultAccessTTL)
	if exp, ok := jwtExpiry(tok); ok {
		s.expires = exp
	}
}

func (s *Session) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	tok, epoch, err := s.tokenAndEpoch(ctx)
	if err != nil {
		return err
	}
	do := func(token string) (graphql.Response, json.RawMessage, error) {
		var data json.RawMessage
		wire := graphql.Response{Data: &data}
		err := s.graphQLClient(token).MakeRequest(ctx, req, &wire)
		return wire, data, err
	}
	wire, data, err := do(tok)
	if s.currentEpoch() != epoch {
		return backend.ErrNoToken
	}
	// 返回了部分结果时，服务端可能已经执行写入，不能因另一字段报错而重放。
	if s.auth == backend.AuthLogin && isUnauthorized(err) && !hasGraphQLResult(data) {
		s.rejectAt(tok, epoch)
		tok, err = s.refreshAt(ctx, tok, epoch)
		if err != nil {
			return err
		}
		if s.currentEpoch() != epoch {
			return backend.ErrNoToken
		}
		wire, data, err = do(tok)
	}
	if s.currentEpoch() != epoch {
		return backend.ErrNoToken
	}
	resp.Errors, resp.Extensions = wire.Errors, wire.Extensions
	if err != nil || len(data) == 0 {
		return err
	}
	return json.Unmarshal(data, &resp.Data)
}

func (s *Session) graphQLClient(token string) graphql.Client {
	return gqlClient(s.base+"/api/graphql", bearer{s.http, token})
}

func hasGraphQLResult(data json.RawMessage) bool {
	if len(data) == 0 {
		return false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return true
	}
	for _, value := range fields {
		if !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return true
		}
	}
	return false
}

func (s *Session) Fetch(ctx context.Context, path string) ([]byte, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, backend.ErrInvalidFilePath
	}
	get := func(tok string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path, nil)
		if err != nil {
			return nil, err
		}
		return bearer{s.http, tok}.Do(req)
	}
	tok, epoch, err := s.tokenAndEpoch(ctx)
	if err != nil {
		return nil, err
	}
	res, err := get(tok)
	if err == nil && res.StatusCode == http.StatusUnauthorized && s.auth == backend.AuthLogin {
		res.Body.Close()
		s.rejectAt(tok, epoch)
		if tok, err = s.refreshAt(ctx, tok, epoch); err != nil {
			return nil, err
		}
		if s.currentEpoch() != epoch {
			return nil, backend.ErrNoToken
		}
		res, err = get(tok)
	}
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if s.currentEpoch() != epoch {
		return nil, backend.ErrNoToken
	}
	if res.StatusCode != http.StatusOK {
		return nil, &backend.FileStatusError{Path: path, Status: res.Status}
	}
	data, err := backend.ReadFile(res.Body)
	if s.currentEpoch() != epoch {
		return nil, backend.ErrNoToken
	}
	return data, err
}

func (s *Session) tokenAndEpoch(ctx context.Context) (string, int, error) {
	s.mu.Lock()
	epoch := s.epoch
	if s.auth == backend.AuthNone {
		s.mu.Unlock()
		return "", epoch, nil
	}
	tok, ok := s.access, s.access != "" && s.now().Add(refreshLeeway).Before(s.expires)
	s.mu.Unlock()
	if ok {
		return tok, epoch, nil
	}
	tok, err := s.refreshAt(ctx, tok, epoch)
	return tok, epoch, err
}

func (s *Session) currentEpoch() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

func (s *Session) Live() *Live { return &Live{URL: s.base, Tokens: s} }

type bearer struct {
	c     *http.Client
	token string
}

// Do 带上令牌（为空时不带）发请求，响应体限在 backend.MaxResponseBytes：
// genqlient 把 JSON 回复整个解码进内存，异常或恶意的服务端回几个 GB 也会照读。
// 拿到响应头就返回，文件请求（Fetch）凭状态码就能续期或报错，不必等出错回复读完。
func (b bearer) Do(r *http.Request) (*http.Response, error) {
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	res, err := b.c.Do(r)
	if err != nil {
		return nil, err
	}
	res.Body = backend.LimitBody(res.Body)
	return res, nil
}

// graphQLDoer 是交给 genqlient 的 bearer：出错回复在这里读完，直接报成 genqlient 同样的 *graphql.HTTPError。
// 读好的正文不再交回 genqlient：它会整个再读一份，接近上限的出错回复就要占两份内存。
type graphQLDoer struct{ bearer }

func gqlClient(url string, b bearer) graphql.Client { return graphql.NewClient(url, graphQLDoer{b}) }

func (d graphQLDoer) Do(r *http.Request) (*http.Response, error) {
	res, err := d.bearer.Do(r)
	if err != nil || res.StatusCode == http.StatusOK {
		return res, err
	}
	// genqlient 把出错回复的读取错误转成纯文本塞进 HTTPError，界面认不出“响应过大”，
	// 只能把那行英文诊断原样显示。过大就报一个两边都认得的错误。
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if errors.Is(err, backend.ErrResponseTooLarge) {
		return nil, oversizeStatus{&graphql.HTTPError{StatusCode: res.StatusCode}}
	}
	if err != nil {
		body = []byte(fmt.Sprintf("<unreadable: %v>", err))
	}
	return nil, httpError(res.StatusCode, body)
}

// httpError 照 genqlient（v0.8.1 graphql/client.go 的 MakeRequest）把非 200 的回复做成 *graphql.HTTPError：
// 正文是 GraphQL 回复就解出来，不是就整段当一条错误消息。Do 报的错 genqlient 原样返回。
func httpError(status int, body []byte) *graphql.HTTPError {
	var resp graphql.Response
	if err := json.Unmarshal(body, &resp); err != nil {
		return &graphql.HTTPError{StatusCode: status, Response: graphql.Response{Errors: gqlerror.List{&gqlerror.Error{Message: string(body)}}}}
	}
	return &graphql.HTTPError{StatusCode: status, Response: resp}
}

// oversizeStatus 是出错回复过大：错误链上只有 backend.ErrResponseTooLarge，界面按消息目录显示一句；
// 状态码只经 As 交给 errors.As(*graphql.HTTPError)（鉴权失效靠它认），不当成另一条原因显示。
type oversizeStatus struct{ status *graphql.HTTPError }

func (e oversizeStatus) Error() string { return backend.ErrResponseTooLarge.Error() }
func (e oversizeStatus) Unwrap() error { return backend.ErrResponseTooLarge }
func (e oversizeStatus) As(target any) bool {
	if p, ok := target.(**graphql.HTTPError); ok {
		*p = e.status
		return true
	}
	return false
}

// Suwayomi 会在 HTTP 200 中以 GraphQL Unauthorized 错误返回鉴权失效。
func isUnauthorized(err error) bool {
	if err == nil {
		return false
	}
	if isHTTPStatus(err, http.StatusUnauthorized) {
		return true
	}
	var list gqlerror.List
	if errors.As(err, &list) {
		for _, e := range list {
			if strings.Contains(e.Message, "Unauthorized") {
				return true
			}
		}
	}
	return false
}

func isHTTPStatus(err error, code int) bool {
	var h *graphql.HTTPError
	return errors.As(err, &h) && h.StatusCode == code
}

// 不校验 JWT 签名，仅读取 exp 安排续期时间。
func jwtExpiry(tok string) (time.Time, bool) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var c struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(b, &c) != nil || c.Exp == 0 {
		return time.Time{}, false
	}
	return time.Unix(c.Exp, 0), true
}

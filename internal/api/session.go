package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// AuthKind 是服务端的登录方式。只支持无登录和 UI_LOGIN，其余在 Probe 时报 ErrUnsupportedAuth。
type AuthKind int

const (
	AuthNone AuthKind = iota
	AuthLogin
)

var (
	ErrUnsupportedAuth = errors.New("服务端的登录方式不受支持，请在服务端改为无登录或 UI_LOGIN")
	ErrBadLogin        = errors.New("用户名或密码不对")
)

// ServerInfo 是 Probe 查到的服务端信息。
type ServerInfo struct {
	Name, Version string
	Auth          AuthKind
}

const (
	// 提前多久续期，和网页版一致
	refreshLeeway = time.Minute
	// 令牌里读不出过期时间时按服务端默认的 5 分钟算
	defaultAccessTTL = 5 * time.Minute
)

// Session 是和一台服务端的会话：持有内存里的 access token，过期前用 TokenStore 里的续期令牌换新。
// 它本身就是 graphql.Client，令牌失效时自动续期并重试一次。各方法可从任意 goroutine 调用。
type Session struct {
	base   string
	auth   AuthKind
	store  TokenStore
	http   *http.Client
	anon   graphql.Client
	now    func() time.Time
	signal func() // 续期令牌失效、需要重新登录时调用，可为 nil

	refreshMu sync.Mutex // 同一时间只发一次续期请求

	mu      sync.Mutex
	access  string
	expires time.Time
	epoch   int // 每次登录、退出加一；请求发出后会话换了就不重放
}

// NewSession 建立会话。base 是服务端地址（https://…），auth 来自 Probe。
// onSignedOut 在续期令牌失效时调用（后台 goroutine 里），可为 nil。
func NewSession(base string, auth AuthKind, store TokenStore, onSignedOut func()) *Session {
	base = strings.TrimRight(base, "/")
	hc := &http.Client{Timeout: 30 * time.Second}
	return &Session{
		base:   base,
		auth:   auth,
		store:  store,
		http:   hc,
		anon:   graphql.NewClient(base+"/api/graphql", hc),
		now:    time.Now,
		signal: onSignedOut,
	}
}

// Probe 匿名查询服务端版本和登录方式，不需要令牌。
func Probe(ctx context.Context, base string) (ServerInfo, error) {
	base = strings.TrimRight(base, "/")
	c := graphql.NewClient(base+"/api/graphql", &http.Client{Timeout: 15 * time.Second})
	about, err := AboutServer(ctx, c)
	if err != nil {
		if isHTTPStatus(err, http.StatusUnauthorized) {
			// 连版本都要鉴权的只有 BASIC_AUTH
			return ServerInfo{}, ErrUnsupportedAuth
		}
		return ServerInfo{}, err
	}
	info := ServerInfo{Name: about.AboutServer.Name, Version: about.AboutServer.Version}
	mode, err := ServerAuthMode(ctx, c)
	switch {
	case err == nil && mode.Settings.AuthMode == AuthModeNone:
		info.Auth = AuthNone
	case err == nil:
		return info, ErrUnsupportedAuth
	case isUnauthorized(err):
		// 要求登录的服务端不肯匿名告诉我们是哪种，登录后再核对（见 Login）
		info.Auth = AuthLogin
	default:
		return info, err
	}
	return info, nil
}

// Login 用账号密码换令牌。密码只用这一次，不保存。
func (s *Session) Login(ctx context.Context, username, password string) error {
	r, err := Login(ctx, s.anon, username, password)
	if err != nil {
		var gqlErrs gqlerror.List
		if errors.As(err, &gqlErrs) {
			return ErrBadLogin
		}
		return err
	}
	if err := s.store.Save(r.Login.RefreshToken); err != nil {
		return fmt.Errorf("保存登录令牌失败：%w", err)
	}
	s.mu.Lock()
	s.epoch++
	s.setAccess(r.Login.AccessToken)
	s.mu.Unlock()

	// 匿名时分不清 UI_LOGIN 和 SIMPLE_LOGIN；SIMPLE_LOGIN 发的令牌在 Bearer 里不认
	mode, err := ServerAuthMode(ctx, s)
	if err != nil {
		s.SignOut()
		if isUnauthorized(err) {
			return ErrUnsupportedAuth
		}
		return err
	}
	if mode.Settings.AuthMode != AuthModeUiLogin {
		s.SignOut()
		return ErrUnsupportedAuth
	}
	return nil
}

// Restore 用保存的续期令牌恢复会话。没有保存或已失效时返回 ErrNoToken，需要登录。
func (s *Session) Restore(ctx context.Context) error {
	if s.auth == AuthNone {
		return nil
	}
	_, err := s.refresh(ctx, "")
	return err
}

// SignOut 清掉内存和本机保存的令牌。
func (s *Session) SignOut() {
	s.mu.Lock()
	s.epoch++
	s.access, s.expires = "", time.Time{}
	s.mu.Unlock()
	s.store.Clear()
}

// AccessToken 返回可用的 access token，快过期时先续期。无登录的服务端返回 ""。
func (s *Session) AccessToken(ctx context.Context) (string, error) {
	if s.auth == AuthNone {
		return "", nil
	}
	s.mu.Lock()
	tok, ok := s.access, s.access != "" && s.now().Add(refreshLeeway).Before(s.expires)
	s.mu.Unlock()
	if ok {
		return tok, nil
	}
	return s.refresh(ctx, tok)
}

// Reject 记下服务端拒绝了 token；还是当前令牌的话作废它，下次重新续期。
func (s *Session) Reject(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if token != "" && s.access == token {
		s.access, s.expires = "", time.Time{}
	}
}

// refresh 换新的 access token。stale 是调用方手里已不能用的令牌：
// 排队等锁期间别人已经换过了，就直接用新的，不重复续期。
func (s *Session) refresh(ctx context.Context, stale string) (string, error) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	s.mu.Lock()
	if s.access != "" && s.access != stale && s.now().Add(refreshLeeway).Before(s.expires) {
		tok := s.access
		s.mu.Unlock()
		return tok, nil
	}
	epoch := s.epoch
	s.mu.Unlock()

	rt, err := s.store.Load()
	if err != nil {
		return "", err
	}
	r, err := RefreshToken(ctx, s.anon, rt)
	if err != nil {
		var gqlErrs gqlerror.List
		if !errors.As(err, &gqlErrs) && !isHTTPStatus(err, http.StatusUnauthorized) {
			// 断网、服务端停机：保留登录态，下次再试
			return "", err
		}
		s.mu.Lock()
		changed, tok := s.epoch != epoch, s.access
		s.mu.Unlock()
		if changed {
			// 期间重新登录或退出过，旧续期令牌失败不影响新会话
			return tok, noTokenIfEmpty(tok)
		}
		s.SignOut()
		if s.signal != nil {
			s.signal()
		}
		return "", ErrNoToken
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch {
		// 期间重新登录或退出过：这次换到的是旧会话的令牌，不能用
		return s.access, noTokenIfEmpty(s.access)
	}
	s.setAccess(r.RefreshToken.AccessToken)
	return s.access, nil
}

func noTokenIfEmpty(tok string) error {
	if tok == "" {
		return ErrNoToken
	}
	return nil
}

// setAccess 要在持有 mu 时调用。
func (s *Session) setAccess(tok string) {
	s.access = tok
	s.expires = s.now().Add(defaultAccessTTL)
	if exp, ok := jwtExpiry(tok); ok {
		s.expires = exp
	}
}

// MakeRequest 让 Session 当 graphql.Client 用：带上令牌，令牌失效时续期后重试一次。
func (s *Session) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	data := resp.Data
	tok, epoch, err := s.tokenAndEpoch(ctx)
	if err != nil {
		return err
	}
	err = graphql.NewClient(s.base+"/api/graphql", bearer{s.http, tok}).MakeRequest(ctx, req, resp)
	if !isUnauthorized(err) || s.auth == AuthNone {
		return err
	}
	s.Reject(tok)
	tok, err = s.refresh(ctx, tok)
	if err != nil {
		return err
	}
	if s.currentEpoch() != epoch {
		return ErrNoToken
	}
	*resp = graphql.Response{Data: data}
	return graphql.NewClient(s.base+"/api/graphql", bearer{s.http, tok}).MakeRequest(ctx, req, resp)
}

// Fetch 带令牌 GET 服务端上的文件（封面、漫画页），path 是服务端给的相对路径。
func (s *Session) Fetch(ctx context.Context, path string) ([]byte, error) {
	get := func(tok string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path, nil)
		if err != nil {
			return nil, err
		}
		return bearer{s.http, tok}.Do(req)
	}
	tok, _, err := s.tokenAndEpoch(ctx)
	if err != nil {
		return nil, err
	}
	res, err := get(tok)
	if err == nil && res.StatusCode == http.StatusUnauthorized && s.auth == AuthLogin {
		res.Body.Close()
		s.Reject(tok)
		if tok, err = s.refresh(ctx, tok); err != nil {
			return nil, err
		}
		res, err = get(tok)
	}
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("取 %s 失败：%s", path, res.Status)
	}
	return io.ReadAll(res.Body)
}

func (s *Session) tokenAndEpoch(ctx context.Context) (string, int, error) {
	epoch := s.currentEpoch()
	tok, err := s.AccessToken(ctx)
	return tok, epoch, err
}

func (s *Session) currentEpoch() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

// Live 返回用这个会话鉴权的订阅连接。
func (s *Session) Live() *Live { return &Live{URL: s.base, Tokens: s} }

type bearer struct {
	c     *http.Client
	token string
}

func (b bearer) Do(r *http.Request) (*http.Response, error) {
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.c.Do(r)
}

// isUnauthorized 认两种失效：HTTP 401，以及 200 里带 Unauthorized 的 GraphQL 错误（Suwayomi 两种都会发）。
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

// jwtExpiry 读 JWT 里的 exp。只用来安排续期时间，不校验签名。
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

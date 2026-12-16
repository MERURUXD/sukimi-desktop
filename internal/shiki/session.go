// Package shiki 是连 Shiki 服务端的 backend.Conn 实现，建在 Shiki 仓库的 client 包上。
package shiki

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Name 是 Shiki 在 /info 里报的名字，Probe 只认它。
const Name = "Shiki"

// ErrNotShiki：服务端答了 /info 却不是 Shiki（多半是 Suwayomi），该按别的后端试。
var ErrNotShiki = errors.New("不是 Shiki 服务端")

const probeTimeout = 15 * time.Second

// requestTimeout 是普通请求从发出到读完响应的上限：睡眠唤醒、NAT 半开后连接不会自己断，
// 不设上限界面就一直转圈。事件流与备份上传下载（最大 256 MiB）不受它管。
var requestTimeout = 60 * time.Second

// newHTTP 不设 http.Client 的整体超时（它连事件流一起掐），由 deadlines 按请求定。
// 等响应头有上限；跳转只跟同一来源，令牌不发给别的主机。
func newHTTP() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{Transport: deadlines{t}, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || !sameOrigin(req.URL, via[0].URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

// deadlines 给普通请求套上 requestTimeout，读完或关掉响应体才放开；响应体限在 backend.MaxResponseBytes。
type deadlines struct{ next http.RoundTripper }

func (d deadlines) RoundTrip(req *http.Request) (*http.Response, error) {
	// 跳转过来的请求按最初那一个定：普通请求跳到备份或事件流的路径，调用方照样当 JSON 解码，不能放开上限
	first := req
	for first.Response != nil && first.Response.Request != nil {
		first = first.Response.Request
	}
	path := first.URL.Path
	if untimed(path) {
		resp, err := d.next.RoundTrip(req)
		if err == nil && !streamed(path) {
			resp.Body = backend.LimitBody(resp.Body)
		}
		return resp, err
	}
	ctx, cancel := context.WithTimeout(req.Context(), requestTimeout)
	resp, err := d.next.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	// client 包把 JSON 回复整个解码进内存：普通响应限在 backend.MaxResponseBytes，异常或恶意的服务端回几个 GB 也读不进来
	resp.Body = &cancelBody{backend.LimitBody(resp.Body), cancel}
	return resp, nil
}

// untimed 是不套 requestTimeout 的请求：事件流一直开着，备份上传下载可能很久。
func untimed(path string) bool {
	return strings.HasSuffix(path, "/events") || strings.Contains(path, "/backup/")
}

// streamed 是响应体不解码进内存、不受大小上限管的请求：事件流和导出的备份文件。
// 备份的校验、导入、预览回的是 JSON，照样限。
func streamed(path string) bool {
	return strings.HasSuffix(path, "/events") || strings.HasSuffix(path, "/backup/export")
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host) && a.User == nil && b.User == nil
}

// minAPILevel 是本客户端要的 Shiki 接口级别：1 起摘要带最先没读的一话，2 起导入能指定 Suwayomi 账号。
// 更旧的 Shiki 当作过旧不连，不为它留退路；它的版本号（开发版是 dev）比不出新旧，所以按级别认。
const minAPILevel = 2

// Probe 认服务端：答了 /info、名字是 Shiki、带着实例 ID 才算。答了别的报 ErrNotShiki；
// 连不上原样报错，不用再按别的后端试。
func Probe(ctx context.Context, base string) (backend.ServerInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return probe(ctx, remote(base)())
}

// ProbeLocal 认进程内的 Shiki（h 是内置模式的 handler）。
func ProbeLocal(ctx context.Context, h http.Handler) (backend.ServerInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return probe(ctx, inProcess(h)())
}

func probe(ctx context.Context, c *client.Client) (backend.ServerInfo, error) {
	info, err := c.Info(ctx)
	var ue *url.Error
	var ne net.Error
	var ce *client.Error
	switch {
	case errors.As(err, &ue) || errors.As(err, &ne) || ctx.Err() != nil || errors.Is(err, backend.ErrResponseTooLarge):
		// 回了超大响应的也照实报，不当成「不是 Shiki」再按 Suwayomi 试一遍
		return backend.ServerInfo{}, err
	case errors.As(err, &ce) && (ce.Status >= 500 || ce.Status == http.StatusTooManyRequests):
		// 服务端（或它前面的反代）这会儿答不上来，换 Suwayomi 再问只会把原因盖成认证错误。
		// 401、403 仍往下按 Suwayomi 认：BASIC_AUTH 的 Suwayomi 连 /info 都要鉴权
		return backend.ServerInfo{}, serverError(err)
	case err != nil || info.Name != Name || info.InstanceID == "":
		return backend.ServerInfo{}, ErrNotShiki
	}
	out := backend.ServerInfo{
		Name: info.Name, Version: info.Version, Auth: backend.AuthLogin,
		Instance: backend.Instance{Kind: backend.Shiki, ID: info.InstanceID},
	}
	if info.APILevel < minAPILevel {
		out.TooOld = true
		return out, nil
	}
	if !info.AuthRequired {
		out.Auth = backend.AuthNone
	}
	if info.SetupRequired {
		return out, backend.ErrSetupRequired
	}
	return out, nil
}

// dial 每轮登录开一个新 client：远程的走网络，内置的直接调 handler。
type dial func() *client.Client

func remote(base string) dial {
	base = strings.TrimRight(base, "/")
	return func() *client.Client { return client.New(base, newHTTP()) }
}

func inProcess(h http.Handler) dial {
	return func() *client.Client { return client.NewInProcess(h) }
}

// Session 是一次到 Shiki 的连接。续期令牌一次一换，每次换了都存进 store；
// 退出登录后换一个 client，旧 client 晚到的续期结果不再存。
type Session struct {
	dial   dial
	auth   backend.AuthKind
	store  backend.TokenStore
	signal func()

	mu    sync.Mutex
	epoch int
	c     *client.Client
	user  int64
	lost  bool // 这一轮登录已经失效、通知过了
	// saveErr 是这一轮最近一次没存上的续期令牌，登录、恢复时报给界面
	saveErr error
	admin   bool // 当前账号是管理员，随账号号一起记
	// names 是上次取到的图源名，图源列表一时取不到时先用它（只整份替换，不就地改）
	names map[int64]string

	capability *apiCapability
}

// onSignedOut 在登录失效（续期令牌被拒）时于后台 goroutine 调用一次，可为 nil。
func NewSession(base string, auth backend.AuthKind, store backend.TokenStore, onSignedOut func()) *Session {
	return newSession(remote(base), auth, store, onSignedOut)
}

// NewLocal 连进程内的 Shiki：内置模式不登录，所有请求都是本机用户。
func NewLocal(h http.Handler) *Session {
	return newSession(inProcess(h), backend.AuthNone, &backend.MemoryTokens{}, nil)
}

func newSession(d dial, auth backend.AuthKind, store backend.TokenStore, onSignedOut func()) *Session {
	s := &Session{dial: d, auth: auth, store: store, signal: onSignedOut}
	s.c = s.newClient(0)
	return s
}

func (s *Session) newClient(epoch int) *client.Client {
	c := s.dial()
	c.OnSession = func(se api.Session) { s.saved(epoch, se) }
	return c
}

func (s *Session) Kind() backend.Kind { return backend.Shiki }

// saved 记下新的一轮会话：账号与续期令牌。存不上只能记日志——续期已经换掉了旧令牌，
// 下次启动要重新登录。
func (s *Session) saved(epoch int, se api.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch {
		return
	}
	s.user, s.admin, s.lost = se.User.ID, se.User.Role == roleAdmin, false
	if err := s.store.Save(se.RefreshToken); err != nil {
		s.saveErr = &backend.TokenSaveError{Err: err}
	}
}

// conn 返回这一轮的 client 与它的轮次。
func (s *Session) conn() (*client.Client, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c, s.epoch
}

// fail 把 client 的错误换成界面认得的：会话被拒说明续期也失败了，这一轮登录作废、通知一次。
func (s *Session) fail(epoch int, err error) error {
	if !client.IsCode(err, api.CodeUnauthorized) {
		return serverError(err)
	}
	s.mu.Lock()
	notify := s.epoch == epoch && !s.lost && s.auth == backend.AuthLogin
	if notify {
		s.lost = true
		s.store.Clear()
	}
	s.mu.Unlock()
	if notify && s.signal != nil {
		go s.signal()
	}
	return backend.ErrNoToken
}

var serverErrors = map[string]error{
	api.CodeForbidden:       backend.ErrForbidden,
	api.CodeNotFound:        backend.ErrNotFound,
	api.CodeInvalid:         backend.ErrRejected,
	api.CodeConflict:        backend.ErrRejected,
	api.CodeTooLarge:        backend.ErrRejected,
	api.CodeUnavailable:     backend.ErrUnavailable,
	api.CodeUpstream:        backend.ErrUpstream,
	api.CodeTooManyRequests: backend.ErrServerBusy,
	api.CodeInternal:        backend.ErrServer,
	api.CodeNoPublicKey:     backend.ErrNoStoreKey,
}

// serverError 给服务端回的错误标上领域里的种类，原错误留在链上。
func serverError(err error) error {
	var ce *client.Error
	if !errors.As(err, &ce) {
		return err
	}
	if k := ce.KeyChange; ce.Code == api.CodeKeyChanged && k != nil {
		return &backend.StoreKeyChangedError{Change: backend.StoreKeyChange{Store: strconv.FormatInt(k.RepoID, 10),
			PublicKey: k.PublicKey, Fingerprint: k.Fingerprint, NewPublicKey: k.NewPublicKey, NewFingerprint: k.NewFingerprint}, Err: err}
	}
	kind, ok := serverErrors[ce.Code]
	if !ok {
		kind = backend.ErrServer
	}
	return &backend.ServerError{Kind: kind, Detail: ce.Message, Err: err}
}

// call 用这一轮的 client 调 fn，错误经 fail 换过。
func call[T any](ctx context.Context, s *Session, fn func(*client.Client) (T, error)) (T, error) {
	c, epoch := s.conn()
	return callOn(s, c, epoch, fn)
}

func callOn[T any](s *Session, c *client.Client, epoch int, fn func(*client.Client) (T, error)) (T, error) {
	v, err := fn(c)
	if err != nil {
		var zero T
		return zero, s.fail(epoch, err)
	}
	if s.current() != epoch {
		var zero T
		return zero, backend.ErrNoToken
	}
	return v, nil
}

// do 是不带结果的 call。
func do(ctx context.Context, s *Session, fn func(*client.Client) error) error {
	_, err := call(ctx, s, func(c *client.Client) (struct{}, error) { return struct{}{}, fn(c) })
	return err
}

func (s *Session) current() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

// Login 不保存密码。
func (s *Session) Login(ctx context.Context, username, password string) error {
	c, epoch := s.conn()
	_, err := c.Login(ctx, username, password)
	switch {
	case client.IsCode(err, api.CodeUnauthorized):
		return backend.ErrBadLogin
	case client.IsCode(err, api.CodeTooManyRequests):
		return backend.ErrTooManyLogins
	case err != nil:
		return serverError(err)
	}
	return s.takeSaveErr(epoch)
}

func (s *Session) takeSaveErr(epoch int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch {
		return backend.ErrNoToken
	}
	err := s.saveErr
	s.saveErr = nil
	return err
}

// Restore 用存着的续期令牌接上会话，没有或被拒时返回 ErrNoToken。
func (s *Session) Restore(ctx context.Context) error {
	if s.auth == backend.AuthNone {
		_, err := s.Me(ctx)
		return err
	}
	tok, err := s.store.Load()
	if err != nil {
		return backend.ErrNoToken
	}
	c, epoch := s.conn()
	c.SetSession(api.Session{RefreshToken: tok})
	if _, err := s.Me(ctx); err != nil {
		return err
	}
	return s.takeSaveErr(epoch)
}

// Me 查当前账号，顺带记下账号号。
func (s *Session) Me(ctx context.Context) (api.User, error) {
	u, err := call(ctx, s, func(c *client.Client) (api.User, error) { return c.Me(ctx) })
	if err == nil {
		s.mu.Lock()
		s.user, s.admin = u.ID, u.Role == roleAdmin
		s.mu.Unlock()
	}
	return u, err
}

const roleAdmin = "admin"

// Admin 是会话恢复或登录时查到的角色。
func (s *Session) Admin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.admin
}

// SignOut 作废服务端上的这一轮会话（尽力而为，在后台发），删掉本机令牌；删不掉时报错。
func (s *Session) SignOut() error {
	s.mu.Lock()
	old := s.c
	s.epoch++
	s.c, s.user, s.admin, s.lost = s.newClient(s.epoch), 0, false, false
	err := s.store.Clear()
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		old.Logout(ctx)
	}()
	return err
}

func (s *Session) CurrentUser(ctx context.Context) (int, error) {
	s.mu.Lock()
	id := s.user
	s.mu.Unlock()
	if id > 0 {
		return int(id), nil
	}
	u, err := s.Me(ctx)
	if err != nil {
		return 0, err
	}
	if u.ID <= 0 {
		return 0, backend.ErrAccountUnknown
	}
	return int(u.ID), nil
}

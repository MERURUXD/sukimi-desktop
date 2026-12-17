// Package connect 认出地址上的服务端并开会话。界面只经这里碰到具体后端的实现，
// 别的地方都只认 internal/backend。
package connect

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync"
	"sync/atomic"

	shikiserver "github.com/MERURUXD/shiki"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
)

// SuwayomiMinVersion 是支持的最旧 Suwayomi，登录页上写给用户看。
const SuwayomiMinVersion = suwayomi.MinServerVersion

// LocalAddr 是内置 Shiki 的地址。它不是网址：连它就在本进程里跑一个 Shiki，不开端口。
const LocalAddr = "shiki://local"

// ErrNoLocal：没有本机数据目录，内置 Shiki 无处存数据。
var ErrNoLocal = errors.New("no data directory for the built-in Shiki")

// LocalError 是内置 Shiki 起不来，与「连不上」分开说；Kind 是其中用户能处理的几种。
type LocalError struct {
	Err  error
	Kind LocalKind
	// Aside 是恢复中断时留着的原数据，Dir 是它该回去的数据目录；只有 LocalRestoreInterrupted 有
	Aside, Dir string
}

type LocalKind int

const (
	LocalOther              LocalKind = iota
	LocalInUse                        // 数据目录被别的 Shiki 占着
	LocalTooNew                       // 数据由更新的版本写入，这一版不动它
	LocalNotShiki                     // 数据库文件不是 Shiki 的，原样留着
	LocalRestoreInterrupted           // 上次恢复备份中断，数据目录不在了
)

func localError(err error) *LocalError {
	var ie *shikiserver.InterruptedRestoreError
	switch {
	case errors.Is(err, shikiserver.ErrDataDirInUse):
		return &LocalError{Err: err, Kind: LocalInUse}
	case errors.Is(err, shikiserver.ErrDataTooNew):
		return &LocalError{Err: err, Kind: LocalTooNew}
	case errors.Is(err, shikiserver.ErrNotShikiData):
		return &LocalError{Err: err, Kind: LocalNotShiki}
	case errors.As(err, &ie):
		return &LocalError{Err: err, Kind: LocalRestoreInterrupted, Aside: ie.Aside, Dir: ie.DataDir}
	}
	return &LocalError{Err: err}
}

func (e *LocalError) Error() string { return "built-in Shiki: " + e.Err.Error() }
func (e *LocalError) Unwrap() error { return e.Err }

// Dialer 认地址、开会话，也管内置的 Shiki：第一次连 LocalAddr 时在 dir 里起，StopLocal 时关。
// 内置会话的请求经 Dialer 转给当时在跑的那个，关了以后回 503。
type Dialer struct {
	dir      string
	location *string

	mu  sync.Mutex // 起与关排队，不会两个同时开数据目录
	srv atomic.Pointer[shikiserver.Server]
}

// NewDialer 的 dir 是内置 Shiki 的数据目录，空的话没有内置模式。
func NewDialer(dir string) *Dialer { return &Dialer{dir: dir} }

// ExistingDialer 只打开迁移过的书库。外接卷断开时不能在挂载点新建空库。
func ExistingDialer(dir, id string) *Dialer { return &Dialer{dir: dir, location: &id} }

// LocalDir 是内置 Shiki 的数据目录，空的话没有内置模式（没有 Dialer 也一样）。
func (d *Dialer) LocalDir() string {
	if d == nil {
		return ""
	}
	return d.dir
}

// Probe 问出服务端是哪种后端、名字、版本与登录方式。
func (d *Dialer) Probe(ctx context.Context, addr string) (backend.ServerInfo, error) {
	if addr != LocalAddr {
		return probe(ctx, addr)
	}
	if err := d.startLocal(ctx); err != nil {
		return backend.ServerInfo{}, err
	}
	return shiki.ProbeLocal(ctx, http.HandlerFunc(d.serveLocal))
}

// Open 按 Probe 认出的后端开会话；onSignedOut 在令牌失效、得重新登录时调用。
func (d *Dialer) Open(addr string, info backend.ServerInfo, store backend.TokenStore, onSignedOut func()) backend.Conn {
	if addr == LocalAddr {
		return shiki.NewLocal(http.HandlerFunc(d.serveLocal))
	}
	return open(addr, info, store, onSignedOut)
}

var stampShikiVersion sync.Once

// embeddedShikiVersion：内置 Shiki 的版本号要打包时用 ldflags 设，没设（为 dev）时取依赖的模块版本，
// 关于页与备份里才不是 dev。
func embeddedShikiVersion(v string) string {
	if v != "dev" {
		return v
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return v
	}
	for _, d := range bi.Deps {
		if d.Path != shikiModule {
			continue
		}
		if d.Replace != nil {
			d = d.Replace
		}
		if d.Version != "" && d.Version != "(devel)" {
			return d.Version
		}
	}
	return v
}

const shikiModule = "github.com/MERURUXD/shiki"

func (d *Dialer) startLocal(ctx context.Context) error {
	if d.dir == "" {
		return &LocalError{Err: ErrNoLocal}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.srv.Load() != nil {
		return nil
	}
	if d.location != nil {
		if err := storage.CheckLibrary(d.dir, *d.location); err != nil {
			return localError(err)
		}
	}
	stampShikiVersion.Do(func() { shikiserver.Version = embeddedShikiVersion(shikiserver.Version) })
	// 服务端活得比这次连接长，起的时候不跟着连接取消
	srv, err := shikiserver.New(context.WithoutCancel(ctx), shikiserver.Options{DataDir: d.dir, Embedded: true, Log: slog.Default()})
	if err != nil {
		return localError(err)
	}
	d.srv.Store(srv)
	return nil
}

func (d *Dialer) serveLocal(w http.ResponseWriter, r *http.Request) {
	srv := d.srv.Load()
	if srv == nil {
		http.Error(w, "built-in Shiki is not running", http.StatusServiceUnavailable)
		return
	}
	srv.Handler().ServeHTTP(w, r)
}

// StopLocal 关掉内置 Shiki（没在跑就什么也不做）：不再接新请求，等手里的请求做完，
// ctx 到期就不等了。换去别的服务端与退出时调用，免得没人看着的定时更新还在跑、数据目录还占着。
func (d *Dialer) StopLocal(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	srv := d.srv.Swap(nil)
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

// probe 先按 Shiki 认，答了却不是 Shiki 再按 Suwayomi 认；连不上就不再试第二种。
func probe(ctx context.Context, addr string) (backend.ServerInfo, error) {
	info, err := shiki.Probe(ctx, addr)
	if !errors.Is(err, shiki.ErrNotShiki) {
		return info, err
	}
	return suwayomi.Probe(ctx, addr)
}

func open(addr string, info backend.ServerInfo, store backend.TokenStore, onSignedOut func()) backend.Conn {
	if info.Instance.Kind == backend.Shiki {
		return shiki.NewSession(addr, info.Auth, store, onSignedOut)
	}
	return suwayomi.NewSession(addr, info.Auth, store, onSignedOut)
}

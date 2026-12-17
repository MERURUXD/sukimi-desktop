// Package backend defines the interfaces, types, and errors shared by the UI
// and server adapters. It does not depend on a concrete adapter.
package backend

import (
	"context"
	"errors"
	"fmt"
)

// Conn is a connection to one server. Its methods may be called from any
// goroutine. Optional capabilities live in separate interfaces; a successful
// type assertion does not imply that the connected server version supports them.
type Conn interface {
	Kind() Kind
	Books
	Feeds
	Catalog
	Extensions
	Downloads
	Categories
	Meta
	Tracking
	Migration
	Origins
	// Login uses the password only for this request. Invalid credentials yield ErrBadLogin.
	Login(ctx context.Context, username, password string) error
	// Restore resumes an authenticated session using the stored refresh token.
	// Authenticated servers without a usable token return ErrNoToken.
	Restore(ctx context.Context) error
	// SignOut invalidates the local session even if removing the stored token fails.
	// It reports that failure because a later launch could resume the session.
	SignOut() error
	// Fetch reads a file at an opaque server-supplied path, which must start with /.
	Fetch(ctx context.Context, path string) ([]byte, error)
}

// AuthKind 是服务端的登录方式。
type AuthKind int

const (
	AuthNone AuthKind = iota
	AuthLogin
)

type ServerInfo struct {
	Name, Version string
	Auth          AuthKind
	// Instance identifies the backend and dataset for local storage.
	Instance Instance
	// MinVersion 是本客户端支持的最旧版本；TooOld 时不连，请用户升级到它。
	MinVersion string
	TooOld     bool
	// VersionUnknown：版本号认不出（自编译、预览版），不拦，只在设置里标出来。
	VersionUnknown bool
}

var (
	ErrUnsupportedAuth = errors.New("服务端的登录方式不受支持，请在服务端改为无登录或 UI_LOGIN")
	ErrBadLogin        = errors.New("用户名或密码不对")
	ErrInvalidFilePath = errors.New("服务端文件路径无效")
	// ErrSetupRequired：服务端还没有任何账号，要先建第一个管理员（Accounts.Setup）
	ErrSetupRequired = errors.New("服务端还没完成初始化")
	ErrTooManyLogins = errors.New("登录失败次数太多，请稍后再试")
	// ErrNotSupported means the connected server does not support the requested feature.
	ErrNotSupported = errors.New("当前服务端不支持这个功能")
	// ErrNoStoreKey：加仓库没给公钥，而仓库没有可自动取得的。
	ErrNoStoreKey = errors.New("取不到扩展仓库的公钥")
)

// 服务端拒绝或做不成请求的几种情形，见 ServerError。
var (
	ErrForbidden   = errors.New("没有权限")
	ErrNotFound    = errors.New("服务端上没有")
	ErrRejected    = errors.New("服务端不接受这个请求")
	ErrUnavailable = errors.New("图源没有可用的插件")
	ErrUpstream    = errors.New("图源或插件仓库出错")
	ErrServerBusy  = errors.New("服务端忙")
	ErrServer      = errors.New("服务端出错")
)

// ServerError classifies a server failure. Use errors.Is with Kind when
// handling the failure, not a string match on Detail. Detail is the server's
// original message; Err preserves the cause.
type ServerError struct {
	Kind   error
	Detail string
	Err    error
}

func (e *ServerError) Error() string        { return e.Err.Error() }
func (e *ServerError) Is(target error) bool { return target == e.Kind }
func (e *ServerError) Unwrap() error        { return e.Err }

type TokenSaveError struct{ Err error }

func (e *TokenSaveError) Error() string { return "保存登录令牌失败：" + e.Err.Error() }
func (e *TokenSaveError) Unwrap() error { return e.Err }

type FileStatusError struct {
	Path, Status string
}

func (e *FileStatusError) Error() string {
	return fmt.Sprintf("取 %s 失败：%s", e.Path, e.Status)
}

// AuthResponseError retains the cause for error inspection. The cause may
// contain credentials or tokens. Display a localized message using StatusCode,
// not the cause.
type AuthResponseError struct {
	StatusCode int
	Err        error
}

func (e *AuthResponseError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("服务端认证请求失败（HTTP %d）", e.StatusCode)
	}
	return "服务端认证请求失败"
}

func (e *AuthResponseError) Unwrap() error { return e.Err }

// ErrIncomplete means a successful response lacks required data, such as a
// write acknowledgment. It does not establish that the write did not happen.
var ErrIncomplete = errors.New("服务端返回的结果不完整")

// Package backend 是界面与服务端之间的边界：界面只认这里的接口、类型与错误，
// 具体服务端（Suwayomi 由 internal/suwayomi 实现）在别的包里实现它们。本包不引用任何具体实现。
package backend

import (
	"context"
	"errors"
	"fmt"
)

// Conn 是和一台服务端的连接：登录、续期与取文件。各方法可从任意 goroutine 调用。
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
	// Login 不保存密码，失败时密码错误报 ErrBadLogin。
	Login(ctx context.Context, username, password string) error
	// Restore 用本机存的续期令牌恢复会话，没有可用令牌时报 ErrNoToken。
	Restore(ctx context.Context) error
	// SignOut 退出这次登录、删掉本机令牌；会话照样作废，只在令牌删不掉时报错（下次启动可能自动登录）。
	SignOut() error
	// Fetch 取服务端给的不透明文件路径（封面、页图、图标），路径须以 / 开头。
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
	// Instance 是这台服务端是哪种后端、哪一份数据，本机数据按它分开。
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
	// ErrNotSupported：连着的服务端没有这个功能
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

// ServerError 是服务端回的错误：Is 认 Kind（上面那几种之一），Detail 是服务端的原话（英文），
// Err 是原来的错误。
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

// AuthResponseError 的 Err 可能含令牌或回显的凭据：保留错误链，展示时只用状态码。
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

// ErrIncomplete 表示服务端回了成功却缺了该有的数据（如没确认写入）。
var ErrIncomplete = errors.New("服务端返回的结果不完整")

// Package connect 认出地址上的服务端并开会话。界面只经这里碰到具体后端的实现，
// 别的地方都只认 internal/backend。
package connect

import (
	"context"
	"errors"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
)

// SuwayomiMinVersion 是支持的最旧 Suwayomi，登录页上写给用户看。
const SuwayomiMinVersion = suwayomi.MinServerVersion

// Probe 问出服务端是哪种后端、名字、版本与登录方式：先按 Shiki 认，答了却不是 Shiki 再按 Suwayomi 认；
// 连不上就不再试第二种。
func Probe(ctx context.Context, addr string) (backend.ServerInfo, error) {
	info, err := shiki.Probe(ctx, addr)
	if !errors.Is(err, shiki.ErrNotShiki) {
		return info, err
	}
	return suwayomi.Probe(ctx, addr)
}

// Open 按 Probe 认出的后端开会话；onSignedOut 在令牌失效、得重新登录时调用。
func Open(addr string, info backend.ServerInfo, store backend.TokenStore, onSignedOut func()) backend.Conn {
	if info.Instance.Kind == backend.Shiki {
		return shiki.NewSession(addr, info.Auth, store, onSignedOut)
	}
	return suwayomi.NewSession(addr, info.Auth, store, onSignedOut)
}

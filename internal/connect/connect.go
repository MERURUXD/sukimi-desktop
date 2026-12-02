// Package connect 认出地址上的服务端并开会话。界面只经这里碰到具体后端的实现，
// 别的地方都只认 internal/backend。
package connect

import (
	"context"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
)

// SuwayomiMinVersion 是支持的最旧 Suwayomi，登录页上写给用户看。
const SuwayomiMinVersion = suwayomi.MinServerVersion

// Probe 问出服务端的名字、版本与登录方式。
func Probe(ctx context.Context, addr string) (backend.ServerInfo, error) {
	return suwayomi.Probe(ctx, addr)
}

// Open 按 Probe 的结果开会话；onSignedOut 在令牌失效、得重新登录时调用。
func Open(addr string, info backend.ServerInfo, store backend.TokenStore, onSignedOut func()) backend.Conn {
	return suwayomi.NewSession(addr, info.Auth, store, onSignedOut)
}

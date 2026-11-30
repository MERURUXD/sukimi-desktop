package backend

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

var ErrNoToken = errors.New("没有保存的登录令牌")

// TokenStore 保存续期令牌（refresh token）。access token 只在内存里，不经过这里。
type TokenStore interface {
	Load() (string, error) // 没有或解不开时返回 ErrNoToken
	Save(token string) error
	Clear() error
}

// FileTokens 用 DPAPI 加密后存文件；不用 Windows 凭据管理器，因其在凭据较多时会受登录会话上限限制而写入失败。
type FileTokens struct{ Path string }

func (f FileTokens) Load() (string, error) {
	sealed, err := os.ReadFile(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", ErrNoToken
	}
	if err != nil {
		return "", err
	}
	plain, err := unprotect(sealed)
	if err != nil {
		// 从别的电脑或账号拷来的、或文件损坏：解不开就当没登录
		return "", ErrNoToken
	}
	return string(plain), nil
}

func (f FileTokens) Save(token string) error {
	sealed, err := protect([]byte(token))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	tmp := f.Path + ".tmp"
	if err := os.WriteFile(tmp, sealed, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.Path)
}

func (f FileTokens) Clear() error {
	if err := os.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// MemoryTokens 仅在内存中保存令牌，用于测试及找不到数据目录时的兜底。
type MemoryTokens struct {
	mu    sync.Mutex
	token string
}

func (m *MemoryTokens) Load() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.token == "" {
		return "", ErrNoToken
	}
	return m.token, nil
}

func (m *MemoryTokens) Save(token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.token = token
	return nil
}

func (m *MemoryTokens) Clear() error { return m.Save("") }

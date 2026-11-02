package api

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// ErrNoToken 表示本机没有可用的续期令牌，需要重新登录。
var ErrNoToken = errors.New("没有保存的登录令牌")

// TokenStore 保存续期令牌（refresh token）。access token 只在内存里，不经过这里。
type TokenStore interface {
	Load() (string, error) // 没有或解不开时返回 ErrNoToken
	Save(token string) error
	Clear() error
}

// FileTokens 把续期令牌用 DPAPI 加密后存成文件，放在数据目录里。
// 不用凭据管理器：它有每个登录会话的总量上限，凭据多的电脑上会写不进去（11-02 实测）。
// 开发版和正式版的数据目录不同，令牌也各存各的。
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
	// 先写临时文件再改名，写到一半断电也不会留下半个令牌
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

// MemoryTokens 是只在内存里的 TokenStore，给测试用，也在找不到数据目录时兜底。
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

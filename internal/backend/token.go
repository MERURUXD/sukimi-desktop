package backend

import (
	"crypto/sha256"
	"encoding/hex"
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

// Keyring 按服务端分槽存续期令牌：地址与实例都对上才是同一槽。换去别的服务端不删旧槽，
// 切回来不用重新登录；A 的令牌只在连 A 时取出，冒用 A 实例 ID 的另一个地址也拿不到。
type Keyring interface {
	For(addr string, inst Instance) TokenStore
}

// FileKeyring 每槽一个 FileTokens，文件名是槽的摘要（不把地址写进文件名）。
type FileKeyring struct{ Dir string }

func (k FileKeyring) For(addr string, inst Instance) TokenStore {
	return FileTokens{Path: k.Path(addr, inst)}
}

// Path 是这一槽的文件。
func (k FileKeyring) Path(addr string, inst Instance) string {
	sum := sha256.Sum256([]byte(slotKey(addr, inst)))
	return filepath.Join(k.Dir, hex.EncodeToString(sum[:16]))
}

// slotKey 用地址里不会出现的 NUL 分隔各段。
func slotKey(addr string, inst Instance) string {
	nul := string(rune(0))
	return addr + nul + string(inst.Kind) + nul + inst.ID
}

// MemoryKeyring 是只在内存里的 Keyring，演示与测试用。
type MemoryKeyring struct {
	mu    sync.Mutex
	slots map[string]*MemoryTokens
}

func (k *MemoryKeyring) For(addr string, inst Instance) TokenStore {
	k.mu.Lock()
	defer k.mu.Unlock()
	key := slotKey(addr, inst)
	if k.slots == nil {
		k.slots = map[string]*MemoryTokens{}
	}
	if k.slots[key] == nil {
		k.slots[key] = &MemoryTokens{}
	}
	return k.slots[key]
}

// FileTokens 加密后存文件，加密随系统：Windows 用 DPAPI（不用凭据管理器，它在凭据较多时会受登录会话
// 上限限制而写入失败），macOS 见 keychain_darwin.go。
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

// For 让 MemoryTokens 当只有一槽的 Keyring 用：不分服务端，只给只连一台的测试用。
func (m *MemoryTokens) For(string, Instance) TokenStore { return m }

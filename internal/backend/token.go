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

// FileKeyring 每槽一个令牌文件，文件名是槽的摘要（不把地址写进文件名）。
//
// 每次 For 都让这一槽换一个主人：此后只有最新取到的那份能写、能删，之前取的照样能读。
// 换服务端再切回来时旧会话还在（Shiki 的续期不随请求取消），它晚到的续期或被拒，
// 不能盖掉、删掉新会话刚存的令牌，也不能把旧账号的令牌写回这一槽。
type FileKeyring struct{ Dir string }

func (k FileKeyring) For(addr string, inst Instance) TokenStore {
	f := FileTokens{Path: k.Path(addr, inst)}
	l := tokenLockFor(f.Path)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.owner++
	return slotTokens{f, l, l.owner}
}

// ErrTokenSlotTaken：同一槽后来又开了会话，这份已经不能写了。
var ErrTokenSlotTaken = errors.New("这一槽的登录令牌已归后来的会话")

// slotTokens 是 FileKeyring 发出的一份，owner 是取到时这一槽的轮次。
type slotTokens struct {
	f     FileTokens
	l     *tokenLock
	owner uint64
}

func (s slotTokens) Load() (string, error) { return s.f.Load() }

func (s slotTokens) Save(token string) error {
	s.l.mu.Lock()
	defer s.l.mu.Unlock()
	if s.l.owner != s.owner {
		return ErrTokenSlotTaken
	}
	return s.f.saveLocked(token)
}

// Clear 在这一槽已归后来的会话时什么都不做：要删的令牌已经不是这份存下的了。
func (s slotTokens) Clear() error {
	s.l.mu.Lock()
	defer s.l.mu.Unlock()
	if s.l.owner != s.owner {
		return nil
	}
	return s.f.clearLocked()
}

// tokenLock 让本进程里对同一个令牌文件的读写一个一个来，并记着这一槽的轮次（见 FileKeyring.For）。
type tokenLock struct {
	mu    sync.Mutex
	owner uint64
}

var (
	tokenLocksMu sync.Mutex
	tokenLocks   = map[string]*tokenLock{}
)

func tokenLockFor(path string) *tokenLock {
	path = filepath.Clean(path)
	tokenLocksMu.Lock()
	defer tokenLocksMu.Unlock()
	l := tokenLocks[path]
	if l == nil {
		l = &tokenLock{}
		tokenLocks[path] = l
	}
	return l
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
	l := tokenLockFor(f.Path)
	l.mu.Lock()
	sealed, err := os.ReadFile(f.Path)
	l.mu.Unlock()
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
	l := tokenLockFor(f.Path)
	l.mu.Lock()
	defer l.mu.Unlock()
	return f.saveLocked(token)
}

func (f FileTokens) saveLocked(token string) error {
	sealed, err := protect([]byte(token))
	if err != nil {
		return err
	}
	return writeTokenFile(f.Path, sealed)
}

// writeTokenFile 先写同目录里唯一名字的临时文件、落盘后再改名替换：同一槽的两次保存
// （哪怕来自两个进程）不会写进同一个临时文件拼出解不开的令牌，写到一半断电、磁盘满时原令牌也还在。
func writeTokenFile(path string, sealed []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(sealed)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func (f FileTokens) Clear() error {
	l := tokenLockFor(f.Path)
	l.mu.Lock()
	defer l.mu.Unlock()
	return f.clearLocked()
}

func (f FileTokens) clearLocked() error {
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

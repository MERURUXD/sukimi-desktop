package backend

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"sync"
	"testing"

	"github.com/egoist/mygo"
)

// macOS 上令牌仍按槽存文件，用 AES-GCM 加密，密钥放登录钥匙串。不把各槽令牌逐条存进钥匙串：
// 应用重新构建后系统按条目询问是否允许读取，只有一条就只问一次。
const (
	keychainService = "io.github.meruruxd.sukimi"
	keychainAccount = "token-key"
)

type secretStore interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
}

// 任何包的测试进程都不碰用户的钥匙串。
var tokenSecrets = func() secretStore {
	if testing.Testing() {
		return memorySecrets{}
	}
	return keychainSecrets{mygo.Secrets.Service(keychainService)}
}()

// keychainSecrets forwards to MyGo's keychain. SecretsModule is not used as a secretStore
// directly: since v1.0.0-beta.14 its Set takes optional SecretOptions, so its signature no
// longer matches the interface. Forwarding compiles against both old and new versions.
type keychainSecrets struct{ store mygo.SecretsModule }

func (k keychainSecrets) Get(key string) ([]byte, error) { return k.store.Get(key) }

func (k keychainSecrets) Set(key string, value []byte) error { return k.store.Set(key, value) }

type memorySecrets map[string][]byte

func (m memorySecrets) Get(key string) ([]byte, error) {
	if v, ok := m[key]; ok {
		return v, nil
	}
	return nil, mygo.ErrSecretNotFound
}

func (m memorySecrets) Set(key string, value []byte) error {
	m[key] = value
	return nil
}

var tokenCipherCache struct {
	sync.Mutex
	aead cipher.AEAD
}

// tokenCipher 用钥匙串里的密钥建加密器，create 时没有密钥就生成一把。读现有密钥失败（用户拒绝、
// 钥匙串锁着）不另生成，否则已存的令牌全部解不开；失败也不缓存，下次再试。
func tokenCipher(create bool) (cipher.AEAD, error) {
	c := &tokenCipherCache
	c.Lock()
	defer c.Unlock()
	if c.aead != nil {
		return c.aead, nil
	}
	key, err := tokenSecrets.Get(keychainAccount)
	if create && errors.Is(err, mygo.ErrSecretNotFound) {
		key = make([]byte, 32)
		rand.Read(key)
		err = tokenSecrets.Set(keychainAccount, key)
	}
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	c.aead = aead
	return aead, nil
}

func protect(plain []byte) ([]byte, error) {
	aead, err := tokenCipher(true)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, nil, plain, nil), nil
}

func unprotect(sealed []byte) ([]byte, error) {
	aead, err := tokenCipher(false)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, nil, sealed, nil)
}

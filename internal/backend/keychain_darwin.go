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

// macOS encrypts per-slot token files with AES-GCM and stores a single key in the login Keychain.
// After a rebuild, macOS can prompt per item; storing one key avoids a prompt for each token slot.
const (
	keychainService = "io.github.meruruxd.sukimi"
	keychainAccount = "token-key"
)

type secretStore interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
}

// Tests use in-memory key storage by default. The opt-in smoke test uses a separate Keychain service.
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

// tokenCipher uses the Keychain key. Only a definite not-found result permits generation, and only when create is true.
// A denied or locked read neither replaces the key nor caches the failure; a later call can retry without invalidating stored tokens.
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

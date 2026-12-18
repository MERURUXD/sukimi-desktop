package backend

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
)

// useSecrets switches the key store and clears the cache to simulate a restart.
func useSecrets(t *testing.T, s secretStore) {
	saved := tokenSecrets
	tokenSecrets, tokenCipherCache.aead = s, nil
	t.Cleanup(func() { tokenSecrets, tokenCipherCache.aead = saved, nil })
}

// deniedSecrets simulates denying access to an existing Keychain item.
type deniedSecrets struct{ memorySecrets }

func (deniedSecrets) Get(string) ([]byte, error) { return nil, errors.New("拒绝访问") }

func TestKeychainDeniedKeepsKey(t *testing.T) {
	kept := memorySecrets{}
	useSecrets(t, kept)
	f := FileTokens{Path: filepath.Join(t.TempDir(), "refresh-token")}
	if err := f.Save("虚构令牌"); err != nil {
		t.Fatal(err)
	}

	useSecrets(t, deniedSecrets{kept})
	if _, err := f.Load(); !errors.Is(err, ErrNoToken) {
		t.Errorf("Unreadable key returned %v, want signed-out behavior", err)
	}
	if err := (FileTokens{Path: f.Path + "-other"}).Save("另一台的令牌"); err == nil {
		t.Error("Token was written despite the existing key being unreadable")
	}

	useSecrets(t, kept)
	if got, err := f.Load(); err != nil || got != "虚构令牌" {
		t.Errorf("After restoring access, read %q, err=%v", got, err)
	}
}

// If the key is missing, treat the old file as signed out and save normally after signing in again.
func TestKeychainLostKey(t *testing.T) {
	useSecrets(t, memorySecrets{})
	f := FileTokens{Path: filepath.Join(t.TempDir(), "refresh-token")}
	if err := f.Save("旧令牌"); err != nil {
		t.Fatal(err)
	}
	useSecrets(t, memorySecrets{})
	if _, err := f.Load(); !errors.Is(err, ErrNoToken) {
		t.Fatalf("With no key, got %v", err)
	}
	if err := f.Save("新令牌"); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Load(); err != nil || got != "新令牌" {
		t.Errorf("Read %q, err=%v", got, err)
	}
}

// Real Keychain smoke test: SUKIMI_KEYCHAIN_TEST=1 go test -run RealKeychain ./internal/backend
// Use a distinct service name and dummy data, then remove the item.
func TestRealKeychain(t *testing.T) {
	if os.Getenv("SUKIMI_KEYCHAIN_TEST") == "" {
		t.Skip("Read and write the real Keychain only when SUKIMI_KEYCHAIN_TEST is set")
	}
	real := mygo.Secrets.Service(keychainService + ".selftest")
	t.Cleanup(func() {
		if err := real.Delete(keychainAccount); err != nil {
			t.Errorf("Test entry was not deleted: %v", err)
		}
	})
	useSecrets(t, keychainSecrets{real})
	f := FileTokens{Path: filepath.Join(t.TempDir(), "refresh-token")}
	if err := f.Save("虚构令牌"); err != nil {
		t.Fatal(err)
	}
	useSecrets(t, keychainSecrets{real}) // Clear the cache so the next call reads the key from Keychain again.
	if got, err := f.Load(); err != nil || got != "虚构令牌" {
		t.Fatalf("Read %q, err=%v", got, err)
	}
}

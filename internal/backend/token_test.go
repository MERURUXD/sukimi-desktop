package backend

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

func init() {
	storage.SetSkipFileSyncForTest(true)
}

func TestFileTokens(t *testing.T) {
	f := FileTokens{Path: filepath.Join(t.TempDir(), "sub", "refresh-token")}
	if _, err := f.Load(); !errors.Is(err, ErrNoToken) {
		t.Fatalf("Unexpected result without a token file: %v", err)
	}
	// Dummy token with roughly the length of a real server JWT.
	token := "eyJhbGciOiJIUzI1NiJ9." + string(bytes.Repeat([]byte("x"), 600)) + ".sig"
	if err := f.Save(token); errors.Is(err, errors.ErrUnsupported) {
		t.Skip("Token encryption is implemented only on Windows and macOS")
	} else if err != nil {
		t.Fatal(err)
	}
	sealed, _ := os.ReadFile(f.Path)
	if bytes.Contains(sealed, []byte("eyJhbGciOiJIUzI1NiJ9")) {
		t.Error("The file contains a plaintext token")
	}
	if got, err := f.Load(); err != nil || got != token {
		t.Errorf("Token read returned %d bytes, %v", len(got), err)
	}
	if err := f.Clear(); err != nil {
		t.Fatal(err)
	}
	if err := f.Clear(); err != nil {
		t.Errorf("Repeated deletion returned an error: %v", err)
	}
	if _, err := f.Load(); !errors.Is(err, ErrNoToken) {
		t.Errorf("Unexpected result after deletion: %v", err)
	}
}

func TestFileTokensCorruptMeansSignedOut(t *testing.T) {
	f := FileTokens{Path: filepath.Join(t.TempDir(), "refresh-token")}
	os.WriteFile(f.Path, []byte("不是加密过的内容"), 0o600)
	if _, err := f.Load(); !errors.Is(err, ErrNoToken) {
		t.Errorf("A corrupt token file returned %v; it should be treated as signed out", err)
	}
}

// A slot requires both the address and instance to match. Changing either prevents access to the old token.
func TestKeyringSlots(t *testing.T) {
	ring := FileKeyring{Dir: t.TempDir()}
	a := Instance{Kind: Shiki, ID: "inst-a"}
	if ring.Path("http://a", a) != ring.Path("http://a", a) {
		t.Fatal("The path was not stable for the same slot")
	}
	for _, other := range []string{ring.Path("http://a", Instance{Kind: Shiki, ID: "inst-b"}), ring.Path("http://b", a)} {
		if other == ring.Path("http://a", a) {
			t.Fatal("Different servers mapped to the same slot")
		}
	}
	mem := &MemoryKeyring{}
	mem.For("http://a", a).Save("t")
	if _, err := mem.For("http://b", a).Load(); err == nil {
		t.Fatal("A different address retrieved the token")
	}
}

// Concurrent saves to one slot can occur when a late refresh from an old session overlaps a new sign-in after switching back.
// Each save must succeed. The file must contain one complete value and leave no temporary file.
func TestTokenFileWritesDoNotInterleave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens", "slot")
	var payloads [][]byte
	for i := range 16 {
		payloads = append(payloads, bytes.Repeat([]byte{byte('a' + i)}, 4096+i*997))
	}
	for range 20 {
		var wg sync.WaitGroup
		errs := make([]error, len(payloads))
		for i, p := range payloads {
			wg.Go(func() { errs[i] = writeTokenFile(path, p) })
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatalf("A concurrent save failed: %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil || !slices.ContainsFunc(payloads, func(p []byte) bool { return bytes.Equal(p, got) }) {
			t.Fatalf("The file did not contain the complete contents from any single write: %d bytes, %v", len(got), err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.tmp")); len(left) != 0 {
		t.Fatalf("A temporary file was left behind: %v", left)
	}
}

// After a new handle owns the slot, an old handle cannot delete or overwrite the new session's tokens.
func TestOnlyNewestSlotHandleWritesToken(t *testing.T) {
	ring := FileKeyring{Dir: t.TempDir()}
	inst := Instance{Kind: Shiki, ID: "inst-a"}
	old := ring.For("http://a", inst)
	fresh := ring.For("http://a", inst)
	path := ring.Path("http://a", inst)
	// Seed the new session's token using pre-encrypted bytes so this test does not depend on platform encryption.
	if err := writeTokenFile(path, []byte("新会话的令牌")); err != nil {
		t.Fatal(err)
	}
	if err := old.Clear(); err != nil {
		t.Fatalf("Deleting the token from the old session returned an error: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("Rejecting the old session's refresh deleted the new session's token: %v", err)
	}
	if err := old.Save("旧会话续期换来的"); !errors.Is(err, ErrTokenSlotTaken) {
		t.Fatalf("The old session could still write to the slot: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "新会话的令牌" {
		t.Fatalf("The new session's token changed to %q", b)
	}
	if err := fresh.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Signing out of the new session did not delete its token: %v", err)
	}
}

func TestLoadSecretPreservesUnreadableSlot(t *testing.T) {
	ring := FileKeyring{Dir: t.TempDir()}
	const addr = "syncyomi://local/1"
	inst := Instance{Kind: Shiki, ID: "fiction"}
	slot := ring.For(addr, inst)
	if _, err := LoadSecret(slot); !errors.Is(err, ErrNoToken) {
		t.Fatal(err)
	}
	path := ring.Path(addr, inst)
	data := []byte("invalid ciphertext")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSecret(slot); !errors.Is(err, errUnreadableSecret) {
		t.Fatal("corrupt secret treated as absent")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
		t.Fatal("original lost")
	}
	if _, err := slot.Load(); !errors.Is(err, ErrNoToken) {
		t.Fatal("sign-in behavior changed")
	}
}

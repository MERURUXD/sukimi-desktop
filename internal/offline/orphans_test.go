package offline

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// The first real Suwayomi account claims the whole legacy address-only store, including pending progress.
// Account 0 cannot claim it.
func TestFirstSuwayomiAccountClaimsTheAddressDirectory(t *testing.T) {
	root := t.TempDir()
	old := open(t, root)
	keepChapter(t, old)
	if err := old.Record(Progress{Chapter: 71, Page: 3, At: 5}, true); err != nil {
		t.Fatal(err)
	}
	suwa := backend.SuwayomiAt(addr)
	alice, bob := backend.AccountOf(suwa, 3), backend.AccountOf(suwa, 4)
	if !WouldClaim(old, alice) || WouldClaim(old, server) {
		t.Fatal("Opening the legacy directory should recognize that a real account will claim it, but single-user account 0 will not")
	}

	a, err := Open(root, alice, addr)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Has(71) || len(a.Pending()) != 1 || a.Owner() != alice {
		t.Fatalf("Claim should preserve the original offline copy and pending progress: has=%v pending=%v", a.Has(71), a.Pending())
	}
	if _, err := os.Stat(Dir(root, server)); !os.IsNotExist(err) {
		t.Fatalf("Entire legacy directory should have been renamed: %v", err)
	}
	b, err := Open(root, bob, addr)
	if err != nil {
		t.Fatal(err)
	}
	if b.Count() != 0 || len(b.Pending()) != 0 {
		t.Fatal("Later account should not see another account's offline copies")
	}
}

// If the account already owns a directory, leave the legacy directory intact instead of merging or overwriting either.
func TestClaimNeverMergesIntoAnExistingDirectory(t *testing.T) {
	root := t.TempDir()
	keepChapter(t, open(t, root))
	alice := backend.AccountOf(backend.SuwayomiAt(addr), 3)
	if err := os.MkdirAll(filepath.Join(Dir(root, alice), "mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	a, err := Open(root, alice, addr)
	if err != nil {
		t.Fatal(err)
	}
	if a.Count() != 0 || !open(t, root).Has(71) {
		t.Fatal("An existing target directory should prevent claiming, leaving the legacy directory intact")
	}
}

// Switching to Shiki at the same address lists both legacy and account-scoped Suwayomi copies; retaining the same Suwayomi instance lists no orphans.
// Skip other addresses and empty copies. Cleanup preserves user-added files.
func TestOrphansAfterTheAddressSwitchesBackend(t *testing.T) {
	root := t.TempDir()
	suwa := backend.SuwayomiAt(addr)
	alice := backend.AccountOf(suwa, 4)
	st, err := Open(root, alice, addr)
	if err != nil {
		t.Fatal(err)
	}
	if Dir(root, alice) == Dir(root, server) {
		t.Fatal("Test precondition: alice has her own directory")
	}
	keepChapter(t, st)
	elsewhere := backend.AccountOf(backend.SuwayomiAt("https://other.example"), 1)
	other, err := Open(root, elsewhere, "https://other.example")
	if err != nil {
		t.Fatal(err)
	}
	keepChapter(t, other)
	if _, err := Open(root, backend.AccountOf(suwa, 5), addr); err != nil { // Nothing was written; the directory does not exist.
		t.Fatal(err)
	}
	keepChapter(t, open(t, root)) // Legacy address-only storage had no owner.json.
	if err := os.Remove(filepath.Join(Dir(root, server), ownerFile)); err != nil {
		t.Fatal(err)
	}

	if got, err := Orphans(root, addr, suwa); err != nil || len(got) != 0 {
		t.Fatalf("There should be no unreachable directories while the same Suwayomi server is at the address: %+v %v", got, err)
	}
	shiki := backend.Instance{Kind: backend.Shiki, ID: "uuid"}
	got, err := Orphans(root, addr+"/", shiki)
	if err != nil {
		t.Fatal(err)
	}
	owners := []backend.Account{}
	for _, o := range got {
		owners = append(owners, o.Owner)
		if o.Chapters != 1 || o.Bytes == 0 {
			t.Errorf("Unexpected chapter count or storage usage for %+v", o)
		}
	}
	if len(owners) != 2 || !slices.Contains(owners, server) || !slices.Contains(owners, alice) {
		t.Fatalf("Should list the pre-upgrade directory and alice's directory, got %+v", owners)
	}

	user := filepath.Join(Dir(root, alice), "我的笔记.txt")
	if err := os.WriteFile(user, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, o := range got {
		if err := Discard(root, o.Owner, addr); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(Dir(root, server)); !os.IsNotExist(err) {
		t.Fatalf("Pre-upgrade directory should be gone after cleanup: %v", err)
	}
	if _, err := os.Stat(user); err != nil {
		t.Fatalf("User-added file must not be deleted: %v", err)
	}
	if left, err := Orphans(root, addr, shiki); err != nil || len(left) != 0 {
		t.Fatalf("Directory should no longer be listed after cleanup: %+v %v", left, err)
	}
	if again, _ := Open(root, elsewhere, "https://other.example"); !again.Has(71) {
		t.Fatal("Offline copies for other addresses should be left alone")
	}
}

func keepChapter(t *testing.T, s *Store) {
	t.Helper()
	if err := s.PutManga(work(), 1); err != nil {
		t.Fatal(err)
	}
	saveChapter(t, s, 7, 71, "页")
}

// Skip an unreadable directory, continue listing the rest, and return the error.
func TestOrphansSkipABrokenDirectory(t *testing.T) {
	root := t.TempDir()
	suwa := backend.SuwayomiAt(addr)
	for _, user := range []int{3, 4} {
		st, err := Open(root, backend.AccountOf(suwa, user), addr)
		if err != nil {
			t.Fatal(err)
		}
		keepChapter(t, st)
	}
	broken := filepath.Join(Dir(root, backend.AccountOf(suwa, 3)), "m7", mangaFile)
	if err := os.WriteFile(broken, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Orphans(root, addr, backend.Instance{Kind: backend.Shiki, ID: "uuid"})
	if err == nil || len(got) != 1 || got[0].Owner != backend.AccountOf(suwa, 4) {
		t.Fatalf("Should skip the broken directory, list the valid ones, and report the error: %+v %v", got, err)
	}
}

// Preserve user-added files. A failed partial removal keeps ownership so the directory can be listed and removal retried.
func TestDiscardKeepsUserFilesAndCanBeRetried(t *testing.T) {
	root := t.TempDir()
	alice := backend.AccountOf(backend.SuwayomiAt(addr), 3)
	st, err := Open(root, alice, addr)
	if err != nil {
		t.Fatal(err)
	}
	keepChapter(t, st)
	note := filepath.Join(st.mangaDir(7), "笔记.txt")
	if err := os.WriteFile(note, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	shiki := backend.Instance{Kind: backend.Shiki, ID: "uuid"}

	removeDir = func(string) error { return os.ErrPermission }
	if err := Discard(root, alice, addr); err == nil {
		t.Fatal("Deletion failure should be reported")
	}
	removeDir = os.RemoveAll
	if got, err := Orphans(root, addr, shiki); err != nil || len(got) != 1 {
		t.Fatalf("Partial deletion failure should leave the directory listed for retry: %+v %v", got, err)
	}

	if err := Discard(root, alice, addr); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(note); err != nil {
		t.Fatalf("User-added file in the work directory must not be deleted: %v", err)
	}
	if got, _ := Orphans(root, addr, shiki); len(got) != 0 {
		t.Fatalf("Directory should no longer be listed after deletion: %+v", got)
	}
}

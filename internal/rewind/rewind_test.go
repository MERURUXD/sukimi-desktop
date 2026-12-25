package rewind

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

func init() {
	storage.SetSkipFileSyncForTest(true)
}

func TestPutGetDropAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	e := Entry{Origin: Spot{Chapter: 86, Page: 11, Name: "第86话"}, At: Spot{Manga: 3, Chapter: 83, Name: "第83话"}}
	if err := s.Put("acct-a", 7, e); err != nil {
		t.Fatal(err)
	}
	again := Open(dir)
	if got, ok := again.Get("acct-a", 7); !ok || got != e {
		t.Fatalf("after reopening: %+v %v", got, ok)
	}
	if _, ok := again.Get("acct-b", 7); ok {
		t.Fatal("another account should not see the entry")
	}
	if err := again.Drop("acct-a", 7); err != nil {
		t.Fatal(err)
	}
	if _, ok := Open(dir).Get("acct-a", 7); ok {
		t.Fatal("dropped entry came back")
	}
}

func TestEmptyAccountNotSaved(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	if err := s.Put("", 1, Entry{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); !os.IsNotExist(err) {
		t.Fatal("an entry without an account should not be written")
	}
}

func TestBadFileMovedAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	os.WriteFile(path, []byte("{broken"), 0o600)
	s := Open(dir)
	if err := s.Put("a", 1, Entry{At: Spot{Chapter: 2}}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	aside := false
	for _, e := range entries {
		aside = aside || strings.HasPrefix(e.Name(), FileName+".bad-")
	}
	if !aside {
		t.Fatal("the undecodable file should be kept aside")
	}
}

func TestNewerVersionNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	os.WriteFile(path, []byte(`{"version": 99}`), 0o600)
	Open(dir).Put("a", 1, Entry{})
	entries, _ := os.ReadDir(dir)
	found := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), FileName+".bad-") {
			b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			found = strings.Contains(string(b), "99")
		}
	}
	if !found {
		t.Fatal("a file from a newer version should be kept aside, not overwritten")
	}
}

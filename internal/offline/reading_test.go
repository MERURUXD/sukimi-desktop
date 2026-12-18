package offline

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func readingIDs(rs []backend.ReadingSession) []string {
	var ids []string
	for _, r := range rs {
		ids = append(ids, r.ID)
	}
	return ids
}

// Unreported reading sessions survive reopen. New cumulative data replaces the old value for a session; acknowledge only the value that was sent, and remove the file when empty.
func TestReadingKeptAcrossOpen(t *testing.T) {
	root := t.TempDir()
	st := open(t, root)
	start := time.Unix(1_700_000_000, 0).UTC()
	a := backend.ReadingSession{ID: "a", Chapter: 1, Started: start, Active: time.Minute, Pages: []backend.PageRange{{Start: 0, End: 2}}}
	b := backend.ReadingSession{ID: "b", Chapter: 2, Started: start, Active: time.Second, Pages: []backend.PageRange{}}
	for _, r := range []backend.ReadingSession{a, b} {
		if err := st.KeepReading(r); err != nil {
			t.Fatal(err)
		}
	}
	a2 := a
	a2.Active, a2.Pages = 2*time.Minute, []backend.PageRange{{Start: 0, End: 3}}
	if err := st.KeepReading(a2); err != nil {
		t.Fatal(err)
	}
	re := open(t, root)
	got := re.Reading()
	if ids := readingIDs(got); len(ids) != 2 || ids[0] != "a" || ids[1] != "b" || !SameReading(got[0], a2) || !SameReading(got[1], b) {
		t.Fatalf("Unexpected state after reopening: %+v", got)
	}
	// The acknowledged value was the older one; keep its replacement.
	if err := re.SettleReading(a); err != nil {
		t.Fatal(err)
	}
	if ids := readingIDs(re.Reading()); len(ids) != 2 {
		t.Fatalf("The old aggregate removed a newer reading record: %v", ids)
	}
	for _, r := range []backend.ReadingSession{a2, b} {
		if err := re.SettleReading(r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(Dir(root, server), readingFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("A file remained after all sessions were reported: %v", err)
	}
}

// An unreadable reading.json prevents opening the directory, preserving it rather than overwriting it on the next write.
func TestUnreadableReadingNotOverwritten(t *testing.T) {
	root := t.TempDir()
	dir := Dir(root, server)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, readingFile)
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Open(root, server, addr)
	var index *IndexDecodeError
	if !errors.As(err, &index) {
		t.Fatalf("Opening unreadable reading sessions returned %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{" {
		t.Fatalf("The unreadable file was overwritten with %q", b)
	}
}

// Deleting the whole offline store also deletes its unreported reading sessions.
func TestDiscardRemovesReading(t *testing.T) {
	root := t.TempDir()
	st := open(t, root)
	if err := st.KeepReading(backend.ReadingSession{ID: "a", Chapter: 1, Started: time.Unix(1_700_000_000, 0)}); err != nil {
		t.Fatal(err)
	}
	if err := Discard(root, server, addr); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Dir(root, server)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("The directory still exists: %v", err)
	}
}

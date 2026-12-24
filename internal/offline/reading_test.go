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

func TestReadingWriteFailuresPreserveMemoryAndRetry(t *testing.T) {
	root := t.TempDir()
	st := open(t, root)
	start := time.Unix(1_700_000_000, 0).UTC()
	a := backend.ReadingSession{ID: "a", Chapter: 1, Started: start, Active: time.Minute, Pages: []backend.PageRange{{Start: 0, End: 2}}}
	a2 := backend.ReadingSession{ID: "a", Chapter: 1, Started: start, Active: 2 * time.Minute, Pages: []backend.PageRange{{Start: 0, End: 4}}}
	b := backend.ReadingSession{ID: "b", Chapter: 2, Started: start, Active: time.Second, Pages: []backend.PageRange{}}
	readingPath := filepath.Join(Dir(root, server), readingFile)

	// KeepReading (insert) failure must not mutate memory.
	restore := blockFile(t, readingPath)
	if err := st.KeepReading(a); err == nil {
		t.Fatal("KeepReading insert succeeded despite blocked reading.json")
	}
	if got := st.Reading(); len(got) != 0 {
		t.Fatalf("Memory changed after failed KeepReading insert: %+v", got)
	}
	restore()
	if got := open(t, root).Reading(); len(got) != 0 {
		t.Fatalf("Reopened reading sessions non-empty: %+v", got)
	}
	if err := st.KeepReading(a); err != nil {
		t.Fatalf("Retry KeepReading insert failed: %v", err)
	}

	// KeepReading (update existing) failure must keep prior session value.
	restore = blockFile(t, readingPath)
	if err := st.KeepReading(a2); err == nil {
		t.Fatal("KeepReading update succeeded despite blocked reading.json")
	}
	if got := st.Reading(); len(got) != 1 || !SameReading(got[0], a) {
		t.Fatalf("Memory changed after failed KeepReading update: %+v", got)
	}
	restore()
	if got := open(t, root).Reading(); len(got) != 1 || !SameReading(got[0], a) {
		t.Fatalf("Reopened state differs after failed KeepReading update: %+v", got)
	}
	if err := st.KeepReading(a2); err != nil {
		t.Fatalf("Retry KeepReading update failed: %v", err)
	}
	if err := st.KeepReading(b); err != nil {
		t.Fatal(err)
	}

	// SettleReading (non-last item) failure must not delete or corrupt backing array.
	restore = blockFile(t, readingPath)
	if err := st.SettleReading(a2); err == nil {
		t.Fatal("SettleReading succeeded despite blocked reading.json")
	}
	if got := st.Reading(); len(got) != 2 || !SameReading(got[0], a2) || !SameReading(got[1], b) {
		t.Fatalf("Memory changed after failed SettleReading: %+v", got)
	}
	restore()
	if got := open(t, root).Reading(); len(got) != 2 || !SameReading(got[0], a2) || !SameReading(got[1], b) {
		t.Fatalf("Reopened state differs after failed SettleReading: %+v", got)
	}
	if err := st.SettleReading(a2); err != nil {
		t.Fatalf("Retry SettleReading failed: %v", err)
	}

	// SettleReading (last item, removeFile path) failure must keep the remaining session.
	restore = blockFile(t, readingPath)
	if err := st.SettleReading(b); err == nil {
		t.Fatal("SettleReading last item succeeded despite blocked reading.json removal")
	}
	if got := st.Reading(); len(got) != 1 || !SameReading(got[0], b) {
		t.Fatalf("Memory changed after failed last SettleReading: %+v", got)
	}
	restore()
	if got := open(t, root).Reading(); len(got) != 1 || !SameReading(got[0], b) {
		t.Fatalf("Reopened state differs after failed last SettleReading: %+v", got)
	}
	if err := st.SettleReading(b); err != nil {
		t.Fatalf("Retry last SettleReading failed: %v", err)
	}
	if len(st.Reading()) != 0 || len(open(t, root).Reading()) != 0 {
		t.Fatal("Reading sessions remained after retry last SettleReading")
	}

	// ClearReading failure must preserve all queued sessions until file removal succeeds.
	if err := st.KeepReading(a); err != nil {
		t.Fatal(err)
	}
	if err := st.KeepReading(b); err != nil {
		t.Fatal(err)
	}
	restore = blockFile(t, readingPath)
	if err := st.ClearReading(); err == nil {
		t.Fatal("ClearReading succeeded despite blocked reading.json removal")
	}
	if got := st.Reading(); len(got) != 2 || !SameReading(got[0], a) || !SameReading(got[1], b) {
		t.Fatalf("Memory changed after failed ClearReading: %+v", got)
	}
	restore()
	if got := open(t, root).Reading(); len(got) != 2 || !SameReading(got[0], a) || !SameReading(got[1], b) {
		t.Fatalf("Reopened state differs after failed ClearReading: %+v", got)
	}
	if err := st.ClearReading(); err != nil {
		t.Fatalf("Retry ClearReading failed: %v", err)
	}
	if len(st.Reading()) != 0 || len(open(t, root).Reading()) != 0 {
		t.Fatal("Reading sessions remained after retry ClearReading")
	}
	if _, err := os.Stat(readingPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading.json still exists after ClearReading: %v", err)
	}
}

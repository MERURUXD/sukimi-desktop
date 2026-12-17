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

// 没报的阅读会话重开还在；同一次的新累计替换旧的；报上去的那份只在没被新的替换时删掉；删空了不留文件。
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
	// 报上去的是旧的那份：新的留着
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

// reading.json 读不出来时不打开目录，文件原样留着，不会被下一次写覆盖。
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

// 删掉整个离线目录时阅读会话一并删掉。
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

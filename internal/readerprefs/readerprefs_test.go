package readerprefs

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

func init() {
	storage.SetSkipFileSyncForTest(true)
}

var shared = []string{"dir", "mode", "fit"}

func TestSaveAndReopen(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	a := s.Account("acct", true)
	a.Record(MangaKey(3), true).Put("double", "on")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	got := Open(dir).Account("acct", false)
	if got == nil || got.Record(MangaKey(3), false).Set["double"] != "on" {
		t.Fatalf("reopened store lost the override: %#v", got)
	}
	if Open(dir).Account("other", false) != nil {
		t.Fatal("another account must not see these records")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, FileName+".tmp-*")); len(left) > 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func TestCorruptFileIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte("{nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Open(dir)
	if !strings.Contains(s.Problem, ".bad-") {
		t.Fatalf("Problem = %q, want the renamed backup", s.Problem)
	}
	if b, err := os.ReadFile(s.Problem); err != nil || string(b) != "{nope" {
		t.Fatalf("backup = %q, %v", b, err)
	}
	s.Account("acct", true).Record("m1", true).Put("crop", "on")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
}

func TestNewerVersionIsNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	os.WriteFile(path, []byte(`{"version":99}`), 0o644)
	s := Open(dir)
	if s.Problem == "" {
		t.Fatal("a file from a newer version must be set aside")
	}
	if _, err := os.Stat(s.Problem); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
}

func TestEmptyAccountKeyHasNoRecords(t *testing.T) {
	if Open("").Account("", true) != nil {
		t.Fatal("an unresolved account must not get a record set")
	}
}

func TestLinkMovesMangaRecordToWork(t *testing.T) {
	a := &Account{}
	a.Record(MangaKey(5), true).Put("fit", "width")
	if a.Key(5, 0) != MangaKey(5) {
		t.Fatal("before linking, the manga keeps its own record")
	}
	if !a.Link(5, 9) {
		t.Fatal("Link reported no change")
	}
	if a.Key(5, 0) != WorkKey(9) || a.Record(WorkKey(9), false).Set["fit"] != "width" {
		t.Fatalf("record not moved: %#v", a.Works)
	}
	// Another source of the same work shares it.
	if a.Key(6, 9) != WorkKey(9) {
		t.Fatal("other sources must share the work record")
	}
	if a.Link(5, 9) {
		t.Fatal("relinking the same work must be a no-op")
	}
}

func TestLinkKeepsExistingWorkRecord(t *testing.T) {
	a := &Account{}
	a.Record(WorkKey(9), true).Put("fit", "height")
	a.Record(MangaKey(5), true).Put("fit", "width")
	a.Link(5, 9)
	if got := a.Record(WorkKey(9), false).Set["fit"]; got != "height" {
		t.Fatalf("work record overwritten: %q", got)
	}
	if a.Record(MangaKey(5), false) != nil {
		t.Fatal("stale manga record kept")
	}
}

func TestRemoteBaselineThenChanges(t *testing.T) {
	r := &Record{}
	if got := r.Remote(1, map[string]string{"dir": "ltr"}, shared, false); len(got) != 0 {
		t.Fatalf("first sight without adopt must only set a baseline, got %v", got)
	}
	// Nothing changed elsewhere.
	if got := r.Remote(1, map[string]string{"dir": "ltr"}, shared, false); len(got) != 0 {
		t.Fatalf("unchanged server reported %v", got)
	}
	// The web client changed the fit and cleared the direction.
	got := r.Remote(1, map[string]string{"fit": "width"}, shared, false)
	if want := map[string]string{"fit": "width", "dir": ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Remote = %v, want %v", got, want)
	}
}

func TestRemoteAdoptsOnNewRecord(t *testing.T) {
	r := &Record{}
	got := r.Remote(1, map[string]string{"mode": "double", "dir": ""}, shared, true)
	if want := map[string]string{"mode": "double"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Remote = %v, want %v", got, want)
	}
}

func TestPendingAndAgreed(t *testing.T) {
	r := &Record{}
	if r.Pending(1, map[string]string{"dir": "ltr"}, shared) != nil {
		t.Fatal("no baseline: nothing to push yet")
	}
	r.Remote(1, map[string]string{"fit": "width"}, shared, false)
	push := r.Pending(1, map[string]string{"dir": "ltr"}, shared)
	// A field this work does not set is left alone: it may be a value remembered before.
	if want := map[string]string{"dir": "ltr"}; !reflect.DeepEqual(push, want) {
		t.Fatalf("Pending = %v, want %v", push, want)
	}
	r.Agreed(1, push)
	if got := r.Pending(1, map[string]string{"dir": "ltr"}, shared); len(got) != 0 {
		t.Fatalf("after agreement nothing should be pending, got %v", got)
	}
	// Our own confirmed write is not mistaken for a remote edit.
	if got := r.Remote(1, map[string]string{"dir": "ltr", "fit": "width"}, shared, false); len(got) != 0 {
		t.Fatalf("own write reported as remote: %v", got)
	}
}

func TestClearAllMarksPending(t *testing.T) {
	a := &Account{}
	r := a.Record(WorkKey(1), true)
	r.Put("dir", "ltr")
	r.Touch([]int{4}, "fit")
	r.Remote(4, map[string]string{"dir": "ltr"}, shared, false)
	a.ClearAll()
	if a.Count() != 0 || r.Dirty != nil || !a.ClearPending {
		t.Fatalf("ClearAll should drop overrides and pending writes and ask for a server clear: %+v %v", r, a.ClearPending)
	}
	if got := r.Pending(4, map[string]string{}, shared); len(got) != 0 {
		t.Fatalf("Nothing is written per source: the server clear deletes it all, got %v", got)
	}
	a.ServerCleared()
	if a.ClearPending || len(r.Synced[4]) != 0 {
		t.Fatalf("After the server clear the baseline is empty and nothing is pending: %+v", r)
	}
}

func TestDirtyAndServerCleared(t *testing.T) {
	a := &Account{}
	r := a.Record(WorkKey(1), true)
	if !r.Touch([]int{4}, "fit", "dir") || r.Touch([]int{4}, "fit") {
		t.Fatal("Touch should report only new fields")
	}
	if !r.Settle(4, "fit") || !reflect.DeepEqual(r.DirtyFor(4), []string{"dir"}) {
		t.Fatalf("Settle left %v", r.Dirty)
	}
	r.Remote(4, map[string]string{"fit": "width"}, shared, false)
	a.ClearAll()
	a.ServerCleared()
	if len(r.Synced[4]) != 0 {
		t.Fatalf("after the server clear the baseline should be empty: %+v", r)
	}
	if push := r.Pending(4, map[string]string{"fit": "width"}, shared); push["fit"] != "width" {
		t.Fatalf("a value picked again after the clear should be written: %v", push)
	}
}

// A write confirmed for one source leaves the change owed to the others.
func TestDirtySettledPerSource(t *testing.T) {
	r := &Record{}
	r.Touch([]int{4, 5}, "fit")
	r.Settle(4, "fit")
	if r.DirtyFor(4) != nil || !reflect.DeepEqual(r.DirtyFor(5), []string{"fit"}) {
		t.Fatalf("Settling one source changed the other: %v", r.Dirty)
	}
}

// Linking a source whose work already has a record keeps that source's sync state.
func TestLinkMergesSyncState(t *testing.T) {
	a := &Account{}
	w := a.Record(WorkKey(9), true)
	w.Put("fit", "width")
	m := a.Record(MangaKey(4), true)
	m.Put("fit", "height")
	m.Remote(4, map[string]string{"fit": "height"}, shared, false)
	m.Touch([]int{4}, "dir")
	a.Link(4, 9)
	if a.Record(MangaKey(4), false) != nil {
		t.Fatal("The source's own record should be folded into the work")
	}
	if w.Set["fit"] != "width" || w.Synced[4]["fit"] != "height" || !reflect.DeepEqual(w.DirtyFor(4), []string{"dir"}) {
		t.Fatalf("The work keeps its overrides and gains the source's sync state: %+v", w)
	}
}

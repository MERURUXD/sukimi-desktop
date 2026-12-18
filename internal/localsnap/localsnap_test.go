package localsnap

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type payload struct{ N int }

func at(addr string) backend.Account { return backend.SuwayomiAt(addr).Unclaimed() }

// Accounts on one Shiki server cannot read each other's snapshots. Without a known account, neither read nor write.
func TestSnapshotsBelongToAnAccount(t *testing.T) {
	s := Open(t.TempDir())
	shiki := backend.Instance{Kind: backend.Shiki, ID: "inst"}
	alice, bob := backend.AccountOf(shiki, 1), backend.AccountOf(shiki, 2)
	if err := s.Save(s.Ticket(), "home", alice, "v1", payload{7}); err != nil {
		t.Fatal(err)
	}
	var got payload
	if s.Load("home", bob, "v1", &got) || s.Load("home", backend.Account{Instance: shiki}, "v1", &got) {
		t.Fatal("a different or unresolved account could read this account's snapshot")
	}
	if err := s.Save(s.Ticket(), "other", backend.Account{Instance: shiki}, "v1", payload{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path("other")); !os.IsNotExist(err) {
		t.Fatalf("snapshot was saved with no resolved account: %v", err)
	}
}

func TestLoadChecksServerAndVersion(t *testing.T) {
	s := Open(t.TempDir())
	if err := s.Save(s.Ticket(), "home", at("http://a.test"), "v1", payload{7}); err != nil {
		t.Fatal(err)
	}
	var got payload
	if !s.Load("home", at("http://a.test"), "v1", &got) || got.N != 7 {
		t.Fatalf("snapshot could not be read with the same server and format version: %+v", got)
	}
	if s.Load("home", at("http://b.test"), "v1", &got) {
		t.Fatal("another server could read this server's snapshot")
	}
	if s.Load("home", at("http://a.test"), "v2", &got) {
		t.Fatal("old snapshot was still readable after changing the data format")
	}
}

func TestTicketsOrderWrites(t *testing.T) {
	s := Open(t.TempDir())
	early, late := s.Ticket(), s.Ticket()
	s.Save(late, "detail/1", at("srv"), "v", payload{2})
	s.Save(early, "detail/1", at("srv"), "v", payload{1})
	var got payload
	if !s.Load("detail/1", at("srv"), "v", &got) || got.N != 2 {
		t.Fatalf("save with the older ticket overwrote the newer save: %+v", got)
	}
	// This snapshot's sequence does not affect other snapshots.
	s.Save(early, "detail/2", at("srv"), "v", payload{1})
	if !s.Load("detail/2", at("srv"), "v", &got) || got.N != 1 {
		t.Fatal("a separate snapshot was incorrectly blocked")
	}
	s.Remove(early, "detail/1")
	if !s.Load("detail/1", at("srv"), "v", &got) {
		t.Fatal("deletion with the older ticket removed data saved with the newer ticket")
	}
}

func TestDropDiscardsQueuedWrites(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "snap"))
	before := s.Ticket()
	s.Save(s.Ticket(), "library", at("srv"), "v", payload{1})
	if err := s.Drop(); err != nil {
		t.Fatal(err)
	}
	var got payload
	if s.Load("library", at("srv"), "v", &got) {
		t.Fatal("snapshot remained readable after deletion")
	}
	s.Save(before, "library", at("srv"), "v", payload{2})
	if s.Load("library", at("srv"), "v", &got) {
		t.Fatal("a write queued before deletion recreated the snapshot")
	}
	s.Save(s.Ticket(), "library", at("srv"), "v", payload{3})
	if !s.Load("library", at("srv"), "v", &got) || got.N != 3 {
		t.Fatal("a save with a new ticket failed after deletion")
	}
}

func TestGoRunsInOrder(t *testing.T) {
	s := Open(t.TempDir())
	done := make(chan struct{})
	var got []int
	for i := range 50 {
		s.Go(func() { got = append(got, i) })
	}
	s.Go(func() { close(done) })
	<-done
	for i, v := range got {
		if v != i {
			t.Fatalf("operation %d ran item %d", i, v)
		}
	}
}

func TestNilStore(t *testing.T) {
	if Open("") != nil {
		t.Fatal("Data should not be written to disk when there is no directory")
	}
	var s *Store
	s.Save(s.Ticket(), "x", at("srv"), "v", payload{1})
	s.Remove(s.Ticket(), "x")
	s.Trim("x", 0, func(string) bool { return true })
	if s.Load("x", at("srv"), "v", &payload{}) || s.Drop() != nil {
		t.Fatal("nil Store unexpectedly contained data")
	}
}

func TestTrimKeepsRecentWithinLimit(t *testing.T) {
	s := Open(t.TempDir())
	big := make([]int, 4000)
	for i := range big {
		big[i] = i * 7919
	}
	for _, name := range []string{"d/1", "d/2", "d/3", "d/4"} {
		s.Save(s.Ticket(), name, at("srv"), "v", big)
	}
	old := time.Now().Add(-time.Hour)
	for i, name := range []string{"d/1", "d/2", "d/3"} {
		at := old.Add(time.Duration(i) * time.Minute)
		os.Chtimes(s.path(name), at, at)
	}
	info, _ := os.Stat(s.path("d/1"))
	size := info.Size()
	// d/4 left the library. The other three exceed the limit, so evict the least recently accessed of them.
	s.Trim("d", size*2, func(name string) bool { return name != "4" })
	var got []int
	for name, want := range map[string]bool{"d/1": false, "d/2": false, "d/3": true, "d/4": false} {
		if kept := s.Load(name, at("srv"), "v", &got); kept != want {
			t.Errorf("%s retained=%t; want %t", name, kept, want)
		}
	}
}

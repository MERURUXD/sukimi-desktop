package suwayomi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// accountServer handles only the user query and the two chapter-metadata writes, logging keys and values for assertions.
type accountServer struct {
	mu     sync.Mutex
	user   string // CurrentUser responds with a numeric ID, "legacy" (no account query), or "fail".
	asked  int
	writes []string // Key=value.
}

func (f *accountServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OperationName string
		Variables     map[string]any
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch req.OperationName {
	case "CurrentUser":
		f.asked++
		switch f.user {
		case "missing":
			fmt.Fprint(w, `{"data":{"user":{}}}`)
		case "legacy":
			fmt.Fprint(w, `{"errors":[{"message":"Validation error (FieldUndefined@[user]) : Field 'user' in type 'Query' is undefined"}]}`)
		case "fail":
			fmt.Fprint(w, `{"errors":[{"message":"虚构的服务端错误"}]}`)
		default:
			fmt.Fprintf(w, `{"data":{"user":{"id":%s}}}`, f.user)
		}
	case "HideHistory", "SetPageBookmarks":
		key, value := req.Variables["key"].(string), req.Variables["value"].(string)
		f.writes = append(f.writes, key+"="+value)
		id := 7
		if v, ok := req.Variables["id"].(float64); ok {
			id = int(v)
		}
		fmt.Fprintf(w, `{"data":{"setChapterMetas":{"metas":[{"chapterId":%d,"key":%q,"value":%q}]}}}`, id, key, value)
	default:
		fmt.Fprint(w, `{"errors":[{"message":"unknown operation"}]}`)
	}
}

func (f *accountServer) set(user string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.user = user
}

func (f *accountServer) state() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked, slices.Clone(f.writes)
}

func accountSession(t *testing.T, user string) (*Session, *accountServer) {
	t.Helper()
	f := &accountServer{user: user}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil), f
}

// Wire keys match the website exactly, with the account suffix and account 0 for legacy servers.
func TestAccountMetaWireKeys(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ user, hidden, pages string }{
		{"3", "suwayomi-web.historyHiddenAt.3=1700", "sukimi.pageBookmarks.3=0,2"},
		{"0", "suwayomi-web.historyHiddenAt.0=1700", "sukimi.pageBookmarks.0=0,2"},
		{"legacy", "suwayomi-web.historyHiddenAt.0=1700", "sukimi.pageBookmarks.0=0,2"},
	} {
		s, f := accountSession(t, c.user)
		if err := s.HideHistory(ctx, []int{7, 8}, 1700); err != nil {
			t.Fatal(err)
		}
		if err := s.SetPageBookmarks(ctx, 7, []int{0, 2}); err != nil {
			t.Fatal(err)
		}
		asked, writes := f.state()
		if want := []string{c.hidden, c.pages}; !slices.Equal(writes, want) || asked != 1 {
			t.Errorf("%s: wrote %v (want %v), with %d account lookups", c.user, writes, want, asked)
		}
	}
}

// Run no write if lookup fails, and retry the lookup next time. Preserve the failure reason rather than treating it as no account.
func TestAccountMetaUnknownUserNeverWrites(t *testing.T) {
	ctx := context.Background()
	s, f := accountSession(t, "fail")
	if err := s.HideHistory(ctx, []int{7}, 1700); err == nil || errors.Is(err, backend.ErrAccountUnknown) {
		t.Fatalf("unexpected result when removing from history: %v", err)
	}
	if err := s.SetPageBookmarks(ctx, 7, []int{1}); err == nil || errors.Is(err, backend.ErrAccountUnknown) {
		t.Fatalf("unexpected page bookmark result: %v", err)
	}
	f.set("-1")
	if err := s.SetPageBookmarks(ctx, 7, []int{1}); !errors.Is(err, backend.ErrAccountUnknown) {
		t.Fatalf("unexpected page bookmark result without an account: %v", err)
	}
	if asked, writes := f.state(); len(writes) != 0 || asked != 3 {
		t.Fatalf("looked up the account %d times and wrote %v", asked, writes)
	}
	f.set("5")
	if err := s.SetPageBookmarks(ctx, 7, []int{1}); err != nil {
		t.Fatal(err)
	}
	if _, writes := f.state(); !slices.Equal(writes, []string{"sukimi.pageBookmarks.5=1"}) {
		t.Fatalf("unexpected writes after resolving the account: %v", writes)
	}
}

// Signing out before switching users must discard the old account ID.
func TestAccountMetaRelookupAfterSignOut(t *testing.T) {
	ctx := context.Background()
	s, f := accountSession(t, "3")
	if id, err := s.CurrentUser(ctx); err != nil || id != 3 {
		t.Fatalf("unexpected account result: %d, %v", id, err)
	}
	f.set("4")
	if id, _ := s.CurrentUser(ctx); id != 3 {
		t.Fatalf("repeated account lookups within the same session: %d", id)
	}
	s.SignOut()
	if err := s.HideHistory(ctx, []int{7}, 1700); err != nil {
		t.Fatal(err)
	}
	if asked, writes := f.state(); asked != 2 || !slices.Equal(writes, []string{"suwayomi-web.historyHiddenAt.4=1700"}) {
		t.Fatalf("looked up the account %d times and wrote %v", asked, writes)
	}
}

// Read only the current account's keys. For account 0, history removal also reads the legacy unsuffixed key and uses the later timestamp.
func TestAccountMetaRead(t *testing.T) {
	meta := map[string]string{
		"suwayomi-web.historyHiddenAt":   "300",
		"suwayomi-web.historyHiddenAt.0": "200",
		"suwayomi-web.historyHiddenAt.9": "900",
		"sukimi.pageBookmarks.0":         " 10, 2,2,0,, -1,+4, 1.5,x,999999999999999999999999",
		"sukimi.pageBookmarks.9":         "5",
		"sukimi.reader.mode":             "strip",
	}
	single := &account{looked: true, id: 0}
	if got := single.hiddenAt(meta); got != 300 {
		t.Errorf("unexpected single-user removal timestamp: %d", got)
	}
	if got, err := single.pageBookmarks(meta); err != nil || !slices.Equal(got, []int{0, 2, 10}) {
		t.Errorf("unexpected single-user page bookmarks: %v, %v", got, err)
	}
	other := &account{looked: true, id: 4}
	if got := other.hiddenAt(meta); got != 0 {
		t.Errorf("an entry was hidden based on another account's record: %d", got)
	}
	if got, err := other.pageBookmarks(meta); err != nil || len(got) != 0 {
		t.Errorf("read another account's page bookmarks: %v, %v", got, err)
	}
	unknown := &account{looked: true, err: errors.New("虚构的错误")}
	if got := unknown.hiddenAt(meta); got != 0 {
		t.Errorf("an entry was hidden before resolving the account: %d", got)
	}
	if _, err := unknown.pageBookmarks(meta); err == nil {
		t.Error("reading page bookmarks without a known account must fail; editing from an empty list would overwrite existing bookmarks")
	}
	none := &account{looked: true, err: errors.New("不该查")}
	if _, err := none.pageBookmarks(map[string]string{"sukimi.reader.mode": "strip"}); err != nil {
		t.Errorf("looked up the account even though nobody had page bookmarks: %v", err)
	}
}

// Work-mark wire keys match the website: the account follows the feature. Ignore data belonging to other accounts.
func TestMarkKeysOnWire(t *testing.T) {
	for domain, wire := range map[string]string{
		"sukimi.later.42":       "sukimi.later.3.42",
		"sukimi.favorite.7":     "sukimi.favorite.3.7",
		"sukimi.nsfw.m.5":       "sukimi.nsfw.3.m.5",
		"sukimi.nsfw.s.12345":   "sukimi.nsfw.3.s.12345",
		"sukimi.tags.":          "sukimi.tags.3.",
		"sukimi.reader.mode":    "sukimi.reader.mode",
		"suwayomi-web.whatever": "suwayomi-web.whatever",
	} {
		if got := WireMarkKey(3, domain); got != wire {
			t.Errorf("WireMarkKey(%q) = %q; want %q", domain, got, wire)
		}
		if got, ok := MarkKeyOf(3, wire); !ok || got != domain {
			t.Errorf("MarkKeyOf(%q) = %q, %v", wire, got, ok)
		}
	}
	for _, other := range []string{"sukimi.later.30.42", "sukimi.nsfw.4.m.5", "sukimi.later.42"} {
		if got, ok := MarkKeyOf(3, other); ok {
			t.Errorf("accepted a key from another account: %q (%q)", other, got)
		}
	}
}

func TestAccountMetaIncompleteUserIsNotAccountZero(t *testing.T) {
	for _, value := range []string{"missing", "null"} {
		s, f := accountSession(t, value)
		if err := s.SetPageBookmarks(t.Context(), 7, []int{1}); !errors.Is(err, backend.ErrAccountUnknown) {
			t.Fatalf("%s: got %v", value, err)
		}
		f.set("3")
		if id, err := s.CurrentUser(t.Context()); err != nil || id != 3 {
			t.Fatalf("retry = %d, %v", id, err)
		}
		if _, writes := f.state(); len(writes) != 0 {
			t.Fatalf("unexpected writes %v", writes)
		}
	}
}

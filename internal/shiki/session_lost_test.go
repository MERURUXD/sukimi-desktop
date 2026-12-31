package shiki

import (
	"errors"
	"testing"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestLateSessionCallbackCannotReviveLostEpoch(t *testing.T) {
	store := &backend.MemoryTokens{}
	s := NewSession("http://example.invalid", backend.AuthLogin, store, nil)
	c, epoch := s.conn()
	s.fail(epoch, &client.Error{Code: api.CodeUnauthorized})
	c.OnSession(api.Session{User: api.User{ID: 7, Role: roleAdmin}, RefreshToken: "fictional"})
	if _, err := store.Load(); !errors.Is(err, backend.ErrNoToken) || s.Admin() {
		t.Fatalf("late session persisted: %v", err)
	}
}

func TestCallOnAndDoOnPreCheckSkipsSupersededEpoch(t *testing.T) {
	s := NewSession("http://example.invalid", backend.AuthLogin, &backend.MemoryTokens{}, nil)
	c, oldEpoch := s.conn()
	if err := s.SignOut(); err != nil {
		t.Fatal(err)
	}

	called := false
	if _, err := callOn(s, c, oldEpoch, func(*client.Client) (int, error) {
		called = true
		return 1, nil
	}); !errors.Is(err, backend.ErrNoToken) || called {
		t.Fatalf("callOn superseded epoch = (err=%v, called=%v), want (ErrNoToken, false)", err, called)
	}

	if err := doOn(s, c, oldEpoch, func(*client.Client) error {
		called = true
		return nil
	}); !errors.Is(err, backend.ErrNoToken) || called {
		t.Fatalf("doOn superseded epoch = (err=%v, called=%v), want (ErrNoToken, false)", err, called)
	}
}

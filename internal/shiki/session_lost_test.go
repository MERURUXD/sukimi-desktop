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

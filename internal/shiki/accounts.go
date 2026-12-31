package shiki

import (
	"context"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var _ backend.Accounts = (*Session)(nil)

// Setup follows the sign-in path: log in as the created administrator and persist the refresh token. Persistence failure yields TokenSaveError,
// but the account was created and the current session remains signed in, unlike Suwayomi Login; the UI can proceed.
func (s *Session) Setup(ctx context.Context, token, name, password string) error {
	return s.signIn(func(c *client.Client) error {
		if _, err := c.Setup(ctx, name, password, token); err != nil {
			return serverError(err)
		}
		return nil
	})
}

// A successful ChangePassword invalidates every server session for the account. End this session locally rather than waiting for rejection.
// Failure to delete the local token is not a password-change failure. The revoked token cannot resume the session on next launch.
func (s *Session) ChangePassword(ctx context.Context, current, next string) error {
	err := do(ctx, s, func(c *client.Client) error { return c.ChangePassword(ctx, current, next) })
	switch {
	case client.IsCode(err, api.CodeForbidden):
		return backend.ErrBadLogin
	case client.IsCode(err, api.CodeTooManyRequests):
		return backend.ErrTooManyLogins
	case err != nil:
		return err
	}
	s.mu.Lock()
	cancelReading := s.resetReadingCtxLocked()
	s.epoch++
	s.c, s.user, s.admin, s.lost = s.newClient(s.epoch), 0, false, false
	s.names = sourceNames{}
	s.store.Clear()
	s.mu.Unlock()
	cancelReading()
	return nil
}

func (s *Session) Users(ctx context.Context) ([]backend.User, error) {
	got, err := call(ctx, s, func(c *client.Client) ([]api.User, error) { return c.Users(ctx) })
	if err != nil {
		return nil, err
	}
	out := make([]backend.User, len(got))
	for i, u := range got {
		out[i] = userOf(u)
	}
	return out, nil
}

func userOf(u api.User) backend.User {
	return backend.User{ID: int(u.ID), Name: u.Name, Admin: u.Role == roleAdmin, Created: u.CreatedAt}
}

func (s *Session) CreateUser(ctx context.Context, name, password string, admin bool) (backend.User, error) {
	role := "user"
	if admin {
		role = roleAdmin
	}
	u, err := call(ctx, s, func(c *client.Client) (api.User, error) {
		return c.CreateUser(ctx, api.CreateUserRequest{Name: name, Password: password, Role: role})
	})
	if client.IsCode(err, api.CodeConflict) {
		return backend.User{}, backend.ErrNameTaken
	}
	return userOf(u), err
}

func (s *Session) DeleteUser(ctx context.Context, id int) error {
	return do(ctx, s, func(c *client.Client) error { return c.DeleteUser(ctx, int64(id)) })
}

func (s *Session) ResetPassword(ctx context.Context, id int, password string) error {
	return do(ctx, s, func(c *client.Client) error { return c.ResetPassword(ctx, int64(id), password) })
}

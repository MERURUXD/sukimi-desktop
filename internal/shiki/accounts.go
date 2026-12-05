package shiki

import (
	"context"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var _ backend.Accounts = (*Session)(nil)

// Setup 与 Login 同路：建好的管理员直接登录，续期令牌照常存。存不上时报 TokenSaveError，
// 但账号已建好、这一轮已登录（不同于 Suwayomi 的 Login），界面照常进去。
func (s *Session) Setup(ctx context.Context, token, name, password string) error {
	c, epoch := s.conn()
	_, err := c.Setup(ctx, name, password, token)
	if err != nil {
		return serverError(err)
	}
	return s.takeSaveErr(epoch)
}

// ChangePassword 成功后服务端删了这个账号的全部会话：这里也退出这一轮，不等下次请求被拒才发现。
// 本机令牌删不掉也算成功：它已被服务端吊销，下次启动恢复不了，只会回登录页。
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
	s.epoch++
	s.c, s.user, s.admin, s.lost = s.newClient(s.epoch), 0, false, false
	s.store.Clear()
	s.mu.Unlock()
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

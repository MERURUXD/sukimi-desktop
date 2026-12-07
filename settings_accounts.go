package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// accountsView 是设置 › 服务端里的改密码与账号管理（backend.Accounts）。
// 密码类输入发出即清，收起表单时也清，不存盘、不进日志与错误信息。
type accountsView struct {
	// 改自己的密码
	changing             bool
	current, next, again string
	changeBusy           bool
	changeErr            catalogError
	users                []backend.User
	loading, loaded      bool
	loadErr              error
	busy                 bool // 新建、重置、删除，一次一件
	problem              catalogError
	newName, newPassword string
	newAdmin             bool
	resetFor, deleteFor  int // 正在重置密码、确认删除的账号，0 为无
	resetPassword        string
}

func (v *accountsView) forgetPasswords() {
	v.current, v.next, v.again, v.newPassword, v.resetPassword = "", "", "", "", ""
}

func (a *app) accountsState() (*accountsView, backend.Accounts) {
	accounts, ok := a.conn.(backend.Accounts)
	if !ok || a.info.Auth != backend.AuthLogin {
		return nil, nil
	}
	if a.accounts == nil {
		a.accounts = &accountsView{}
	}
	return a.accounts, accounts
}

// checkPassword 是 Shiki 认的密码：够长、两遍一样。
func checkPassword(pw, again string) catalogError {
	switch {
	case len(pw) < backend.MinPasswordLen:
		return func(m locales.Messages) string { return m.AuthPasswordTooShort(strconv.Itoa(backend.MinPasswordLen)) }
	case pw != again:
		return locales.Messages.AuthPasswordMismatch
	}
	return nil
}

// changePasswordRow 画在「账号」一节、退出登录之上。
func (a *app) changePasswordRow() {
	unported("settings_accounts.go:app.changePasswordRow")
}

// passwordChanged：服务端已让这个账号在所有设备上的登录作废，这台回登录页。
func (a *app) passwordChanged() {
	a.resetSession()
	a.dropSnaps()
	a.screen, a.authNotice = screenLogin, locales.Messages.AuthPasswordChanged
	// 同退出登录：再登录上之前连不上也不给看本机存的
	a.cfg.OfflineLocked = true
	a.saveConfig()
}

func (a *app) loadUsers() {
	v, accounts := a.accountsState()
	if v == nil || v.loading {
		return
	}
	v.loading = true
	ctx := a.sessionCtx
	a.later(func() func() {
		users, err := accounts.Users(ctx)
		return func() {
			v.loading, v.loadErr = false, err
			if err == nil {
				v.users, v.loaded = users, true
			}
		}
	})
}

// usersSection 是管理员才有的账号列表：新建、重置密码、删除。
func (a *app) usersSection() {
	unported("settings_accounts.go:app.usersSection")
}

func (a *app) userRow(v *accountsView, u backend.User, reset, remove func()) {
	unported("settings_accounts.go:app.userRow")
}

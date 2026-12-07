package main

import (
	"errors"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
	c := ui.Current()
	v, accounts := a.accountsState()
	if v == nil {
		return
	}
	m := locales.In(c.Locale())
	if !v.changing {
		settingRow(m.SettingsChangePassword(), m.SettingsChangePasswordHint(), func() {
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			softButton(m.SettingsChangePasswordAction()).OnClick(func() {
				v.changing, v.changeErr = true, nil
			})
		})
		return
	}
	cancel := func() {
		v.changing, v.changeErr = false, nil
		v.forgetPasswords()
	}
	submit := func() {
		if v.changeBusy {
			return
		}
		cur, next, again := v.current, v.next, v.again
		v.current, v.next, v.again = "", "", ""
		if cur == "" {
			v.changeErr = locales.Messages.SettingsCurrentPasswordRequired
			return
		}
		if v.changeErr = checkPassword(next, again); v.changeErr != nil {
			return
		}
		v.changeBusy = true
		ctx := a.sessionCtx
		a.later(func() func() {
			err := accounts.ChangePassword(ctx, cur, next)
			return func() {
				v.changeBusy = false
				switch {
				case err == nil:
					a.passwordChanged()
				case errors.Is(err, backend.ErrBadLogin):
					v.changeErr = locales.Messages.SettingsCurrentPasswordWrong
				case errors.Is(err, backend.ErrTooManyLogins):
					v.changeErr = locales.Messages.ErrorTooManyLogins
				default:
					v.changeErr = func(m locales.Messages) string { return m.SettingsChangePasswordFailed(errorDetail(m, err)) }
				}
			}
		})
	}
	// TODO(mygo 1.0): settingsTile no longer takes a context: give the key to the element it makes with .Key
	settingsTile().Style(s.Gap(10)).Children(func() {
		ui.Column().Style(s.Gap(2)).Children(func() {
			settingName(m.SettingsChangePassword())
			settingHint(m.SettingsChangePasswordHint())
		})
		field := func(key, label string, value *string, first bool) {
			// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
			_, in := kitTextInput(value, kitInputOpts{Size: sizeSM, Label: label, Placeholder: label, Password: true, Disabled: v.changeBusy})
			in.OnSubmit(submit).OnShortcut(0, ui.KeyEscape, cancel)
			if first {
				in.AutoFocus()
			}
		}
		field("pw-current", m.SettingsCurrentPassword(), &v.current, true)
		field("pw-next", m.SettingsNewPassword(), &v.next, false)
		field("pw-again", m.AuthPasswordAgain(), &v.again, false)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.changeErr != nil {
			// TODO(mygo 1.0): .TextColor(errText(c.Theme())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(v.changeErr(m)).Style(s.FontSize(fontBody), s.TextColor(errText(c.Theme())))
		}
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Box().Style(s.Grow(1))
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			softButton(m.CommonCancel()).Disabled(v.changeBusy).OnClick(cancel)
			settingsSolidButton("settings-change-password-save", m.SettingsActionSave(), v.changeBusy, submit)
		})
	})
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
	c := ui.Current()
	v, accounts := a.accountsState()
	if v == nil || !a.admin() {
		return
	}
	if !v.loaded && !v.loading && v.loadErr == nil || a.settingsFresh {
		a.loadUsers()
	}
	m := locales.In(c.Locale())

	if !v.loaded {
		settingsSection(m.SettingsUsers(), "", func() {
			if v.loadErr != nil {
				settingsProblem(m.SettingsUsersLoadFailed(errorDetail(m, v.loadErr)), a.loadUsers)
			} else {
				settingsLoading()
			}
		})
		return
	}
	// run 做一件改账号的事，做完重读列表；done 只在成功时调
	run := func(do func() error, fail func(error) catalogError, done func()) {
		v.busy, v.problem = true, nil
		a.later(func() func() {
			err := do()
			return func() {
				v.busy = false
				if err != nil {
					v.problem = fail(err)
				} else if done != nil {
					done()
				}
				a.loadUsers()
			}
		})
	}
	ctx := a.sessionCtx
	users := func() {
		if v.problem != nil {
			settingsProblem(v.problem(m), nil)
		}
		for _, u := range v.users {
			a.userRow(v, u, func() {
				id, pw := u.ID, v.resetPassword
				v.resetPassword = ""
				if err := checkPassword(pw, pw); err != nil {
					v.problem = err
					return
				}
				v.resetFor = 0
				run(func() error { return accounts.ResetPassword(ctx, id, pw) }, func(err error) catalogError {
					return func(m locales.Messages) string { return m.SettingsResetPasswordFailed(errorDetail(m, err)) }
				}, nil)
			}, func() {
				id := u.ID
				v.deleteFor = 0
				run(func() error { return accounts.DeleteUser(ctx, id) }, func(err error) catalogError {
					return func(m locales.Messages) string { return m.SettingsDeleteUserFailed(errorDetail(m, err)) }
				}, nil)
			})
		}
	}

	create := func() {
		name, pw := strings.TrimSpace(v.newName), v.newPassword
		v.newPassword = ""
		if name == "" {
			v.problem = locales.Messages.SettingsUserNameRequired
			return
		}
		if err := checkPassword(pw, pw); err != nil {
			v.problem = err
			return
		}
		admin := v.newAdmin
		run(func() error {
			_, err := accounts.CreateUser(ctx, name, pw, admin)
			return err
		}, func(err error) catalogError {
			if errors.Is(err, backend.ErrNameTaken) {
				return func(m locales.Messages) string { return m.SettingsUserNameTaken(name) }
			}
			return func(m locales.Messages) string { return m.SettingsCreateUserFailed(errorDetail(m, err)) }
		}, func() { v.newName, v.newAdmin = "", false })
	}
	settingsBusySection(m.SettingsUsers(), "", v.busy || v.loading, func() {
		users()
		// TODO(mygo 1.0): settingsTile no longer takes a context: give the key to the element it makes with .Key
		settingsTile().Style(s.Gap(10)).Children(func() {
			settingName(m.SettingsNewUser())
			ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
				row, in := kitTextInput(&v.newName, kitInputOpts{Size: sizeSM, Label: m.AuthUsername(), Placeholder: m.AuthUsername(), Disabled: v.busy})
				row.Grow(1).Basis(160)
				in.OnSubmit(create)
				// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
				row, in = kitTextInput(&v.newPassword, kitInputOpts{Size: sizeSM, Label: m.AuthPassword(),
					Placeholder: m.AuthPasswordLength(strconv.Itoa(backend.MinPasswordLen)), Password: true, Disabled: v.busy})
				row.Grow(1).Basis(160)
				in.OnSubmit(create)
			})
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
				toggle(&v.newAdmin).Label(m.SettingsUserAdmin()).Disabled(v.busy)
				ui.Text(m.SettingsUserAdmin()).Style(s.FontSize(fontBody), s.TextColor(s.Palette.Text))
				ui.Box().Style(s.Grow(1))
				settingsSolidButton("settings-create-user", m.SettingsCreateUser(), v.busy || strings.TrimSpace(v.newName) == "" || v.newPassword == "", create)
			})
		})
	})
}

func (a *app) userRow(v *accountsView, u backend.User, reset, remove func()) {
	c := ui.Current()
	m := locales.In(c.Locale())

	self := u.ID == a.account.User
	// TODO(mygo 1.0): settingsListTile no longer takes a context: give the key to the element it makes with .Key
	tile := settingsListTile()
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	show := (tile.Hovered() || tile.FocusWithin()) && !self
	role := m.SettingsUserRegular()
	if u.Admin {
		role = m.SettingsUserAdmin()
	}
	meta := role + " · " + m.SettingsUserCreated(u.Created.Local().Format("2006-01-02"))
	if self {
		meta = m.SettingsUserSelf() + " · " + meta
	}
	tile.Children(func() {
		ui.Row().Style(s.MinHeight(settingsRowMinH-2*settingsRowPadY), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case v.deleteFor == u.ID:
				rowText(m.SettingsDeleteUserPrompt(u.Name), m.SettingsDeleteUserHint(), s.Palette.TextMuted)
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(m.CommonCancel()).OnClick(func() { v.deleteFor = 0 })
				// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
				kitButton(m.SettingsActionDelete(), kitButtonOpts{Variant: btnDanger, Size: sizeSM, Disabled: v.busy}).
					OnClick(remove)
			case v.resetFor == u.ID:
				cancel := func() { v.resetFor, v.resetPassword = 0, "" }
				ui.Text(u.Name).Style(s.FontSize(fontBody), s.FontWeight(500), s.SingleLine(true), s.NoShrink(true))
				// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
				field, in := kitTextInput(&v.resetPassword, kitInputOpts{Size: sizeSM, Label: m.SettingsNewPasswordFor(u.Name),
					Placeholder: m.AuthPasswordLength(strconv.Itoa(backend.MinPasswordLen)), Password: true, Disabled: v.busy})
				field.Grow(1)
				in.AutoFocus().OnSubmit(reset).OnShortcut(0, ui.KeyEscape, cancel)
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(m.CommonCancel()).OnClick(cancel)
				settingsSolidButton("settings-user-reset-save", m.SettingsActionSave(), v.busy || v.resetPassword == "", reset)
			default:
				rowText(u.Name, meta, s.Palette.TextMuted)
				if show {
					off := v.busy
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton(m.SettingsResetPassword()).Disabled(off).OnClick(func() {
						v.resetFor, v.deleteFor, v.resetPassword, v.problem = u.ID, 0, "", nil
					})
					toolButton("delete", m.SettingsDeleteUser(u.Name), iconTrash, off, func() {
						v.deleteFor, v.resetFor, v.resetPassword, v.problem = u.ID, 0, "", nil
					})
				}
			}
		})
	})
}

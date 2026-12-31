package app

import (
	"errors"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// accountsView provides password changes and account administration under Settings › Server (backend.Accounts).
// Clear password inputs upon submitting or dismissing their form. Do not persist passwords or include them in logs or errors.
type accountsView struct {
	// Current-account password change.
	changing             bool
	current, next, again string
	changeBusy           bool
	changeErr            catalogError
	users                []backend.User
	loading, loaded      bool
	loadErr              error
	busy                 bool // Create, reset, and delete are mutually exclusive operations.
	problem              catalogError
	newName, newPassword string
	newAdmin             bool
	resetFor, deleteFor  int // Account being reset or awaiting deletion confirmation; zero means none.
	resetPassword        string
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

// checkPassword enforces Shiki's minimum length and checks that the entries match.
func checkPassword(pw, again string) catalogError {
	switch {
	case len(pw) < backend.MinPasswordLen:
		return func(m locales.Messages) string { return m.AuthPasswordTooShort(strconv.Itoa(backend.MinPasswordLen)) }
	case pw != again:
		return locales.Messages.AuthPasswordMismatch
	}
	return nil
}

// changePasswordRow is in Account, above Sign Out.
func (a *app) changePasswordRow() {
	c := ui.Current()
	v, accounts := a.accountsState()
	if v == nil {
		return
	}
	m := locales.In(c.Locale())
	ui.DynamicOn(live(func() bool { return v.changing }), func(changing bool) {
		if !changing {
			settingRowWith(m.SettingsChangePassword(), "", settingOpts{tip: staticTip("change-password", m.SettingsChangePasswordHint())}, func() {
				settingsTextButtonEnd(m.SettingsChangePasswordAction()).OnClick(act(func() {
					v.changing, v.changeErr = true, nil
				}))
			})
			return
		}
		cancel := act(func() {
			if v.changeBusy {
				return
			}
			v.changing, v.changeErr = false, nil
			v.current, v.next, v.again = "", "", ""
		})
		submit := act(func() {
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
		})
		busyFn := live(func() bool { return v.changeBusy })
		settingsTile().Style(s.Gap(10)).Children(func() {
			ui.Column().Style(s.Gap(2)).Children(func() {
				settingName(m.SettingsChangePassword())
				settingHint(m.SettingsChangePasswordHint())
			})
			field := func(key, label string, value *string, first bool) {
				row, in := kitTextInput(value, kitInputOpts{Size: sizeSM, Label: label, Placeholder: label, Password: true, DisabledFn: busyFn})
				row.Key(key)
				in.OnSubmit(submit).OnShortcut(0, ui.KeyEscape, cancel)
				if first {
					in.AutoFocus()
				}
			}
			field("pw-current", m.SettingsCurrentPassword(), &v.current, true)
			field("pw-next", m.SettingsNewPassword(), &v.next, false)
			field("pw-again", m.AuthPasswordAgain(), &v.again, false)
			ui.DynamicOn(live(func() string {
				if v.changeErr == nil {
					return ""
				}
				return v.changeErr(m)
			}), func(msg string) {
				if msg != "" {
					ui.Text(msg).Style(s.FontSize(fontBody), s.TextColor(errText(ui.Untrack(c.Theme))))
				}
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Box().Style(s.Grow(1))
				settingsQuietButton(m.CommonCancel()).Disabled(busyFn).OnClick(cancel)
				settingsSolidButtonLive("settings-change-password-save", func() string { return m.SettingsActionSave() }, busyFn, submit)
			})
		})
	})
}

// passwordChanged returns this client to sign-in after the server invalidates the account's sessions on all devices.
func (a *app) passwordChanged() {
	a.resetSession()
	a.forgetAccount()
	a.authNotice = locales.Messages.AuthPasswordChanged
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

// usersSection is the admin-only list for creating accounts, resetting passwords, and deleting accounts.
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

	// run performs one account operation and rereads the list afterward. Invoke done only on success.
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
	create := act(func() {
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
	})

	type loadKey struct {
		loaded bool
		hasErr bool
	}
	ui.DynamicOn(live(func() loadKey { return loadKey{v.loaded, v.loadErr != nil} }), func(lk loadKey) {
		if !lk.loaded {
			settingsSection(m.SettingsUsers(), "", func() {
				if v.loadErr != nil {
					settingsProblem(m.SettingsUsersLoadFailed(errorDetail(m, v.loadErr)), a.loadUsers)
				} else {
					settingsLoading()
				}
			})
			return
		}
		type listKey struct {
			count     int
			busy      bool
			resetFor  int
			deleteFor int
			hash      uint64
		}
		userHash := func() uint64 {
			var h uint64
			for _, u := range v.users {
				h = h*131 + uint64(u.ID)*17
				if u.Admin {
					h += 3
				}
			}
			return h
		}
		settingsBusySection(m.SettingsUsers(), "", live(func() bool { return v.busy || v.loading }), func() {
			ui.DynamicOn(live(func() string {
				if v.problem == nil {
					return ""
				}
				return v.problem(m)
			}), func(msg string) {
				if msg != "" {
					settingsProblem(msg, nil)
				}
			})
			ui.DynamicOn(live(func() listKey {
				return listKey{len(v.users), v.busy, v.resetFor, v.deleteFor, userHash()}
			}), func(_ listKey) {
				for _, u := range v.users {
					u := u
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
						a.settingsConfirmFocusCancel = ""
						v.deleteFor = 0
						run(func() error { return accounts.DeleteUser(ctx, id) }, func(err error) catalogError {
							return func(m locales.Messages) string { return m.SettingsDeleteUserFailed(errorDetail(m, err)) }
						}, nil)
					})
				}
				if !v.busy && v.deleteFor == 0 {
					a.finishSettingsConfirmRefocus("user-delete-", tabServer)
				}
			})
			busyFn := live(func() bool { return v.busy })
			settingsTile().Style(s.Gap(10)).Children(func() {
				settingName(m.SettingsNewUser())
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					row, in := kitTextInput(&v.newName, kitInputOpts{Size: sizeSM, Label: m.AuthUsername(), Placeholder: m.AuthUsername(), DisabledFn: busyFn})
					row.Style(s.Grow(1), s.Basis(160))
					in.OnSubmit(create)
					row, in = kitTextInput(&v.newPassword, kitInputOpts{Size: sizeSM, Label: m.AuthPassword(),
						Placeholder: m.SettingsUserPasswordPlaceholder(strconv.Itoa(backend.MinPasswordLen)), Password: true, DisabledFn: busyFn})
					row.Style(s.Grow(1), s.Basis(160))
					in.OnSubmit(create)
				})
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					toggle(live(func() bool { return v.newAdmin }), func(b bool) { v.newAdmin = b }).Label(m.SettingsUserAdmin()).Disabled(busyFn)
					ui.Text(m.SettingsUserAdmin()).Style(s.FontSize(fontBody), s.TextColor(s.Palette.Text))
					ui.Box().Style(s.Grow(1))
					settingsSolidButtonLive("settings-create-user", func() string { return m.SettingsCreateUser() },
						live(func() bool { return v.busy || strings.TrimSpace(v.newName) == "" || v.newPassword == "" }), create)
				})
			})
		})
	})
}

func (a *app) userRow(v *accountsView, u backend.User, reset, remove func()) {
	c := ui.Current()
	m := locales.In(c.Locale())

	self := u.ID == a.account.User
	hovered := ui.NewSignal(false)
	tile := settingsListTile().Key("user-" + strconv.Itoa(u.ID))
	tile.OnHover(hovered.Set)
	show := func() bool { return hovered.Get() || tile.FocusWithin() }
	role := m.SettingsUserRegular()
	if u.Admin {
		role = m.SettingsUserAdmin()
	}
	meta := role + " · " + m.SettingsUserCreated(u.Created.Local().Format("2006-01-02"))
	if self {
		meta = m.SettingsUserSelf() + " · " + meta
	}
	tile.Children(func() {
		if v.deleteFor == u.ID {
			key := userDeleteKey(u.ID)
			settingsConfirmRow(settingsConfirmOpts{
				Title:           m.SettingsDeleteUserPrompt(u.Name),
				Hint:            m.SettingsDeleteUserHint(),
				CancelKey:       key + "-cancel",
				ConfirmLabel:    m.SettingsActionDelete(),
				ConfirmKey:      "settings-user-delete-confirm",
				ConfirmVariant:  btnDanger,
				FocusCancel:     a.takeSettingsConfirmCancelFocus(key, v.busy),
				CancelDisabled:  v.busy,
				ConfirmDisabled: v.busy,
				OnCancel: func() {
					if !v.busy {
						a.settingsConfirmFocusCancel = ""
						a.armSettingsConfirmRefocus(key)
						v.deleteFor = 0
					}
				},
				OnConfirm: remove,
			})
			return
		}
		ui.Row().Style(s.MinHeight(settingsRowMinH-2*settingsRowPadY), s.Gap(8), s.Align(s.Center)).Children(func() {
			switch {
			case v.resetFor == u.ID:
				cancel := act(func() {
					if v.busy {
						return
					}
					v.resetFor, v.resetPassword = 0, ""
				})
				ui.Text(u.Name).Style(s.FontSize(fontBody), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
				field, in := kitTextInput(&v.resetPassword, kitInputOpts{Size: sizeSM, Label: m.SettingsNewPasswordFor(u.Name),
					Placeholder: m.SettingsUserPasswordPlaceholder(strconv.Itoa(backend.MinPasswordLen)), Password: true, Disabled: v.busy})
				field.Style(s.Grow(1), s.MinWidth(140))
				in.OnSubmit(act(reset)).AutoFocus().OnShortcut(0, ui.KeyEscape, cancel)
				settingsQuietButton(m.CommonCancel()).Disabled(v.busy).OnClick(cancel)
				settingsSolidButtonLive("settings-user-reset-save", func() string { return m.SettingsActionSave() },
					live(func() bool { return v.busy || v.resetPassword == "" }), reset)
			default:
				tk := kitTokens()
				rowText(u.Name, meta, mutedTextColor(tk))
				if !self {
					settingsRowActions(show, func() {
						off := v.busy
						settingsTextButton(m.SettingsResetPassword()).Disabled(off).OnClick(act(func() {
							v.resetFor, v.deleteFor, v.resetPassword, v.problem = u.ID, 0, "", nil
						}))
						a.returnSettingsConfirmFocus(
							toolButton("delete", m.SettingsDeleteUser(u.Name), iconTrash, off, func() {
								v.deleteFor, v.resetFor, v.resetPassword, v.problem = u.ID, 0, "", nil
								a.armSettingsConfirmCancel(userDeleteKey(u.ID))
							}),
							userDeleteKey(u.ID),
							off,
						)
					})
				}
			}
		})
	})
}

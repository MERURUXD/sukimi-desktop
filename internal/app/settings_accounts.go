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

type changeErrField uint8

const (
	changeErrNone    changeErrField = 0
	changeErrCurrent changeErrField = 1 << iota
	changeErrNext
	changeErrAgain
)

// accountsView provides password changes and account administration under Settings › Server (backend.Accounts).
// Clear password inputs upon submitting or dismissing their form. Do not persist passwords or include them in logs or errors.
type accountsView struct {
	// Current-account password change.
	changing             bool
	current, next, again string
	changeBusy           bool
	changeErr            catalogError
	changeErrFields      changeErrField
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
			settingRow(m.SettingsChangePassword(), m.SettingsChangePasswordHint(), func() {
				softButton(m.SettingsChangePasswordAction()).OnClick(act(func() {
					v.changing, v.changeErr, v.changeErrFields = true, nil, changeErrNone
				}))
			})
			return
		}
		cancel := act(func() {
			v.changing, v.changeErr, v.changeErrFields = false, nil, changeErrNone
			v.forgetPasswords()
		})
		submit := act(func() {
			if v.changeBusy {
				return
			}
			cur, next, again := v.current, v.next, v.again
			v.current, v.next, v.again = "", "", ""
			v.changeErr, v.changeErrFields = nil, changeErrNone
			if cur == "" {
				v.changeErr, v.changeErrFields = locales.Messages.SettingsCurrentPasswordRequired, changeErrCurrent
				return
			}
			if len(next) < backend.MinPasswordLen {
				v.changeErr = func(m locales.Messages) string { return m.AuthPasswordTooShort(strconv.Itoa(backend.MinPasswordLen)) }
				v.changeErrFields = changeErrNext
				return
			}
			if next != again {
				v.changeErr, v.changeErrFields = locales.Messages.AuthPasswordMismatch, changeErrNext|changeErrAgain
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
						v.changeErr, v.changeErrFields = locales.Messages.SettingsCurrentPasswordWrong, changeErrCurrent
					case errors.Is(err, backend.ErrTooManyLogins):
						v.changeErr, v.changeErrFields = locales.Messages.ErrorTooManyLogins, changeErrNone
					default:
						v.changeErr = func(m locales.Messages) string { return m.SettingsChangePasswordFailed(errorDetail(m, err)) }
						v.changeErrFields = changeErrNone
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
			errMsg := live(func() string {
				if v.changeErr == nil {
					return ""
				}
				return v.changeErr(m)
			})
			var ins []*ui.TextInputElement
			field := func(key, label string, value *string, mask changeErrField, first bool) {
				f, in := kitFormField(label, value, kitFieldOpts{
					Input: kitInputOpts{
						Size: sizeSM, Password: true,
						DisabledFn: busyFn,
						InvalidFn:  live(func() bool { return v.changeErr != nil && v.changeErrFields&mask != 0 }),
					},
				})
				f.Key(key)
				in.OnChange(act(func() { v.changeErrFields &^= mask }))
				in.OnSubmit(submit).OnShortcut(0, ui.KeyEscape, cancel)
				if first {
					in.AutoFocus()
				}
				ins = append(ins, in)
			}
			field("pw-current", m.SettingsCurrentPassword(), &v.current, changeErrCurrent, true)
			field("pw-next", m.SettingsNewPassword(), &v.next, changeErrNext, false)
			field("pw-again", m.AuthPasswordAgain(), &v.again, changeErrAgain, false)
			errEl := ui.Text(errMsg).Hidden(func() bool { return errMsg() == "" }).
				Style(s.FontSize(fontBody), s.TextColor(errText(ui.Untrack(c.Theme))))
			for _, in := range ins {
				in.ErrorMessage(errEl)
			}
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Box().Style(s.Grow(1))
				softButton(m.CommonCancel()).Disabled(busyFn).OnClick(cancel)
				settingsSolidButtonLive("settings-change-password-save", func() string { return m.SettingsActionSave() }, busyFn, submit)
			})
		})
	})
}

// passwordChanged returns this client to sign-in after the server invalidates the account's sessions on all devices.
func (a *app) passwordChanged() {
	a.resetSession()
	a.dropSnaps()
	a.screen, a.authNotice = screenLogin, locales.Messages.AuthPasswordChanged
	// As with sign-out, hide local saved content when disconnected until the user signs in again.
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
						v.deleteFor = 0
						run(func() error { return accounts.DeleteUser(ctx, id) }, func(err error) catalogError {
							return func(m locales.Messages) string { return m.SettingsDeleteUserFailed(errorDetail(m, err)) }
						}, nil)
					})
				}
			})
			busyFn := live(func() bool { return v.busy })
			settingsTile().Style(s.Gap(10)).Children(func() {
				settingName(m.SettingsNewUser())
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.End)).Children(func() {
					f, in := kitFormField(m.AuthUsername(), &v.newName, kitFieldOpts{
						Input: kitInputOpts{Size: sizeSM, DisabledFn: busyFn},
					})
					f.Style(s.Grow(1), s.Basis(160))
					in.OnSubmit(create)
					f, in = kitFormField(m.AuthPassword(), &v.newPassword, kitFieldOpts{
						Input: kitInputOpts{
							Size: sizeSM, Placeholder: m.AuthPasswordLength(strconv.Itoa(backend.MinPasswordLen)),
							Password: true, DisabledFn: busyFn,
						},
					})
					f.Style(s.Grow(1), s.Basis(160))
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
	tile.OnHover(func(in bool) { hovered.Set(in) })
	show := func() bool { return !self && (hovered.Get() || tile.FocusWithin()) }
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
			switch {
			case v.deleteFor == u.ID:
				rowText(m.SettingsDeleteUserPrompt(u.Name), m.SettingsDeleteUserHint(), s.Palette.TextMuted)
				softButton(m.CommonCancel()).OnClick(act(func() { v.deleteFor = 0 }))
				kitButton(m.SettingsActionDelete(), kitButtonOpts{Variant: btnDanger, Size: sizeSM, Disabled: v.busy}).
					OnClick(act(remove))
			case v.resetFor == u.ID:
				cancel := act(func() { v.resetFor, v.resetPassword = 0, "" })
				ui.Text(u.Name).Style(s.FontSize(fontBody), s.FontWeight(500), s.SingleLine(true), s.NoShrink(true))
				field, in := kitTextInput(&v.resetPassword, kitInputOpts{Size: sizeSM, Label: m.SettingsNewPasswordFor(u.Name),
					Placeholder: m.AuthPasswordLength(strconv.Itoa(backend.MinPasswordLen)), Password: true, Disabled: v.busy})
				field.Style(s.Grow(1))
				in.OnSubmit(act(reset)).AutoFocus().OnShortcut(0, ui.KeyEscape, cancel)
				softButton(m.CommonCancel()).OnClick(cancel)
				settingsSolidButtonLive("settings-user-reset-save", func() string { return m.SettingsActionSave() },
					live(func() bool { return v.busy || v.resetPassword == "" }), reset)
			default:
				rowText(u.Name, meta, s.Palette.TextMuted)
				if !self {
					ui.Show(show, func() {
						off := v.busy
						softButton(m.SettingsResetPassword()).Disabled(off).OnClick(act(func() {
							v.resetFor, v.deleteFor, v.resetPassword, v.problem = u.ID, 0, "", nil
						}))
						toolButton("delete", m.SettingsDeleteUser(u.Name), iconTrash, off, func() {
							v.deleteFor, v.resetFor, v.resetPassword, v.problem = u.ID, 0, "", nil
						})
					})
				}
			}
		})
	})
}

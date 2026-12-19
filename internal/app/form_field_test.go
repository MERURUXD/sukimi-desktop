package app

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestKitTextInputSemantics(t *testing.T) {
	var (
		query   string
		user    string
		pass    string
		newPass string
		errText string
		extErr  string
	)
	tt := ui.NewTester(pilotPage(func() {
		ui.Column().Style(style.Gap(10)).Children(func() {
			kitTextInput(&query, kitInputOpts{
				Search:      true,
				Label:       "搜索框",
				Placeholder: "输入关键词",
			})
			kitTextInput(&user, kitInputOpts{
				Label:    "用户名",
				Autofill: ui.AutofillUsername,
				ErrorFn:  live(func() string { return errText }),
			})
			kitTextInput(&pass, kitInputOpts{
				Label:    "密码",
				Password: true,
				Autofill: ui.AutofillPassword,
			})
			extEl := ui.Text(live(func() string { return extErr })).Hidden(live(func() bool { return extErr == "" }))
			kitTextInput(&newPass, kitInputOpts{
				Label:     "新密码",
				Password:  true,
				Autofill:  ui.AutofillNewPassword,
				InvalidFn: live(func() bool { return extErr != "" }),
				ErrorEl:   extEl,
			})
		})
	}), 720, 600)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// Search semantics.
	searchInfo, ok := tt.AccessByRole(ui.RoleTextField, "搜索框")
	if !ok {
		t.Fatal("could not find search input")
	}
	if !searchInfo.Search {
		t.Fatal("expected Search=true on search kitTextInput")
	}

	// Autofill traits on credential inputs.
	for _, tc := range []struct {
		label string
		want  ui.AutofillKind
	}{
		{"用户名", ui.AutofillUsername},
		{"密码", ui.AutofillPassword},
		{"新密码", ui.AutofillNewPassword},
	} {
		if err := tt.Focus(tc.label); err != nil {
			t.Fatalf("focus %q: %v", tc.label, err)
		}
		tt.Frame()
		if got := tt.TextInputState().Traits.Autofill; got != tc.want {
			t.Fatalf("input %q autofill = %v, want %v", tc.label, got, tc.want)
		}
	}

	// ErrorFn sets Invalid and exposes error text in Description.
	userInfo, ok := tt.AccessByRole(ui.RoleTextField, "用户名")
	if !ok || userInfo.Invalid {
		t.Fatalf("expected valid username input initially, got ok=%v invalid=%v", ok, userInfo.Invalid)
	}
	errText = "用户名不能为空"
	touch()
	tt.Frame()
	userInfo, ok = tt.AccessByRole(ui.RoleTextField, "用户名")
	if !ok || !userInfo.Invalid || !strings.Contains(userInfo.Description, errText) {
		t.Fatalf("expected invalid username with error in description, got invalid=%v desc=%q", userInfo.Invalid, userInfo.Description)
	}
	errText = ""
	touch()
	tt.Frame()
	userInfo, _ = tt.AccessByRole(ui.RoleTextField, "用户名")
	if userInfo.Invalid {
		t.Fatal("expected username input to become valid after clearing ErrorFn")
	}

	// ErrorEl + InvalidFn sets Invalid and populates ErrorMessage.
	extErr = "两次输入的密码不一致"
	touch()
	tt.Frame()
	npInfo, ok := tt.AccessByRole(ui.RoleTextField, "新密码")
	if !ok || !npInfo.Invalid || !slices.Contains(npInfo.ErrorMessage, extErr) {
		t.Fatalf("expected invalid new password with ErrorMessage=%q, got invalid=%v msgs=%v", extErr, npInfo.Invalid, npInfo.ErrorMessage)
	}
	extErr = ""
	touch()
	tt.Frame()
	npInfo, _ = tt.AccessByRole(ui.RoleTextField, "新密码")
	if npInfo.Invalid || len(npInfo.ErrorMessage) != 0 {
		t.Fatalf("expected cleared ErrorEl state, got invalid=%v msgs=%v", npInfo.Invalid, npInfo.ErrorMessage)
	}
}

func TestKitFormFieldLabelFocusAndError(t *testing.T) {
	var (
		addr    string
		addrErr string
	)
	tt := ui.NewTester(pilotPage(func() {
		ui.Column().Style(style.Gap(10)).Children(func() {
			kitFormField("服务器地址", &addr, kitFieldOpts{
				Input:       kitInputOpts{Size: sizeSM, Placeholder: "https://example.invalid"},
				Description: "填写服务端根地址",
				ErrorFn:     live(func() string { return addrErr }),
			})
		})
	}), 720, 480)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// Persistent visible label and description.
	if !tt.HasExactText("服务器地址") {
		t.Fatal("expected persistent visible label")
	}
	// Clicking the visible label focuses the associated text input.
	labelRect, ok := tt.Find("服务器地址")
	if !ok || labelRect.W <= 0 || labelRect.H <= 0 {
		t.Fatalf("label bounds invalid: ok=%v rect=%+v", ok, labelRect)
	}
	tt.ClickAt(ui.Point{X: labelRect.X + labelRect.W/2, Y: labelRect.Y + labelRect.H/2})
	tt.Frame()
	if !tt.Focused("服务器地址") {
		t.Fatal("expected clicking field label to focus the text input")
	}

	// Typing keeps the visible label readable.
	typeKeys(tt, "https://demo.invalid")
	tt.Frame()
	if addr != "https://demo.invalid" {
		t.Fatalf("typed value = %q", addr)
	}
	if !tt.HasExactText("服务器地址") {
		t.Fatal("label disappeared after typing")
	}

	// Description populates DescribedBy.
	info, ok := tt.AccessByRole(ui.RoleTextField, "服务器地址")
	if !ok {
		t.Fatal("could not find text field")
	}
	if !slices.Contains(info.DescribedBy, "填写服务端根地址") {
		t.Fatalf("expected DescribedBy to contain description, got %v", info.DescribedBy)
	}

	// Field.Error sets Invalid and ErrorMessage.
	addrErr = "地址格式无效"
	touch()
	tt.Frame()
	info, _ = tt.AccessByRole(ui.RoleTextField, "服务器地址")
	if !info.Invalid || !slices.Contains(info.ErrorMessage, addrErr) {
		t.Fatalf("expected Invalid=true and ErrorMessage=%q, got invalid=%v msgs=%v", addrErr, info.Invalid, info.ErrorMessage)
	}
	addrErr = ""
	touch()
	tt.Frame()
	info, _ = tt.AccessByRole(ui.RoleTextField, "服务器地址")
	if info.Invalid || len(info.ErrorMessage) != 0 {
		t.Fatalf("expected valid state after clearing error, got invalid=%v msgs=%v", info.Invalid, info.ErrorMessage)
	}
}

func clickTextField(t *testing.T, tt *ui.Tester, label string) ui.AccessInfo {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("could not find text field %q", label)
	}
	tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
	tt.Frame()
	return info
}

func TestFormFieldsAccessibilityAndErrors(t *testing.T) {
	// 1. auth.go: loginView & setupView autofill + linked error message.
	t.Run("auth", func(t *testing.T) {
		a := &app{
			screen: screenLogin,
			server: "https://demo.invalid",
			info:   backend.ServerInfo{Name: "Shiki", Version: "1.0", Auth: backend.AuthLogin},
		}
		tt := ui.NewTester(func() {
			ui.DynamicOn(live(func() screen { return a.screen }), func(sc screen) {
				if sc == screenSetup {
					a.setupView()
				} else {
					a.loginView()
				}
			})
		}, 1100, 760)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		clickTextField(t, tt, zh.AuthUsername())
		if got := tt.TextInputState().Traits.Autofill; got != ui.AutofillUsername {
			t.Fatalf("login username autofill = %v, want %v", got, ui.AutofillUsername)
		}
		clickTextField(t, tt, zh.AuthPassword())
		if got := tt.TextInputState().Traits.Autofill; got != ui.AutofillPassword {
			t.Fatalf("login password autofill = %v, want %v", got, ui.AutofillPassword)
		}

		// Trigger validation error by submitting empty credentials.
		a.submitLogin()
		touch()
		tt.Frame()
		userInfo, ok := tt.AccessByRole(ui.RoleTextField, zh.AuthUsername())
		if !ok || !userInfo.Invalid || !slices.Contains(userInfo.ErrorMessage, zh.AuthCredentialsRequired()) {
			t.Fatalf("login username invalid=%v msgs=%v want %q", userInfo.Invalid, userInfo.ErrorMessage, zh.AuthCredentialsRequired())
		}

		// Switch to setupView and check AutofillNewPassword.
		a.screen, a.authProblem = screenSetup, nil
		touch()
		tt.Frame()
		for _, tc := range []struct {
			label string
			want  ui.AutofillKind
		}{
			{zh.AuthAdminName(), ui.AutofillUsername},
			{zh.AuthPassword(), ui.AutofillNewPassword},
			{zh.AuthPasswordAgain(), ui.AutofillNewPassword},
		} {
			clickTextField(t, tt, tc.label)
			if got := tt.TextInputState().Traits.Autofill; got != tc.want {
				t.Fatalf("setup %q autofill = %v, want %v", tc.label, got, tc.want)
			}
		}
	})

	// 2. settings_controls.go: settingText links settingsProblem via ErrorMessage.
	t.Run("settings_controls", func(t *testing.T) {
		a := &app{}
		tt := ui.NewTester(pilotPage(func() {
			settingsSection("分组", "", func() {
				a.settingText("port", "本机端口", "说明", "8080", textOpts{number: true}, func(v string) error {
					return catalogError(func(m locales.Messages) string { return m.SettingsErrorCount("本机端口") })
				})
			})
		}), 900, 500)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		clickTextField(t, tt, "本机端口")
		typeKeys(tt, "abc")
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		info, ok := tt.AccessByRole(ui.RoleTextField, "本机端口")
		wantErr := zh.SettingsErrorCount("本机端口")
		if !ok || !info.Invalid || !slices.Contains(info.ErrorMessage, wantErr) {
			t.Fatalf("settingText invalid=%v msgs=%v want %q", info.Invalid, info.ErrorMessage, wantErr)
		}
	})

	// 3. settings_accounts.go: password change persistent labels, autofill, and linked error.
	t.Run("settings_accounts", func(t *testing.T) {
		a := &app{
			conn:     fakeAccountsConn{},
			info:     backend.ServerInfo{Auth: backend.AuthLogin},
			accounts: &accountsView{changing: true},
		}
		tt := ui.NewTester(pilotPage(func() {
			settingsSection("账号", "", func() {
				a.changePasswordRow()
			})
		}), 900, 600)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		for _, tc := range []struct {
			label string
			want  ui.AutofillKind
		}{
			{zh.SettingsCurrentPassword(), ui.AutofillPassword},
			{zh.SettingsNewPassword(), ui.AutofillNewPassword},
			{zh.AuthPasswordAgain(), ui.AutofillNewPassword},
		} {
			if !tt.HasExactText(tc.label) {
				t.Fatalf("expected persistent label %q in changePasswordRow", tc.label)
			}
			clickTextField(t, tt, tc.label)
			if got := tt.TextInputState().Traits.Autofill; got != tc.want {
				t.Fatalf("changePassword %q autofill = %v, want %v", tc.label, got, tc.want)
			}
		}

		// Submitting with empty current password sets Invalid and links SettingsCurrentPasswordRequired.
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		info, ok := tt.AccessByRole(ui.RoleTextField, zh.SettingsCurrentPassword())
		wantErr := zh.SettingsCurrentPasswordRequired()
		if !ok || !info.Invalid || !slices.Contains(info.ErrorMessage, wantErr) {
			t.Fatalf("changePassword invalid=%v msgs=%v want %q", info.Invalid, info.ErrorMessage, wantErr)
		}
	})

	// 4. settings_sync.go: KOReader sync persistent labels, autofill, and linked error.
	t.Run("settings_sync", func(t *testing.T) {
		sv := &syncView{}
		a := &app{}
		tt := ui.NewTester(pilotPage(func() {
			a.koSyncSettings(sv, func(_ settingsGroup, note string, body func()) {
				settingsSection("KOReader", note, body)
			}, false)
		}), 900, 600)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		for _, tc := range []struct {
			label string
			want  ui.AutofillKind
		}{
			{zh.SettingsKOUsername(), ui.AutofillUsername},
			{zh.SettingsKOPassword(), ui.AutofillPassword},
		} {
			if !tt.HasExactText(tc.label) {
				t.Fatalf("expected persistent label %q in koreaderSyncSettings", tc.label)
			}
			clickTextField(t, tt, tc.label)
			if got := tt.TextInputState().Traits.Autofill; got != tc.want {
				t.Fatalf("koreader %q autofill = %v, want %v", tc.label, got, tc.want)
			}
		}

		sv.koErr = func(m locales.Messages) string { return "连接 KOReader 同步服务失败" }
		touch()
		tt.Frame()
		info, ok := tt.AccessByRole(ui.RoleTextField, zh.SettingsKOAddress())
		if !ok || !info.Invalid || !slices.Contains(info.ErrorMessage, "连接 KOReader 同步服务失败") {
			t.Fatalf("koreader invalid=%v msgs=%v", info.Invalid, info.ErrorMessage)
		}
	})

	// 3. settings_local_sync.go: persistent labels + linked URL/token errors.
	t.Run("settings_local_sync", func(t *testing.T) {
		a := &app{}
		sv := &localSyncView{phase: syncInvalid}
		tt := ui.NewTester(pilotPage(func() {
			ui.DynamicOn(live(func() localSyncPhase { return sv.phase }), func(ph localSyncPhase) {
				a.localSyncForm(sv, ph)
			})
		}), 900, 500)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		if !tt.HasExactText(zh.SettingsSyncServerAddress()) || !tt.HasExactText("API Key") {
			t.Fatal("expected persistent visible labels in localSyncForm")
		}
		urlInfo, ok := tt.AccessByRole(ui.RoleTextField, zh.SettingsSyncServerAddress())
		if !ok || !urlInfo.Invalid || !slices.Contains(urlInfo.ErrorMessage, zh.SettingsSyncYomiInvalid()) {
			t.Fatalf("localSync URL invalid=%v msgs=%v want %q", urlInfo.Invalid, urlInfo.ErrorMessage, zh.SettingsSyncYomiInvalid())
		}
		tokInfo, _ := tt.AccessByRole(ui.RoleTextField, "API Key")
		if tokInfo.Invalid {
			t.Fatal("expected API Key valid during syncInvalid phase")
		}

		sv.phase = syncNoKey
		touch()
		tt.Frame()
		tokInfo, ok = tt.AccessByRole(ui.RoleTextField, "API Key")
		if !ok || !tokInfo.Invalid || !slices.Contains(tokInfo.ErrorMessage, zh.SettingsSyncYomiNoKey()) {
			t.Fatalf("localSync token invalid=%v msgs=%v want %q", tokInfo.Invalid, tokInfo.ErrorMessage, zh.SettingsSyncYomiNoKey())
		}
	})

	// 4. trackerlogin.go: persistent label + linked problemLine error.
	t.Run("trackerlogin", func(t *testing.T) {
		a := &app{}
		l := &trackerLogin{name: "Bangumi"}
		tt := ui.NewTester(pilotPage(func() {
			a.trackerLoginPanel(l)
		}), 900, 480)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		lbl := zh.TrackingLoginToken("Bangumi")
		if !tt.HasExactText(lbl) {
			t.Fatalf("expected persistent label %q", lbl)
		}
		l.problem = func(m locales.Messages) string { return "授权码无效" }
		touch()
		tt.Frame()
		info, ok := tt.AccessByRole(ui.RoleTextField, lbl)
		if !ok || !info.Invalid || !slices.Contains(info.ErrorMessage, "授权码无效") {
			t.Fatalf("trackerLogin invalid=%v msgs=%v", info.Invalid, info.ErrorMessage)
		}
	})

	// 5. sourcelogin.go: persistent labels + AutofillUsername / AutofillPassword.
	t.Run("sourcelogin", func(t *testing.T) {
		a := &app{conn: fakeSourceLoginConn{}}
		p := &sourcePreferences{
			state: loadState{loaded: true},
			login: []sourceLoginField{
				{key: "user", title: "账号", summary: "输入虚构账号"},
				{key: "pass", title: "密码", summary: "输入虚构密码", secret: true},
			},
		}
		tt := ui.NewTester(pilotPage(func() {
			a.sourceLoginForm(p)
		}), 720, 480)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		if !tt.HasExactText("账号") || !tt.HasExactText("密码") {
			t.Fatal("expected persistent visible labels in sourceLoginForm")
		}
		clickTextField(t, tt, "账号")
		typeKeys(tt, "demo-user")
		tt.Frame()
		if !tt.HasExactText("账号") {
			t.Fatal("source username label disappeared after typing")
		}
		if got := tt.TextInputState().Traits.Autofill; got != ui.AutofillUsername {
			t.Fatalf("source username autofill = %v, want %v", got, ui.AutofillUsername)
		}
		clickTextField(t, tt, "密码")
		if got := tt.TextInputState().Traits.Autofill; got != ui.AutofillPassword {
			t.Fatalf("source password autofill = %v, want %v", got, ui.AutofillPassword)
		}
	})
}

// fakeSourceLoginConn satisfies backend.Conn and backend.SourceLogins for sourcelogin UI tests.
type fakeSourceLoginConn struct {
	backend.Conn
	backend.SourceLogins
}

// fakeAccountsConn satisfies backend.Conn and backend.Accounts for settings_accounts UI tests.
type fakeAccountsConn struct {
	backend.Conn
	backend.Accounts
}

func TestFormFieldsLayoutNarrowStandardLongText(t *testing.T) {
	cases := []struct {
		name      string
		width     float32
		locale    string
		addrLabel string
		userLabel string
		passLabel string
		btnLabel  string
		errText   string
	}{
		{
			name:      "narrow-zh",
			width:     860,
			locale:    "zh-Hans",
			addrLabel: "服务器地址",
			userLabel: "用户名",
			passLabel: "密码",
			btnLabel:  "连接",
		},
		{
			name:      "standard-zh",
			width:     1280,
			locale:    "zh-Hans",
			addrLabel: "服务器地址",
			userLabel: "用户名",
			passLabel: "密码",
			btnLabel:  "连接",
		},
		{
			name:      "long-text-en-narrow",
			width:     860,
			locale:    "en",
			addrLabel: "Custom KOReader Synchronization Server Endpoint Address",
			userLabel: "Synchronization Account Username",
			passLabel: "Synchronization Account Password",
			btnLabel:  "Connect",
			errText:   "Unable to verify credentials against the synchronization server. Check the server address and account credentials and try again.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var addr, user, pass string
			errMsg := tc.errText
			tt := ui.NewTester(pilotPage(func() {
				settingsSection("Sync", "", func() {
					settingsTile().Style(style.Gap(8)).Children(func() {
						kitFormField(tc.addrLabel, &addr, kitFieldOpts{
							Input: kitInputOpts{Size: sizeSM, Placeholder: "https://sync.example.invalid"},
						})
						ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.End)).Children(func() {
							ui.Column().Style(style.Grow(1), style.Basis(160), style.MinWidth(0)).Children(func() {
								kitFormField(tc.userLabel, &user, kitFieldOpts{
									Input: kitInputOpts{Size: sizeSM, Autofill: ui.AutofillUsername},
								})
							})
							ui.Column().Style(style.Grow(1), style.Basis(160), style.MinWidth(0)).Children(func() {
								kitFormField(tc.passLabel, &pass, kitFieldOpts{
									Input: kitInputOpts{Size: sizeSM, Password: true, Autofill: ui.AutofillPassword},
								})
							})
							settingsSolidButton("connect", tc.btnLabel, false, func() {})
						})
					})
					if errMsg != "" {
						settingsProblem(errMsg, nil)
					}
				})
			}), tc.width, 720)
			defer tt.Close()
			tt.SetLocale(tc.locale)
			tt.Frame()

			for _, lbl := range []string{tc.addrLabel, tc.userLabel, tc.passLabel} {
				lblRect, ok := tt.Find(lbl)
				if !ok || lblRect.W <= 0 || lblRect.H <= 0 {
					t.Fatalf("%s: label %q has invalid bounds %+v", tc.name, lbl, lblRect)
				}
				inInfo, ok := tt.AccessByRole(ui.RoleTextField, lbl)
				if !ok || inInfo.Bounds.W <= 0 || inInfo.Bounds.H <= 0 {
					t.Fatalf("%s: input %q has invalid bounds %+v", tc.name, lbl, inInfo.Bounds)
				}
				if lblRect.Y+lblRect.H > inInfo.Bounds.Y+1 {
					t.Fatalf("%s: label %q (bottom=%.1f) overlaps input (top=%.1f)", tc.name, lbl, lblRect.Y+lblRect.H, inInfo.Bounds.Y)
				}
				if inInfo.Bounds.X+inInfo.Bounds.W > tc.width+1 {
					t.Fatalf("%s: input %q overflows viewport width %.1f (right=%.1f)", tc.name, lbl, tc.width, inInfo.Bounds.X+inInfo.Bounds.W)
				}
			}

			// Verify bottom alignment of adjacent Connect button with the password input on the same row.
			passInfo, _ := tt.AccessByRole(ui.RoleTextField, tc.passLabel)
			btnInfo, ok := tt.AccessByRole(ui.RoleButton, tc.btnLabel)
			if !ok || btnInfo.Bounds.W <= 0 || btnInfo.Bounds.H <= 0 {
				t.Fatalf("%s: button %q invalid bounds %+v", tc.name, tc.btnLabel, btnInfo.Bounds)
			}
			// If button did not wrap to a new line, its bottom should align with the password input's bottom.
			if math.Abs(float64(btnInfo.Bounds.Y-passInfo.Bounds.Y)) < 20 {
				passBottom := passInfo.Bounds.Y + passInfo.Bounds.H
				btnBottom := btnInfo.Bounds.Y + btnInfo.Bounds.H
				if math.Abs(float64(passBottom-btnBottom)) > 4 {
					t.Fatalf("%s: button bottom (%.1f) not aligned with input bottom (%.1f)", tc.name, btnBottom, passBottom)
				}
			}
		})
	}
}

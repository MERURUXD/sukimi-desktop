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
	// 1. auth.go: loginView & setupView linked error message and no OS autofill prompts.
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

		for _, label := range []string{zh.AuthUsername(), zh.AuthPassword()} {
			clickTextField(t, tt, label)
			if got := tt.TextInputState().Traits.Autofill; got != ui.AutofillNone {
				t.Fatalf("login %q autofill = %v, want AutofillNone", label, got)
			}
		}

		// Trigger validation error by submitting empty credentials.
		a.submitLogin()
		touch()
		tt.Frame()
		userInfo, ok := tt.AccessByRole(ui.RoleTextField, zh.AuthUsername())
		if !ok || !userInfo.Invalid || !slices.Contains(userInfo.ErrorMessage, zh.AuthCredentialsRequired()) {
			t.Fatalf("login username invalid=%v msgs=%v want %q", userInfo.Invalid, userInfo.ErrorMessage, zh.AuthCredentialsRequired())
		}

		// Switch to setupView and verify no OS autofill prompts.
		a.screen, a.authProblem = screenSetup, nil
		touch()
		tt.Frame()
		for _, label := range []string{zh.AuthAdminName(), zh.AuthPassword(), zh.AuthPasswordAgain()} {
			clickTextField(t, tt, label)
			if got := tt.TextInputState().Traits.Autofill; got != ui.AutofillNone {
				t.Fatalf("setup %q autofill = %v, want AutofillNone", label, got)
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

	// 3. settings_downloads.go: conversionRules keeps inline input and inline error while linking ErrorMessage.
	t.Run("settings_downloads", func(t *testing.T) {
		a := &app{}
		q := 0.85
		list := backend.DownloadConversionList{
			Rules: []backend.DownloadConversion{{MIMEType: "image/jpeg", Target: "image/webp", Quality: &q}},
		}
		tt := ui.NewTester(pilotPage(func() {
			settingsSection("转换", "", func() {
				a.conversionRules("dl-conv", list, false, func([]backend.DownloadConversion) {})
			})
		}), 960, 500)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		label := zh.SettingsConversionQuality("JPEG")
		clickTextField(t, tt, label)
		typeKeys(tt, "999")
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		info, ok := tt.AccessByRole(ui.RoleTextField, label)
		wantErr := zh.SettingsConversionQualityError()
		if !ok || !info.Invalid || !slices.Contains(info.ErrorMessage, wantErr) {
			t.Fatalf("conversion quality invalid=%v msgs=%v want %q", info.Invalid, info.ErrorMessage, wantErr)
		}
		errRect, ok := tt.Find(wantErr)
		if !ok || errRect.X < info.Bounds.X+info.Bounds.W-1 {
			t.Fatalf("expected inline error to the right of quality input, input=%+v err=%+v ok=%v", info.Bounds, errRect, ok)
		}
	})

	// 4. settings_accounts.go: per-field invalid attribution and no OS autofill.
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

		for _, label := range []string{zh.SettingsCurrentPassword(), zh.SettingsNewPassword(), zh.AuthPasswordAgain()} {
			if !tt.HasExactText(label) {
				t.Fatalf("expected persistent label %q in changePasswordRow", label)
			}
			clickTextField(t, tt, label)
			if got := tt.TextInputState().Traits.Autofill; got != ui.AutofillNone {
				t.Fatalf("changePassword %q autofill = %v, want AutofillNone", label, got)
			}
		}

		// Empty current password marks only current password invalid.
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		curInfo, ok := tt.AccessByRole(ui.RoleTextField, zh.SettingsCurrentPassword())
		nextInfo, _ := tt.AccessByRole(ui.RoleTextField, zh.SettingsNewPassword())
		againInfo, _ := tt.AccessByRole(ui.RoleTextField, zh.AuthPasswordAgain())
		wantErr := zh.SettingsCurrentPasswordRequired()
		if !ok || !curInfo.Invalid || !slices.Contains(curInfo.ErrorMessage, wantErr) {
			t.Fatalf("current password invalid=%v msgs=%v want %q", curInfo.Invalid, curInfo.ErrorMessage, wantErr)
		}
		if nextInfo.Invalid || againInfo.Invalid {
			t.Fatalf("expected new/again valid when only current is empty, got next=%v again=%v", nextInfo.Invalid, againInfo.Invalid)
		}

		// Password mismatch marks new and confirm password invalid, not current password.
		a.accounts.current = "fictional-current"
		a.accounts.next = "fictional-new-1"
		a.accounts.again = "fictional-new-2"
		touch()
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		curInfo, _ = tt.AccessByRole(ui.RoleTextField, zh.SettingsCurrentPassword())
		nextInfo, _ = tt.AccessByRole(ui.RoleTextField, zh.SettingsNewPassword())
		againInfo, _ = tt.AccessByRole(ui.RoleTextField, zh.AuthPasswordAgain())
		if curInfo.Invalid || !nextInfo.Invalid || !againInfo.Invalid {
			t.Fatalf("mismatch invalid states: cur=%v next=%v again=%v, want false/true/true", curInfo.Invalid, nextInfo.Invalid, againInfo.Invalid)
		}

		// Rate limit / server error marks none of the three password inputs invalid.
		a.accounts.changeErr = locales.Messages.ErrorTooManyLogins
		a.accounts.changeErrFields = changeErrNone
		touch()
		tt.Frame()
		for _, label := range []string{zh.SettingsCurrentPassword(), zh.SettingsNewPassword(), zh.AuthPasswordAgain()} {
			info, _ := tt.AccessByRole(ui.RoleTextField, label)
			if info.Invalid {
				t.Fatalf("expected %q valid on non-field error", label)
			}
		}
	})

	// 5. settings_sync.go: per-field invalid attribution on missing fields, none on server error.
	t.Run("settings_sync", func(t *testing.T) {
		sv := &syncView{koAddr: "https://sync.example.invalid", koUser: "demo"}
		a := &app{syncView: sv}
		tt := ui.NewTester(pilotPage(func() {
			a.koSyncSettings(sv, func(_ settingsGroup, note string, body func()) {
				settingsSection("KOReader", note, body)
			}, false)
		}), 900, 600)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		for _, label := range []string{zh.SettingsKOUsername(), zh.SettingsKOPassword()} {
			if !tt.HasExactText(label) {
				t.Fatalf("expected persistent label %q in koSyncSettings", label)
			}
			clickTextField(t, tt, label)
			if got := tt.TextInputState().Traits.Autofill; got != ui.AutofillNone {
				t.Fatalf("koreader %q autofill = %v, want AutofillNone", label, got)
			}
		}

		// Missing only password marks only password invalid.
		a.connectKoSync()
		touch()
		tt.Frame()
		addrInfo, _ := tt.AccessByRole(ui.RoleTextField, zh.SettingsKOAddress())
		userInfo, _ := tt.AccessByRole(ui.RoleTextField, zh.SettingsKOUsername())
		passInfo, ok := tt.AccessByRole(ui.RoleTextField, zh.SettingsKOPassword())
		if addrInfo.Invalid || userInfo.Invalid || !ok || !passInfo.Invalid || !slices.Contains(passInfo.ErrorMessage, zh.SettingsKOFieldsRequired()) {
			t.Fatalf("koreader missing-pass invalid: addr=%v user=%v pass=%v msgs=%v", addrInfo.Invalid, userInfo.Invalid, passInfo.Invalid, passInfo.ErrorMessage)
		}

		// Server connection error marks none of the three inputs invalid.
		sv.koBadAddr, sv.koBadUser, sv.koBadPass = false, false, false
		sv.koErr = func(m locales.Messages) string { return "连接 KOReader 同步服务失败" }
		touch()
		tt.Frame()
		for _, label := range []string{zh.SettingsKOAddress(), zh.SettingsKOUsername(), zh.SettingsKOPassword()} {
			info, _ := tt.AccessByRole(ui.RoleTextField, label)
			if info.Invalid {
				t.Fatalf("expected %q valid on server connection error", label)
			}
		}
	})

	// 6. settings_local_sync.go: localized API key label, per-field errors, and no invalid inputs on syncSaveFailed.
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

		if !tt.HasExactText(zh.SettingsSyncServerAddress()) || !tt.HasExactText(zh.SettingsSyncAPIKey()) {
			t.Fatal("expected localized persistent visible labels in localSyncForm")
		}
		urlInfo, ok := tt.AccessByRole(ui.RoleTextField, zh.SettingsSyncServerAddress())
		if !ok || !urlInfo.Invalid || !slices.Contains(urlInfo.ErrorMessage, zh.SettingsSyncYomiInvalid()) {
			t.Fatalf("localSync URL invalid=%v msgs=%v want %q", urlInfo.Invalid, urlInfo.ErrorMessage, zh.SettingsSyncYomiInvalid())
		}
		tokInfo, _ := tt.AccessByRole(ui.RoleTextField, zh.SettingsSyncAPIKey())
		if tokInfo.Invalid {
			t.Fatal("expected API key valid during syncInvalid phase")
		}

		sv.phase = syncNoKey
		touch()
		tt.Frame()
		tokInfo, ok = tt.AccessByRole(ui.RoleTextField, zh.SettingsSyncAPIKey())
		if !ok || !tokInfo.Invalid || !slices.Contains(tokInfo.ErrorMessage, zh.SettingsSyncYomiNoKey()) {
			t.Fatalf("localSync token invalid=%v msgs=%v want %q", tokInfo.Invalid, tokInfo.ErrorMessage, zh.SettingsSyncYomiNoKey())
		}

		// System keychain failure must not mark URL or API key invalid.
		sv.phase = syncSaveFailed
		touch()
		tt.Frame()
		urlInfo, _ = tt.AccessByRole(ui.RoleTextField, zh.SettingsSyncServerAddress())
		tokInfo, _ = tt.AccessByRole(ui.RoleTextField, zh.SettingsSyncAPIKey())
		if urlInfo.Invalid || tokInfo.Invalid {
			t.Fatalf("expected both inputs valid on syncSaveFailed, got url=%v token=%v", urlInfo.Invalid, tokInfo.Invalid)
		}
	})

	// 7. trackerlogin.go: non-token problems (port busy, OAuth denied) stay valid; token exchange failure marks invalid.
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
		// Port busy or OAuth denial is not a token input error.
		l.problem = func(m locales.Messages) string { return m.TrackingLoginPortBusy("8080") }
		l.tokenProblem = false
		touch()
		tt.Frame()
		info, ok := tt.AccessByRole(ui.RoleTextField, lbl)
		if !ok || info.Invalid {
			t.Fatalf("expected token input valid on port-busy problem, got ok=%v invalid=%v", ok, info.Invalid)
		}

		// Pasted token submission error marks token input invalid and links ErrorMessage.
		l.problem = func(m locales.Messages) string { return "授权码无效" }
		l.tokenProblem = true
		touch()
		tt.Frame()
		info, ok = tt.AccessByRole(ui.RoleTextField, lbl)
		if !ok || !info.Invalid || !slices.Contains(info.ErrorMessage, "授权码无效") {
			t.Fatalf("trackerLogin token error invalid=%v msgs=%v", info.Invalid, info.ErrorMessage)
		}
	})

	// 8. sourcelogin.go: persistent labels without OS autofill heuristics.
	t.Run("sourcelogin", func(t *testing.T) {
		a := &app{conn: fakeSourceLoginConn{}}
		p := &sourcePreferences{
			state: loadState{loaded: true},
			login: []sourceLoginField{
				{key: "region", title: "地区", summary: "输入地区"},
				{key: "pass", title: "密码", summary: "输入虚构密码", secret: true},
			},
		}
		tt := ui.NewTester(pilotPage(func() {
			a.sourceLoginForm(p)
		}), 720, 480)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		if !tt.HasExactText("地区") || !tt.HasExactText("密码") {
			t.Fatal("expected persistent visible labels in sourceLoginForm")
		}
		clickTextField(t, tt, "地区")
		typeKeys(tt, "demo-region")
		tt.Frame()
		if !tt.HasExactText("地区") {
			t.Fatal("source field label disappeared after typing")
		}
		if got := tt.TextInputState().Traits.Autofill; got != ui.AutofillNone {
			t.Fatalf("source non-secret field autofill = %v, want AutofillNone", got)
		}
		clickTextField(t, tt, "密码")
		if got := tt.TextInputState().Traits.Autofill; got != ui.AutofillNone {
			t.Fatalf("source password autofill = %v, want AutofillNone", got)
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
		name    string
		width   float32
		locale  string
		errText string
	}{
		{
			name:   "narrow-zh",
			width:  860,
			locale: "zh-Hans",
		},
		{
			name:   "standard-zh",
			width:  1280,
			locale: "zh-Hans",
		},
		{
			name:    "long-text-en-narrow",
			width:   860,
			locale:  "en",
			errText: "Unable to verify credentials against the synchronization server. Check the server address and account credentials and try again.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sv := &syncView{}
			if tc.errText != "" {
				msg := tc.errText
				sv.koErr = func(locales.Messages) string { return msg }
			}
			a := &app{syncView: sv}
			tt := ui.NewTester(pilotPage(func() {
				a.koSyncSettings(sv, func(g settingsGroup, note string, body func()) {
					settingsSection(string(g), note, body)
				}, false)
			}), tc.width, 720)
			defer tt.Close()
			tt.SetLocale(tc.locale)
			tt.Frame()

			m := locales.In(tc.locale)
			addrLabel := m.SettingsKOAddress()
			userLabel := m.SettingsKOUsername()
			passLabel := m.SettingsKOPassword()
			btnLabel := m.SettingsConnect()

			for _, lbl := range []string{addrLabel, userLabel, passLabel} {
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
			passInfo, _ := tt.AccessByRole(ui.RoleTextField, passLabel)
			btnInfo, ok := tt.AccessByRole(ui.RoleButton, btnLabel)
			if !ok || btnInfo.Bounds.W <= 0 || btnInfo.Bounds.H <= 0 {
				t.Fatalf("%s: button %q invalid bounds %+v", tc.name, btnLabel, btnInfo.Bounds)
			}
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

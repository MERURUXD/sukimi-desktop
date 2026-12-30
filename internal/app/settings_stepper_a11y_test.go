package app

import (
	"slices"
	"strconv"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func focusedAccessName(tt *ui.Tester) (string, bool) {
	for _, n := range tt.AccessAll() {
		if n.Focused {
			return n.Name, true
		}
	}
	return "", false
}

func focusButtonByTab(t *testing.T, tt *ui.Tester, target string) {
	t.Helper()
	for range 32 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		for _, n := range tt.AccessAll() {
			if n.Focused && n.Role == ui.RoleButton && n.Name == target {
				return
			}
		}
	}
	t.Fatalf("could not focus button %q via Tab", target)
}

func TestStepperAnnouncementsAndNoRedundantSpeech(t *testing.T) {
	for _, loc := range []string{"zh-Hans", "en"} {
		t.Run(loc, func(t *testing.T) {
			resetEpoch()
			m := locales.In(loc)
			a := &app{cfg: &config{ReaderPreload: 3, DownloadAhead: 2}}
			serverVal := 5
			noLabelVal := 4
			var noLabelRoll digitRoll
			var noopRoll digitRoll

			tt := ui.NewTesterWith(func() {
				c := ui.Current()
				c.SetTheme(lightTheme)
				lm := locales.In(c.Locale())
				tk := kitTokens()
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(12), s.Background(tk.Canvas)).Children(func() {
					settingsSection("虚构步进器播报", "", func() {
						settingRow(lm.ReaderPreloadPages(), "", func() {
							a.preloadStepper(func() bool { return false })
						})
						a.downloadPolicyRows(lm)
						a.settingStepper("max-sources", lm.SettingsServerDownloadsAtOnce(), "", settingStepOpts{
							min:   1,
							max:   10,
							value: func() int { return serverVal },
							save: func(n int, done func(bool)) bool {
								serverVal = n
								done(true)
								return true
							},
						})
						settingRow("无分组名步进器", "", func() {
							stepper(stepperOpts{
								key:   "nolabel-step",
								dec:   func() string { return "减少无分组名步进器" },
								inc:   func() string { return "增加无分组名步进器" },
								value: live(func() int { return noLabelVal }),
								min:   1,
								max:   10,
								roll:  &noLabelRoll,
								step:  func(delta int) { noLabelVal = min(10, max(1, noLabelVal+delta)) },
							})
						})
						settingRow("不变步进器", "", func() {
							stepper(stepperOpts{
								key:   "noop-step",
								label: func() string { return lm.SettingsPickerAria("不变步进器", "5") },
								dec:   func() string { return "减少不变步进器" },
								inc:   func() string { return "增加不变步进器" },
								value: func() int { return 5 },
								min:   1,
								max:   10,
								roll:  &noopRoll,
								step:  func(int) {},
							})
						})
					})
				})
			}, 720, 560, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
			})
			defer tt.Close()
			tt.SetLocale(loc)
			tt.Frame()
			tt.UseScreenReader()
			tt.Frame()
			_ = tt.Announcements()

			// 1. preloadStepper: Enter on +inc announces 4; Space on -dec announces 3.
			focusButtonByTab(t, tt, m.ReaderIncreasePreload())
			_ = tt.Announcements()
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			wantPreloadInc := m.SettingsPickerAria(m.ReaderPreloadPages(), "4")
			if anns := tt.Announcements(); !slices.Contains(anns, wantPreloadInc) {
				t.Errorf("preloadStepper Enter(+1) announcements = %v, want %q", anns, wantPreloadInc)
			}

			focusButtonByTab(t, tt, m.ReaderDecreasePreload())
			_ = tt.Announcements()
			tt.Key(0, ui.KeySpace)
			tt.Frame()
			wantPreloadDec := m.SettingsPickerAria(m.ReaderPreloadPages(), "3")
			if anns := tt.Announcements(); !slices.Contains(anns, wantPreloadDec) {
				t.Errorf("preloadStepper Space(-1) announcements = %v, want %q", anns, wantPreloadDec)
			}

			// 2. step-download-ahead: Enter on +inc announces 3; Space on -dec announces 2.
			dlName := m.SettingsDownloadAhead()
			focusButtonByTab(t, tt, m.SettingsStepUp(dlName))
			_ = tt.Announcements()
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			wantDlInc := m.SettingsPickerAria(dlName, "3")
			if anns := tt.Announcements(); !slices.Contains(anns, wantDlInc) {
				t.Errorf("step-download-ahead Enter(+1) announcements = %v, want %q", anns, wantDlInc)
			}

			focusButtonByTab(t, tt, m.SettingsStepDown(dlName))
			_ = tt.Announcements()
			tt.Key(0, ui.KeySpace)
			tt.Frame()
			wantDlDec := m.SettingsPickerAria(dlName, "2")
			if anns := tt.Announcements(); !slices.Contains(anns, wantDlDec) {
				t.Errorf("step-download-ahead Space(-1) announcements = %v, want %q", anns, wantDlDec)
			}

			// 3. settingStepper: Enter on +inc announces 6; Space on -dec announces 5.
			srvName := m.SettingsServerDownloadsAtOnce()
			focusButtonByTab(t, tt, m.SettingsStepUp(srvName))
			_ = tt.Announcements()
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			wantSrvInc := m.SettingsPickerAria(srvName, "6")
			if anns := tt.Announcements(); !slices.Contains(anns, wantSrvInc) {
				t.Errorf("settingStepper Enter(+1) announcements = %v, want %q", anns, wantSrvInc)
			}

			focusButtonByTab(t, tt, m.SettingsStepDown(srvName))
			_ = tt.Announcements()
			tt.Key(0, ui.KeySpace)
			tt.Frame()
			wantSrvDec := m.SettingsPickerAria(srvName, "5")
			if anns := tt.Announcements(); !slices.Contains(anns, wantSrvDec) {
				t.Errorf("settingStepper Space(-1) announcements = %v, want %q", anns, wantSrvDec)
			}

			// 4. Fallback when o.label == nil: announces strconv.Itoa(newVal).
			focusButtonByTab(t, tt, "增加无分组名步进器")
			_ = tt.Announcements()
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if anns := tt.Announcements(); !slices.Contains(anns, "5") {
				t.Errorf("nil-label stepper Enter(+1) announcements = %v, want %q", anns, "5")
			}

			// 5. No redundant announcement when step() does not change the value.
			focusButtonByTab(t, tt, "增加不变步进器")
			_ = tt.Announcements()
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if anns := tt.Announcements(); len(anns) != 0 {
				t.Errorf("unchanged stepper should not announce; got %v", anns)
			}
		})
	}
}

func TestPreloadStepperGroupLabelSingleAndDouble(t *testing.T) {
	for _, loc := range []string{"zh-Hans", "en"} {
		t.Run(loc, func(t *testing.T) {
			resetEpoch()
			m := locales.In(loc)
			a := &app{cfg: &config{ReaderPreload: 3}}
			doubleMode := false

			tt := ui.NewTesterWith(func() {
				c := ui.Current()
				c.SetTheme(lightTheme)
				lm := locales.In(c.Locale())
				tk := kitTokens()
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(tk.Canvas)).Children(func() {
					settingsSection("虚构阅读设置", "", func() {
						settingLine(func() {
							settingName(func() string {
								if doubleMode {
									return lm.SettingsPreloadScreenCount()
								}
								return lm.SettingsPreload()
							})
						}, func() {
							a.preloadStepper(live(func() bool { return doubleMode }))
						})
					})
				})
			}, 600, 240, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
			})
			defer tt.Close()
			tt.SetLocale(loc)
			tt.Frame()
			tt.UseScreenReader()
			tt.Frame()

			wantSingle := m.SettingsPickerAria(m.ReaderPreloadPages(), strconv.Itoa(a.cfg.readerPreload()))
			if _, ok := tt.AccessByRole(ui.RoleGroup, wantSingle); !ok {
				t.Errorf("single-page preloadStepper missing RoleGroup %q", wantSingle)
			}

			act(func() { doubleMode = true })()
			tt.Frame()
			wantDouble := m.SettingsPickerAria(m.ReaderPreloadScreenCount(), strconv.Itoa(a.cfg.readerPreload()))
			if _, ok := tt.AccessByRole(ui.RoleGroup, wantDouble); !ok {
				t.Errorf("double-page preloadStepper missing RoleGroup %q", wantDouble)
			}
		})
	}
}

func TestStepperBoundaryFocusMigration(t *testing.T) {
	for _, tc := range []struct {
		name string
		th   *ui.Theme
	}{
		{"light", lightTheme},
		{"dark", darkTheme},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetEpoch()
			a := &app{
				cfg:      &config{DownloadAhead: 1},
				dlPolicy: &downloadPolicyState{scopeLoaded: true},
			}
			offlineOn := false

			tt := ui.NewTesterWith(func() {
				c := ui.Current()
				c.SetTheme(tc.th)
				lm := locales.In(c.Locale())
				tk := kitTokens()
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(12), s.Background(tk.Canvas)).Children(func() {
					settingsSection("虚构顶部离线组", "", func() {
						settingSwitchKey("top-offline", "虚构顶部离线开关", "", live(func() bool { return offlineOn }), nil, func(v bool) { offlineOn = v })
					})
					settingsSection("虚构自动下载组", "", func() {
						a.downloadPolicyRows(lm)
					})
				})
			}, 680, 360, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
			})
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			tt.Frame()
			tt.UseScreenReader()
			tt.Frame()

			dlName := zh.SettingsDownloadAhead()
			decLabel := zh.SettingsStepDown(dlName)
			incLabel := zh.SettingsStepUp(dlName)

			// 1. Focus -dec when value == 1, press Enter -> value drops to 0, -dec disabled, focus moves to -inc.
			focusButtonByTab(t, tt, decLabel)
			_ = tt.Announcements()
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			saveStepperShot(t, tt, "stepper-boundary-min-"+tc.name)

			if decNode, ok := tt.AccessByRole(ui.RoleButton, decLabel); !ok || !decNode.Disabled {
				t.Fatalf("after stepping to 0, -dec should be disabled; ok=%v disabled=%v", ok, decNode.Disabled)
			}
			incNode, incOK := tt.AccessByRole(ui.RoleButton, incLabel)
			if !incOK || !incNode.Focused {
				name, hasFocus := focusedAccessName(tt)
				t.Fatalf("after stepping to min (0), focus = (%q, ok=%v), want button %q", name, hasFocus, incLabel)
			}
			if anns := tt.Announcements(); !slices.Contains(anns, zh.SettingsPickerAria(dlName, "0")) {
				t.Errorf("after stepping to 0, announcements = %v, want %q", anns, zh.SettingsPickerAria(dlName, "0"))
			}

			// Next Tab must move to the following setting item (download-scope), not jump back to the page top.
			tt.Key(0, ui.KeyTab)
			tt.Frame()
			nextName, nextOK := focusedAccessName(tt)
			if !nextOK || nextName == "虚构顶部离线开关" {
				t.Fatalf("Tab after min boundary jumped to %q (ok=%v), want next setting item %q", nextName, nextOK, zh.SettingsDownloadScope())
			}

			// 2. Set value to max-1, focus -inc, press Enter -> value reaches max, -inc disabled, focus moves to -dec.
			act(func() { a.cfg.DownloadAhead = downloadAheadMax - 1 })()
			tt.Frame()
			focusButtonByTab(t, tt, incLabel)
			_ = tt.Announcements()
			tt.Key(0, ui.KeyEnter)
			tt.Frame()

			if incNode, ok := tt.AccessByRole(ui.RoleButton, incLabel); !ok || !incNode.Disabled {
				t.Fatalf("after stepping to max, -inc should be disabled; ok=%v disabled=%v", ok, incNode.Disabled)
			}
			decNode, decOK := tt.AccessByRole(ui.RoleButton, decLabel)
			if !decOK || !decNode.Focused {
				name, hasFocus := focusedAccessName(tt)
				t.Fatalf("after stepping to max (%d), focus = (%q, ok=%v), want button %q", downloadAheadMax, name, hasFocus, decLabel)
			}
			if anns := tt.Announcements(); !slices.Contains(anns, zh.SettingsPickerAria(dlName, strconv.Itoa(downloadAheadMax))) {
				t.Errorf("after stepping to max, announcements = %v, want %q", anns, zh.SettingsPickerAria(dlName, strconv.Itoa(downloadAheadMax)))
			}
		})
	}
}

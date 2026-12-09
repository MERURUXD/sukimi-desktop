package main

import (
	"bytes"
	"context"
	"math"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
)

func downloadSettingsHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	return h
}

func loadTestDownloadSettings(h *harness) *downloadSettingsState {
	h.t.Helper()
	s := h.a.loadDownloadSettings()
	h.until("下载设置载入", func() bool { return s != nil && !s.loading })
	return s
}

func finishTestDownloadSettingsSave(h *harness, s *downloadSettingsState, err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
	h.until("下载设置保存返回", func() bool { return !s.saving })
}

func TestDownloadSettingsSaveEachScopeAndKeepExplicitZeroValues(t *testing.T) {
	h := downloadSettingsHarness(t)
	s := loadTestDownloadSettings(h)
	if s.global == nil || s.personal == nil {
		t.Fatal("管理员没读到全局和个人下载设置", s.accountErr, s.globalErr, s.personalErr)
	}
	path, enabled, limit := " /fiction/downloads ", true, 3
	finishTestDownloadSettingsSave(h, s, h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Path: &path, CBZ: &enabled}))
	if s.saveErr != nil || s.global.Path != "/fiction/downloads" || !s.global.CBZ {
		t.Fatal("未确认下载目录或 CBZ 保存", s.saveErr)
	}
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{
		Auto: &enabled, SkipUnread: &enabled, IgnoreReuploads: &enabled, Limit: &limit,
	}))
	if s.saveErr != nil || !s.personal.Auto || !s.personal.SkipUnread || !s.personal.IgnoreReuploads || s.personal.Limit != 3 {
		t.Fatal("未确认自动下载设置", s.saveErr)
	}
	path, enabled, limit = "", false, 0
	finishTestDownloadSettingsSave(h, s, h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Path: &path, CBZ: &enabled}))
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Auto: &enabled, Limit: &limit}))
	s = loadTestDownloadSettings(h)
	if s.global == nil || s.global.Path != "" || s.global.CBZ || s.personal == nil || s.personal.Auto || s.personal.Limit != 0 ||
		!s.personal.SkipUnread || !s.personal.IgnoreReuploads {
		t.Fatal("空目录、关闭或不限未保存，或者改动覆盖了未提交的字段")
	}
	if h.fake.Requests("GlobalDownloadSettingsWrite") != 2 || h.fake.Requests("PersonalDownloadSettingsWrite") != 2 ||
		h.fake.Requests("LegacyDownloadSettingsWrite") != 0 {
		t.Fatal("全局和个人设置没有分别写入")
	}
}

func TestDownloadSettingsUsePersonalScopeAndLegacyFallback(t *testing.T) {
	for _, tc := range []struct {
		name           string
		legacy, manage bool
		write          string
	}{
		{"普通账号", false, false, "PersonalDownloadSettingsWrite"},
		{"有管理权限的账号", false, true, "PersonalDownloadSettingsWrite"},
		{"旧服务端", true, false, "LegacyDownloadSettingsWrite"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := downloadSettingsHarness(t)
			h.fake.SetDownloadSettingsAccount(tc.legacy, false, tc.manage)
			s := loadTestDownloadSettings(h)
			if s.personal == nil || (s.global != nil) != (tc.manage || tc.legacy) {
				t.Fatal("没有按当前权限展示可用设置", s.accountErr, s.globalErr, s.personalErr)
			}
			on := true
			if !tc.manage && !tc.legacy {
				if err := h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{CBZ: &on}); err == nil {
					t.Fatal("普通账号发起了全局保存")
				}
				if h.fake.Requests("GlobalDownloadSettingsRead") != 0 || h.fake.Requests("GlobalDownloadSettingsWrite") != 0 {
					t.Fatal("普通账号访问了全局设置")
				}
			}
			finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Auto: &on}))
			if s.saveErr != nil || !s.personal.Auto || h.fake.Requests(tc.write) != 1 || h.fake.Requests("GlobalDownloadSettingsWrite") != 0 {
				t.Fatal("个人设置写入范围不正确", s.saveErr)
			}
		})
	}
}

func TestDownloadSettingsAccountErrorDoesNotFallback(t *testing.T) {
	for _, tc := range []struct{ name, response string }{
		{"权限拒绝", `{"data":null,"errors":[{"message":"Forbidden"}]}`},
		{"账号编号字段缺失", `{"data":null,"errors":[{"message":"Cannot query field 'id' on type 'User'"}]}`},
		{"账号响应不完整", `{"data":{"user":{"id":1}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := downloadSettingsHarness(t)
			trackingResponses(t, h, func(op string, body []byte) []byte {
				if op == "DownloadSettingsAccount" {
					return []byte(tc.response)
				}
				return body
			})
			s := loadTestDownloadSettings(h)
			if s.accountErr == nil || s.global != nil || s.personal != nil || h.fake.Requests("LegacyDownloadSettingsRead") != 0 ||
				h.fake.Requests("GlobalDownloadSettingsRead") != 0 {
				t.Fatal("权限查询失败后误用全局范围")
			}
		})
	}
}

func TestDownloadSettingsRetryKeepsIntentAndRequiresConfirmation(t *testing.T) {
	h := downloadSettingsHarness(t)
	s := loadTestDownloadSettings(h)
	if s.personal == nil {
		t.Fatal("没有载入个人设置")
	}
	before := s.personal.Limit
	limit := before + 5
	want := limit
	h.fake.SetFailWrites(true)
	err := h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Limit: &limit})
	limit = 99
	finishTestDownloadSettingsSave(h, s, err)
	if s.saveErr == nil || s.personal.Limit != before {
		t.Fatal("写入失败覆盖了已确认的设置")
	}
	h.fake.SetFailWrites(false)
	finishTestDownloadSettingsSave(h, s, h.a.retryDownloadSettingsSave())
	if s.saveErr != nil || s.personal.Limit != want {
		t.Fatal("重试没有保存原来的值", s.saveErr)
	}
}

func TestDownloadConversionValidationAndClear(t *testing.T) {
	h := downloadSettingsHarness(t)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "PersonalDownloadSettingsWrite" {
			return bytes.ReplaceAll(body, []byte(`"headers":[]`), []byte(`"headers":null`))
		}
		return body
	})
	s := loadTestDownloadSettings(h)
	if s.personal == nil {
		t.Fatal("没有载入个人设置")
	}
	nan := math.NaN()
	invalid := [][]backend.DownloadConversion{
		{{MIMEType: "image/webp", Target: "image/jpeg", Quality: &nan}},
		{{MIMEType: "image/webp", Target: "image/gif"}},
		{{MIMEType: "default", Target: "image/jpeg"}, {MIMEType: "default", Target: "image/png"}},
	}
	for _, rules := range invalid {
		if err := h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Conversions: &rules}); err == nil {
			t.Fatal("接受了无效的转换规则")
		}
	}
	negative := -1
	if err := h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Limit: &negative}); err == nil {
		t.Fatal("接受了负数的自动下载话数")
	}
	if h.fake.Requests("PersonalDownloadSettingsWrite") != 0 {
		t.Fatal("输入无效时请求了写入")
	}
	rules := []backend.DownloadConversion{{MIMEType: "image/webp", Target: "image/jpeg"}}
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Conversions: &rules}))
	if s.saveErr != nil || len(s.personal.Conversions.Rules) != 1 || s.personal.Conversions.Rules[0].Quality != nil {
		t.Fatal("转换规则或默认质量未保存", s.saveErr)
	}
	rules = nil
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Conversions: &rules}))
	if s.saveErr != nil || len(s.personal.Conversions.Rules) != 0 {
		t.Fatal("显式清空转换规则未生效", s.saveErr)
	}
}

func TestDownloadConversionDoesNotOverwriteAdvancedOrChangedRules(t *testing.T) {
	h := downloadSettingsHarness(t)
	h.fake.SetDownloadSettingsAdvanced(true)
	s := loadTestDownloadSettings(h)
	if s.global == nil || s.personal == nil || !s.personal.Conversions.HasAdvancedOptions {
		t.Fatal("服务端高级规则没有标记为受保护")
	}
	empty := []backend.DownloadConversion{}
	if err := h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Conversions: &empty}); err == nil {
		t.Fatal("允许覆盖含高级选项的规则")
	}
	on := true
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Auto: &on}))
	if s.saveErr != nil || !s.personal.Auto || !s.personal.Conversions.HasAdvancedOptions || h.fake.Requests("PersonalDownloadSettingsWrite") != 1 {
		t.Fatal("保存其他字段时没有保留高级规则", s.saveErr)
	}
	external := []backend.DownloadConversion{{MIMEType: "image/png", Target: "image/webp"}}
	if _, err := suwayomi.SaveGlobalDownloadSettings(context.Background(), h.a.gql(), backend.GlobalDownloadSettingsPatch{Conversions: &external}); err != nil {
		t.Fatal(err)
	}
	stale := []backend.DownloadConversion{{MIMEType: "image/jpeg", Target: "image/png"}}
	finishTestDownloadSettingsSave(h, s, h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Conversions: &stale}))
	if s.saveErr == nil || !strings.Contains(s.saveErr.Error(), zh.SettingsErrorDownloadRulesChanged()) || h.fake.Requests("GlobalDownloadSettingsWrite") != 1 {
		t.Fatal("旧列表覆盖了另一客户端写入的规则", s.saveErr)
	}
}

func TestDownloadSettingsRechecksPermissionBeforeWrite(t *testing.T) {
	h := downloadSettingsHarness(t)
	s := loadTestDownloadSettings(h)
	h.fake.SetDownloadSettingsAccount(false, false, false)
	on := true
	finishTestDownloadSettingsSave(h, s, h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{CBZ: &on}))
	if s.saveErr == nil || h.fake.Requests("GlobalDownloadSettingsWrite") != 0 {
		t.Fatal("权限收回后仍提交了全局设置")
	}
}

func TestDownloadSettingsRejectsDifferentAccountWithSamePermission(t *testing.T) {
	h := downloadSettingsHarness(t)
	var changed atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "DownloadSettingsAccount" && changed.Load() {
			return []byte(`{"data":{"user":{"id":987,"roles":["ADMIN"],"permissions":[]}}}`)
		}
		return body
	})
	s := loadTestDownloadSettings(h)
	changed.Store(true)
	on := true
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Auto: &on}))
	if s.saveErr == nil || h.fake.Requests("PersonalDownloadSettingsWrite") != 0 {
		t.Fatal("同权限的另一个账号收到了旧账号的设置")
	}
}

func TestDownloadSettingsIncompleteWriteReplyDoesNotConfirmZero(t *testing.T) {
	h := downloadSettingsHarness(t)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "PersonalDownloadSettingsWrite" {
			return []byte(`{"data":{"setUserSettings":{"userSettings":{}}}}`)
		}
		return body
	})
	s := loadTestDownloadSettings(h)
	limit := 0
	before := s.personal
	finishTestDownloadSettingsSave(h, s, h.a.savePersonalDownloadSettings(backend.PersonalDownloadSettingsPatch{Limit: &limit}))
	if s.saveErr == nil || s.personal != before {
		t.Fatal("漏字段的保存响应被当成了已确认的零值")
	}
}

func TestDownloadSettingsDiscardsReplyFromEndedSession(t *testing.T) {
	h := downloadSettingsHarness(t)
	callbacks := 0
	h.a.post = func(fn func()) {
		h.post(func() {
			fn()
			callbacks++
		})
	}
	old := loadTestDownloadSettings(h)
	ready, release := gateDownloadResponse(t, h, "GlobalDownloadSettingsWrite")
	path := "/fiction/old-session"
	if err := h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Path: &path}); err != nil {
		t.Fatal(err)
	}
	waitGatedResponse(t, ready)
	h.a.resetSession()
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	h.fake.SetDownloadSettingsAccount(false, false, false)
	close(release)
	current := loadTestDownloadSettings(h)
	h.until("旧会话保存回调已到", func() bool { return callbacks == 3 })
	if current == old || h.a.downloadSettings != current || current.global != nil || !old.saving {
		t.Fatal("旧会话的保存回包仍被应用")
	}
}

// 读取失败后点重试：载入会换一份新状态，设置页要跟上它，报错换成读到的设置，不等离开再回来。
func TestDownloadSettingsRetryAfterLoadFailureShowsResult(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	var failing atomic.Bool
	failing.Store(true)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "DownloadSettingsAccount" && failing.Load() {
			return []byte(`{"data":null,"errors":[{"message":"Forbidden"}]}`)
		}
		return body
	})
	h.openSettings(zh.SettingsTabDownloads())
	h.until("读取失败", func() bool {
		s := h.a.downloadSettings
		return s != nil && !s.loading && s.accountErr != nil && h.tt.HasText(zh.CommonRetry())
	})
	failed := h.a.downloadSettings
	failing.Store(false)
	h.click(zh.CommonRetry())
	group := settingsGroupTitle(zh, settingsGroupAutoDownload)
	h.until("重试后显示设置", func() bool {
		s := h.a.downloadSettings
		return s != failed && !s.loading && s.accountErr == nil && !h.tt.HasText(zh.CommonRetry()) && h.tt.HasText(group)
	})
}

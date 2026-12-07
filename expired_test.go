//go:build mygo1pending

package main

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

type notice struct{ id, title string }

// 窗口缩在托盘里时登录过期，要发系统通知；窗口开着时登录页就在眼前，不用发
func TestExpiredLoginNotifiesWhenHidden(t *testing.T) {
	for _, hidden := range []bool{true, false} {
		h := newHarness(t, "UI_LOGIN", nil, "")
		var got []notice
		h.a.shell.visible = func() bool { return !hidden }
		h.a.shell.notify = func(id, title, _ string, _ []byte) { got = append(got, notice{id, title}) }
		h.connect()
		h.until("登录页", func() bool { return h.a.screen == screenLogin })
		h.login(apitest.Password)
		h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
		h.fake.RevokeRefresh()
		h.fake.ExpireAll()
		h.a.loadLibrary()
		h.until("回到登录页", func() bool { return h.tt.HasText(zh.AuthExpired()) })
		switch {
		case hidden && (len(got) != 1 || got[0].id != noticeExpired):
			t.Errorf("窗口藏着时应发一条登录过期通知：%v", got)
		case !hidden && len(got) != 0:
			t.Errorf("窗口开着也发了通知：%v", got)
		}
	}
}

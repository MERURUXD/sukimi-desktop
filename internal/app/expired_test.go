package app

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
		h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
		h.login(apitest.Password)
		h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
		h.fake.RevokeRefresh()
		h.fake.ExpireAll()
		h.a.loadLibrary()
		h.until("return to sign-in", func() bool { return h.tt.HasText(zh.AuthExpired()) })
		switch {
		case hidden && (len(got) != 1 || got[0].id != noticeExpired):
			t.Errorf("Expected one expired sign-in notification with the window hidden: %v", got)
		case !hidden && len(got) != 0:
			t.Errorf("An expired sign-in notification was sent with the window visible: %v", got)
		}
	}
}

package main

import (
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 连上真的 Shiki、登录：会话按 Shiki 开，账号按 Shiki 实例与用户认，令牌存下。
func TestConnectsToShikiAndSignsIn(t *testing.T) {
	s := shikitest.Start(t)
	h := newHarness(t, "NONE", nil, "")
	h.a.server = s.URL
	h.a.connect()
	h.until("登录页", func() bool { return h.a.screen == screenLogin && !h.a.busy })
	h.typeInto(zh.AuthUsername(), shikitest.AdminName)
	h.typeInto(zh.AuthPassword(), shikitest.AdminPassword)
	h.clickLoginButton()
	h.until("进主界面", func() bool { return h.a.screen == screenMain && !h.a.busy })
	if h.a.conn.Kind() != backend.Shiki || h.a.account.Kind != backend.Shiki || h.a.account.ID != s.InstanceID || h.a.account.User <= 0 {
		t.Fatalf("会话 %s，账号 %+v", h.a.conn.Kind(), h.a.account)
	}
	if _, err := h.store.Load(); err != nil {
		t.Fatal("登录后没存令牌")
	}
}

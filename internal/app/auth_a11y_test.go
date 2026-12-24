package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestFormSubmitLiveRegionsAndFocus(t *testing.T) {
	resetEpoch()
	a := &app{screen: screenConnect}
	tt := ui.NewTester(func() {
		a.formInput("虚构服务器", "", func() ui.Element {
			return ui.TextInput(bridge(&a.server)).Element
		})
		a.formSubmit(zh.AuthConnect(), zh.AuthConnecting(), func() {})
	}, 480, 320)
	defer tt.Close()
	tt.Frame()
	tt.UseScreenReader()
	tt.Frame()
	_ = tt.Alerts()
	_ = tt.Announcements()

	// Focus the server input and verify live updates do not steal focus.
	in, ok := tt.AccessByRole(ui.RoleTextField, "虚构服务器")
	if !ok {
		t.Fatal("server input not found in accessibility tree")
	}
	tt.ClickAt(ui.Point{X: in.Bounds.X + in.Bounds.W/2, Y: in.Bounds.Y + in.Bounds.H/2})
	tt.Frame()
	if cur, ok := tt.AccessByRole(ui.RoleTextField, "虚构服务器"); !ok || !cur.Focused {
		t.Fatal("expected server input to be focused before status update")
	}

	// Non-error notice uses RoleStatus and announces politely without moving focus.
	const noticeText = "虚构会话状态提示"
	act(func() { a.authNotice = func(locales.Messages) string { return noticeText } })()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleStatus, noticeText); !ok {
		t.Errorf("auth notice missing RoleStatus node for %q", noticeText)
	}
	if anns := tt.Announcements(); !slices.Contains(anns, noticeText) {
		t.Errorf("auth notice did not announce via RoleStatus; got %v, want %q", anns, noticeText)
	}
	if cur, ok := tt.AccessByRole(ui.RoleTextField, "虚构服务器"); !ok || !cur.Focused {
		t.Error("auth notice moved focus away from input")
	}

	// Error uses RoleAlert and emits an alert without moving focus.
	act(func() { a.authProblem = locales.Messages.AuthBadCredentials })()
	tt.Frame()
	errMsg := zh.AuthBadCredentials()
	if _, ok := tt.AccessByRole(ui.RoleAlert, errMsg); !ok {
		t.Errorf("auth problem missing RoleAlert node for %q", errMsg)
	}
	if alerts := tt.Alerts(); !slices.Contains(alerts, errMsg) {
		t.Errorf("auth problem did not emit Alert; got %v, want %q", alerts, errMsg)
	}
	if cur, ok := tt.AccessByRole(ui.RoleTextField, "虚构服务器"); !ok || !cur.Focused {
		t.Error("auth problem moved focus away from input")
	}

	// While busy, the submit button already exposes busyLabel; its decorative spinner should not duplicate a RoleProgress node.
	act(func() { a.busy = true })()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, zh.AuthConnecting()); !ok {
		t.Errorf("busy submit button missing label %q", zh.AuthConnecting())
	}
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleProgress {
			t.Errorf("busy submit button should suppress decorative spinner from accessibility tree; found RoleProgress %q", n.Name)
		}
	}
}

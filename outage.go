package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 推送断开后探测一次服务端：探测也不通才算掉线，提示一次；推送重连上（catchUp 补查）就收起。
// 不自动切去离线书架：书架没有自动回来的路，睡眠唤醒时一次探测失败就会把人困在离线里，
// 所以只在有本机副本时给「改看本机副本」，由用户决定走现有的连接流程。
const outageToast = "outage"

func (a *app) liveChanged(up bool) {
	if up {
		a.outage = false
		a.syncWidgetStatus()
		return
	}
	if !a.wasLive || a.probingOutage || a.outage {
		return
	}
	a.probingOutage = true
	dial, addr, ctx := a.dial, a.server, a.sessionCtx
	a.later(func() func() {
		_, err := dial.Probe(ctx, addr)
		return func() {
			a.probingOutage = false
			a.outage = err != nil && !a.live
			a.syncWidgetStatus()
		}
	})
}

// outageFeedback 每帧对一次掉线状态与提示条，像 downloadFeedback 一样按 ID 增删。
func (a *app) outageFeedback() {
	c := ui.Current()
	if a.outage == a.outageShown {
		return
	}
	a.outageShown = a.outage
	if !a.outage {
		c.CloseToast(outageToast)
		return
	}
	m := locales.In(c.Locale())
	t := ui.Toast{ID: outageToast, Title: m.ServerLost(), Type: toastError, Timeout: -1}
	if st := a.offStore(); st != nil && st.Count() > 0 {
		gen := a.gen
		t.Action, t.OnAction = m.ServerLostReadOffline(), func() {
			if a.gen == gen {
				a.connect()
			}
		}
	}
	a.toast(t)
}

package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// Probe the server after the push stream disconnects. Only a failed probe reports an outage once; catch-up after reconnect clears it.
// Do not switch automatically to the offline shelf: it has no automatic return route, so one failed probe after wake could strand the user.
// Offer local copies only when available and let the user choose through the existing connection flow.
const outageToast = "outage"

func (a *app) liveChanged(up bool) {
	if up {
		a.outage = false
		a.syncWidgetStatus()
		a.retryReadAhead()
		a.retryFailedLoads()
		a.resumeOffline()
		a.checkServerBackups()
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

// outageFeedback reconciles outage notices per frame by ID, as downloadFeedback does.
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

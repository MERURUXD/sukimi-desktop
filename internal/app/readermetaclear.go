package app

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Count and clear per-work reader settings from Settings. The count comes
// from this device's store; clearing also deletes the shared fields on the
// server so a work opened later does not take them back.

type layoutIndex struct {
	confirm, cleared bool
	askedAt          time.Time // When confirm was set.
	clearErr         catalogError
}

func (a *app) openLayoutIndex() *layoutIndex {
	if a.layoutIndex == nil {
		a.layoutIndex = &layoutIndex{}
	}
	return a.layoutIndex
}

// clearLayouts removes all per-work overrides, then deletes the shared values
// on the server. Offline, or if the deletion fails, the account keeps a
// pending clear that the next session runs again (resumeLayoutClear); until
// then nothing is taken from or written to the server's shared values.
// Reader edits made while the server clear runs are queued and written afterward.
func (a *app) clearLayouts() {
	w := &a.metaWrites
	if w.busy() {
		return
	}
	x := a.openLayoutIndex()
	x.confirm, x.clearErr, x.cleared = false, nil, false
	a.prefAccount(false).ClearAll()
	a.savePrefs()
	a.syncReaderPrefs()
	if a.conn == nil {
		x.cleared = true
		return
	}
	a.runLayoutClear()
}

// clearPending reports whether this account's server values still await a bulk clear.
func (a *app) clearPending() bool {
	acct := a.prefAccount(false)
	return acct != nil && acct.ClearPending
}

// resumeLayoutClear runs a clear left pending by an earlier session.
func (a *app) resumeLayoutClear() {
	if a.conn != nil && a.clearPending() && !a.metaWrites.busy() {
		a.runLayoutClear()
	}
}

// runLayoutClear deletes every manga's shared reader values on the server.
func (a *app) runLayoutClear() {
	w := &a.metaWrites
	w.clearing = true
	s, ctx, start := a.conn, a.sessionCtx, w.seq
	a.later(func() func() {
		ids, err := s.MangasWithMeta(ctx, readerMetaPrefix)
		if err == nil && len(ids) > 0 {
			err = s.DeleteMangaMeta(ctx, ids, readerMetaPrefix)
		}
		return func() {
			w.clearing = false
			if err == nil {
				// Invalidate old cached metadata, but preserve new edits queued during the clear so they can be written next.
				w.clears, w.clearedAt = w.clears+1, start
				a.prefAccount(false).ServerCleared()
				a.savePrefs()
				ds := []*detail{a.detail}
				if r := a.reader; r != nil {
					ds = append(ds, r.d)
				}
				for _, d := range ds {
					if d != nil {
						d.readerMeta = w.since(d.m.id, start)
					}
				}
			}
			// Kept even before Settings was opened: a clear resumed at startup
			// leaves the account pending, and Settings is its only retry.
			x := a.openLayoutIndex()
			if err != nil {
				x.clearErr = func(m locales.Messages) string { return m.ReaderMetaClearFailed(errorDetail(m, err)) }
				// Edits made during the clear are already persisted in rec.Set and rec.Dirty;
				// drop the in-memory queue so ClearPending writes stay held without leaving busy() stuck.
				clear(w.queued)
			} else {
				x.cleared = true
				for id := range w.queued {
					a.sendLayout(id)
				}
				a.pushClearedPrefs()
			}
			a.settleQuit()
		}
	})
}

// A first open during a pending clear has no trusted metadata. The successful
// clear confirms an empty baseline, unless this source already has a newer one.
func (a *app) pushClearedPrefs() {
	rec := a.readerRecord(false)
	if rec == nil || a.reader.cfg == nil {
		return
	}
	id := a.reader.d.m.id
	if _, known := rec.Synced[id]; !known && len(rec.DirtyFor(id)) > 0 {
		a.mergeServerPrefs(a.reader, nil)
	}
	a.pushPrefs()
}

func (a *app) layoutIndexRow() {
	if !a.canPerWork() {
		return
	}
	ui.Dynamic(func() {
		epoch.Get()
		a.layoutIndexState()
	})
}

func (a *app) layoutIndexState() {
	c := ui.Current()
	m := locales.In(c.Locale())
	x := a.openLayoutIndex()
	n := a.prefAccount(false).Count()
	hint := m.ReaderMetaHint()
	switch {
	case a.metaWrites.clearing:
		hint = m.ReaderMetaClearing()
	case x.confirm:
		hint = m.ReaderMetaConfirm(n)
	case x.clearErr != nil:
		hint = x.clearErr(m)
	case x.cleared && n == 0:
		hint = m.ReaderMetaCleared()
	case n > 0:
		hint = m.ReaderMetaRemembered(n)
	}
	settingRow(m.ReaderMetaRememberedManga(), hint, func() {
		ui.Row().Style(style.Gap(8), style.NoShrink(true)).Children(func() {
			switch {
			case a.metaWrites.clearing:
			case x.confirm:
				settingsConfirmActions(settingsConfirmOpts{
					CancelLabel:  m.ReaderCancel(),
					CancelKey:    readerMetaClearKey + "-cancel",
					ConfirmLabel: m.ReaderClearAll(),
					ConfirmKey:   "reader-meta-clear-confirm",
					FocusCancel:  a.takeSettingsConfirmCancelFocus(readerMetaClearKey, false),
					AskedAt:      &x.askedAt,
					OnCancel: func() {
						a.settingsConfirmFocusCancel = ""
						a.armSettingsConfirmRefocus(readerMetaClearKey)
						x.confirm = false
					},
					OnConfirm: func() {
						a.settingsConfirmFocusCancel = ""
						a.clearLayouts()
					},
				})
			case x.clearErr != nil:
				// A failed clear needs a new confirmation before retrying the deletion.
				// The error stays until then, so canceling keeps the retry offered.
				b := settingsQuietButton(m.ReaderClearAgain()).Key("reader-meta-clear-again").OnClick(act(func() {
					x.confirm, x.askedAt = true, c.Now()
					a.armSettingsConfirmCancel(readerMetaClearKey)
				}))
				a.returnSettingsConfirmFocus(b, readerMetaClearKey, false)
			case n > 0:
				busy := a.metaWrites.busy()
				b := settingsQuietButton(m.ReaderClear()).Key(readerMetaClearKey).Disabled(busy).OnClick(act(func() {
					x.confirm, x.cleared, x.askedAt = true, false, c.Now()
					a.armSettingsConfirmCancel(readerMetaClearKey)
				}))
				if busy && !a.metaWrites.clearing {
					b.Tooltip(m.ReaderClearBusy())
				}
				a.returnSettingsConfirmFocus(b, readerMetaClearKey, busy)
			default:
				a.finishSettingsConfirmRefocus(readerMetaClearKey, "read")
			}
		})
	})
}

package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Count and clear per-work reader settings, as in the web app's remember-per-title setting.

// The count is for display: refresh when entering Reader Settings and after reader writes finish. Clearing lives
// on metaWriter as clearing and shares the write queue, so count invalidation does not reset it.
type layoutIndex struct {
	loading, confirm bool
	loaded           bool
	ids              []int // Works with individually remembered reading settings.
	cleared          bool
	// Track count and clear failures separately. Retrying a count must never delete anything.
	countErr, clearErr catalogError
}

// openLayoutIndex starts the count on the first display of the Settings pane.
func (a *app) openLayoutIndex() *layoutIndex {
	if a.layoutIndex == nil && a.conn != nil {
		a.layoutIndex = &layoutIndex{}
		a.loadLayoutIndex()
	}
	return a.layoutIndex
}

func (a *app) loadLayoutIndex() {
	x := a.layoutIndex
	if x == nil || x.loading || a.metaWrites.clearing {
		return
	}
	x.loading, x.countErr, x.clearErr, x.confirm = true, nil, nil, false
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		ids, err := s.MangasWithMeta(ctx, readerMetaPrefix)
		return func() {
			if a.layoutIndex != x {
				return
			}
			x.loading = false
			if err != nil {
				x.countErr = func(m locales.Messages) string { return m.ReaderMetaCountFailed(errorDetail(m, err)) }
				return
			}
			x.ids, x.loaded = ids, true
		}
	})
}

// clearLayouts removes all per-work overrides. Reread the list first to include recently added records;
// reader edits made during clear are queued and written afterward.
func (a *app) clearLayouts() {
	w := &a.metaWrites
	if a.conn == nil || w.busy() {
		return
	}
	if x := a.layoutIndex; x != nil {
		x.confirm, x.clearErr, x.cleared = false, nil, false
	}
	w.clearing = true
	s, ctx, gen, start := a.conn, a.sessionCtx, a.gen, w.seq
	a.later(func() func() {
		ids, err := s.MangasWithMeta(ctx, readerMetaPrefix)
		if err == nil && len(ids) > 0 {
			err = s.DeleteMangaMeta(ctx, ids, readerMetaPrefix)
		}
		return func() {
			if gen != a.gen {
				return
			}
			w.clearing = false
			if err == nil {
				// Invalidate old cached overrides, but preserve new edits queued during the clear so they can be written next.
				w.clears, w.clearedAt = w.clears+1, start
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
			if x := a.layoutIndex; x != nil {
				if err != nil {
					x.clearErr = func(m locales.Messages) string { return m.ReaderMetaClearFailed(errorDetail(m, err)) }
				} else {
					x.ids, x.cleared = nil, true
				}
			}
			for id := range w.queued {
				a.sendLayout(id)
			}
			if a.quitting == quitFlushing {
				a.finishTrackingQuit()
			}
		}
	})
}

func (a *app) layoutIndexRow() {
	if a.settingsFresh && a.layoutIndex != nil {
		a.loadLayoutIndex() // Recount on entering this pane; another device or the web app may have added settings.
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
	if x == nil {
		return
	}
	n := len(x.ids)
	hint := m.ReaderMetaHint()
	switch {
	case x.loading:
		hint = m.ReaderMetaCounting()
	case a.metaWrites.clearing:
		hint = m.ReaderMetaClearing()
	case x.countErr != nil:
		hint = x.countErr(m)
	case x.clearErr != nil:
		hint = x.clearErr(m)
	case x.confirm:
		hint = m.ReaderMetaConfirm(n)
	case x.cleared:
		hint = m.ReaderMetaCleared()
	case n > 0:
		hint = m.ReaderMetaRemembered(n)
	}
	settingRow(m.ReaderMetaRememberedManga(), hint, func() {
		ui.Row().Style(style.Gap(8), style.NoShrink(true)).Children(func() {
			switch {
			case a.metaWrites.clearing || x.loading:
			case x.countErr != nil:
				softButton(m.ReaderRetry()).OnClick(act(a.loadLayoutIndex))
			case x.clearErr != nil:
				// A failed clear needs a new confirmation before retrying the deletion.
				softButton(m.ReaderClearAgain()).OnClick(act(func() { x.confirm, x.clearErr = true, nil }))
			case x.confirm:
				softButton(m.ReaderCancel()).OnClick(act(func() { x.confirm = false }))
				softButton(m.ReaderClearAll()).OnClick(act(a.clearLayouts))
			case n > 0:
				b := softButton(m.ReaderClear()).Disabled(a.metaWrites.busy()).OnClick(act(func() { x.confirm, x.cleared = true, false }))
				if a.metaWrites.busy() && !a.metaWrites.clearing {
					b.Tooltip(m.ReaderClearBusy())
				}
			}
		})
	})
}

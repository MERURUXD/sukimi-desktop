package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Count and clear per-work reader settings from Settings. The count comes
// from this device's store; clearing also deletes the shared fields on the
// server so a work opened later does not take them back.

type layoutIndex struct {
	confirm, cleared bool
	clearErr         catalogError
}

func (a *app) openLayoutIndex() *layoutIndex {
	if a.layoutIndex == nil {
		a.layoutIndex = &layoutIndex{}
	}
	return a.layoutIndex
}

// clearLayouts removes all per-work overrides. Reader edits made while the
// server clear runs are queued and written afterward.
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
		// Each work's sync state is kept, so its next online open clears the server values too.
		x.cleared = true
		return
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
			if x := a.layoutIndex; x != nil {
				if err != nil {
					x.clearErr = func(m locales.Messages) string { return m.ReaderMetaClearFailed(errorDetail(m, err)) }
				} else {
					x.cleared = true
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
	case x.clearErr != nil:
		hint = x.clearErr(m)
	case x.confirm:
		hint = m.ReaderMetaConfirm(n)
	case x.cleared && n == 0:
		hint = m.ReaderMetaCleared()
	case n > 0:
		hint = m.ReaderMetaRemembered(n)
	}
	settingRow(m.ReaderMetaRememberedManga(), hint, func() {
		ui.Row().Style(style.Gap(8), style.NoShrink(true)).Children(func() {
			switch {
			case a.metaWrites.clearing:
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

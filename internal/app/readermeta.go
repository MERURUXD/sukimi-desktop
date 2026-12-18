package app

import (
	"context"
	"errors"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"maps"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Store mode, direction, and scaling mode (fit) in manga metadata. Keys and
// values must match features/reader/remote.ts in the web client so both apps
// can read each other's changes. Other reader preferences remain global.

const readerMetaPrefix = "sukimi.reader."

// Ignore values from other clients or older versions that are not recognized.
var readerMetaValid = map[string][]string{
	"mode": {"single", "double", "vertical", "webtoon"},
	"dir":  {"ltr", "rtl"},
	"fit":  {"screen", "width", "height", "original"},
}

// Apply direction before mode, which depends on it.
var readerMetaFields = []string{"dir", "mode", "fit"}

// readerMetaKey includes the desktop device type when per-device storage is enabled.
func readerMetaKey(field string, perDevice bool) string {
	if perDevice {
		return readerMetaPrefix + "desktop." + field
	}
	return readerMetaPrefix + field
}

// layout is the portion of reader settings that can be remembered per work.
type layout struct {
	mode  string // rtl / ltr / strip
	dir   string // Paged reading direction; keep it in strip mode for the switch back.
	twoUp bool   // Two-page spreads in paged mode.
	gap   bool   // Gap between pages in strip mode.
	fit   string
}

func (c *config) layout() layout {
	return layout{mode: c.reading(), dir: c.pagedDir(), twoUp: c.ReaderDouble, gap: c.ReaderGap, fit: c.readerFit()}
}

func (c *config) setLayout(l layout) {
	c.PagedDir, c.Reading = l.dir, l.mode
	c.ReaderDouble, c.ReaderGap, c.ReaderFit = l.twoUp, l.gap, l.fit
}

// fields maps layouts to web-app names: single or double page, and continuous vertical with gaps or seamless Webtoon.
func (l layout) fields() map[string]string {
	mode := "single"
	switch {
	case l.mode == "strip" && l.gap:
		mode = "vertical"
	case l.mode == "strip":
		mode = "webtoon"
	case l.twoUp:
		mode = "double"
	}
	return map[string]string{"mode": mode, "dir": l.dir, "fit": l.fit}
}

func (l *layout) apply(field, value string) {
	switch field {
	case "dir":
		l.dir = value
		if l.mode != "strip" {
			l.mode = value
		}
	case "mode":
		switch value {
		case "single", "double":
			l.mode, l.twoUp = l.dir, value == "double"
		case "vertical", "webtoon":
			l.mode, l.gap = "strip", value == "vertical"
		}
	case "fit":
		l.fit = value
	}
}

// withMeta overlays work metadata on defaults. When perDevice is enabled, prefer a device-specific key and fall back to the shared key.
func (l layout) withMeta(meta map[string]string, perDevice bool) layout {
	for _, f := range readerMetaFields {
		for _, key := range []string{readerMetaKey(f, true), readerMetaKey(f, false)} {
			if key == readerMetaKey(f, true) && !perDevice {
				continue
			}
			if v := meta[key]; slices.Contains(readerMetaValid[f], v) {
				l.apply(f, v)
				break
			}
		}
	}
	return l
}

func (c *config) rememberLayout() bool { return c.ReaderRemember != "off" }

// metaWriter serializes writes per manga. Queued changes keep only the latest
// value for each key. State lives on the UI thread and is discarded on session
// reset.
type metaWriter struct {
	queued map[int]map[string]string
	flying map[int]map[string]string
	// Keep the sequence and value of edits so an older metadata fetch
	// cannot overwrite changes made while the reader was opening.
	seq     int
	changed map[int]map[string]metaChange
	// Queue edits during a bulk clear so it cannot delete them after saving.
	clearing bool
	// Count successful bulk clears and keep the edit sequence at the start of
	// the latest one. Discard metadata fetched across a clear and keep only
	// edits after that sequence.
	clears, clearedAt int
}

type metaChange struct {
	value string
	seq   int
}

// since returns keys changed after sequence seq.
func (w *metaWriter) since(id, seq int) map[string]string {
	out := map[string]string{}
	for k, c := range w.changed[id] {
		if c.seq > seq {
			out[k] = c.value
		}
	}
	return out
}

// pending returns the edits that override server metadata while writes
// are unconfirmed. Queued values take precedence over in-flight values.
func (w *metaWriter) pending(id int) map[string]string {
	out := maps.Clone(w.flying[id])
	if out == nil {
		out = map[string]string{}
	}
	maps.Copy(out, w.queued[id])
	return out
}

func (w *metaWriter) busy() bool { return w.clearing || len(w.queued) > 0 || len(w.flying) > 0 }

// keepLayout persists layout edits made in the reader. With per-work settings enabled and a connection, write only edited fields for that work;
// leave global defaults alone, matching the web app. Otherwise change the defaults.
func (a *app) keepLayout(before layout) {
	r := a.reader
	if !a.cfg.rememberLayout() || a.conn == nil {
		a.cfg.setLayout(r.layout)
		a.saveConfig()
		return
	}
	old, now := before.fields(), r.layout.fields()
	set := map[string]string{}
	for _, f := range readerMetaFields {
		if old[f] != now[f] {
			set[readerMetaKey(f, a.cfg.ReaderPerDevice)] = now[f]
		}
	}
	if len(set) == 0 {
		return
	}
	id := r.d.m.id
	a.layoutIndex = nil // Invalidate the Settings count so the next open recalculates it.
	if r.d.readerMeta == nil {
		r.d.readerMeta = map[string]string{}
	}
	maps.Copy(r.d.readerMeta, set)
	w := &a.metaWrites
	if w.queued == nil {
		w.queued, w.flying, w.changed = map[int]map[string]string{}, map[int]map[string]string{}, map[int]map[string]metaChange{}
	}
	if w.queued[id] == nil {
		w.queued[id] = map[string]string{}
	}
	if w.changed[id] == nil {
		w.changed[id] = map[string]metaChange{}
	}
	w.seq++
	for k, v := range set {
		w.queued[id][k] = v
		w.changed[id][k] = metaChange{v, w.seq}
	}
	a.sendLayout(id)
}

func (a *app) sendLayout(id int) {
	w := &a.metaWrites
	if w.clearing || len(w.flying[id]) > 0 || len(w.queued[id]) == 0 {
		return
	}
	sent := w.queued[id]
	delete(w.queued, id)
	w.flying[id] = sent
	metas := make([]backend.MetaEntry, 0, len(sent))
	for _, k := range slices.Sorted(maps.Keys(sent)) {
		metas = append(metas, backend.MetaEntry{Key: k, Value: sent[k]})
	}
	s, ctx, gen := a.conn, a.sessionCtx, a.gen
	a.later(func() func() {
		err := s.SetMangaMeta(ctx, id, metas)
		if errors.Is(err, backend.ErrMetaUnconfirmed) {
			err = catalogError(locales.Messages.ReaderServerUnconfirmed)
		}
		return func() {
			if gen != a.gen {
				return // Ignore writes completed for a previous session.
			}
			delete(w.flying, id)
			a.layoutIndex = nil // Settings may have counted before the write landed; recalculate after completion.
			if err != nil {
				// Do not revert the active reader on failure. On the next open, use the values stored by the server.
				if r := a.reader; r != nil && r.d.m.id == id {
					r.notice = a.messages().ReaderLayoutSaveFailed(errorDetail(a.messages(), err))
				}
			}
			a.sendLayout(id)
			if a.quitting == quitFlushing {
				a.finishTrackingQuit()
			}
		}
	})
}

// readerLayout starts with global defaults. When remembering this manga,
// overlay its metadata and pending changes.
func (a *app) readerLayout(d *detail) layout {
	l := a.cfg.layout()
	if !a.cfg.rememberLayout() || a.conn == nil {
		return l
	}
	meta := maps.Clone(d.readerMeta)
	if meta == nil {
		meta = map[string]string{}
	}
	maps.Copy(meta, a.metaWrites.pending(d.m.id))
	return l.withMeta(meta, a.cfg.ReaderPerDevice)
}

// metaLoader supplies a background fetch for manga metadata, or a no-op
// when remembering layouts is disabled or no server is connected. A fetch
// failure does not block opening the reader; use the session's cached values.
func (a *app) metaLoader(d *detail) func(context.Context) (map[string]string, error) {
	if !a.cfg.rememberLayout() || a.conn == nil {
		return func(context.Context) (map[string]string, error) { return nil, nil }
	}
	s, id := a.conn, d.m.id
	return func(ctx context.Context) (map[string]string, error) {
		return s.MangaMeta(ctx, id)
	}
}

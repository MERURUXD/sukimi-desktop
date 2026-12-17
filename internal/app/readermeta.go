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

// layout 是阅读器里按作品记住的那部分。
type layout struct {
	mode  string // rtl / ltr / strip
	dir   string // 分页方向；长条时记着切回分页用哪个方向
	twoUp bool   // 分页时双页
	gap   bool   // 长条页间留缝
	fit   string
}

func (c *config) layout() layout {
	return layout{mode: c.reading(), dir: c.pagedDir(), twoUp: c.ReaderDouble, gap: c.ReaderGap, fit: c.readerFit()}
}

func (c *config) setLayout(l layout) {
	c.PagedDir, c.Reading = l.dir, l.mode
	c.ReaderDouble, c.ReaderGap, c.ReaderFit = l.twoUp, l.gap, l.fit
}

// fields 换成网页版的说法：分页的单页 / 双页，长条的纵向连续（留缝）/ Webtoon（无缝）。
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

// withMeta 把作品元数据盖在默认值上；perDevice 时电脑自己的键优先，没有再用通用键。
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

// since 返回序号 seq 之后改过的键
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

// keepLayout 记下阅读器里改的阅读方式。按作品记住且连着服务端时只写这部作品改了的那几项，
// 不动全局默认（同网页版）；否则改全局默认。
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
	a.layoutIndex = nil // 设置页的统计作废，下次打开重数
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
			a.layoutIndex = nil // 设置页的统计可能在写上之前数的，写完再数一次
			if err != nil {
				// 不退回界面：阅读器里照新的看，下次打开按服务端存着的来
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

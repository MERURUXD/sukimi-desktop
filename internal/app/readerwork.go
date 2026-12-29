package app

import (
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/readerprefs"
)

// Per-work reader settings. The reader edits "this work" by default; each
// work stores only the fields that differ from the global defaults, on this
// device, per account (see internal/readerprefs). The reader runs on an
// effective config: the global config with the work's overrides applied.
//
// Direction, mode and fit are also written to the manga's server metadata
// under the web client's keys, so the web app and other devices keep
// following them. A per-field baseline tells edits made elsewhere from local
// ones; see mergeServerPrefs.

const (
	scopeWork = iota
	scopeGlobal
)

const (
	prefOn  = "on"
	prefOff = "off"
)

// prefField reads and writes one overridable value on a config. set reports
// false for a value it does not recognize, which is then ignored.
type prefField struct {
	name string
	get  func(*config) string
	set  func(*config, string) bool
}

func boolPref(name string, get func(*config) bool, set func(*config, bool)) prefField {
	return prefField{name: name,
		get: func(c *config) string {
			if get(c) {
				return prefOn
			}
			return prefOff
		},
		set: func(c *config, v string) bool {
			if v != prefOn && v != prefOff {
				return false
			}
			set(c, v == prefOn)
			return true
		},
	}
}

func optionPref(name string, opts []option, get func(*config) string, set func(*config, string)) prefField {
	return prefField{name: name, get: get, set: func(c *config, v string) bool {
		if !slices.ContainsFunc(opts, func(o option) bool { return o.value == v }) {
			return false
		}
		set(c, v)
		return true
	}}
}

func intPref(name string, lo, hi int, get func(*config) int, set func(*config, int)) prefField {
	return prefField{name: name,
		get: func(c *config) string { return strconv.Itoa(get(c)) },
		set: func(c *config, v string) bool {
			n, err := strconv.Atoi(v)
			if err != nil || n < lo || n > hi {
				return false
			}
			set(c, n)
			return true
		},
	}
}

var pagedDirs = []option{{value: "rtl"}, {value: "ltr"}}

// prefFields lists every overridable setting in application order: dir
// comes before strip, which restores the paged direction when turned off.
// Controls (taps, preload, auto-advance, keep-awake, swipes, Touch Bar),
// upscaling hardware and cache limits stay global.
var prefFields = []prefField{
	optionPref("dir", pagedDirs, (*config).pagedDir, func(c *config, v string) {
		c.PagedDir = v
		if c.reading() != "strip" {
			c.Reading = v
		}
	}),
	boolPref("strip", func(c *config) bool { return c.reading() == "strip" }, func(c *config, on bool) {
		if on {
			c.setReading("strip")
		} else {
			c.setReading(c.pagedDir())
		}
	}),
	boolPref("double", func(c *config) bool { return c.ReaderDouble }, func(c *config, on bool) { c.ReaderDouble = on }),
	boolPref("gap", func(c *config) bool { return c.ReaderGap }, func(c *config, on bool) { c.ReaderGap = on }),
	boolPref("offset", (*config).offsetFirst, func(c *config, on bool) { c.ReaderOffset = onOff(on) }),
	boolPref("stitch", func(c *config) bool { return c.ReaderStitch }, func(c *config, on bool) { c.ReaderStitch = on }),
	optionPref("fit", readerFits, (*config).readerFit, func(c *config, v string) { c.ReaderFit = v }),
	optionPref("enhance", readerEnhances, (*config).readerEnhance, func(c *config, v string) {
		if c.ReaderEnhance == enhanceSharpen {
			c.ReaderSharpen = true
		}
		c.ReaderEnhance = v
		if v == enhanceOff {
			c.ReaderEnhance = ""
		}
	}),
	boolPref("sharpen", (*config).readerSharpen, func(c *config, on bool) {
		if c.ReaderEnhance == enhanceSharpen {
			c.ReaderEnhance = enhanceLanczos
		}
		c.ReaderSharpen = on
	}),
	boolPref("crop", func(c *config) bool { return c.ReaderCrop }, func(c *config, on bool) { c.ReaderCrop = on }),
	boolPref("split", func(c *config) bool { return c.ReaderSplit }, func(c *config, on bool) { c.ReaderSplit = on }),
	intPref("bright", 30, 100, (*config).bright, func(c *config, n int) {
		c.ReaderBright = n
		if n >= 100 {
			c.ReaderBright = 0
		}
	}),
	intPref("warm", 0, 60, func(c *config) int { return min(60, max(0, c.ReaderWarm)) }, func(c *config, n int) { c.ReaderWarm = n }),
	boolPref("gray", func(c *config) bool { return c.ReaderGray }, func(c *config, on bool) { c.ReaderGray = on }),
	boolPref("invert", func(c *config) bool { return c.ReaderInvert }, func(c *config, on bool) { c.ReaderInvert = on }),
	optionPref("bg", readerBgs, (*config).readerBg, func(c *config, v string) { c.ReaderBg = v }),
}

func prefFieldNamed(name string) prefField {
	i := slices.IndexFunc(prefFields, func(f prefField) bool { return f.name == name })
	return prefFields[i]
}

// withPrefs returns a copy of base with the overrides applied.
func withPrefs(base *config, set map[string]string) *config {
	c := *base
	for _, f := range prefFields {
		if v, ok := set[f.name]; ok {
			f.set(&c, v)
		}
	}
	return &c
}

// webShared are the fields the web client stores in manga metadata.
var webShared = []string{"dir", "mode", "fit"}

// webValues maps the overridden shared fields to the web client's values
// under the effective config. Mode combines strip, double and gap.
func webValues(eff *config, set map[string]string, touched []string) map[string]string {
	out := map[string]string{}
	has := func(f string) bool {
		_, ok := set[f]
		return ok || slices.Contains(touched, f)
	}
	if has("dir") {
		out["dir"] = eff.pagedDir()
	}
	if has("fit") {
		out["fit"] = eff.readerFit()
	}
	if has("strip") || has("double") || has("gap") {
		out["mode"] = eff.layout().fields()["mode"]
	}
	return out
}

// webField names the shared server field a setting is written under, or "".
func webField(name string) string {
	switch name {
	case "dir", "fit":
		return name
	case "strip", "double", "gap":
		return "mode"
	}
	return ""
}

// webNames lists the settings stored under the given shared fields.
func webNames(fields map[string]string) []string {
	var out []string
	for _, f := range prefFields {
		if _, ok := fields[webField(f.name)]; ok {
			out = append(out, f.name)
		}
	}
	return out
}

// adoptWeb applies shared values changed elsewhere to a record. An empty
// value means the other client cleared that field.
func adoptWeb(rec *readerprefs.Record, changed map[string]string, global *config) {
	put := func(f, v string) {
		// A value matching the global default is no override of its own.
		if v != "" && global != nil && prefFieldNamed(f).get(global) == v {
			v = ""
		}
		rec.Put(f, v)
	}
	for f, v := range changed {
		switch f {
		case "dir", "fit":
			put(f, v)
		case "mode":
			strip, double, gap := "", "", ""
			switch v {
			case "single":
				strip, double = prefOff, prefOff
			case "double":
				strip, double = prefOff, prefOn
			case "vertical":
				strip, gap = prefOn, prefOn
			case "webtoon":
				strip, gap = prefOn, prefOff
			}
			put("strip", strip)
			put("double", double)
			put("gap", gap)
		}
	}
}

// serverWebValues reads the shared fields from manga metadata, preferring
// the desktop-scoped keys when this device was set to keep its own.
func serverWebValues(meta map[string]string, perDevice bool) map[string]string {
	out := map[string]string{}
	for _, f := range webShared {
		for _, key := range []string{readerMetaKey(f, true), readerMetaKey(f, false)} {
			if key == readerMetaKey(f, true) && !perDevice {
				continue
			}
			if v := meta[key]; slices.Contains(readerMetaValid[f], v) {
				out[f] = v
				break
			}
		}
	}
	return out
}

// openPrefs opens the per-work store next to the config; a config without a path keeps it in memory.
func openPrefs(cfg *config) *readerprefs.Store {
	if cfg.path == "" {
		return readerprefs.Open("")
	}
	dir := filepath.Dir(cfg.path)
	readerprefs.SweepTemps(dir)
	s := readerprefs.Open(dir)
	if s.Problem != "" {
		log.Printf("Could not read per-work reading settings; kept %s", s.Problem)
	}
	return s
}

func (a *app) prefAccount(create bool) *readerprefs.Account {
	if a.prefs == nil {
		return nil
	}
	return a.prefs.Account(a.account.Key(), create)
}

// prefKey names the record for d, read through the reader's work home when one is known.
func (a *app) prefKey(r *reader) string {
	h := r.home
	if h == nil {
		h = r.d
	}
	var work int64
	if h.work != nil {
		work = h.work.work.ID
	}
	return a.prefAccount(false).Key(r.d.m.id, work)
}

// recordFor returns r's record, or nil without a reader or a resolved account.
func (a *app) recordFor(r *reader, create bool) *readerprefs.Record {
	if r == nil || r.d == nil || r.d.m == nil {
		return nil
	}
	acct := a.prefAccount(create)
	if acct == nil {
		return nil
	}
	return acct.Record(a.prefKey(r), create)
}

// pc is the configuration the reader's controls show and edit: this work's
// effective settings in this-work scope, else the global defaults.
func (a *app) pc() *config {
	if a.perWork() {
		return a.rc()
	}
	return a.cfg
}

func (a *app) readerRecord(create bool) *readerprefs.Record { return a.recordFor(a.reader, create) }

func (a *app) readerOverrides() map[string]string {
	if rec := a.readerRecord(false); rec != nil {
		return rec.Set
	}
	return nil
}

// rc is the config the reader runs on: the effective config while reading, otherwise the global one.
func (a *app) rc() *config {
	if r := a.reader; r != nil && r.cfg != nil {
		return r.cfg
	}
	return a.cfg
}

// perWork reports whether reader edits go to this work rather than the global defaults.
func (a *app) perWork() bool {
	return a.readerScope == scopeWork && a.prefs != nil && a.account.Key() != ""
}

func (a *app) savePrefs() {
	if a.prefs == nil {
		return
	}
	if err := a.prefs.Save(); err != nil {
		log.Printf("Could not save per-work reading settings: %v", err)
		m := a.messages()
		a.fail(m.ReaderWorkSaveFailed(errorDetail(m, err)))
	}
}

// readerCfgFor computes r's effective config from its record.
func (a *app) readerCfgFor(r *reader) *config {
	var set map[string]string
	if rec := a.recordFor(r, false); rec != nil {
		set = rec.Set
	}
	return withPrefs(a.cfg, set)
}

// useCfg installs an effective config on a reader that has no pages yet.
func (r *reader) useCfg(c *config) {
	r.cfg = c
	r.layout = c.layout()
	r.look = c.look(r.layout.mode == "strip" && !r.layout.gap)
	r.bright, r.warm = float64(c.bright()), float64(c.ReaderWarm)
}

// syncReaderPrefs recomputes the open reader's effective config after a
// global or per-work change and applies whatever differs.
func (a *app) syncReaderPrefs() {
	r := a.reader
	if r == nil || r.cfg == nil {
		return
	}
	old := r.cfg
	r.cfg = withPrefs(a.cfg, a.readerOverrides())
	if len(r.pages) == 0 {
		r.useCfg(r.cfg)
		return
	}
	now := r.cfg
	l := now.layout()
	moved := false
	if l != r.layout {
		prev := r.layout
		fit := l.fit != prev.fit
		strip := l.mode == "strip" || prev.mode == "strip"
		moved = (l.mode == "strip") != (prev.mode == "strip") ||
			l.twoUp != prev.twoUp ||
			strip && (l.gap != prev.gap || l.dir != prev.dir)
		flipped := !strip && (l.mode != prev.mode || l.dir != prev.dir)
		r.layout = l
		if moved {
			a.reflow()
		} else if flipped {
			// Flipping paged LTR/RTL keeps the current spread anchor, split half, and zoom;
			// clear any in-flight swipe or pending click computed for the old direction, and
			// re-home unzoomed overflowing pages to the new direction's leading edge.
			r.stopSlide()
			r.click.cancel()
			if r.zoom == 1 {
				r.homePan()
			} else {
				r.clampPan()
			}
			if r.stitching() {
				r.refreshAllSeams()
				r.pin = nil
				r.pinEnd = false
			}
			a.readerSettled()
		}
		if fit {
			a.resetZoom()
		}
	}
	// When multiple prefs change at once (e.g. restoreAllPrefs or learnWork),
	// offsetFirst reflow takes precedence over preserving the old pin for ReaderSplit,
	// and ReaderStitch always syncs independently.
	if !moved {
		switch {
		case old.offsetFirst() != now.offsetFirst():
			a.show(r.index)
		case old.ReaderSplit != now.ReaderSplit:
			a.showSpread(r.index, r.pin, 0) // Recompute dimensions and progress for the new spread.
		}
	}
	stitchChanged := old.ReaderStitch != now.ReaderStitch
	if stitchChanged {
		a.syncReaderStitch()
	}
	a.syncLook()
	if !stitchChanged && old.readerEnhance() != now.readerEnhance() {
		a.syncReaderUpscale()
	}
}

// editPrefs changes the named fields. In the reader's work scope the result
// is stored as overrides (a value equal to the global default is not one);
// otherwise the global config changes.
func (a *app) editPrefs(edit func(*config), names ...string) {
	a.editPrefsFor(a.perWork(), edit, names...)
}

// editPrefsFor applies edit to this work's overrides when perWork and a.canPerWork()
// are both true, or to the global config otherwise.
func (a *app) editPrefsFor(perWork bool, edit func(*config), names ...string) {
	r := a.reader
	if r != nil && r.cfg != nil && perWork && a.canPerWork() {
		if rec := a.readerRecord(true); rec != nil {
			c := *r.cfg
			edit(&c)
			for _, n := range names {
				f := prefFieldNamed(n)
				if v := f.get(&c); v == f.get(a.cfg) {
					rec.Put(n, "")
				} else {
					rec.Put(n, v)
				}
			}
			a.prefsDone = ""
			a.savePrefs()
			a.syncReaderPrefs()
			a.pushPrefs(names...)
			return
		}
	}
	edit(a.cfg)
	a.prefsDone = ""
	a.saveConfig()
}

// restorePrefs drops overrides so those fields follow the global defaults again.
func (a *app) restorePrefs(names ...string) {
	rec := a.readerRecord(false)
	if rec == nil {
		return
	}
	for _, n := range names {
		rec.Put(n, "")
	}
	a.savePrefs()
	a.syncReaderPrefs()
	a.pushPrefs(names...)
}

func (a *app) restoreAllPrefs() {
	rec := a.readerRecord(false)
	if rec == nil || len(rec.Set) == 0 {
		return
	}
	touched := slices.Collect(maps.Keys(rec.Set))
	a.prefsUndoRec, a.prefsUndo = rec, rec.Set
	rec.Set = nil
	a.prefsConfirm, a.prefsDone = false, prefsRestored
	a.savePrefs()
	a.syncReaderPrefs()
	a.pushPrefs(touched...)
}

// canUndoRestore reports whether the last "reset all" was for the work on screen and can still be taken back.
func (a *app) canUndoRestore() bool {
	return a.prefsDone == prefsRestored && a.prefsUndoRec != nil && a.readerRecord(false) == a.prefsUndoRec
}

// undoRestorePrefs gives the work back the overrides the last "reset all" dropped.
func (a *app) undoRestorePrefs() {
	if !a.canUndoRestore() {
		return
	}
	rec, names := a.prefsUndoRec, slices.Collect(maps.Keys(a.prefsUndo))
	for n, v := range a.prefsUndo {
		rec.Put(n, v)
	}
	a.prefsDone, a.prefsUndoRec, a.prefsUndo = "", nil, nil
	a.savePrefs()
	a.syncReaderPrefs()
	a.pushPrefs(names...)
}

// applyPrefsGlobally makes this work's overrides the global defaults. The
// work's own effect does not change; other works without overrides follow.
func (a *app) applyPrefsGlobally() {
	rec := a.readerRecord(false)
	if rec == nil || len(rec.Set) == 0 {
		return
	}
	set, old := rec.Set, map[string]string{}
	for _, f := range prefFields {
		if v, ok := set[f.name]; ok {
			old[f.name] = f.get(a.cfg)
			f.set(a.cfg, v)
		}
	}
	if !a.saveConfig() {
		// Keep the overrides, the only saved copy of these values, and the defaults on disk.
		for _, f := range prefFields {
			if v, ok := old[f.name]; ok {
				f.set(a.cfg, v)
			}
		}
		a.syncReaderPrefs()
		return
	}
	rec.Set = nil
	a.prefsConfirm, a.prefsDone = false, prefsApplied
	a.savePrefs()
	a.syncReaderPrefs()
	a.pushPrefs(slices.Collect(maps.Keys(set))...)
}

const (
	prefsRestored = "restored"
	prefsApplied  = "applied"
)

// mergeServerPrefs reconciles the shared fields of a reader being opened
// with the server metadata fetched for it. A work opened for the first time
// takes over values remembered before this store existed (unless
// remembering was turned off); later, only values changed elsewhere since
// the last agreement are taken. Then local values the server lacks are written.
func (a *app) mergeServerPrefs(r *reader, meta map[string]string) {
	acct := a.prefAccount(true)
	if acct == nil || a.conn == nil || a.metaWrites.clearing || acct.ClearPending {
		// The fetched values are about to be deleted by a bulk clear.
		return
	}
	id := r.d.m.id
	rec := acct.Record(a.prefKey(r), true)
	// Take over remembered values until a first agreement with the server,
	// even if a local-only setting created the record while it was offline.
	fresh := len(rec.Synced) == 0
	others := slices.DeleteFunc(slices.Sorted(maps.Keys(rec.Synced)), func(m int) bool { return m == id })
	changed := rec.Remote(id, serverWebValues(meta, a.cfg.ReaderPerDevice), webShared, fresh && a.cfg.rememberLayout())
	if fresh {
		// A shared field already set or changed here stays as it is.
		for _, n := range append(slices.Collect(maps.Keys(rec.Set)), rec.DirtyFor(id)...) {
			delete(changed, webField(n))
		}
	}
	adoptWeb(rec, changed, a.cfg)
	names := webNames(changed)
	rec.Settle(id, names...) // Taken over from elsewhere: nothing of ours to retry here.
	// The work's other sources still hold the old values; they owe the new
	// ones, even when the value taken over matches the global default and
	// leaves no override behind.
	rec.Touch(others, names...)
	a.savePrefs()
}

// pushPrefs writes the shared fields that differ from the server's last agreed
// values: those this work overrides plus the touched ones, so an edit or
// restore back to the global value still reaches the web app.
func (a *app) pushPrefs(touched ...string) {
	r := a.reader
	rec := a.readerRecord(false)
	if r == nil || rec == nil {
		return
	}
	var web []string
	for _, n := range touched {
		if webField(n) != "" {
			web = append(web, n)
		}
	}
	// Every source of the work owes the change, not just the one being read.
	owed := slices.Sorted(maps.Keys(rec.Synced))
	if !slices.Contains(owed, r.d.m.id) {
		owed = append(owed, r.d.m.id)
	}
	if rec.Touch(owed, web...) {
		a.savePrefs()
	}
	if a.conn == nil || a.clearPending() && !a.metaWrites.clearing {
		return // Dirty fields are written on the next online open, after any pending clear.
	}
	eff := withPrefs(a.cfg, rec.Set)
	local := webValues(eff, rec.Set, rec.DirtyFor(r.d.m.id))
	push := rec.Pending(r.d.m.id, local, webShared)
	if a.metaWrites.clearing {
		// The baseline is about to be deleted on the server: write every value
		// again after the clear rather than trusting it.
		push = maps.Clone(local)
	}
	if push == nil {
		return
	}
	// A value still being written counts as the server's: compare against it,
	// so returning to the last agreed value while a write is in flight still
	// writes it again.
	transit := a.metaInTransit(r.d.m.id)
	for f, sent := range transit {
		if v, ok := local[f]; ok {
			if v == sent {
				delete(push, f)
			} else {
				push[f] = v
			}
		}
	}
	// A dirty field the server already holds needs no write.
	var settled []string
	for _, n := range rec.DirtyFor(r.d.m.id) {
		f := webField(n)
		if _, ok := push[f]; !ok {
			if _, ok := transit[f]; !ok {
				settled = append(settled, n)
			}
		}
	}
	if rec.Settle(r.d.m.id, settled...) {
		a.savePrefs()
	}
	if len(push) == 0 {
		return
	}
	set := map[string]string{}
	for f, v := range push {
		set[readerMetaKey(f, a.cfg.ReaderPerDevice)] = v
	}
	a.queueMeta(r.d, set)
}

// metaInTransit maps shared fields to the newest value queued or being
// written for manga.
func (a *app) metaInTransit(manga int) map[string]string {
	out := map[string]string{}
	w := &a.metaWrites
	for _, batch := range []map[string]string{w.flying[manga], w.queued[manga]} {
		for _, f := range webShared {
			if v, ok := batch[readerMetaKey(f, a.cfg.ReaderPerDevice)]; ok {
				out[f] = v
			}
		}
	}
	return out
}

// prefsAgreed records shared values the server confirmed for a manga.
func (a *app) prefsAgreed(manga int, sent map[string]string) {
	acct := a.prefAccount(false)
	if acct == nil {
		return
	}
	rec := acct.Record(acct.Key(manga, 0), false)
	if rec == nil {
		return
	}
	values := map[string]string{}
	for k, v := range sent {
		for _, f := range webShared {
			if k == readerMetaKey(f, true) || k == readerMetaKey(f, false) {
				values[f] = v
			}
		}
	}
	rec.Agreed(manga, values)
	// Settle only fields whose intended value is the one acknowledged: an edit
	// made while this write was in flight is still owed to the server.
	local := webValues(withPrefs(a.cfg, rec.Set), rec.Set, rec.DirtyFor(manga))
	var settled []string
	for _, n := range rec.DirtyFor(manga) {
		f := webField(n)
		if v, ok := values[f]; ok && local[f] == v {
			settled = append(settled, n)
		}
	}
	rec.Settle(manga, settled...)
	a.savePrefs()
}

// learnWork links the members of a loaded work to it, so their records are
// shared, and unlinks a manga that left its work. If the open reader's
// record changes as a result, apply it.
func (a *app) learnWork(d *detail) {
	if d.work == nil {
		return
	}
	// A known membership is kept even before this account has any record,
	// so the work's record is found later through any of its sources.
	acct := a.prefAccount(d.work.work.ID != 0)
	if acct == nil {
		return
	}
	changed := false
	w := d.work.work
	if w.ID == 0 {
		if _, ok := acct.Links[d.m.id]; ok {
			delete(acct.Links, d.m.id)
			changed = true
		}
	}
	for _, id := range w.MangaIDs {
		changed = acct.Link(id, w.ID) || changed
	}
	if changed {
		a.savePrefs()
	}
	// The work was just assigned to d, so the reader's key may have moved even
	// without a new link; compare what the reader shows with what applies now.
	if r := a.reader; r != nil && r.cfg != nil && !samePrefs(r.cfg, a.readerCfgFor(r)) {
		a.syncReaderPrefs()
	}
}

// samePrefs reports whether two configs agree on every per-work setting.
func samePrefs(x, y *config) bool {
	for _, f := range prefFields {
		if f.get(x) != f.get(y) {
			return false
		}
	}
	return true
}

// prefsOverridden reports which of the named fields this work overrides.
func (a *app) prefsOverridden(names ...string) bool {
	set := a.readerOverrides()
	for _, n := range names {
		if _, ok := set[n]; ok {
			return true
		}
	}
	return false
}

// overrideNames lists this work's overridden fields in display order.
func (a *app) overrideNames() []string {
	set := a.readerOverrides()
	var out []string
	for _, f := range prefFields {
		if _, ok := set[f.name]; ok {
			out = append(out, f.name)
		}
	}
	return out
}

// queueMeta sends metadata for d through the shared write queue.
func (a *app) queueMeta(d *detail, set map[string]string) {
	id := d.m.id
	if d.readerMeta == nil {
		d.readerMeta = map[string]string{}
	}
	maps.Copy(d.readerMeta, set)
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

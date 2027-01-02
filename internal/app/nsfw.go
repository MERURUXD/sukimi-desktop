package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Category and source NSFW marks, and per-entry marks on older servers, use the same global metadata as the web client.
// Cover blurring is a local preference. Shift+H reveals content temporarily without saving that state.

// Scale up before blurring so the background cannot show around the edges; match the web client's 18px blur.
const (
	nsfwBlurSigma = 18
	nsfwBlurScale = 1.15
)

type nsfwWholeKind string

const (
	nsfwWholeCategory nsfwWholeKind = "category"
	nsfwWholeSource   nsfwWholeKind = "source"
)

func (k nsfwWholeKind) label(m locales.Messages) string {
	if k == nsfwWholeCategory {
		return m.LibraryNSFWCategory()
	}
	return m.LibraryNSFWSource()
}

func (a *app) nsfwMarks() marks.NSFWMarks {
	m := &a.marks
	if m.nsfw.Manga != nil && m.nsfwRev == m.rev {
		return m.nsfw
	}
	values := m.values
	if m.user == nil {
		values = nil
	}
	m.nsfw, m.nsfwRev = marks.ParseNSFW(values), m.rev
	m.nsfw.AdultSources = m.adult
	return m.nsfw
}

func (a *app) nsfwReason(m *manga) marks.NSFWReason {
	if !a.nsfwKnown() {
		if a.marks.noUser && a.marks.adult[a.nsfwLibraryManga(m).source] {
			return marks.NSFWSource
		}
		return marks.NotNSFW
	}
	if a.personalMarksActive() || a.marks.personal.kept {
		switch a.personalMarkValue(marks.NSFW, m.id) {
		case "1":
			return marks.NSFWManual
		case "0":
			return marks.NotNSFW
		}
		return a.personalNSFWInherited(m)
	}
	m = a.nsfwLibraryManga(m)
	return a.nsfwMarks().Reason(m.id, m.nsfwCategories(), m.source)
}

func (a *app) nsfwLibraryManga(m *manga) *manga {
	if lib := a.mangaByID(m.id); lib != nil {
		return lib
	}
	return m
}

func (a *app) personalNSFWInherited(m *manga) marks.NSFWReason {
	k := a.nsfwMarks()
	if work := a.personalWork(m.id); work != nil {
		return a.workNSFWInherited(k, work)
	}
	m = a.nsfwLibraryManga(m)
	return k.Inherited(m.nsfwCategories(), m.source)
}

// nsfwCategories includes hidden presets, which can still carry a category-wide NSFW mark.
// The result is read-only. Home and the shelves ask for every work in the library, so avoid copying.
func (m *manga) nsfwCategories() []int {
	if len(m.presets) == 0 {
		return m.categories
	}
	return slices.Concat(m.categories, m.presets)
}

func (a *app) workNSFWInherited(k marks.NSFWMarks, work *backend.Work) marks.NSFWReason {
	reason := marks.NotNSFW
	for _, id := range work.MangaIDs {
		if m := a.mangaByID(id); m != nil {
			switch k.Inherited(m.nsfwCategories(), m.source) {
			case marks.NSFWCategory:
				return marks.NSFWCategory
			case marks.NSFWSource:
				reason = marks.NSFWSource
			}
		}
		if src := a.personalSource(id); k.SourceMarked(src) {
			reason = marks.NSFWSource
		}
	}
	return reason
}

func (a *app) isNSFW(m *manga) bool {
	return a.nsfwReason(m) != marks.NotNSFW
}

// nsfwKnown requires ready marks and a loaded library, fresh when personal work marks are active.
// Some Home and Week entries need their library summary for category and source data; entries with no library copy keep their own source.
// An edit that leaves the members of works alone, such as filing one on a shelf, keeps the last marks in use while they
// are read again. Otherwise every cover would blur for a moment.
func (a *app) nsfwKnown() bool {
	if a.marks.personal.kept {
		l := a.marks.loads[marks.NSFW]
		return a.libraryLoaded && !a.libraryStale && l != nil && l.ok
	}
	return a.personalMarksKnown() && a.libraryLoaded && (!a.personalMarksActive() || !a.libraryStale) && a.marksShown(marks.NSFW)
}

func (a *app) nsfwPending() bool {
	return !a.personalMarksKnown() && !a.marks.personal.kept || !a.marks.noUser && !a.nsfwKnown()
}

type nsfwCoverState int

const (
	nsfwCoverClear nsfwCoverState = iota
	nsfwCoverBlur
	nsfwCoverPending
)

func (a *app) nsfwCoverState(m *manga) nsfwCoverState {
	if a.nsfwRevealed {
		return nsfwCoverClear
	}
	if a.nsfwBlurs() && a.nsfwPending() {
		return nsfwCoverPending
	}
	if a.coverHidden(m) {
		return nsfwCoverBlur
	}
	if a.blurPending() || a.pendingDownloadOn(a.shelfDisplay().blur, m.id) {
		return nsfwCoverPending
	}
	return nsfwCoverClear
}

func (a *app) nsfwBlurred(m *manga) bool { return a.nsfwCoverState(m) != nsfwCoverClear }

// homeHidden keeps NSFW entries and those on hidden shelves out of Home listings. A temporary Shift+H reveal bypasses this filter.
// Statistics still count those entries.
func (a *app) homeHidden(m *manga) bool {
	return !a.nsfwRevealed && (a.homeHidePending() || a.offHome(m))
}

func (a *app) homeHidePending() bool {
	return a.nsfwHides() && !a.nsfwRevealed && a.nsfwPending()
}

// A different homeHideKey invalidates the cached lists filtered by homeHidden.
type homeHideKey struct {
	on, nsfw, pending bool
	marks             int
	shelves           shelfDisplayRev
}

func (a *app) homeHideKey() homeHideKey {
	d := a.shelfDisplay()
	nsfw := a.nsfwHides()
	return homeHideKey{!a.nsfwRevealed && (nsfw || len(d.hide) > 0), nsfw, a.homeHidePending(), a.marks.rev, d.rev}
}

// Blur and zoom transition together over 250 ms, as on the web, keeping the background covered around the edges.
var nsfwBlurAnim = ui.Animation{Duration: 250 * time.Millisecond, Ease: flightEase}

func (a *app) nsfwImage(img ui.Element, m *manga, show bool) ui.Element {
	return a.nsfwImageLive(img, m, func() bool { return show })
}

func (a *app) nsfwImageLive(img ui.Element, m *manga, show func() bool) ui.Element {
	return nsfwBlurred(img, a.nsfwBlurLevel(m, show))
}

func nsfwBlurred(img ui.Element, k *ui.Animated) ui.Element {
	return img.Style(
		style.Blur(func() float32 { return nsfwBlurSigma * k.Get() }),
		style.Scale(func() float32 { return 1 + (nsfwBlurScale-1)*k.Get() }),
	)
}

// Apply pending blur immediately. Hover affects the target only once classification is known.
func (a *app) nsfwBlurLevel(m *manga, show func() bool) *ui.Animated {
	type blurTarget struct {
		state nsfwCoverState
		level float32
	}
	want := live(func() blurTarget {
		state := a.nsfwCoverState(m)
		if state == nsfwCoverClear || state == nsfwCoverBlur && show != nil && show() {
			return blurTarget{state: state}
		}
		return blurTarget{state: state, level: 1}
	})
	k := ui.NewAnimated(ui.Untrack(want).level, nsfwBlurAnim)
	ui.Watch(want, func(target, prev blurTarget) {
		if target.state == nsfwCoverPending || target.level > 0 && prev.state == nsfwCoverClear {
			k.Jump(target.level)
			return
		}
		k.Set(target.level)
	})
	return k
}

// Shift+H temporarily reveals NSFW content. nav also registers it on the sidebar because MyGo 1.0 beta
// handles letters there as type-to-jump keys, even with Shift, before trying window shortcuts.
const nsfwRevealMods, nsfwRevealKey = ui.Shift, ui.KeyH

func (a *app) toggleNSFWReveal() {
	c := ui.Current()
	m := locales.In(c.Locale())
	a.nsfwRevealed = !a.nsfwRevealed
	if a.nsfwRevealed {
		a.say(m.LibraryNSFWRevealed())
	} else {
		a.done(m.LibraryNSFWRestored())
	}
}

// Clear a redundant override, but persist an explicit allow for a grouped work: relinking can merge manual marks from older members.
func (a *app) personalNSFWWriteValue(m *manga, want bool) string {
	if !want && a.personalWork(m.id) != nil {
		return "0"
	}
	inherited := a.personalNSFWInherited(m) != marks.NotNSFW
	switch {
	case inherited == want:
		return ""
	case want:
		return "1"
	default:
		return "0"
	}
}

func (a *app) setNSFW(ms []*manga, want bool) {
	if !a.marksReady(marks.NSFW) || !a.personalMarksKnown() {
		return
	}
	// The write decision compares with inherited category and source marks; stale library data could wrongly turn an intended override into a deletion.
	if a.libraryStale {
		a.say(a.messages().LibraryStillRefreshing())
		return
	}
	failed := func(err error) {
		if err != nil {
			a.fail(a.messages().LibraryNSFWMarkFailed(errorDetail(a.messages(), err)))
		}
	}
	if a.personalMarksActive() {
		a.writePersonalNSFW(ms, want, failed)
		return
	}
	k := a.nsfwMarks()
	groups := map[string][]string{} // Group by value for batch writes; an empty value means delete.
	for _, m := range ms {
		m = a.nsfwLibraryManga(m)
		v := k.Write(m.nsfwCategories(), m.source, want)
		has := ""
		if manual, ok := k.Manga[m.id]; ok {
			has = "0"
			if manual {
				has = "1"
			}
		}
		if v != has {
			groups[v] = append(groups[v], marks.NSFWMangaKey(m.id))
		}
	}
	for _, v := range []string{"1", "0", ""} {
		keys := groups[v]
		if len(keys) == 0 {
			continue
		}
		if v == "" {
			a.writeMarkKeys(marks.NSFW, keys, nil, failed)
		} else {
			a.writeMarkKeys(marks.NSFW, keys, slices.Repeat([]string{v}, len(keys)), failed)
		}
	}
}

func (a *app) setNSFWCategory(id int, on bool) {
	var value *string
	if on {
		value = new("1")
	}
	a.writeNSFWWhole(marks.NSFWCategoryKey(id), value, nsfwWholeCategory)
}

func nsfwSourceValue(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

func (a *app) setNSFWSource(id string, on bool) {
	a.writeNSFWWhole(marks.NSFWSourceKey(id), new(nsfwSourceValue(on)), nsfwWholeSource)
}

func (a *app) resetNSFWSource(id string) {
	a.writeNSFWWhole(marks.NSFWSourceKey(id), nil, nsfwWholeSource)
}

func (a *app) writeNSFWWhole(key string, value *string, what nsfwWholeKind) {
	if !a.marksReady(marks.NSFW) {
		return
	}
	var values []string
	if value != nil {
		values = []string{*value}
	}
	a.writeMarkKeys(marks.NSFW, []string{key}, values, func(err error) {
		if err != nil {
			m := a.messages()
			a.fail(m.LibraryNSFWKindMarkFailed(what.label(m), errorDetail(a.messages(), err)))
		}
	})
}

func (a *app) nsfwKeyPending(key string) bool { return a.marks.pending[key] }

// When category or source rules apply, show the origin in the menu. Turning the mark off writes an explicit allow override.
func (a *app) nsfwMenuItem(m *manga) []menuItem {
	if !a.marksReady(marks.NSFW) || !a.nsfwKnown() {
		return nil
	}
	messages := a.messages()
	reason := a.nsfwReason(m)
	hint := ""
	switch reason {
	case marks.NSFWCategory:
		hint = messages.LibraryNSFWFromCategory()
	case marks.NSFWSource:
		hint = messages.LibraryNSFWFromSource()
	}
	on := reason != marks.NotNSFW
	return []menuItem{{label: messages.LibraryMarkNSFW(), hint: hint, icon: iconEyeOff, checkable: true, on: on, do: func() { a.setNSFW([]*manga{m}, !on) }}}
}

func (a *app) allNSFW(ms []*manga) bool {
	for _, m := range ms {
		if a.nsfwReason(m) == marks.NotNSFW {
			return false
		}
	}
	return len(ms) > 0
}

// nsfwDisplaySettings leads to the NSFW shelf, or offers this computer's own
// switches where the server has none.
func (a *app) nsfwDisplaySettings(m locales.Messages) {
	type state struct {
		shelf   shelfKey
		waiting bool // The shelf decides but has not been read.
		failed  string
	}
	ui.DynamicOn(live(func() state {
		st := state{shelf: a.nsfwShelfKey()}
		if _, _, decides := a.nsfwShelf(); decides && st.shelf == (shelfKey{}) {
			st.waiting = true
			if s := a.smartShelves; s != nil && s.state == smartShelvesFailed {
				st.failed = m.ShelfSmartLoadFailed(shelfManageError(m, s.err))
			} else if a.libraryErr != nil && !a.busy {
				st.failed = a.libraryErr(m)
			}
		}
		return st
	}), func(st state) {
		switch {
		case st.failed != "":
			settingsProblem(st.failed, func() {
				if a.shelfDefs.loaded {
					a.loadSmartShelves()
				} else {
					a.loadLibrary()
				}
			})
		case st.waiting:
			settingsLoading()
		case st.shelf != (shelfKey{}):
			settingsLinkLive("settings-nsfw-shelf", m.SettingsNSFWShelf(), "", live(func() string {
				switch hides, blurs := a.nsfwHides(), a.nsfwBlurs(); {
				case hides && blurs:
					return joinDot(m.ShelfOptionHide(), m.ShelfOptionBlur())
				case hides:
					return m.ShelfOptionHide()
				case blurs:
					return m.ShelfOptionBlur()
				}
				return m.SettingsNSFWShown()
			}), act(func() { a.openShelfOptions(st.shelf) }))
		default:
			settingSwitchTip("nsfw-hide", m.LibraryHideNSFW(), staticTip("nsfw-hide", m.LibraryHideNSFWHint()), live(a.nsfwHides), nil, func(v bool) {
				a.cfg.NSFWHide = onOff(v)
				a.saveConfig()
			})
			settingSwitchTip("nsfw-blur", m.LibraryBlurNSFWCovers(), staticTip("nsfw-blur", m.LibraryBlurNSFWHint()), live(a.nsfwBlurs), nil, func(v bool) {
				a.cfg.setNSFWBlur(v)
				a.saveConfig()
			})
		}
	})
}

func (a *app) nsfwSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.settingsFresh {
		a.loadMarks(marks.NSFW)
		if a.browse == nil {
			a.openBrowse()
		}
	}
	settingsSection(m.LibraryPrivacy(), "", func() {
		a.nsfwDisplaySettings(m)
		settingSwitchTip("nsfw-reveal", m.LibraryRevealTemporarily(), staticTip("nsfw-reveal", m.LibraryRevealTemporarilyHint()), live(func() bool { return a.nsfwRevealed }), nil, func(v bool) {
			a.nsfwRevealed = v
		})
		ui.Dynamic(func() {
			epoch.Get()
			if !a.marksReady(marks.NSFW) {
				a.nsfwMarksUnready(m, false)
				return
			}
			cats, sources := a.nsfwTargets()
			if len(cats)+len(sources) == 0 {
				return
			}
			k := a.nsfwMarks()
			n := 0
			for _, cat := range cats {
				if k.Categories[cat.id] {
					n++
				}
			}
			for _, sr := range sources {
				if k.SourceMarked(sr.id) {
					n++
				}
			}
			value := ""
			if n > 0 {
				value = m.SettingsNSFWMarkedCount(n)
			}
			a.returnSettingsPageFocus(
				settingsLink("settings-nsfw-marks", m.SettingsNSFWMarks(), "", value, act(func() { a.openSettingsPage(pageNSFWMarks) })),
				"settings-nsfw-marks",
			)
		})
	})
}

// nsfwTargets lists eligible user categories (not defaults) and nonlocal sources, including unavailable sources whose marks still apply.
func (a *app) nsfwTargets() (cats []category, sources []source) {
	for _, cat := range a.categories {
		if !cat.isDefault {
			cats = append(cats, cat)
		}
	}
	if b := a.browse; b != nil {
		for _, s := range slices.Concat(b.sources, b.unavailable) {
			if !s.local() {
				sources = append(sources, s)
			}
		}
	}
	return cats, sources
}

func (a *app) nsfwMarksUnready(m locales.Messages, showLoading bool) {
	switch l := a.marks.loads[marks.NSFW]; {
	case a.marks.noUser:
		settingsNote(m.LibraryNSFWNoUser())
	case l != nil && l.err != nil && !l.busy:
		settingsProblem(m.LibraryNSFWLoadFailed(l.err(m)), func() { a.loadMarks(marks.NSFW) })
	case showLoading:
		settingsLoading()
	}
}

// nsfwMarksPage is the Appearance subpage for treating everything in a selected category or source as NSFW.
func (a *app) nsfwMarksPage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	// Rebuild only when what the page shows changes: a rebuild on every click would discard an open info tip.
	ui.DynamicOn(live(a.nsfwMarksPageKey), func(string) {
		if !a.marksReady(marks.NSFW) {
			settingsSection("", "", func() { a.nsfwMarksUnready(m, true) })
			return
		}
		cats, sources := a.nsfwTargets()
		if len(cats) == 0 && len(sources) == 0 {
			settingsSection("", "", func() { settingsNote(m.SettingsNSFWMarksEmpty()) })
			return
		}
		if len(cats) > 0 {
			settingsSection(m.LibraryAllCategoryNSFW(), "", func() {
				for _, cat := range cats {
					cat := cat
					key := marks.NSFWCategoryKey(cat.id)
					ui.Column().Key(key).Children(func() {
						settingSwitch(cat.name, "", live(func() bool { return a.nsfwMarks().Categories[cat.id] }),
							live(func() bool { return a.nsfwKeyPending(key) }),
							func(v bool) { a.setNSFWCategory(cat.id, v) })
					})
				}
			})
		}
		if len(sources) > 0 {
			settingsSectionTip(m.LibraryAllSourceNSFW(), staticTip("nsfw-sources", m.LibraryAllSourceNSFWHint()), func() {
				for _, sr := range sources {
					sr := sr
					key := marks.NSFWSourceKey(sr.id)
					ui.Column().Key(key).Children(func() {
						a.nsfwSourceSetting(m, sr, key)
					})
				}
			})
		}
	})
}

// nsfwMarksPageKey sums up everything nsfwMarksPage reads while building. Category switches read their values live.
func (a *app) nsfwMarksPageKey() string {
	if !a.marksReady(marks.NSFW) {
		l := a.marks.loads[marks.NSFW]
		return fmt.Sprint("unready", a.marks.noUser, l != nil && l.busy, l != nil && l.err != nil)
	}
	cats, sources := a.nsfwTargets()
	k := a.nsfwMarks()
	var b strings.Builder
	for _, cat := range cats {
		fmt.Fprintf(&b, "c%d %q;", cat.id, cat.name)
	}
	for _, sr := range sources {
		mark, set := k.Sources[sr.id]
		fmt.Fprintf(&b, "s%v %q %q %v %v %v %v;", sr.id, sr.name, sr.lang, sr.rating, set, mark, a.nsfwKeyPending(marks.NSFWSourceKey(sr.id)))
	}
	return b.String()
}

func (a *app) nsfwSourceSetting(m locales.Messages, sr source, key string) {
	policy := m.SettingsSourceDefaultOff()
	if sr.rating == backend.Adult {
		policy = m.SettingsSourceDefaultOn()
	}
	hint := joinDot(languageName(m, langGroup(sr.lang)), ratingLabel(m, sr.rating), policy)
	opts := [][2]string{
		{"", m.SettingsSourceFollowDefault()},
		{"1", m.SettingsSourceMark()},
		{"0", m.SettingsSourceUnmark()},
	}
	value := ""
	if on, ok := a.nsfwMarks().Sources[sr.id]; ok {
		value = nsfwSourceValue(on)
	}
	a.settingPick(key, sr.name, hint, opts, value, a.nsfwKeyPending(key), func(v string) {
		if v == "" {
			a.resetNSFWSource(sr.id)
		} else {
			a.setNSFWSource(sr.id, v == "1")
		}
	})
}

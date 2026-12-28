package app

import (
	"cmp"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Chapter-row column widths. Offline shelf rows share the first four.
const (
	chMarkW     = 14
	chIconW     = 18
	chProgW     = 130
	chProgEstW  = 192
	chDateW     = 84
	chNumW      = 52 // Chapter-number column.
	chVerW      = 68 // Trailing version control in a unified row.
	chCompactAt = 960
	chGap       = 10
	chPadX      = 12
	verH        = 28
	// Align version rows and conflict captions with the title column, after the left padding, marker, number, and gaps.
	chNameX = chPadX + chMarkW + chGap + chNumW + chGap
)

func chapterProgressText(m locales.Messages, inProgress, next, read bool, lastPage, pages int) string {
	switch {
	case inProgress && pages > 0:
		return m.DetailPageProgress(lastPage+1, pages)
	case inProgress:
		return m.DetailPageProgressUnknownTotal(lastPage + 1)
	case next:
		return m.DetailNextChapter()
	case read:
		return m.DetailRead()
	}
	return ""
}

func chapterProgressWithEst(m locales.Messages, inProgress, next, read bool, lastPage, pages int, estDur time.Duration, hasEst bool) string {
	if !hasEst || read {
		return chapterProgressText(m, inProgress, next, read, lastPage, pages)
	}
	est := formatEstShort(m, estDur)
	switch {
	case inProgress && pages > 0:
		return m.DetailChapterProgressEst(m.DetailPageProgress(lastPage+1, pages), est)
	case inProgress:
		return m.DetailChapterProgressEst(m.DetailPageProgressUnknownTotal(lastPage+1), est)
	case next:
		return m.DetailChapterNextEst(est)
	default:
		return m.DetailChapterEst(est)
	}
}

func (a *app) detailHasWorkPace(d *detail) bool {
	ids := a.detailMemberIDs(d)
	if len(ids) == 0 {
		return false
	}
	snap, ok := a.readTimeWorkOnlySnapshot(ids, "")
	return ok && snap.HasPace && snap.Pace.PerPage > 0
}

// compactChapterWidths measures the widest progress and date labels in a chapter view so narrow windows (< chCompactAt)
// reclaim unused column width for titles without truncating actual labels or breaking vertical alignment across rows.
func (a *app) compactChapterWidths(d *detail, v *chapterView, m locales.Messages, now time.Time) (progW, dateW float32) {
	year := now.Year()
	readRev, readState := a.readTime.rev, a.readTime.state
	if v.compactReady && v.compactMessages == m && v.compactYear == year && v.compactReadRev == readRev && v.compactReadState == readState {
		return v.compactProgW, v.compactDateW
	}
	small := style.FontSize(fontSmall)
	smallBold := style.Of(style.FontSize(fontSmall), style.FontWeight(600))
	seenProg := map[string]bool{}
	seenDate := map[string]bool{}
	var snap readspeed.WorkSnapshot
	var hasSnap bool
	if ids := a.detailMemberIDs(d); len(ids) > 0 {
		snap, hasSnap = a.readTimeWorkOnlySnapshot(ids, "")
	}
	maxProgW := float32(chProgW)
	if hasSnap && snap.HasPace && snap.Pace.PerPage > 0 {
		maxProgW = chProgEstW
	}
	for i := range v.lines {
		l := &v.lines[i]
		if l.key.kind != lineChapter && l.key.kind != lineVersion {
			continue
		}
		st := a.lineState(v, l)
		if progW < maxProgW {
			next := l.key.kind == lineChapter && l.key.id == v.next
			var estDur time.Duration
			var hasEst bool
			if !st.read && hasSnap {
				ch := *st.rep.ch()
				if est, ok := snap.EstimateChapterRemaining(readspeed.ChapterInput{
					ID:       ch.id,
					Pages:    ch.pages,
					LastPage: ch.lastPage,
					Read:     ch.read,
				}, -1); ok && est.Duration > 0 {
					estDur, hasEst = est.Duration, true
				}
			}
			if s := chapterProgressWithEst(m, st.inProgress(), next, st.read, st.lastPage, st.pages, estDur, hasEst); s != "" {
				bold := next && !st.inProgress()
				k := s
				if bold {
					k = "!" + s
				}
				if !seenProg[k] {
					seenProg[k] = true
					attr := small
					if bold {
						attr = smallBold
					}
					w := float32(math.Ceil(float64(shapeText(s, attr, 0).Width))) + 2
					if w > progW {
						progW = min(w, maxProgW)
					}
				}
			}
		}
		if dateW < chDateW {
			var s string
			if st.missing && l.key.kind == lineChapter {
				s = m.DetailChapterMissing()
			} else if st.uploaded > 0 {
				s = chapterDate(m, st.uploaded, now)
			}
			if s != "" && !seenDate[s] {
				seenDate[s] = true
				w := float32(math.Ceil(float64(shapeText(s, small, 0).Width))) + 2
				if w > dateW {
					dateW = min(w, chDateW)
				}
			}
		}
		if progW >= maxProgW && dateW >= chDateW {
			break
		}
	}
	v.compactReady = true
	v.compactMessages = m
	v.compactYear = year
	v.compactReadRev = readRev
	v.compactReadState = readState
	v.compactProgW = progW
	v.compactDateW = dateW
	return progW, dateW
}

// detailChapterFilterLabel names a filter with its count. An empty filter keeps its place but shows no zero.
func detailChapterFilterLabel(m locales.Messages, filter, count int) string {
	label := m.DetailChapterFilterAll(count)
	switch filter {
	case 1:
		label = m.DetailChapterFilterUnread(count)
	case 2:
		label = m.DetailChapterFilterDownloaded(count)
	case 3:
		label = m.DetailChapterFilterBookmarked(count)
	}
	if count == 0 {
		label, _ = splitTrailingCount(label)
	}
	return label
}

// chapterNumText formats the number column: a number for whole or decimal chapters, a number and part for splits (including an unresolved final part), a volume label or an extra/prologue label when appropriate, and no label when unrecognized.
func chapterNumText(m locales.Messages, h workch.Heading) (text string, word bool) {
	n := strconv.FormatFloat(float64(h.Num)/1000, 'f', -1, 64)
	switch h.Kind {
	case workch.Regular, workch.Decimal:
		return n, false
	case workch.Part:
		switch {
		case h.Part == 127:
			return m.DetailPartLast(n), false
		case h.Part > 0:
			return n + "-" + strconv.Itoa(int(h.Part)), false
		}
		return n, false
	case workch.Volume:
		return m.DetailVolumeMark(n), false
	case workch.Special:
		return m.DetailExtraMark(), true
	case workch.Prologue:
		return m.DetailPrologueMark(), true
	}
	return "", false
}

// chapterTitle names a chapter in notices, accessibility labels, and source progress. Numbered chapters use a localized chapter label;
// volumes, extras, and prologues use their labels, and an unrecognized number falls back to the chapter name.
func chapterTitle(m locales.Messages, h workch.Heading, name string) string {
	text, _ := chapterNumText(m, h)
	switch h.Kind {
	case workch.Regular, workch.Decimal, workch.Part:
		return m.DetailChapterNumbered(text)
	}
	return cmp.Or(text, name)
}

// unifiedSummary reports how many sources loaded while the view is partial, instead of presenting an incomplete chapter total as final.
func unifiedSummary(m locales.Messages, v *chapterView) string {
	switch {
	case v.partial:
		return m.DetailSourcesLoaded(v.loaded, v.members)
	case v.scheme == workch.Volumes:
		return m.DetailUnifiedVolumes(v.units)
	case v.other > 0:
		return m.DetailUnifiedChaptersExtras(v.units, v.other)
	}
	return m.DetailUnifiedChapters(v.units)
}

var onChapterHeadMeasure func()

// chapterHeadMeasureKey captures all inputs that affect chapterHead's measured text widths.
// Preferences.TextScale is intentionally omitted: chapterHead renders its heading, summary, filter tabs,
// and source pill with explicit style.FontSize constants, which mygo/ui does not scale by TextScale
// (TextScale only scales the Theme.FontSize fallback), matching shapeText directly.
type chapterHeadMeasureKey struct {
	locale  string
	counts  [4]int
	summary string
	multi   bool
	source  string
	sources int
}

type chapterHeadState struct {
	measure      chapterHeadMeasureKey
	asc, picking bool
	partial      bool
}

type chapterHeadMetrics struct {
	baseNeed float32
	summaryW float32
}

func (a *app) chapterHead(d *detail) {
	c := ui.Current()
	// Rebuild only when rendered content changes. Let the segmented control track its own selection so the slider transition survives.
	type face struct {
		locale              string
		counts              [4]int
		summary             string
		multi               bool
		source              string
		sources             int
		asc, picking, tight bool
	}
	winSize := c.Size()
	filterNames := func(m locales.Messages, counts [4]int) []string {
		names := make([]string, len(counts))
		for k, count := range counts {
			names[k] = detailChapterFilterLabel(m, k, count)
		}
		return names
	}
	// Separate width-independent chapter state and text measurement from window/sidebar width checks
	// so sidebar fold frames only run float threshold comparisons instead of reshaping heading text.
	stateMemo := ui.NewMemo(live(func() chapterHeadState {
		loc := c.Locale()
		m := locales.In(loc)
		v := a.chapterView(d)
		k := chapterHeadMeasureKey{
			locale: loc,
			counts: v.counts,
			multi:  d.work.multi(),
		}
		if v.mode == listUnified {
			k.summary = unifiedSummary(m, v)
		} else {
			k.summary = m.DetailChapterSummary(v.counts[0], v.counts[1])
		}
		if k.multi {
			k.source = m.DetailAllSources()
			k.sources = len(d.work.work.MangaIDs)
			if d.work.view != 0 {
				k.source, k.sources = d.sourceName(d.work.view), 0
			}
		}
		return chapterHeadState{
			measure: k,
			asc:     d.asc,
			picking: d.picking,
			partial: v.partial,
		}
	}))
	measureKeyMemo := ui.NewMemo(func() chapterHeadMeasureKey {
		return stateMemo.Get().measure
	})
	metricsMemo := ui.NewMemo(func() chapterHeadMetrics {
		k := measureKeyMemo.Get()
		if onChapterHeadMeasure != nil {
			onChapterHeadMeasure()
		}
		m := locales.In(k.locale)
		need := 12 + shapeText(m.DetailChaptersHeading(), style.Of(style.FontSize(fontHead), style.FontWeight(600)), 0).Width +
			capsuleTabsCountWidth(sizeMD, filterNames(m, k.counts)) + 2*ctrlH + 4*10
		if k.multi {
			need += sourcePillWidth(k.source, k.sources) + 10
		}
		var summaryW float32
		if k.summary != "" {
			summaryW = 10 + shapeText(k.summary, style.Of(style.FontSize(fontSmall), style.FontFeatures("tnum")), 0).Width
		}
		return chapterHeadMetrics{baseNeed: need, summaryW: summaryW}
	})
	ui.DynamicOn(func() face {
		st := stateMemo.Get()
		met := metricsMemo.Get()
		f := face{
			locale:  st.measure.locale,
			counts:  st.measure.counts,
			summary: st.measure.summary,
			multi:   st.measure.multi,
			source:  st.measure.source,
			sources: st.measure.sources,
			asc:     st.asc,
			picking: st.picking,
		}
		// Drop the count first, as the All tab has one too, unless it reports sources still loading.
		// If the title, tabs, and buttons still do not fit on one line, wrap the filter tabs onto a second row.
		room := winSize.Get().Width - a.pageLeft() - 32
		need := met.baseNeed
		if f.summary != "" {
			if need <= room && need+met.summaryW > room && !st.partial {
				f.summary = ""
			} else {
				need += met.summaryW
			}
		}
		f.tight = need > room
		return f
	}, func(f face) {
		m := locales.In(f.locale)
		actions := func() {
			if f.multi {
				a.sourcePill(d, f.source, f.sources)
			}
			sort := m.DetailSortNewest()
			icon := iconSortDesc
			if f.asc {
				sort = m.DetailSortFirst()
				icon = iconSortAsc
			}
			iconPill(sort, icon).OnClick(act(func() { d.asc = !d.asc }))
			multi := kitIconButton(m.DetailSelect(), iconMulti, kitButtonOpts{Variant: btnGlass, Size: sizeMD, Toggle: true, On: f.picking})
			multi.OnClick(act(func() { d.togglePicking() }))
		}
		if f.tight {
			ui.Column().Style(style.Gap(8), style.Padding(0, 0, 12, 12)).Children(func() {
				sectionHead(m.DetailChaptersHeading(), f.summary, actions)
				ui.Row().Style(style.Align(style.Center)).Children(func() {
					capsuleTabsWith(&d.filter, capsuleTabsOpts{TrailingCount: true, Size: sizeSM}, filterNames(m, f.counts)...).Label(m.DetailFilterChapters()).
						Style(style.NoShrink(true))
				})
			})
			return
		}
		sectionHead(m.DetailChaptersHeading(), f.summary, func() {
			capsuleTabsWith(&d.filter, capsuleTabsOpts{TrailingCount: true, Size: sizeMD}, filterNames(m, f.counts)...).Label(m.DetailFilterChapters()).
				Style(style.NoShrink(true))
			actions()
		}).Style(style.Padding(0, 0, 12, 12))
	})
	type chapterHeadStatusKey struct {
		locale      string
		failedCount int
		hasLines    bool
		waitProblem string
		waitIsSelf  bool
		loading     bool
		partial     bool
		total       int
		filter      int
	}
	ui.DynamicOn(live(func() chapterHeadStatusKey {
		loc := c.Locale()
		msg := locales.In(loc)
		v := a.chapterView(d)
		k := chapterHeadStatusKey{
			locale:      loc,
			failedCount: len(v.failed),
			hasLines:    len(v.lines) > 0,
		}
		if k.hasLines {
			return k
		}
		if v.waiting != nil && v.waiting.err != nil && !v.waiting.refreshing {
			k.waitProblem = v.waiting.err(msg)
			k.waitIsSelf = v.waiting == d
			return k
		}
		k.loading = v.loading
		if k.loading {
			return k
		}
		k.partial = v.partial
		k.total = v.counts[0]
		k.filter = d.filter
		return k
	}), func(k chapterHeadStatusKey) {
		msg := locales.In(k.locale)
		if k.failedCount > 0 {
			pageProblem(msg.DetailMembersFailed(k.failedCount), act(func() { a.loadMembers(d) })).Style(style.Margin(0, 0, 12, 12))
		}
		if k.hasLines {
			return
		}
		switch {
		case k.waitProblem != "":
			ui.Column().Style(style.Gap(10), style.Padding(20, 12), style.Align(style.Start)).Children(func() {
				failBlock(k.waitProblem, act(func() {
					// loadMembers skips the detail's own entry, so retry that one directly.
					if k.waitIsSelf {
						a.refreshDetail(d)
					} else {
						a.loadMembers(d)
					}
				}))
			})
			return
		case k.loading:
			ui.Box().Style(style.Padding(20, 12)).Children(func() { spinner().Label(msg.CommonLoading()) })
			return
		}
		var empty string
		switch {
		case k.total == 0 && k.partial:
			// Loaded members have no chapters, but some members are still unaccounted for. Suppress the global no-chapters message.
			return
		case k.total == 0:
			empty = msg.DetailNoChapters()
		case k.filter == 1:
			empty = msg.DetailAllRead()
		case k.filter == 2:
			empty = msg.DetailNoDownloadedChapters()
		case k.filter == 3:
			empty = msg.DetailNoChapterBookmarks()
		default:
			empty = msg.DetailNoChapters()
		}
		ui.Text(empty).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Padding(20, 12))
	})
}

func sourcePillWidth(label string, count int) float32 {
	w := 14 + shapeText(label, style.FontSize(fontBody), 0).Width + 6 + 14 + 12
	if count > 0 {
		w += 6 + shapeText(strconv.Itoa(count), style.FontSize(fontBody), 0).Width
	}
	return w
}

// sourcePill opens the source selector: a unified list, each member's original list, and a final action to manage sources.
// count is the number of sources in the unified view. Zero hides the count for a single-source view.
func (a *app) sourcePill(d *detail, shown string, count int) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	var hovBool bool
	label := m.DetailSourcePicker(shown)
	b := glassButton(ui.ButtonBase().Key("chapter-source").Label(label).Tooltip(label).Style(
		style.Height(ctrlH), style.MaxWidth(240), style.Padding(0, 12, 0, 14), style.Gap(6),
		style.Radius(ctrlR), style.NoShrink(true), style.Align(style.Center),
	), t, d.work.view != 0)
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	face := func(animated bool) {
		var text ui.Element
		if animated {
			text = ui.Text(shown)
		} else {
			text = ui.Text(shown)
		}
		text.Style(style.FontSize(fontBody), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
		if count > 0 {
			var n ui.Element
			if animated {
				n = ui.Text(strconv.Itoa(count))
			} else {
				n = ui.Text(strconv.Itoa(count))
			}
			n.Style(style.FontSize(fontBody), style.TextColor(glassMuted()), style.FontFeatures("tnum"), style.NoShrink(true))
		}
	}
	b.Children(func() {
		face(true)
		animIcon(iconChevronsUpDown, 14, iconAnimOpts{Hovered: hov.Get, Opacity: 0.6})
	})
	glyph := func() {
		ui.Row().Style(style.Width(glyphWidth(b)), style.Padding(0, 12, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
			face(false)
			ui.Icon(iconChevronsUpDown).Style(style.Width(14), style.Height(14), style.Opacity(0.6), style.NoShrink(true))
		})
	}
	a.choiceMenuLive("chapter-source"+strconv.Itoa(d.m.id), b, style.AnchorTopEnd, m.DetailChapterSources(), popSource{glass: true, hovered: &hovBool, glyph: glyph}, func() []menuChoice {
		return a.sourceChoices(d, m)
	})
}

func (a *app) sourceChoices(d *detail, m locales.Messages) []menuChoice {
	w := d.work
	if !w.multi() {
		return nil
	}
	pick := func(id int) func() {
		return func() {
			if w.view == id {
				return
			}
			// Preserve the filter and expanded rows, but exit multi-selection because its row identities belong to the old list.
			w.view = id
			if d.picking {
				d.togglePicking()
			}
		}
	}
	v := a.chapterView(d)
	all := menuChoice{label: m.DetailAllSources(), checkable: true, on: w.view == 0, do: pick(0)}
	if w.view == 0 && !v.partial {
		all.hint = unifiedSummary(m, v)
	}
	items := []menuChoice{all}
	for k, sum := range workSheetMembers(w) {
		name := d.sourceName(sum.ID)
		if sum.ID == w.work.PrimaryMangaID {
			name = m.DetailSourcePrimary(name)
		}
		it := menuChoice{label: name, checkable: true, on: w.view == sum.ID, gap: k == 0, do: pick(sum.ID)}
		switch md := d.member(sum.ID); {
		case md == nil || md.loading && (md.err == nil || md.refreshing):
			it.hint = m.CommonLoading()
		case md.loading:
			it.hint = m.DetailSourceNotLoaded()
		default:
			it.hint = memberCount(m, md)
		}
		items = append(items, it)
	}
	return append(items, menuChoice{label: m.DetailManageSources(), icon: iconVersions, gap: true, do: func() { a.openWorkSources(d) }})
}

// memberCount counts unique recognized chapter numbers, grouping parts of the same chapter. Prefer volumes if they outnumber chapters; if neither is recognized, count entries.
func memberCount(m locales.Messages, md *detail) string {
	md.base.update([]*detail{md}, 0, nil, false)
	units, vols := map[workch.Num]bool{}, map[workch.Num]bool{}
	for _, ch := range md.chapters {
		switch h := md.base.heads[ch.id]; h.Kind {
		case workch.Regular, workch.Part:
			units[h.Num] = true
		case workch.Volume:
			vols[h.Num] = true
		}
	}
	switch {
	case len(vols) > len(units):
		return m.DetailUnifiedVolumes(len(vols))
	case len(units) > 0:
		return m.DetailUnifiedChapters(len(units))
	}
	return m.DetailSequenceEntries(len(md.chapters))
}

// lineFace snapshots the state a chapter-list row renders. Update that row when its snapshot changes.
type lineFace struct {
	ok                                       bool
	pos                                      int
	num, name, aside, full                   string
	title                                    string // Accessible chapter name; see chapterTitle.
	numWord                                  bool
	uploaded                                 int64
	pages, lastPage                          int
	estDur                                   time.Duration
	hasEst                                   bool
	read, inProgress, downloaded, bookmarked bool
	missing, next, offline, offlineWait      bool
	versions                                 int
	expanded, tail, unified                  bool
	progW, dateW                             float32
	above, below                             int // Adjacent chapter row IDs for contiguous multi-selection highlighting; zero means no neighbor.
	repID                                    int
	text, note                               string // Conflict caption and section-heading text.
	accent, wash                             style.Color
}

func (a *app) lineFace(d *detail, key lineKey, m locales.Messages, t *ui.Theme) lineFace {
	v := a.chapterView(d)
	k, ok := v.index[key]
	if !ok {
		return lineFace{}
	}
	l := &v.lines[k]
	f := lineFace{ok: true, pos: k + 2, unified: v.mode == listUnified}
	switch key.kind {
	case lineConflict:
		f.text = conflictCaption(m, l.region)
		return f
	case lineSection:
		names := make([]string, len(l.seqInfo.Members))
		for i, id := range l.seqInfo.Members {
			names[i] = d.sourceName(id)
		}
		f.text = strings.Join(names, " · ")
		f.note = sectionNote(m, l.seqInfo.Scheme, l.seqCounts)
		return f
	}
	st := a.lineState(v, l)
	ch := st.rep.ch()
	f.num, f.numWord = chapterNumText(m, l.head)
	f.name, f.full, f.title = l.name, ch.name, chapterTitle(m, l.head, l.name)
	f.uploaded, f.pages, f.lastPage = st.uploaded, st.pages, st.lastPage
	f.read, f.inProgress, f.downloaded, f.bookmarked = st.read, st.inProgress(), st.downloaded, st.bookmarked
	if !st.read {
		if est, ok := a.detailWorkChapterRemaining(d, *ch, ""); ok && est.Duration > 0 {
			f.estDur, f.hasEst = est.Duration, true
		}
	}
	f.missing, f.offline, f.offlineWait = st.missing, st.offline, st.offlineWait
	f.versions, f.expanded, f.tail, f.repID = len(l.versions), l.expanded, l.tail, ch.id
	switch {
	case key.kind == lineVersion:
		f.name = d.sourceName(l.source)
		f.aside = joinNonEmpty(" · ", ch.scanlator, ch.name)
	case l.only != 0:
		f.aside = m.DetailOnlyIn(d.sourceName(l.only))
	case l.source != 0:
		f.aside = d.sourceName(l.source)
	}
	if key.kind == lineChapter {
		f.next = key.id == v.next
		if k > 0 && v.lines[k-1].key.kind == lineChapter {
			f.above = v.lines[k-1].key.id
		}
		if k+1 < len(v.lines) && v.lines[k+1].key.kind == lineChapter {
			f.below = v.lines[k+1].key.id
		}
	}
	f.accent, _ = coverAccent(d.m, t)
	f.wash = coverWash(d.m, t)
	return f
}

func conflictCaption(m locales.Messages, r region) string {
	if r.kind != workch.Regular && r.kind != workch.Part {
		return m.DetailConflictGeneric()
	}
	n := strconv.FormatFloat(float64(r.num)/1000, 'f', -1, 64)
	if r.repeat {
		return m.DetailConflictRepeat(n)
	}
	return m.DetailConflictSources(n)
}

func sectionNote(m locales.Messages, scheme workch.Scheme, counts [2]int) string {
	var kind, count string
	switch scheme {
	case workch.Volumes:
		kind, count = m.DetailSchemeVolumes(), m.DetailUnifiedVolumes(counts[0])
	case workch.PerVolume:
		kind, count = m.DetailSchemePerSeason(), m.DetailUnifiedChapters(counts[0])
	case workch.Opaque:
		kind, count = m.DetailSchemeOpaque(), m.DetailSequenceEntries(counts[0]+counts[1])
	default:
		count = m.DetailUnifiedChapters(counts[0])
	}
	return joinNonEmpty(" · ", kind, count, m.DetailSequenceApart())
}

// chapterLineRow dispatches the row by kind. Its parent supplies the outer horizontal margins.
func (a *app) chapterLineRow(d *detail, key lineKey, now func() time.Time, compact func() bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.DynamicOn(live(func() lineFace {
		f := a.lineFace(d, key, m, ui.Untrack(c.Theme))
		if compact != nil && compact() {
			f.progW, f.dateW = a.compactChapterWidths(d, a.chapterView(d), m, now())
		} else {
			f.progW, f.dateW = chProgW, chDateW
			if a.detailHasWorkPace(d) {
				f.progW = chProgEstW
			}
		}
		return f
	}), func(f lineFace) {
		if !f.ok {
			return
		}
		ui.Untrack(func() bool {
			switch key.kind {
			case lineConflict:
				ui.Row().Style(style.Padding(8, 0, 0, chNameX), style.Height(38), style.Align(style.Center)).Children(func() {
					ui.Text(f.text).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
				})
			case lineSection:
				ui.Row().Style(style.Padding(28, 0, 8, chPadX), style.Gap(10), style.Align(style.Baseline)).Children(func() {
					ui.Text(f.text).Style(style.FontSize(fontTitle), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
					ui.Text(f.note).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
				})
			case lineVersion:
				a.versionRow(d, key, f, m, now())
			default:
				a.chapterRow(d, key, f, m, now())
			}
			return true
		})
	})
}

// groupFill gives an expanded chapter and its versions one continuous background at the same opacity as multi-selection.
func groupFill(t *ui.Theme) style.Color {
	return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.1, 0.06))
}

func (a *app) chapterRow(d *detail, key lineKey, f lineFace, m locales.Messages, now time.Time) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	prog := chapterProgressWithEst(m, f.inProgress, f.next, f.read, f.lastPage, f.pages, f.estDur, f.hasEst)
	label := m.DetailChapterRowUnread(f.full)
	if f.read || f.inProgress {
		label = m.DetailChapterRowProgress(f.full, prog)
	} else if f.hasEst && prog != "" {
		label = m.DetailChapterRowProgress(f.full, prog)
	}
	menuKey := "chapter" + strconv.Itoa(key.id)
	menuOpen := a.rowMenuOpen(menuKey)
	picked := live(func() bool { return d.picking && d.picked[key.id] })
	picking := live(func() bool { return d.picking })
	hov := ui.NewSignal(false)
	entry := entryKey(entryChapter, f.repID)

	line := ui.Row().Style(style.Grow(1)).Children(func() {
		r := accessibleListItem(label, picked).Key(key.id).Style(
			style.Grow(1), style.Height(48), style.Padding(0, chPadX), style.Gap(chGap), style.Radius(rowR), style.Align(style.Center),
			style.Dynamic(func() style.Attr {
				if picked() {
					cs := pickCorners(f.above != 0 && d.picked[f.above], f.below != 0 && d.picked[f.below])
					return style.Of(style.Radius(cs[0], cs[1], cs[2], cs[3]), style.Background(style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.16, 0.08))))
				}
				if hov.Get() || menuOpen() {
					return style.Of(style.Radius(rowR), style.Background(rowHover))
				}
				if f.expanded {
					return style.Of(style.Radius(rowR, rowR, 0, 0), style.Background(groupFill(t)))
				}
				if f.next {
					return style.Of(style.Radius(rowR), style.Background(f.wash))
				}
				return style.Of(style.Radius(rowR), style.Background(style.Transparent))
			}),
		)
		r.OnHover(hov.Set)
		r.Children(func() {
			ui.Box().Style(style.Width(chMarkW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Show(picked, func() {
					ui.Icon(iconCheck).Style(style.Width(13), style.Height(13))
				})
				ui.Show(func() bool { return !picked() && hov.Get() && !picking() }, func() {
					animIcon(iconPlay, 11, iconAnimOpts{Hovered: hov.Get, PlayOnMount: true})
				})
				ui.Show(func() bool { return !picked() && !(hov.Get() && !picking()) && !f.read }, func() {
					col := t.Text
					if f.next {
						col = f.accent
					}
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(col))
				})
			})
			num := ui.Text(f.num).Style(style.Width(chNumW), style.SingleLine(true), style.NoShrink(true), style.FontFeatures("tnum"), style.FontWeight(600))
			switch {
			case f.numWord:
				num.Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
			case f.read:
				num.Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
			default:
				num.Style(style.FontSize(fontBody))
			}
			ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Align(style.Baseline)).Children(func() {
				name := ui.Text(f.name).Style(style.FontSize(fontBody), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
				if f.read {
					name.Style(style.TextColor(style.Palette.TextMuted))
				} else {
					name.Style(style.FontWeight(500))
				}
				if f.aside != "" {
					ui.Text(f.aside).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Shrink(4), style.MinWidth(0))
				}
			})
			chapterMarks(m, f)
			p := ui.Column().Style(style.Width(f.progW), style.Gap(4), style.NoShrink(true))
			p.Children(func() {
				shown := prog
				if f.read && !f.inProgress && !f.next {
					shown = "" // The dimmed row without a dot says so, and so does the row's label.
				}
				text := ui.Text(shown).Style(style.FontSize(fontSmall), style.SingleLine(true))
				if f.next && !f.inProgress {
					text.Style(style.FontWeight(600))
				} else {
					text.Style(style.TextColor(style.Palette.TextMuted))
				}
				if f.inProgress && f.pages > 0 {
					share := min(float32(f.lastPage+1)/float32(f.pages), 1)
					barW := min(float32(96), f.progW)
					ui.Box().Style(style.Width(barW), style.Height(4), style.Radius(2), style.Background(trackColor(t))).Children(func() {
						ui.Box().Style(style.Width(barW*share), style.Height(4), style.Radius(2), style.Background(t.Text))
					})
				}
			})
			if f.missing {
				ui.Text(m.DetailChapterMissing()).Label(m.DetailChapterMissingHint()).Tooltip(m.DetailChapterMissingHint()).Style(
					style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(f.dateW), style.TextAlign(style.End), style.SingleLine(true), style.NoShrink(true),
				)
			} else {
				ui.Text(chapterDate(m, f.uploaded, now)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(f.dateW), style.TextAlign(style.End), style.SingleLine(true), style.NoShrink(true))
			}
			if f.unified {
				ui.Box().Style(style.Width(chVerW), style.NoShrink(true), style.Align(style.End)).Children(func() {
					if f.versions > 1 {
						a.versionsButton(d, key, f, m, t)
					}
				})
			}
		})
		r.OnClick(act(func() {
			if d.picking {
				d.pick(a.chapterView(d), key.id, c.Modifiers()&ui.Shift != 0)
				return
			}
			if loc, ok := a.lineRep(d, key); ok && a.conn != nil {
				a.openChapter(loc.d, loc.i, entryKey(entryChapter, loc.ch().id))
			}
		}))
		a.entryAt(entry, r, rowR)
		a.rowMenu(r, menuKey, m.CommonItemActions(f.full), func() []menuItem {
			// A disconnected view, such as a component-lab fixture, has no server actions.
			if d.picking || a.conn == nil {
				return nil
			}
			return a.lineMenuItems(d, key, m)
		})
	})
	rise(line, d.opened, 3*riseStep+time.Duration(min(f.pos, 10))*20*time.Millisecond, 10)
}

// chapterMarks reserves separate icon slots for the local copy, server download, and bookmark so even empty slots stay aligned.
func chapterMarks(m locales.Messages, f lineFace) {
	ui.Box().Style(style.Width(chIconW), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
		switch {
		case f.offline:
			ui.Icon(iconOffline).Label(m.DetailStoredLocally()).Style(style.Width(14), style.Height(14), style.Opacity(0.6))
		case f.offlineWait:
			spinner().Label(m.DetailSavingLocally()).Style(style.Width(13), style.Height(13))
		}
	})
	ui.Box().Style(style.Width(chIconW), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
		if f.downloaded {
			ui.Icon(iconDownloaded).Label(m.DetailDownloaded()).Style(style.Width(14), style.Height(14), style.Opacity(0.6))
		}
	})
	ui.Box().Style(style.Width(chIconW), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
		if f.bookmarked {
			ui.Icon(iconBookmark).Label(m.DetailChapterBookmarked()).Style(style.Width(14), style.Height(14))
		}
	})
}

// versionsButton toggles multiple versions of a chapter independently of the main row's click action.
func (a *app) versionsButton(d *detail, key lineKey, f lineFace, m locales.Messages, t *ui.Theme) {
	name := f.title
	label := m.DetailVersionsShow(name, f.versions)
	icon := iconChevronDown
	if f.expanded {
		label, icon = m.DetailVersionsHide(name, f.versions), iconUp
	}
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key("versions").Label(label).Tooltip(label).Checked(f.expanded).Style(
		style.Height(verH), style.Padding(0, 8), style.Gap(4), style.Radius(verH/2), style.Align(style.Center), style.NoShrink(true),
	)
	// Keep the background clear at rest, like the date column. Hover and press reveal the hit area without adding a solid pill to every row.
	stateFill(b, style.RGBA(0, 0, 0, 0), fillColor(t), navSelected(t))
	b.OnHover(hov.Set)
	b.Children(func() {
		animIcon(iconVersions, 13, iconAnimOpts{Hovered: hov.Get, Opacity: 0.6})
		ui.Text(strconv.Itoa(f.versions)).Style(style.FontSize(fontSmall), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted))
		animIcon(icon, 12, iconAnimOpts{Hovered: hov.Get, Opacity: 0.6})
	})
	b.OnClick(act(func() {
		w := d.work
		if w.expanded == nil {
			w.expanded = map[int]bool{}
		}
		w.expanded[key.id] = !w.expanded[key.id]
	}))
}

// versionRow shows the source, scanlator and original title, progress, status, and date. Opening and context actions target that exact version.
func (a *app) versionRow(d *detail, key lineKey, f lineFace, m locales.Messages, now time.Time) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	state := chapterProgressWithEst(m, f.inProgress, false, f.read, f.lastPage, f.pages, f.estDur, f.hasEst)
	label := joinNonEmpty(" · ", f.name, f.aside, state)
	menuKey := "version" + strconv.Itoa(key.id)
	menuOpen := a.rowMenuOpen(menuKey)
	hov := ui.NewSignal(false)
	bottom := float32(0)
	if f.tail {
		bottom = rowR
	}
	ui.Row().Style(style.Grow(1)).Children(func() {
		ui.Row().Style(style.Grow(1), style.Padding(0, 4, 4*b2f(f.tail), 4), style.Radius(0, 0, bottom, bottom), style.Background(groupFill(t))).Children(func() {
			r := accessibleListItem(label).Key(key.id).Style(
				style.Grow(1), style.Height(36), style.Padding(0, chPadX-4, 0, chNameX-4), style.Gap(chGap), style.Radius(rowR-4), style.Align(style.Center),
				style.Background(func() style.Color {
					if hov.Get() || menuOpen() {
						return rowHover
					}
					return style.Transparent
				}),
			)
			r.OnHover(hov.Set)
			r.Children(func() {
				ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Align(style.Baseline)).Children(func() {
					ui.Text(f.name).Style(style.FontSize(fontBody), style.SingleLine(true), style.NoShrink(true))
					ui.Text(f.aside).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
				})
				pages := ""
				if f.pages > 0 {
					pages = m.DetailVersionPages(f.pages)
				}
				ui.Text(pages).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(3*chIconW+2*chGap), style.SingleLine(true), style.NoShrink(true))
				ui.Text(state).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(f.progW), style.SingleLine(true), style.NoShrink(true))
				ui.Text(chapterDate(m, f.uploaded, now)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(f.dateW), style.TextAlign(style.End), style.SingleLine(true), style.NoShrink(true))
				ui.Row().Style(style.Width(chVerW), style.Justify(style.End), style.NoShrink(true)).Children(func() { chapterMarks(m, f) })
			})
			r.OnClick(act(func() {
				if d.picking || a.conn == nil {
					return
				}
				if loc, ok := a.chapterAt(d, key.id); ok {
					a.openChapter(loc.d, loc.i, entryKey(entryChapter, key.id))
				}
			}))
			a.entryAt(entryKey(entryChapter, key.id), r, rowR-4)
			a.rowMenu(r, menuKey, m.CommonItemActions(f.aside), func() []menuItem {
				if loc, ok := a.chapterAt(d, key.id); ok && !d.picking && a.conn != nil {
					return a.chapterMenuItems(loc.d, loc.ch().id, m)
				}
				return nil
			})
		})
	})
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func (a *app) detailFooter(d *detail, now time.Time) {
	c := ui.Current()
	m := locales.In(c.Locale())
	text := live(func() string {
		latest := int64(0)
		for _, all := range a.chapterView(d).all {
			for _, l := range all {
				for _, loc := range l.versions {
					latest = max(latest, loc.ch().uploaded)
				}
			}
		}
		hint := ""
		if d.picking {
			hint = m.DetailFooterSelectHint()
		}
		switch {
		case latest > 0 && hint != "":
			return m.DetailRecentlyUpdated(chapterDate(m, latest, now), hint)
		case latest > 0:
			return m.DetailUpdatedOn(chapterDate(m, latest, now))
		}
		return hint
	})
	ui.Text(text).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Dynamic(func() style.Attr {
		epoch.Get()
		bottom := float32(56)
		if d.picking {
			bottom = 100 // Leave room for the bottom multi-selection action bar.
		}
		return style.Padding(a.pagePad(18, 32, bottom, 12))
	}))
}

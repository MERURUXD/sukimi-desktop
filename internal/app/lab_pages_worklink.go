package app

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Preview linked sources, same-title candidates for a single source, cross-source search, and the add-to-library name match panel.
// Build fictional works with production renderers. The host does not hold them in its library, so actions do not write to the server.
type labWorkLinkData struct {
	multi, single, search *detail
	same                  *libraryAddition

	// unlink is a second detail for the same multi-source work, showing confirmation for removing the preferred entry or dissolving the group.
	unlink    *detail
	unlinkIdx int // 0 for unlinking the preferred entry, 1 for dissolving the group.
}

const labWorkLinkBaseID = 993001

func (l *labState) workLinkData() *labWorkLinkData {
	if l.workLinks != nil {
		return l.workLinks
	}
	a := l.host
	ref := func(k int, title, source string, total int) *manga {
		// Give the fixture a cover path so the source row can reuse its bitmap when rebuilt from the member summary.
		m := &manga{id: labWorkLinkBaseID + k, title: title, sourceName: source, total: total, path: "/lab/work/" + strconv.Itoa(k), requested: true,
			hue: labChartWorks[k%len(labChartWorks)].hue, sat: 0.6, tinted: true, image: l.sampleCovers[k%len(l.sampleCovers)]}
		if a.strays == nil {
			a.strays = map[int]*manga{}
		}
		a.strays[m.id] = m
		return m
	}
	sum := func(m *manga, unread int) backend.Manga {
		return backend.Manga{ID: m.id, Title: m.title, SourceName: m.sourceName, Cover: m.path, Chapters: m.total, Unread: unread}
	}
	ld := &labWorkLinkData{}

	// Keep the fixture date independent of the test clock and current day.
	now := time.Date(2026, 11, 28, 20, 0, 0, 0, time.Local).Unix()
	read := func(upTo int) func(int, *chapter) {
		return func(n int, c *chapter) {
			c.read = n <= upTo
			if n == upTo {
				c.lastReadAt = now - 3600
			}
		}
	}

	// Of three sources, the first is preferred and the second is being read. All have chapters to show progress and coverage differences:
	// the preferred source is complete, the current one lacks eight chapters, and the full-color version reaches chapter 40 without any reads.
	sea, sky, moon := ref(0, "星海旅团", "青空漫画", 96), ref(1, "星海旅團", "竹林书屋", 88), ref(2, "星海旅团（全彩版）", "月見書房", 40)
	ld.multi = &detail{m: sky, chapters: labChapters(sky.id, labNumbered("第%03d話", 1, 88), now, read(84))}
	ld.multi.work = &workDetail{supported: true, checked: true, others: map[int]*detail{}, linked: map[int]bool{},
		work: backend.Work{ID: 1, PrimaryMangaID: sea.id, MangaIDs: []int{sea.id, sky.id, moon.id}}}
	ld.multi.work.members = []backend.Manga{sum(sea, 12), sum(sky, 4), sum(moon, 40)}
	ld.multi.work.others[sea.id] = &detail{m: sea, chapters: labChapters(sea.id, labNamed("第%d话 %s", 1, 96), now, read(84))}
	ld.multi.work.others[moon.id] = &detail{m: moon, chapters: labChapters(moon.id, labNumbered("第%d話", 1, 40), now, nil)}
	ld.unlink = &detail{m: sky, chapters: ld.multi.chapters}
	ld.unlink.work = &workDetail{supported: true, checked: true, others: ld.multi.work.others, linked: map[int]bool{},
		work: ld.multi.work.work, members: ld.multi.work.members, mode: workSheetUnlink, unlinkID: sea.id, unlinkPick: sky.id}

	// The single-source example has a matching library title in the alternate Chinese script.
	rain := ref(3, "雨夜邮差", "青空漫画", 52)
	ld.single = &detail{m: rain, source: rain.sourceName, chapters: labChapters(rain.id, labNamed("第%d话 %s", 1, 52), now, read(20))}
	ld.single.work = &workDetail{supported: true, checked: true, others: map[int]*detail{}, linked: map[int]bool{}}

	// Cross-source search ranks exact titles first, groups the rest by source, and includes one new link and one failed source.
	ld.search = &detail{m: rain, source: rain.sourceName}
	found := []*manga{ref(4, "雨夜郵差", "竹林书屋", 50), ref(5, "雨夜邮差！", "MangaHarbor", 0), ref(6, "雨夜邮差 外传", "竹林书屋", 6), ref(7, "雨夜的邮差先生", "竹林书屋", 0)}
	ld.search.work = &workDetail{supported: true, checked: true, others: map[int]*detail{}, linked: map[int]bool{found[1].id: true}}
	ld.search.work.link = &workLinkSearch{q: rain.title, spellings: []string{rain.title, "雨夜郵差"}, currentID: "1", hits: []*searchHit{
		{src: source{id: "2", name: "竹林书屋"}, state: searchOK, items: []*manga{found[0], found[2], found[3]}, inLib: map[int]bool{found[0].id: true}},
		{src: source{id: "3", name: "MangaHarbor"}, state: searchOK, items: []*manga{found[1]}, inLib: map[int]bool{}},
		{src: source{id: "5", name: "月見書房"}, state: searchFail, inLib: map[int]bool{}},
		{src: source{id: "1", name: "青空漫画"}, state: searchNone, inLib: map[int]bool{}},
	}}

	// Adding this work meets a matching library title in the alternate Chinese script.
	fresh := ref(8, "鐘樓之海", "竹林书屋", 30)
	ld.same = &libraryAddition{target: fresh, phase: libraryAddConfirm, matches: []*manga{ref(9, "钟楼之海", "青空漫画", 64)}, works: true}
	ld.same.pick = ld.same.matches[0].id

	l.workLinks = ld
	return ld
}

func (l *labState) workLinkSpecimens() {
	c := ui.Current()
	m := locales.In(c.Locale())
	a, ld := l.host, l.workLinkData()
	panel := func(body func()) {
		ui.Column().Style(s.Width(460), s.AlignSelf(s.Start), s.Gap(8)).Children(body)
	}
	l.labSpecimen(m.LabWorkSourcesMulti(), "workSourcesView · workSourceRow", func() {
		panel(func() { a.workSourcesView(ld.multi, m) })
	})
	l.labSpecimen(m.LabWorkSourcesSingle(), "workSourceRow · workCandidateRow · workAddRow", func() {
		d := ld.single
		panel(func() {
			workList(func() {
				a.workSourceRow(d, a.workCurrentSummary(d), m)
				workLinkLabel(m.WorkMaybeSame())
				a.workCandidateRow(d, ld.search.work.link.hits[0].items[0], m)
			})
			workAddRow(m.WorkSearchOtherSources(), func() { l.logEvent("Work → " + m.WorkSearchOtherSources()) })
		})
	})
	l.labSpecimen(m.LabWorkLinkResults(), "workLinkResults · workLinkRowView", func() {
		panel(func() {
			ui.Dynamic(func() {
				epoch.Get()
				a.workLinkResultsView(ld.search, m)
			})
		})
	})
	l.labSpecimen(m.LabWorkUnlinkPanel(), "workSheetTitle · workUnlinkView · workDissolveView", func() {
		l.workUnlinkSpecimen(ld)
	})
	l.labSpecimen(m.LabSameTitleLink(), "sameTitleLinkBody · sameTitleChoiceRow", func() {
		t := ui.Untrack(c.Theme)
		panel(func() { a.sameTitleLinkBody(ld.same, m, t) })
	})
	l.labSpecimen(m.LabBrowseCardMarks(), "cardMarkOf · badgeCover.mark", func() { l.browseMarkCards(m) })
}

// workUnlinkSpecimen shows selection of a new preferred source before unlinking, and confirmation before dissolving a group.
// The specimen is not the host's open detail, so confirming does not write to the server. Cancel returns to the source list, where unlink can reopen confirmation.
func (l *labState) workUnlinkSpecimen(ld *labWorkLinkData) {
	c := ui.Current()
	m := locales.In(c.Locale())
	a, d := l.host, ld.unlink
	w := d.work
	confirm := func() { w.mode = [...]workSheetMode{workSheetUnlink, workSheetDissolve}[ld.unlinkIdx] }
	ui.Row().Children(func() {
		capsuleTabs(&ld.unlinkIdx, m.LabWorkUnlinkPrimary(), m.WorkDissolve()).OnChange(act(confirm))
	})
	panel := ui.Column().Style(s.Width(520), s.AlignSelf(s.Start), s.Padding(16, 12), s.Gap(12), s.Radius(sheetR))
	panelGlass(panel).Children(func() {
		sheetHead(live(func() string { return a.workSheetTitle(d, m) }), act(confirm))
		ui.DynamicOn(live(func() workSheetMode { return w.mode }), func(mode workSheetMode) {
			switch mode {
			case workSheetUnlink:
				a.workUnlinkView(d, m)
			case workSheetDissolve:
				a.workDissolveView(d, m)
			default:
				a.workSourcesView(d, m)
			}
		})
	})
}

// browseMarkCards previews library, linked, and unmarked states for browse and search cards. Linked means this entry is outside the library
// but another source of the same work is in it. Reuse coverCard rendering without pointer input.
func (l *labState) browseMarkCards(m locales.Messages) {
	tk := kitTokens()
	cards := []struct {
		title string
		mark  cardMark
	}{
		{"雨夜邮差", cardMark{inLib: true}},
		{"雨夜郵差", cardMark{work: "雨夜邮差"}},
		{"雨夜的邮差先生", cardMark{}},
	}
	ui.Row().Style(s.Gap(16), s.Align(s.Start)).Children(func() {
		for i, cd := range cards {
			ui.Column().Key("lab-browse-mark-"+strconv.Itoa(i)).Style(s.Width(148), s.Gap(8)).Children(func() {
				cover := ui.Box().Style(s.AspectRatio(3.0/4), s.Radius(coverR), s.Overflow(s.Clip), s.Background(tk.SurfaceSubtle))
				cover.Children(func() {
					ui.Image(l.sampleCovers[i%len(l.sampleCovers)]).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
					switch {
					case cd.mark.inLib:
						l.badgesOn(cover, i).mark(m.BrowseInLibrary(), "", iconCheck)
					case cd.mark.work != "":
						l.badgesOn(cover, i).mark(m.WorkLinked(), m.BrowseLinkedWork(cd.mark.work), iconVersions)
					}
				})
				ui.Text(cd.title).Style(s.FontSize(fontBody), s.FontWeight(500), s.SingleLine(true))
				if cd.mark.work != "" {
					ui.Text(m.BrowseLinkedWork(cd.mark.work)).Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted), s.Wrap(true), s.MaxLines(2))
				}
			})
		}
	})
}

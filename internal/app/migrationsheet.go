package app

import (
	"fmt"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Store only the sheet's UI state here. a.migration owns execution and can keep running after dismissal; reopening displays its current state.
type migrationSheet struct {
	open    bool
	from    *manga
	to      *manga
	fixed   bool
	query   string
	allLang bool
	options migrationOptions
}

func (a *app) openMigration(from *manga) {
	if from == nil {
		return
	}
	if m := a.migration; m != nil && m.pair.from == from.id && m.phase != migrationLoading {
		a.migSheet = &migrationSheet{open: true, from: from, to: a.migrationTarget(m), options: m.options}
		return
	}
	a.cancelMigration()
	a.migSheet = &migrationSheet{open: true, from: from, query: from.title, options: defaultMigrationOptions()}
	a.searchMigration(from, from.title, false)
}

func (a *app) openMigrationTo(from, to *manga) {
	if from == nil || to == nil {
		return
	}
	a.cancelLibraryAdd()
	a.cancelMigrationSearch()
	a.migSheet = &migrationSheet{open: true, from: from, to: to, fixed: true, options: defaultMigrationOptions()}
	if a.prepareMigration(from.id, to.id) == nil && !a.migrationActive() {
		a.say(a.messages().MigrationUiNeedConnection())
	}
}

func (a *app) migrationTarget(m *migrationState) *manga {
	if t := a.mangaByID(m.pair.to); t != nil {
		return t
	}
	t := a.mangaRef(m.pair.to, m.preview.to.Title, "")
	if s := m.preview.to.SourceName; s != "" && t.sourceName == "" {
		t.sourceName = s
	}
	return t
}

func (a *app) pickMigrationTarget(s *migrationSheet, to *manga) {
	if a.prepareMigration(s.from.id, to.id) == nil {
		a.say(a.messages().MigrationUiAlreadyRunning())
		return
	}
	s.to, s.options = to, defaultMigrationOptions()
}

func (a *app) closeMigrationSheet() {
	if a.migSheet == nil {
		return
	}
	a.migSheet = nil
	a.cancelMigrationSearch()
	if m := a.migration; m != nil && m.phase != migrationRunning && m.phase != migrationFailed && m.phase != migrationDone {
		a.cancelMigration()
	}
}

// migrationSheetView mounts a dialog per sheet and lets each section rebuild from the content it displays.
// Rebuilding the whole dialog on state changes would lose text focus, scroll position, and mounted option controls.
func (a *app) migrationSheetView() {
	c := ui.Current()
	ui.DynamicOn(live(func() *migrationSheet { return a.migSheet }), func(s *migrationSheet) {
		if s == nil {
			return
		}
		t := ui.Untrack(c.Theme)
		ui.Watch(live(func() bool { return s.open }), func(open, was bool) {
			if was && !open && a.migSheet == s {
				a.closeMigrationSheet()
				touch()
			}
		})
		openDialog(&s.open, func(backdrop, panel ui.Element) {
			ui.Shortcut(nsfwRevealMods, nsfwRevealKey, act(a.toggleNSFWReveal))
			sheetEnter(backdrop, panel, sheetDim(t))
			formGlass(panel.Style(style.Width(600), style.MaxHeight(sheetMaxHeightFunc(c.Size(), 760, 320)), style.Padding(20, 12, 20, 12), style.Radius(sheetR))).Label(locales.In(c.Locale()).MigrationUiTitle())
			ui.DynamicOn(live(func() bool {
				return s.to != nil && !s.fixed && (a.migration == nil || a.migration.phase != migrationRunning && a.migration.phase != migrationDone)
			}), func(canBack bool) { a.migrationHead(s, canBack) })
			ui.DynamicOn(live(func() *manga { return s.to }), func(to *manga) {
				if to == nil {
					a.migrationCandidates(s)
					return
				}
				ui.DynamicOn(live(func() string { return a.migrationPreviewKey(s) }), func(string) {
					if s.to != nil {
						a.migrationPreviewView(s)
					}
				})
			})
		})
	})
}

func (a *app) migrationHead(s *migrationSheet, canBack bool) {
	c := ui.Current()
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(0, 8)).Children(func() {
		if canBack {
			sheetBackButton("mig-back", locales.In(c.Locale()).MigrationUiChooseDifferent(), act(func() {
				a.cancelMigration()
				s.to = nil
				if a.migrationSearch == nil {
					a.searchMigration(s.from, s.query, s.allLang)
				}
			}))
		}
		ui.Text(locales.In(c.Locale()).MigrationUiTitle()).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		sheetCloseButton("sheet-close", locales.In(c.Locale()).MigrationUiClosePanel(), act(a.closeMigrationSheet))
	})
}

// migrationPreviewKey describes the preview contents. Checkboxes bind their state separately and do not affect this key.
func (a *app) migrationPreviewKey(s *migrationSheet) string {
	m := a.migration
	if s.to == nil || m == nil || m.pair != (migrationPair{s.from.id, s.to.id}) {
		return ""
	}
	return fmt.Sprintf("%p %v %v %d %t %d", m, m.phase, m.preview.to.ID, len(m.preview.to.Chapters), m.refreshError != nil, len(m.warnings))
}

func migrationSearchKey(ms *migrationSearch) string {
	if ms == nil {
		return ""
	}
	key := fmt.Sprintf("%p %t %t", ms, ms.srcState.loading, ms.srcState.err != nil)
	for _, h := range ms.hits {
		key += fmt.Sprintf(" %d/%d", h.state, len(h.items))
	}
	return key
}

func (a *app) migrationCandidates(s *migrationSheet) {
	c := ui.Current()
	from := s.from
	msg := locales.In(c.Locale())
	hint := ""
	switch {
	case from.sourceName != "" && from.total > 0:
		hint = msg.MigrationUiSearchFromWithCount(from.sourceName, from.total)
	case from.sourceName != "":
		hint = msg.MigrationUiSearchFrom(from.sourceName)
	case from.total > 0:
		hint = msg.MigrationUiSearchWithCount(from.total)
	}
	if hint != "" {
		ui.Text(hint).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(panelMuted()), style.Margin(6, 8, 12, 8))
	}
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(0, 8), style.Margin(0, 0, 10, 0)).Children(func() {
		row, in := kitTextInput(&s.query, kitInputOpts{Icon: iconSearch, Label: msg.MigrationUiSearchOtherSources()})
		row.Style(style.Grow(1))
		in.OnSubmit(act(func() { a.searchMigration(from, s.query, s.allLang) }))
		ui.DynamicOn(live(func() bool { return s.allLang }), func(all bool) {
			filterChip(msg.MigrationUiIncludeLanguages(), chipIs(all), chipOpts{}).Style(style.NoShrink(true)).OnClick(act(func() {
				s.allLang = !s.allLang
				a.searchMigration(from, s.query, s.allLang)
			}))
		})
	})
	// Held open so the panel does not jump from a spinner to a list.
	size := c.Size()
	ui.Column().Style(style.Shrink(1), style.MinHeight(func() float32 { return min(max(size.Get().Height-360, 120), 280) })).Children(func() {
		ui.DynamicOn(live(func() string { return migrationSearchKey(a.migrationSearch) }), func(string) { a.migrationResults(s) })
	})
}

func (a *app) migrationResults(s *migrationSheet) {
	c := ui.Current()
	from := s.from
	msg := locales.In(c.Locale())
	ms := a.migrationSearch
	switch {
	case ms == nil:
		return
	case ms.srcState.err != nil:
		ui.Column().Style(style.Padding(0, 8)).Children(func() {
			problemLine(ms.srcState.err(msg), act(func() { a.searchMigration(from, s.query, s.allLang) }))
		})
		return
	case ms.srcState.loading:
		ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			spinner()
		})
		return
	}
	none := 0
	for _, h := range ms.hits {
		if h.state == searchNone {
			none++
		}
	}
	// Nothing to choose from says so where the choices would be.
	if none == len(ms.hits) {
		text := msg.MigrationUiNoMatch()
		if none == 0 {
			text = msg.MigrationUiNoSources()
		}
		ui.Column().Style(style.Grow(1), style.Padding(0, 8), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			panelEmpty(text, "")
		})
		return
	}
	scrollEdge(ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), barLane(0, 12))).Children(func() {
		ui.Column().Style(style.Gap(2)).Children(func() {
			for _, h := range ms.hits {
				switch h.state {
				case searchWait:
					a.migrationSourceRow(h, msg.MigrationUiSearching(), false)
				case searchFail:
					a.migrationSourceRow(h, h.err(msg), true)
				case searchOK:
					for i, m := range h.items {
						if i == 3 {
							break // Show only the first three matches per source so long lists do not overwhelm the candidates.
						}
						a.migrationHitRow(s, h, m)
					}
				}
			}
		})
	})
	note := msg.MigrationUiPreviewHint()
	if none > 0 {
		note = msg.MigrationUiNoMatchCount(none, note)
	}
	ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.Margin(10, 8, 0, 8))
}

func (a *app) migrationSourceRow(h *searchHit, note string, failed bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msg := locales.In(c.Locale())
	ui.Row().Key("src-"+h.src.id).Style(style.Height(60), style.Padding(0, rowPadX), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(36), style.Height(48), style.Radius(miniR), style.Background(fillColor(t)), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(h.src.displayName(msg)).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			n := ui.Text(note).Style(style.FontSize(fontSmall), style.SingleLine(true))
			if failed {
				n.Style(style.TextColor(errText(t)))
			} else {
				n.Style(style.TextColor(panelMuted()))
			}
		})
		if failed {
			textButton(msg.CommonRetry(), kitButtonOpts{}).OnClick(act(func() { a.retryMigrationSearch(h) }))
		} else {
			spinner().Style(style.Width(14), style.Height(14), style.Opacity(0.6))
		}
	})
}

func (a *app) migrationHitRow(s *migrationSheet, h *searchHit, m *manga) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	msg := locales.In(c.Locale())
	meta := joinNonEmpty(" · ", h.src.displayName(msg), detailStatusLabel(msg, m.status))
	hov := ui.NewSignal(false)
	row := ui.ButtonBase().Key("hit-"+strconv.Itoa(m.id)).Label(msg.MigrationUiPreviewResult(m.title, meta)).Style(
		style.Height(60), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center),
		style.Background(func() style.Color {
			if hov.Get() {
				return fillColor(t)
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	row.Children(func() {
		a.workMiniCover(m, 36, 48)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(m.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
		})
		ui.Show(live(func() bool { return h.inLib[m.id] }), func() {
			ui.Box().Style(style.Height(22), style.Padding(0, 8), style.Radius(11), style.Align(style.Center), style.Justify(style.Center), style.Background(fillColor(t)), style.NoShrink(true)).Children(func() {
				ui.Text(locales.In(c.Locale()).MigrationUiInLibrary()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(panelMuted()))
			})
		})
	}).OnClick(act(func() { a.pickMigrationTarget(s, m) }))
}

// miniCoverNear starts loading a thumbnail shortly before its row scrolls into view.
const miniCoverNear = 240

// workMiniCover draws a thumbnail for source selection, linking, and migration. Like Browse, it follows NSFW settings for results from any source.
// These panels build every row at once, so only rows near the view ask for their cover. Asking on each update also recovers
// a request the full queue dropped and a cover trimmed from memory.
func (a *app) workMiniCover(m *manga, w, h float32) {
	box := ui.Box().Style(style.Width(w), style.Height(h), style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.Surface), style.NoShrink(true))
	if m == nil {
		return
	}
	near := box.InView(ui.InViewOptions{Margin: style.Pad(miniCoverNear)})
	box.Children(func() {
		ui.Show(live(func() bool {
			if near.Get() {
				a.wantCover(m)
			}
			return m.image != nil
		}), func() {
			img := ui.Image(live(func() ui.ImageSource { return m.image })).Fit(ui.Cover).Element
			a.nsfwImage(img, m, false).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
	})
}

func (a *app) migrationPreviewView(s *migrationSheet) {
	c := ui.Current()
	msg := locales.In(c.Locale())
	m := a.migration
	if m != nil && m.pair != (migrationPair{s.from.id, s.to.id}) {
		m = nil
	}
	if m != nil && s.to.sourceName == "" && m.preview.to.SourceName != "" {
		s.to.sourceName = m.preview.to.SourceName // A destination opened from the same-title prompt or restored state can lack a source name. Fill it from the preview.
	}
	toMeta := s.to.sourceName
	if m != nil && m.phase == migrationLoading {
		toMeta = joinNonEmpty(" · ", toMeta, msg.MigrationUiLoadingChapters())
	} else if m != nil && len(m.preview.to.Chapters) > 0 {
		toMeta = joinNonEmpty(" · ", toMeta, msg.MigrationUiChapterCount(len(m.preview.to.Chapters)))
	}
	fromMeta := s.from.sourceName
	if s.from.total > 0 {
		fromMeta = joinNonEmpty(" · ", fromMeta, msg.MigrationUiChapterCount(s.from.total))
	}
	ui.Row().Style(style.Gap(14), style.Align(style.Center), style.Padding(16, 8, 4, 8)).Children(func() {
		book := func(b *manga, meta string) {
			a.workMiniCover(b, 36, 48)
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(b.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
			})
		}
		book(s.from, fromMeta)
		ui.Icon(iconArrowRight).Style(style.Width(18), style.Height(18), style.Opacity(0.6), style.NoShrink(true))
		book(s.to, toMeta)
	})
	if m == nil {
		ui.Column().Style(style.Padding(12, 8, 0, 8)).Children(func() {
			problemLine(msg.MigrationUiPreviewFailed(), act(func() { a.pickMigrationTarget(s, s.to) }))
		})
		return
	}
	if m.phase == migrationLoading {
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(28, 8, 30, 8)).Children(func() {
			spinner().Style(style.Width(14), style.Height(14))
			ui.Text(msg.MigrationUiFetchingChapters(s.to.sourceName)).Style(style.FontSize(fontBody), style.TextColor(panelMuted()))
		})
		a.migrationFooter(s, m)
		return
	}
	p := m.preview
	// A finished migration leaves only what became of it.
	if m.phase == migrationDone {
		a.migrationFooter(s, m)
		return
	}
	// The options scroll so the actions stay on the panel in a short window. The left margin
	// leaves room for the lifted segment lens.
	lane := max(float32(0), tabsLensRoom-rowPadX)
	ui.ScrollView().Key("mig-body").Style(style.Shrink(1), style.MinHeight(0), barLane(0, 12),
		style.Margin(0, -12, 0, -lane), style.Padding(0, 12, 0, lane)).Children(func() {
		ui.Column().Children(func() {
			if p.to.ID != 0 {
				busy := m.phase == migrationRunning
				text := msg.MigrationUiMatched(p.chapters.Matched)
				if p.chapters.Matched < len(p.from.Chapters) {
					text += msg.MigrationUiUnmatchedHint()
				}
				ui.Text(text).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.Margin(10, 8, 0, 8))
				o := &s.options
				type item struct {
					key   string
					label string
					on    *bool
				}
				var items []item
				// For a backend that copies everything, replace those options with an explanatory note.
				all := a.conn.MigratesAll()
				serverMarks := p.serverMarks
				if n := len(p.chapters.Read); n > 0 && !all {
					items = append(items, item{"read", msg.MigrationUiReadCount(n), &o.read})
				}
				if n := len(p.chapters.Bookmarked); n > 0 && !all {
					items = append(items, item{"bookmarks", msg.MigrationUiBookmarkCount(n), &o.bookmarks})
				}
				// Do not offer the shelved category as an option; migration preserves it, as in the web app.
				if n := len(p.categories); n > 0 && !all {
					items = append(items, item{"categories", msg.MigrationUiCategoryCount(n), &o.categories})
				}
				if p.tracks > 0 && !all {
					items = append(items, item{"tracks", msg.MigrationUiTrackCount(p.tracks), &o.tracks})
				}
				if p.later && !serverMarks {
					items = append(items, item{"later", msg.MigrationUiReadLater(), &o.later})
				}
				if p.favorite && !serverMarks {
					items = append(items, item{"favorite", msg.MigrationUiFavorite(), &o.favorite})
				}
				group := func(title string, body func()) {
					ui.Column().Style(style.Gap(8), style.Padding(16, 8, 0, 8)).Children(func() {
						ui.Text(title).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(panelMuted()))
						body()
					})
				}
				if len(items) > 0 || all {
					group(msg.MigrationUiTransfer(), func() {
						if all {
							note := msg.MigrationUiServerTransfersCore()
							if serverMarks {
								note = msg.MigrationUiServerTransfersAll()
							}
							ui.Text(note).Style(style.FontSize(fontBody), style.TextColor(panelMuted()))
						}
						if len(items) == 0 {
							return
						}
						ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
							for _, it := range items {
								it := it
								ui.DynamicOn(live(func() bool { return *it.on }), func(on bool) {
									filterChip(it.label, chipIs(on), chipOpts{}).Key(it.key).Disabled(busy).OnClick(act(func() {
										if !busy {
											*it.on = !*it.on
										}
									}))
								})
							}
						})
					})
				}
				group(msg.MigrationUiOriginal(), func() {
					keep := 0
					if o.keepOld {
						keep = 1
					}
					capsuleTabsWith(&keep, capsuleTabsOpts{Size: sizeSM}, msg.MigrationUiRemove(), msg.MigrationUiKeepBoth()).
						Label(msg.MigrationUiOriginal()).Style(style.AlignSelf(style.Start)).Disabled(live(func() bool { return busy }))
					ui.Watch(live(func() int { return keep }), func(idx, _ int) {
						if busy {
							return
						}
						want := idx == 1
						if o.keepOld != want {
							o.keepOld = want
							if o.keepOld {
								o.deleteDownloads = false
							}
							touch()
						}
					})
					ui.Show(live(func() bool {
						return len(p.downloaded) > 0 && !o.keepOld && !all
					}), func() {
						label := msg.MigrationUiDeleteDownloads(len(p.downloaded))
						// Align the checkbox with the group heading; the hover background extends farther left.
						checkRow("mig-dl", label, "",
							live(func() bool { return o.deleteDownloads }),
							live(func() bool { return busy }),
							act(func() {
								if busy {
									return
								}
								o.deleteDownloads = !o.deleteDownloads
							}),
							nil,
						).Style(style.Margin(0, -rowPadX))
					})
				})
			}
		})
	})
	a.migrationFooter(s, m)
}

func (a *app) migrationFooter(s *migrationSheet, m *migrationState) {
	c := ui.Current()
	msg := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	switch m.phase {
	case migrationRunning:
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(18, 8, 0, 8)).Children(func() {
			spinner().Style(style.Width(14), style.Height(14))
			ui.Text(live(func() string {
				step := msg.MigrationUiInProgress()
				if m.step != nil {
					step = m.step(msg)
				}
				return step + "…"
			})).Style(style.FontSize(fontBody), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			ui.Text(msg.MigrationUiKeepsRunning()).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.NoShrink(true))
		})
	case migrationDone:
		ui.Column().Style(style.Gap(6), style.Padding(18, 8, 0, 8)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Icon(iconCheck).Style(style.Width(14), style.Height(14))
				done := msg.MigrationUiDone()
				if m.options.keepOld {
					done = msg.MigrationUiCopied(s.to.sourceName)
				}
				ui.Text(done).Style(style.FontSize(fontBody), style.FontWeight(600))
			})
			for _, w := range m.warnings {
				ui.Text(w(msg)).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(panelMuted()))
			}
		})
	case migrationFailed:
		ui.Column().Style(style.Gap(4), style.Padding(18, 8, 0, 8)).Children(func() {
			ui.Text(m.message(msg)).Style(style.FontSize(fontBody), style.TextColor(errText(t)))
			hint := msg.MigrationUiResumeHint()
			if m.refreshError != nil {
				hint = msg.MigrationUiVerifyHint()
			}
			ui.Text(hint).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(panelMuted()))
			for _, w := range m.warnings {
				ui.Text(w(msg)).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()))
			}
		})
	case migrationReady:
		ui.Show(live(func() bool { return m.message != nil }), func() {
			ui.Text(live(func() string {
				if m.message == nil {
					return ""
				}
				return m.message(msg)
			})).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.Margin(18, 8, 0, 8))
		})
	}
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(18, 8, 0, 8)).Children(func() {
		ui.Spacer()
		running := m.phase == migrationRunning
		if m.phase != migrationDone {
			quietButton(msg.CommonCancel(), sizeMD).Disabled(live(func() bool { return running })).OnClick(act(a.closeMigrationSheet))
		}
		label := live(func() string {
			switch m.phase {
			case migrationRunning:
				return msg.MigrationUiWorking()
			case migrationDone:
				return msg.MigrationUiOpenTarget()
			case migrationFailed:
				if m.refreshError != nil {
					return msg.MigrationUiReloadResult()
				}
				return msg.CommonRetry()
			default:
				return msg.MigrationUiStart()
			}
		})
		off := live(func() bool { return m.phase == migrationLoading || m.phase == migrationRunning })
		accent, on := coverAccent(s.to, t)
		b := ui.ButtonBase().Key("mig-go").Label(label).Disabled(off).Style(
			style.Height(36), style.Padding(0, 20), style.Gap(8), style.Radius(18),
			style.Opacity(func() float32 {
				if off() {
					return 0.45
				}
				return 1
			}),
		)
		b.Children(func() {
			ui.Show(live(func() bool { return m.phase == migrationRunning }), func() {
				spinnerColored(on).Style(style.Width(14), style.Height(14))
			})
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on), style.SingleLine(true))
		})
		solidFace(b, accent, 18)
		b.OnClick(act(func() {
			switch m.phase {
			case migrationDone:
				to := s.to
				a.closeMigrationSheet()
				a.migration = nil
				a.openDetailFrom(to, a.section)
			case migrationFailed:
				if m.refreshError != nil {
					a.refreshMigration(m)
					return
				}
				a.pickMigrationTarget(s, s.to)
			default:
				a.confirmMigration(m, s.options)
			}
		}))
	})
}

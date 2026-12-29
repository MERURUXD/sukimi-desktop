package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

// batchMigrationSettings lists library sources under Sources & extensions, where whole-source migration starts.
func (a *app) batchMigrationSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())

	ui.Dynamic(func() {
		epoch.Get()
		sources := a.librarySources()
		held := a.batchMig
		// Keep a running or retained batch accessible even after its source has no titles left in the library.
		if held != nil && (held.running() || held.keep) && !slices.ContainsFunc(sources, func(s librarySource) bool { return s.id == held.fromID }) {
			sources = append(sources, librarySource{id: held.fromID, name: held.fromName})
		}
		if len(sources) == 0 {
			return
		}
		installed := map[string]bool{}
		if b := a.browse; b != nil && b.srcState.loaded {
			for _, s := range b.sources {
				installed[s.id] = true
			}
		}
		// Do not start another source while the current batch is still searching or migrating.
		busy := a.migrationActive() || a.libraryWriting || held.busy()
		settingsSection(m.MigrationBatchTitle(), m.MigrationBatchHint(), func() {
			for _, s := range sources {
				name := s.name
				if name == "" {
					name = s.id
				}
				sub := m.MigrationBatchCount(s.count)
				if a.browse != nil && a.browse.srcState.loaded && !installed[s.id] {
					sub = m.MigrationBatchCountMissing(s.count)
				}
				src := s
				open := func() { a.openBatchMigration(src) }
				// A dismissed batch can be reopened to see its progress or results.
				if held != nil && held.fromID == src.id && !held.open && (held.running() || held.keep) {
					settingsLink("batch-open-"+src.id, name, sub, m.MigrationBatchShow(), open).Label(m.MigrationBatchShowFull(name))
					continue
				}
				settingsLink("batch-open-"+src.id, name, sub, "", open).Label(m.MigrationBatchStart(name)).Disabled(busy)
			}
		})
	})
}

func (a *app) batchMigrationView() {
	ui.DynamicOn(live(func() *batchMigration { return a.batchMig }), func(b *batchMigration) {
		if b == nil {
			return
		}
		c := ui.Current()
		t := ui.Untrack(c.Theme)
		m := locales.In(c.Locale())
		ui.Watch(live(func() bool { return b.open }), func(open, _ bool) {
			if open || a.batchMig != b {
				return
			}
			// live subscribes to epoch. While a dismissed batch stays busy, touching again on every notification would keep waking this watcher.
			if b.busy() {
				if b.keep {
					return
				}
				b.keep = true // Escape or an outside click dismisses the panel without canceling background work or discarding its results.
				touch()
				return
			}
			if !b.keep {
				a.closeBatchMigration()
				touch()
			}
		})
		openDialog(&b.open, func(backdrop, panel ui.Element) {
			ui.Shortcut(nsfwRevealMods, nsfwRevealKey, act(a.toggleNSFWReveal))
			sheetEnter(backdrop, panel, sheetDim(t))
			formGlass(panel.Style(style.Width(640), style.MaxHeight(sheetMaxHeightFunc(c.Size(), 780, 320)), style.Padding(20, 12, 20, 12), style.Radius(sheetR))).Label(m.MigrationBatchSheetTitle(b.fromName))
			ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(0, 8)).Children(func() {
				ui.Text(m.MigrationBatchSheetTitle(b.fromName)).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				sheetCloseButton("batch-close", m.MigrationUiClosePanel(), act(a.closeBatchMigration))
			})
			// A short window has room for the list only if the controls scroll away with it.
			size := c.Size()
			ui.DynamicOn(live(func() bool { return size.Get().Height < 600 }), func(short bool) {
				if !short {
					a.batchControls(b)
				}
				a.batchList(b, short)
			})
			a.batchFooter(b)
		})
	})
}

// batchList scrolls the works of a batch, led by its controls in a short window.
func (a *app) batchList(b *batchMigration, controls bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	scrollEdge(ui.ScrollView().Key("batch-list").Style(style.Shrink(1), style.MinHeight(0), barLane(8, 12))).Children(func() {
		if controls {
			a.batchControls(b)
		}
		ui.Show(live(func() bool { return b.phase == batchChoose && b.target == "" && len(b.targets) > 0 }), func() {
			settingHint(m.MigrationBatchTargetHint()).Style(style.Padding(12, 8, 4, 8))
		})
		// Rebuild only when the ordered membership of either group changes. Progress updates or expanding a row should not reset scrolling.
		groupKey := live(func() string {
			pick, rest := b.grouped()
			var sb strings.Builder
			for _, it := range pick {
				sb.WriteString(strconv.Itoa(it.from.id))
				sb.WriteByte(',')
			}
			sb.WriteByte('|')
			for _, it := range rest {
				sb.WriteString(strconv.Itoa(it.from.id))
				sb.WriteByte(',')
			}
			return sb.String()
		})
		ui.DynamicOn(groupKey, func(string) {
			pick, rest := b.grouped()
			if len(pick) > 0 {
				navGroup(t, m.MigrationBatchPickGroup(len(pick))).Style(style.Padding(4, 8, 4, 8))
				for _, it := range pick {
					a.batchRow(b, it)
				}
				navGroup(t, m.MigrationBatchRestGroup(len(rest))).Style(style.Padding(16, 8, 4, 8))
			}
			for _, it := range rest {
				a.batchRow(b, it)
			}
		})
	})
}

func (a *app) batchControls(b *batchMigration) {
	c := ui.Current()
	m := locales.In(c.Locale())
	locked := live(func() bool { return b.running() })
	ui.Column().Style(style.Padding(0, 8), style.Margin(8, 0, 0, 0)).Children(func() {
		settingsBare(func() {
			type targetKey struct {
				errText string
				loaded  bool
				ids     string
				empty   bool
			}
			settingsDynamicOn(live(func() targetKey {
				var k targetKey
				if b.srcState.err != nil {
					k.errText = b.srcState.err(m)
				}
				k.loaded = b.srcState.loaded
				k.empty = b.target == ""
				var sb strings.Builder
				for _, s := range b.targets {
					sb.WriteString(s.id)
					sb.WriteByte('\x00')
					sb.WriteString(s.displayName(m))
					sb.WriteByte('\x01')
				}
				k.ids = sb.String()
				return k
			}), func(targetKey) {
				switch {
				case b.srcState.err != nil:
					problemLine(b.srcState.err(m), act(func() { a.loadBatchTargets(b) }))
				case !b.srcState.loaded:
					spinner().Style(style.Margin(8, 0))
				case len(b.targets) == 0:
					settingHint(m.MigrationBatchNoTargets())
				default:
					opts := make([][2]string, 0, len(b.targets)+1)
					for _, s := range b.targets {
						opts = append(opts, [2]string{s.id, s.displayName(m)})
					}
					if b.target == "" {
						opts = append([][2]string{{"", m.MigrationBatchPickTarget()}}, opts...)
					}
					a.settingPickLive("batch-target", m.MigrationBatchTarget(), "",
						func() [][2]string { return opts },
						live(func() string { return b.target }),
						locked,
						act1(a.matchBatch),
					)
				}
			})
			settingSwitchKey("batch-remove-old", m.MigrationBatchRemoveOld(), m.MigrationBatchRemoveOldHint(),
				live(func() bool { return b.removeOld }),
				locked,
				act1(func(v bool) { b.removeOld = v }),
			)
		})
	})
}

func (a *app) batchRow(b *batchMigration, it *batchItem) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	inkSec := kitTokens().InkSecondary
	m := locales.In(c.Locale())
	ui.Column().Key("batch-" + strconv.Itoa(it.from.id)).Style(style.Padding(0, 8)).Children(func() {
		ui.Row().Style(style.MinHeight(60), style.Gap(12), style.Align(style.Center)).Label(it.from.title).Children(func() {
			a.workMiniCover(it.from, 36, 48)
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(it.from.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				ui.Text(live(func() string {
					status, _ := batchStatus(m, b, it)
					return status
				})).Style(style.FontSize(fontSmall), style.SingleLine(true), style.TextColor(live(func() style.Color {
					_, failed := batchStatus(m, b, it)
					switch {
					case failed:
						return errText(t)
					case b.needsChoice(it):
						return style.Palette.Text
					default:
						return inkSec
					}
				})))
			})
			type actionKey struct {
				state   batchItemState
				running bool
				phase   batchPhase
				pinned  bool
				picking bool
			}
			ui.DynamicOn(live(func() actionKey {
				return actionKey{it.state, b.running(), b.phase, it.pinned(), it.picking}
			}), func(actionKey) {
				switch {
				case it.state == batchSearching || it.state == batchMigrating:
					spinner().Style(style.Width(14), style.Height(14), style.Opacity(0.6))
				case it.state == batchSearchFailed && !b.running():
					settingsTextButtonEnd(m.CommonRetry()).OnClick(act(func() { a.searchBatchItem(b, it) }))
				case b.phase == batchMatch || b.phase == batchDone:
					if !b.running() {
						switch it.state {
						case batchUnconfirmed:
							settingsTextButton(m.MigrationUiReloadResult()).Key("reload").OnClick(act(func() { a.retryBatchItem(it) }))
						case batchFailed:
							settingsTextButton(m.CommonRetry()).Key("retry").OnClick(act(func() { a.retryBatchItem(it) }))
						}
					}
					if !it.pinned() && (it.state == batchReady || it.state == batchSkipped || it.state == batchFailed) {
						label := m.MigrationBatchChoose()
						if it.picking {
							label = m.MigrationBatchCollapse()
						}
						settingsTextButtonEnd(label).OnClick(act(func() { it.picking = !it.picking }))
					}
				}
			})
		})
		ui.Show(live(func() bool { return it.picking && !b.running() && !it.pinned() }), func() {
			ui.Column().Style(style.Margin(0, 0, 8, 48)).Children(func() {
				ui.DynamicOn(live(func() string {
					var sb strings.Builder
					for _, h := range it.hits {
						sb.WriteString(strconv.Itoa(h.id))
						sb.WriteByte(',')
					}
					return sb.String()
				}), func(string) {
					for _, h := range it.hits {
						a.batchHitRow(it, h)
					}
				})
				ui.Show(live(func() bool { return len(it.hits) == 0 }), func() {
					settingHint(m.MigrationBatchNoHits())
				})
				settingsTextButton(m.MigrationBatchSkip()).Style(style.Margin(6, 0, 0, 0), style.AlignSelf(style.Start)).OnClick(act(func() { a.pickBatchTarget(it, nil) }))
			})
		})
	})
}

func (a *app) batchHitRow(it *batchItem, h *manga) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	row := ui.ButtonBase().Key("hit-"+strconv.Itoa(h.id)).Label(m.MigrationBatchUse(h.title)).Style(
		style.Height(52), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center),
		style.Background(func() style.Color {
			epoch.Get()
			if hov.Get() || it.to == h {
				return fillColor(t)
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	row.Children(func() {
		a.workMiniCover(h, 30, 40)
		ui.Text(h.title).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		ui.Show(live(func() bool { return it.inLib[h.id] }), func() {
			ui.Text(m.MigrationUiInLibrary()).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.NoShrink(true))
		})
	}).OnClick(act(func() { a.pickBatchTarget(it, h) }))
}

func batchStatus(m locales.Messages, b *batchMigration, it *batchItem) (string, bool) {
	to := ""
	if it.to != nil {
		to = it.to.title
	}
	switch it.state {
	case batchSearching:
		if !it.retryAt.IsZero() {
			return m.MigrationBatchThrottled(it.retryAt.Format("15:04")), false
		}
		return m.MigrationBatchSearching(), false
	case batchSearchFailed, batchFailed:
		return it.err(m), true
	case batchSkipped:
		return m.MigrationBatchSkipped(), false
	case batchQueued:
		return m.MigrationBatchQueued(to), false
	case batchMigrating:
		return m.MigrationBatchMigrating(to), false
	case batchMigrated, batchKept, batchUnconfirmed:
		var warnings []migrationText
		if it.mig != nil {
			warnings = it.mig.warnings
		}
		s := m.MigrationBatchMigrated(to)
		if it.state != batchMigrated {
			s = it.err(m)
		}
		return withWarnings(m, s, warnings), len(warnings) > 0 || it.state == batchUnconfirmed
	}
	switch {
	case b.phase == batchChoose:
		return "", false
	case it.to != nil:
		return m.MigrationBatchMatched(to), false
	case len(it.hits) == 0:
		return m.MigrationBatchNoHits(), false
	}
	return m.MigrationBatchAmbiguous(len(it.hits)), false
}

func (a *app) batchFooter(b *batchMigration) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Column().Style(style.Padding(0, 8), style.Margin(10, 0, 0, 0), style.Gap(6)).Children(func() {
		ui.DynamicOn(live(func() string {
			if b.problem == nil {
				return ""
			}
			return b.problem(m)
		}), func(msg string) {
			if msg != "" {
				problemLine(msg, nil)
			}
		})
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Grow(1))
			type footerKey struct {
				running   bool
				stopping  bool
				searching bool
				phase     batchPhase
				chosen    int
				active    bool
			}
			ui.DynamicOn(live(func() footerKey {
				return footerKey{b.running(), b.stopping, b.searching(), b.phase, b.chosen(), a.migrationActive()}
			}), func(k footerKey) {
				switch {
				case k.running:
					label := m.MigrationBatchStop()
					if k.stopping {
						label = m.MigrationBatchStopping()
					}
					quietButton(label, sizeMD).Key("batch-stop").Disabled(k.stopping).OnClick(act(a.stopBatch))
				case k.searching:
					quietButton(m.MigrationBatchStopSearch(), sizeMD).Key("batch-stop-search").OnClick(act(a.stopBatchSearch))
					batchRunButton(m.MigrationBatchRun(k.chosen), true, a.startBatch)
				case k.phase == batchMatch || k.phase == batchDone:
					batchRunButton(m.MigrationBatchRun(k.chosen), k.chosen == 0 || k.searching || k.active, a.startBatch)
				}
			})
		})
	})
}

// batchRunButton is as tall as the actions of other panels.
func batchRunButton(label string, off bool, do func()) {
	kitButton(label, kitButtonOpts{Variant: btnPrimary, Size: sizeMD, QuietOff: true, Disabled: off}).Key("batch-run").Style(style.Padding(0, 18)).OnClick(act(do))
}

func withWarnings(m locales.Messages, s string, warnings []migrationText) string {
	for _, w := range warnings {
		s += m.BrowseListSeparator() + w(m)
	}
	return s
}

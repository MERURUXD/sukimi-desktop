package main

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

// batchMigrationSettings 在「来源与扩展」里列书库里的各图源，从这里整源迁移。
func (a *app) batchMigrationSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())

	sources := a.librarySources()
	held := a.batchMig
	// 迁完了、这个图源在书库里已经没有漫画的那一批也列着，好回去看结果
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
	// 后台还在搜的那一批没收尾前不开别的图源
	busy := a.migrationActive() || a.libraryWriting || held.busy()
	settingsSection(m.MigrationBatchTitle(), m.MigrationBatchHint(), func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, s := range sources {
			name := s.name
			if name == "" {
				name = s.id
			}
			sub := m.MigrationBatchCount(s.count)
			if a.browse != nil && a.browse.srcState.loaded && !installed[s.id] {
				sub = m.MigrationBatchCountMissing(s.count)
			}
			// TODO(mygo 1.0): settingsTile no longer takes a context: give the key to the element it makes with .Key
			settingsTile().Label(name).Children(func() {
				ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
					rowText(name, sub, style.Palette.TextMuted)
					src := s
					// 迁移中或迁完关掉的那一批可以再打开看进度、结果
					if held != nil && held.fromID == s.id && !held.open && (held.running() || held.keep) {
						// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
						softButton(m.MigrationBatchShow()).Label(m.MigrationBatchShowFull(name)).OnClick(func() { a.openBatchMigration(src) })
						return
					}
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton(m.MigrationBatchStartShort()).Label(m.MigrationBatchStart(name)).Disabled(busy).OnClick(func() { a.openBatchMigration(src) })
				})
			})
		}
	})
}

func (a *app) batchMigrationView() {
	c := ui.Current()
	b := a.batchMig
	if b == nil {
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	openDialog("batch-migration", &b.open, func(backdrop, panel ui.Element) {
		sheetEnter(backdrop, panel, sheetDim(t))
		navGlass(panel.Width(640).MaxHeight(780).Padding(20, 12, 20, 12).Radius(sheetR)).Label(m.MigrationBatchSheetTitle(b.fromName))
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(0, 8)).Children(func() {
			ui.Text(m.MigrationBatchSheetTitle(b.fromName)).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			glassButton(ui.ButtonBase().Key("batch-close").Label(m.MigrationUiClosePanel()).Size(30, 30).Style(style.Radius(15), style.Align(style.Center), style.Justify(style.Center)), t, false).Style(style.NoShrink(true)).
				Children(func() { ui.Icon(iconClose).Size(12, 12) }).OnClick(a.closeBatchMigration)
		})
		a.batchControls(b)
		ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), style.Margin(8, 0, 0, 0)).Children(func() {
			pick, rest := b.grouped()
			if len(pick) > 0 {
				// TODO(mygo 1.0): navGroup no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				navGroup(t, m.MigrationBatchPickGroup(len(pick))).Padding(4, 8, 4)
				for _, it := range pick {
					a.batchRow(b, it)
				}
				// TODO(mygo 1.0): navGroup no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				navGroup(t, m.MigrationBatchRestGroup(len(rest))).Padding(16, 8, 4)
			}
			for _, it := range rest {
				a.batchRow(b, it)
			}
		})
		a.batchFooter(b)
	})
	switch {
	case b.open || a.batchMig != b:
	case b.busy():
		b.keep = true // 搜索、迁移中按 Esc 或点外面关掉的：在后台做完，留着结果
	case !b.keep:
		a.closeBatchMigration()
	}
}

func (a *app) batchControls(b *batchMigration) {
	c := ui.Current()
	m := locales.In(c.Locale())
	locked := b.running()
	ui.Column().Style(style.Padding(0, 8), style.Margin(8, 0, 0, 0)).Children(func() {
		settingsBare(func() {
			switch {
			case b.srcState.err != nil:
				problemLine(b.srcState.err(m), nil)
			case !b.srcState.loaded:
				spinner().Style(style.Margin(8, 0))
			case len(b.targets) == 0:
				settingHint(m.MigrationBatchNoTargets())
			default:
				opts := make([][2]string, 0, len(b.targets))
				for _, s := range b.targets {
					opts = append(opts, [2]string{s.id, s.name})
				}
				shown := b.target
				if shown == "" {
					opts = append([][2]string{{"", m.MigrationBatchPickTarget()}}, opts...)
				}
				a.settingPick("batch-target", m.MigrationBatchTarget(), "", opts, shown, locked, a.matchBatch)
			}
			if settingSwitchKey("batch-remove-old", m.MigrationBatchRemoveOld(), m.MigrationBatchRemoveOldHint(), b.removeOld, locked) {
				b.removeOld = !b.removeOld
			}
		})
	})
}

func (a *app) batchRow(b *batchMigration, it *batchItem) {
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
	a.wantCover(it.from)
	status, failed := batchStatus(m, b, it)
	ui.Column().Key("batch-" + strconv.Itoa(it.from.id)).Style(style.Padding(0, 8)).Children(func() {
		ui.Row().Style(style.MinHeight(60), style.Gap(12), style.Align(style.Center)).Label(it.from.title).Children(func() {
			miniCover(it.from, 36, 48)
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(it.from.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				s := ui.Text(status).Style(style.FontSize(fontSmall), style.SingleLine(true))
				switch {
				case failed:
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					s.TextColor(errText(t))
				case b.needsChoice(it):
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					s.TextColor(style.Palette.Text)
				default:
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					s.TextColor(kitTokens().InkSecondary)
				}
			})
			switch {
			case it.state == batchSearching || it.state == batchMigrating:
				spinner().Size(14, 14).Style(style.Opacity(0.6))
			case it.state == batchSearchFailed && !b.running():
				softButton(m.CommonRetry()).OnClick(func() { a.searchBatchItem(b, it) })
			case b.phase == batchMatch || b.phase == batchDone:
				if !b.running() {
					switch it.state {
					case batchUnconfirmed:
						// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
						softButton(m.MigrationUiReloadResult()).OnClick(func() { a.retryBatchItem(it) })
					case batchFailed:
						// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
						softButton(m.CommonRetry()).OnClick(func() { a.retryBatchItem(it) })
					}
				}
				if !it.pinned() && (it.state == batchReady || it.state == batchSkipped || it.state == batchFailed) {
					label := m.MigrationBatchChoose()
					if it.picking {
						label = m.MigrationBatchCollapse()
					}
					softButton(label).OnClick(func() { it.picking = !it.picking })
				}
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if it.picking && !b.running() && !it.pinned() {
			ui.Column().Style(style.Margin(0, 0, 8, 48)).Children(func() {
				for _, h := range it.hits {
					a.batchHitRow(it, h)
				}
				if len(it.hits) == 0 {
					settingHint(m.MigrationBatchNoHits())
				}
				softButton(m.MigrationBatchSkip()).Style(style.Margin(6, 0, 0, 0)).OnClick(func() { a.pickBatchTarget(it, nil) })
			})
		}
	})
}

func (a *app) batchHitRow(it *batchItem, h *manga) {
	c := ui.Current()
	t := c.Theme()
	m := locales.In(c.Locale())
	a.wantCover(h)
	row := ui.ButtonBase().Key("hit-"+strconv.Itoa(h.id)).Label(m.MigrationBatchUse(h.title)).
		Style(style.Height(52), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() || it.to == h {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(fillColor(t))
	}
	row.Children(func() {
		miniCover(h, 30, 40)
		ui.Text(h.title).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if it.inLib[h.id] {
			ui.Text(m.MigrationUiInLibrary()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		}
	}).OnClick(func() { a.pickBatchTarget(it, h) })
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
		if b.problem != nil {
			problemLine(b.problem(m), nil)
		}
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Grow(1))
			switch {
			case b.running():
				label := m.MigrationBatchStop()
				if b.stopping {
					label = m.MigrationBatchStopping()
				}
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(label).Disabled(b.stopping).OnClick(a.stopBatch)
			case b.searching():
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(m.MigrationBatchStopSearch()).OnClick(a.stopBatchSearch)
				settingsSolidButton("batch-run", m.MigrationBatchRun(b.chosen()), true, a.startBatch)
			case b.phase == batchMatch || b.phase == batchDone:
				n := b.chosen()
				settingsSolidButton("batch-run", m.MigrationBatchRun(n), n == 0 || b.searching() || a.migrationActive(), a.startBatch)
			}
		})
	})
}

func withWarnings(m locales.Messages, s string, warnings []migrationText) string {
	for _, w := range warnings {
		s += m.BrowseListSeparator() + w(m)
	}
	return s
}

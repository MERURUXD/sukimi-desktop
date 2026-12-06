package main

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

// batchMigrationSettings 在「来源与扩展」里列书库里的各图源，从这里整源迁移。
func (a *app) batchMigrationSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	t := c.Theme()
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
	settingsSection(c, m.MigrationBatchTitle(), m.MigrationBatchHint(), func() {
		for _, s := range sources {
			name := s.name
			if name == "" {
				name = s.id
			}
			sub := m.MigrationBatchCount(s.count)
			if a.browse != nil && a.browse.srcState.loaded && !installed[s.id] {
				sub = m.MigrationBatchCountMissing(s.count)
			}
			settingsTile(c.Key("batch-src-" + s.id)).Label(name).Children(func() {
				ui.Row(c).MinHeight(settingsRowMinH - 2*settingsRowPadY).Gap(8).AlignItems(ui.Center).Children(func() {
					rowText(c, name, sub, t.TextMuted)
					src := s
					// 迁移中或迁完关掉的那一批可以再打开看进度、结果
					if held != nil && held.fromID == s.id && !held.open && (held.running() || held.keep) {
						softButton(c.Key("batch-open-"+s.id), m.MigrationBatchShow()).Label(m.MigrationBatchShowFull(name)).OnClick(func() { a.openBatchMigration(src) })
						return
					}
					softButton(c.Key("batch-open-"+s.id), m.MigrationBatchStartShort()).Label(m.MigrationBatchStart(name)).Disabled(busy).OnClick(func() { a.openBatchMigration(src) })
				})
			})
		}
	})
}

func (a *app) batchMigrationView(c *ui.Context) {
	b := a.batchMig
	if b == nil {
		return
	}
	t := c.Theme()
	m := locales.In(c.Locale())
	openDialog(c, "batch-migration", &b.open, func(backdrop, panel ui.Element) {
		sheetEnter(c, backdrop, panel, sheetDim(t))
		navGlass(panel.Width(640).MaxHeight(780).Padding(20, 12, 20, 12).Radius(sheetR)).Label(m.MigrationBatchSheetTitle(b.fromName))
		ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(0, 8).Children(func() {
			ui.Text(c, m.MigrationBatchSheetTitle(b.fromName)).FontSize(fontTitle).Bold().Grow(1).MinWidth(0).SingleLine()
			glassButton(ui.ButtonBase(c.Key("batch-close")).Label(m.MigrationUiClosePanel()).Size(30, 30).Radius(15).Center(), t, false).Shrink(0).
				Children(func() { ui.Icon(c, iconClose).Size(12, 12) }).OnClick(a.closeBatchMigration)
		})
		a.batchControls(c, b)
		ui.Scroll(c).Shrink(1).MinHeight(0).Margin(8, 0, 0, 0).Children(func() {
			pick, rest := b.grouped()
			if len(pick) > 0 {
				navGroup(c.Key("batch-pick-head"), t, m.MigrationBatchPickGroup(len(pick))).Padding(4, 8, 4)
				for _, it := range pick {
					a.batchRow(c, b, it)
				}
				navGroup(c.Key("batch-rest-head"), t, m.MigrationBatchRestGroup(len(rest))).Padding(16, 8, 4)
			}
			for _, it := range rest {
				a.batchRow(c, b, it)
			}
		})
		a.batchFooter(c, b)
	})
	switch {
	case b.open || a.batchMig != b:
	case b.busy():
		b.keep = true // 搜索、迁移中按 Esc 或点外面关掉的：在后台做完，留着结果
	case !b.keep:
		a.closeBatchMigration()
	}
}

func (a *app) batchControls(c *ui.Context, b *batchMigration) {
	m := locales.In(c.Locale())
	locked := b.running()
	ui.Column(c).Padding(0, 8).Margin(8, 0, 0, 0).Children(func() {
		settingsBare(func() {
			switch {
			case b.srcState.err != nil:
				problemLine(c, b.srcState.err(m), nil)
			case !b.srcState.loaded:
				ui.Spinner(c).Margin(8, 0)
			case len(b.targets) == 0:
				settingHint(c, m.MigrationBatchNoTargets())
			default:
				opts := make([][2]string, 0, len(b.targets))
				for _, s := range b.targets {
					opts = append(opts, [2]string{s.id, s.name})
				}
				shown := b.target
				if shown == "" {
					opts = append([][2]string{{"", m.MigrationBatchPickTarget()}}, opts...)
				}
				a.settingPick(c, "batch-target", m.MigrationBatchTarget(), "", opts, shown, locked, a.matchBatch)
			}
			if settingSwitchKey(c, "batch-remove-old", m.MigrationBatchRemoveOld(), m.MigrationBatchRemoveOldHint(), b.removeOld, locked) {
				b.removeOld = !b.removeOld
			}
		})
	})
}

func (a *app) batchRow(c *ui.Context, b *batchMigration, it *batchItem) {
	t := c.Theme()
	m := locales.In(c.Locale())
	a.wantCover(it.from)
	status, failed := batchStatus(m, b, it)
	ui.Column(c.Key("batch-"+strconv.Itoa(it.from.id))).Padding(0, 8).Children(func() {
		ui.Row(c).MinHeight(60).Gap(12).AlignItems(ui.Center).Label(it.from.title).Children(func() {
			miniCover(c, it.from, 36, 48)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, it.from.title).FontSize(fontBody).FontWeight(600).SingleLine()
				s := ui.Text(c, status).FontSize(fontSmall).SingleLine()
				switch {
				case failed:
					s.TextColor(errText(t))
				case b.needsChoice(it):
					s.TextColor(t.Text)
				default:
					s.TextColor(kitTokens(c).InkSecondary)
				}
			})
			switch {
			case it.state == batchSearching || it.state == batchMigrating:
				ui.Spinner(c).Size(14, 14).Opacity(0.6)
			case it.state == batchSearchFailed && !b.running():
				softButton(c, m.CommonRetry()).OnClick(func() { a.searchBatchItem(b, it) })
			case b.phase == batchMatch || b.phase == batchDone:
				if !b.running() {
					switch it.state {
					case batchUnconfirmed:
						softButton(c.Key("reload"), m.MigrationUiReloadResult()).OnClick(func() { a.retryBatchItem(it) })
					case batchFailed:
						softButton(c.Key("retry"), m.CommonRetry()).OnClick(func() { a.retryBatchItem(it) })
					}
				}
				if !it.pinned() && (it.state == batchReady || it.state == batchSkipped || it.state == batchFailed) {
					label := m.MigrationBatchChoose()
					if it.picking {
						label = m.MigrationBatchCollapse()
					}
					softButton(c, label).OnClick(func() { it.picking = !it.picking })
				}
			}
		})
		if it.picking && !b.running() && !it.pinned() {
			ui.Column(c).Margin(0, 0, 8, 48).Children(func() {
				for _, h := range it.hits {
					a.batchHitRow(c, it, h)
				}
				if len(it.hits) == 0 {
					settingHint(c, m.MigrationBatchNoHits())
				}
				softButton(c, m.MigrationBatchSkip()).Margin(6, 0, 0, 0).OnClick(func() { a.pickBatchTarget(it, nil) })
			})
		}
	})
}

func (a *app) batchHitRow(c *ui.Context, it *batchItem, h *manga) {
	t := c.Theme()
	m := locales.In(c.Locale())
	a.wantCover(h)
	row := ui.ButtonBase(c.Key("hit-"+strconv.Itoa(h.id))).Label(m.MigrationBatchUse(h.title)).
		Height(52).Padding(0, rowPadX).Gap(12).Radius(rowR).AlignItems(ui.Center)
	if row.Hovered() || it.to == h {
		row.Background(fillColor(t))
	}
	row.Children(func() {
		miniCover(c, h, 30, 40)
		ui.Text(c, h.title).FontSize(fontBody).SingleLine().Grow(1).MinWidth(0)
		if it.inLib[h.id] {
			ui.Text(c, m.MigrationUiInLibrary()).FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0)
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

func (a *app) batchFooter(c *ui.Context, b *batchMigration) {
	m := locales.In(c.Locale())
	ui.Column(c).Padding(0, 8).Margin(10, 0, 0, 0).Gap(6).Children(func() {
		if b.problem != nil {
			problemLine(c, b.problem(m), nil)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1)
			switch {
			case b.running():
				label := m.MigrationBatchStop()
				if b.stopping {
					label = m.MigrationBatchStopping()
				}
				softButton(c.Key("batch-stop"), label).Disabled(b.stopping).OnClick(a.stopBatch)
			case b.searching():
				softButton(c.Key("batch-stop-search"), m.MigrationBatchStopSearch()).OnClick(a.stopBatchSearch)
				settingsSolidButton(c, "batch-run", m.MigrationBatchRun(b.chosen()), true, a.startBatch)
			case b.phase == batchMatch || b.phase == batchDone:
				n := b.chosen()
				settingsSolidButton(c, "batch-run", m.MigrationBatchRun(n), n == 0 || b.searching() || a.migrationActive(), a.startBatch)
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

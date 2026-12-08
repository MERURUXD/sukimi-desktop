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

	ui.Dynamic(func() {
		epoch.Get()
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
				settingsTile().Key("batch-src-" + src.id).Label(name).Children(func() {
					ui.Row().Style(style.MinHeight(settingsRowMinH-2*settingsRowPadY), style.Gap(8), style.Align(style.Center)).Children(func() {
						rowText(name, sub, style.Palette.TextMuted)
						// 迁移中或迁完关掉的那一批可以再打开看进度、结果
						if held != nil && held.fromID == src.id && !held.open && (held.running() || held.keep) {
							softButton(m.MigrationBatchShow()).Key("batch-open-" + src.id).Label(m.MigrationBatchShowFull(name)).OnClick(act(func() { a.openBatchMigration(src) }))
							return
						}
						softButton(m.MigrationBatchStartShort()).Key("batch-open-" + src.id).Label(m.MigrationBatchStart(name)).Disabled(busy).OnClick(act(func() { a.openBatchMigration(src) }))
					})
				})
			}
		})
	})
}

func (a *app) batchMigrationView() {
	ui.Dynamic(func() {
		epoch.Get()
		b := a.batchMig
		if b == nil {
			return
		}
		c := ui.Current()
		t := c.Theme()
		m := locales.In(c.Locale())
		ui.Watch(live(func() bool { return b.open }), func(open, _ bool) {
			if open || a.batchMig != b {
				return
			}
			// live 订阅 epoch。关着且仍在忙时条件一直成立，每次 touch 再 touch 会让效果互相唤醒。
			if b.busy() {
				if b.keep {
					return
				}
				b.keep = true // 搜索、迁移中按 Esc 或点外面关掉的：在后台做完，留着结果
				touch()
				return
			}
			if !b.keep {
				a.closeBatchMigration()
				touch()
			}
		})
		openDialog(&b.open, func(backdrop, panel ui.Element) {
			sheetEnter(backdrop, panel, sheetDim(t))
			navGlass(panel.Style(style.Width(640), style.MaxHeight(780), style.Padding(20, 12, 20, 12), style.Radius(sheetR))).Label(m.MigrationBatchSheetTitle(b.fromName))
			ui.Dynamic(func() {
				epoch.Get()
				ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(0, 8)).Children(func() {
					ui.Text(m.MigrationBatchSheetTitle(b.fromName)).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
					glassButton(ui.ButtonBase().Key("batch-close").Label(m.MigrationUiClosePanel()).Style(
						style.Width(30), style.Height(30), style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
					), t, false).Children(func() {
						ui.Icon(iconClose).Style(style.Width(12), style.Height(12))
					}).OnClick(act(a.closeBatchMigration))
				})
				a.batchControls(b)
				ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0), style.Margin(8, 0, 0, 0)).Children(func() {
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
				a.batchFooter(b)
			})
		})
	})
}

func (a *app) batchControls(b *batchMigration) {
	c := ui.Current()
	m := locales.In(c.Locale())
	locked := live(func() bool { return b.running() })
	ui.Column().Style(style.Padding(0, 8), style.Margin(8, 0, 0, 0)).Children(func() {
		settingsBare(func() {
			ui.Dynamic(func() {
				epoch.Get()
				switch {
				case b.srcState.err != nil:
					problemLine(b.srcState.err(m), nil)
				case !b.srcState.loaded:
					spinner().Style(style.Margin(8, 0))
				case len(b.targets) == 0:
					settingHint(m.MigrationBatchNoTargets())
				default:
					opts := make([][2]string, 0, len(b.targets)+1)
					for _, s := range b.targets {
						opts = append(opts, [2]string{s.id, s.name})
					}
					shown := b.target
					if shown == "" {
						opts = append([][2]string{{"", m.MigrationBatchPickTarget()}}, opts...)
					}
					a.settingPickLive("batch-target", m.MigrationBatchTarget(), "",
						func() [][2]string { return opts },
						func() string { return b.target },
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
	m := locales.In(c.Locale())
	a.wantCover(it.from)
	ui.Column().Key("batch-" + strconv.Itoa(it.from.id)).Style(style.Padding(0, 8)).Children(func() {
		ui.Row().Style(style.MinHeight(60), style.Gap(12), style.Align(style.Center)).Label(it.from.title).Children(func() {
			miniCover(it.from, 36, 48)
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(it.from.title).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				ui.Text(live(func() string {
					status, _ := batchStatus(m, b, it)
					return status
				})).Style(style.FontSize(fontSmall), style.SingleLine(true), style.TextColor(func() style.Color {
					status, failed := batchStatus(m, b, it)
					_ = status
					switch {
					case failed:
						return errText(t)
					case b.needsChoice(it):
						return style.Palette.Text
					default:
						return kitTokens().InkSecondary
					}
				}))
			})
			ui.Dynamic(func() {
				epoch.Get()
				switch {
				case it.state == batchSearching || it.state == batchMigrating:
					spinner().Style(style.Width(14), style.Height(14), style.Opacity(0.6))
				case it.state == batchSearchFailed && !b.running():
					softButton(m.CommonRetry()).OnClick(act(func() { a.searchBatchItem(b, it) }))
				case b.phase == batchMatch || b.phase == batchDone:
					if !b.running() {
						switch it.state {
						case batchUnconfirmed:
							softButton(m.MigrationUiReloadResult()).Key("reload").OnClick(act(func() { a.retryBatchItem(it) }))
						case batchFailed:
							softButton(m.CommonRetry()).Key("retry").OnClick(act(func() { a.retryBatchItem(it) }))
						}
					}
					if !it.pinned() && (it.state == batchReady || it.state == batchSkipped || it.state == batchFailed) {
						label := m.MigrationBatchChoose()
						if it.picking {
							label = m.MigrationBatchCollapse()
						}
						softButton(label).OnClick(act(func() { it.picking = !it.picking }))
					}
				}
			})
		})
		ui.Show(live(func() bool { return it.picking && !b.running() && !it.pinned() }), func() {
			ui.Column().Style(style.Margin(0, 0, 8, 48)).Children(func() {
				for _, h := range it.hits {
					a.batchHitRow(it, h)
				}
				ui.Show(live(func() bool { return len(it.hits) == 0 }), func() {
					settingHint(m.MigrationBatchNoHits())
				})
				softButton(m.MigrationBatchSkip()).Style(style.Margin(6, 0, 0, 0)).OnClick(act(func() { a.pickBatchTarget(it, nil) }))
			})
		})
	})
}

func (a *app) batchHitRow(it *batchItem, h *manga) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	a.wantCover(h)
	hov := ui.NewSignal(false)
	row := ui.ButtonBase().Key("hit-"+strconv.Itoa(h.id)).Label(m.MigrationBatchUse(h.title)).Style(
		style.Height(52), style.Padding(0, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center),
		style.Background(func() style.Color {
			if hov.Get() || it.to == h {
				return fillColor(t)
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	row.Children(func() {
		miniCover(h, 30, 40)
		ui.Text(h.title).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		ui.Show(live(func() bool { return it.inLib[h.id] }), func() {
			ui.Text(m.MigrationUiInLibrary()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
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
		ui.Show(live(func() bool { return b.problem != nil }), func() {
			ui.Dynamic(func() {
				epoch.Get()
				if b.problem != nil {
					problemLine(b.problem(m), nil)
				}
			})
		})
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Grow(1))
			ui.Dynamic(func() {
				epoch.Get()
				switch {
				case b.running():
					label := m.MigrationBatchStop()
					if b.stopping {
						label = m.MigrationBatchStopping()
					}
					softButton(label).Key("batch-stop").Disabled(b.stopping).OnClick(act(a.stopBatch))
				case b.searching():
					softButton(m.MigrationBatchStopSearch()).Key("batch-stop-search").OnClick(act(a.stopBatchSearch))
					settingsSolidButton("batch-run", m.MigrationBatchRun(b.chosen()), true, a.startBatch)
				case b.phase == batchMatch || b.phase == batchDone:
					n := b.chosen()
					settingsSolidButton("batch-run", m.MigrationBatchRun(n), n == 0 || b.searching() || a.migrationActive(), a.startBatch)
				}
			})
		})
	})
}

func withWarnings(m locales.Messages, s string, warnings []migrationText) string {
	for _, w := range warnings {
		s += m.BrowseListSeparator() + w(m)
	}
	return s
}

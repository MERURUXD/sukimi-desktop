package main

import (
	"slices"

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
	unported("batchmigrationview.go:app.batchMigrationView")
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
	unported("batchmigrationview.go:app.batchRow")
}

func (a *app) batchHitRow(it *batchItem, h *manga) {
	unported("batchmigrationview.go:app.batchHitRow")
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

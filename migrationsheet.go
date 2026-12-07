package main

// 仅保存面板界面状态；迁移执行状态在 a.migration，关闭面板后仍在后台运行并在重开时恢复显示。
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

func (a *app) migrationSheetView() {
	unported("migrationsheet.go:app.migrationSheetView")
}

func (a *app) migrationCandidates(s *migrationSheet) {
	unported("migrationsheet.go:app.migrationCandidates")
}

func (a *app) migrationSourceRow(h *searchHit, note string, failed bool) {
	unported("migrationsheet.go:app.migrationSourceRow")
}

func (a *app) migrationHitRow(s *migrationSheet, h *searchHit, m *manga) {
	unported("migrationsheet.go:app.migrationHitRow")
}

func miniCover(m *manga, w, h float32) {
	unported("migrationsheet.go:miniCover")
}

func (a *app) migrationPreviewView(s *migrationSheet) {
	unported("migrationsheet.go:app.migrationPreviewView")
}

func (a *app) migrationFooter(s *migrationSheet, m *migrationState) {
	unported("migrationsheet.go:app.migrationFooter")
}

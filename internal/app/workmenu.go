package app

// Work context menus share labels, icons, and toggle state across Library, Home, Updates, History, and Browse.
// Library offers the full menu; other surfaces select applicable actions. Toggles keep their wording and use a check on the right for their active state.

// resumeItem opens details and continues reading. A multi-source work's detail uses the session route to choose where to resume.
func (a *app) resumeItem(m *manga, open func() *detail) menuItem {
	msgs := a.messages()
	label := msgs.LibraryContinueReading()
	switch {
	case m.read == 0:
		label = msgs.LibraryStartFirstChapter()
	case m.unread == 0:
		label = msgs.LibraryReadAgain()
	}
	return menuItem{label: label, icon: iconPlay, do: func() {
		if d := open(); d != nil {
			d.resume = true
		}
	}}
}

func detailItem(label string, open func()) menuItem {
	return menuItem{label: label, icon: iconBookOpen, do: open}
}

func (a *app) categoriesItem(ids []int) menuItem {
	return menuItem{label: a.messages().LibraryEditCategories(), icon: iconFolders, do: func() { a.openCategorySheet(ids) }}
}

// removeItem offers library removal. The first click shows a notice; a second click while it remains performs the removal (askRemoveLibrary).
func (a *app) removeItem(ids []int, label, confirm string) menuItem {
	if a.removalConfirmed(ids) {
		label = confirm
	}
	return menuItem{label: label, icon: iconTrash, danger: true, do: func() { a.askRemoveLibrary(ids) }}
}

// tileMenu serves single- and multi-source library cards. Multi-source works also offer Work Sources; less-used organization actions live in a submenu.
// - Library membership: a work card belongs to the library even when its primary entry is not collected. Other cards use entry membership.
// - Library edits: without workEditor, hide edits on multi-source cards rather than fall back to a write on the primary entry
// that would look like a change to the entire work.
func (a *app) tileMenu(m *manga) []menuItem {
	msgs := a.messages()
	src := m
	if m.work != nil {
		src = a.shelfWorkSource(m)
	}
	open := func() *detail { return a.openDetail(src) }
	details := detailItem(msgs.LibraryOpenDetails(), func() { open() })
	pick := menuItem{label: msgs.LibrarySelect(), icon: iconMulti, do: func() {
		a.picking, a.picked = true, map[int]bool{m.id: true}
	}}
	grouped := m.work != nil && a.shelfWorks[m.id] == m
	if !grouped && a.libraryCard(m.id) == nil {
		// Read Later title outside the library.
		items := []menuItem{details, {label: msgs.LibraryAddToLibrary(), icon: iconPlus, do: func() { a.startLibraryAdd(m) }}, {separator: true}}
		return append(append(items, a.laterMenuItem(m.id)...), pick)
	}
	items := []menuItem{a.resumeItem(m, open), details}
	if m.work.multi() {
		items = append(items, menuItem{label: msgs.WorkSources(), icon: iconVersions, do: func() {
			if d := open(); d != nil {
				a.openWorkSources(d)
			}
		}})
	}
	items = append(items, menuItem{separator: true})
	items = append(items, a.favoriteMenuItem(m.id)...)
	items = append(items, a.laterMenuItem(m.id)...)
	if m.work.multi() && a.workEditor == nil {
		return append(items, a.nsfwMenuItem(m)...)
	}
	items = append(items, a.categoriesItem([]int{m.id}))
	organize := []menuItem{
		{label: msgs.LibraryMarkAllRead(), icon: iconCheckAll, do: func() { a.markLibrary(a.markTargets([]int{m.id}), true) }},
		{label: msgs.LibraryMarkAllUnread(), icon: iconCircle, do: func() { a.markLibrary(a.markTargets([]int{m.id}), false) }},
		{label: msgs.LibraryDownloadUnread(), icon: iconDownloads, do: func() { a.downloadUnread([]int{m.id}) }},
	}
	organize = append(organize, a.shelveMenuItem(m.id)...)
	organize = append(organize, a.nsfwMenuItem(m)...)
	organize = append(organize, pick)
	return append(items,
		menuItem{label: msgs.LibraryOrganize(), icon: iconMore, sub: organize},
		menuItem{separator: true},
		a.removeItem([]int{m.id}, msgs.LibraryRemoveFromLibrary(), msgs.LibraryConfirmRemoveFromLibrary()),
	)
}

func (a *app) homeTileMenu(m *manga, open func()) []menuItem {
	items := []menuItem{detailItem(a.messages().HomeOpenDetails(), open)}
	more := append(append(a.favoriteMenuItem(m.id), a.laterMenuItem(m.id)...), a.nsfwMenuItem(m)...)
	if len(more) > 0 {
		items = append(append(items, menuItem{separator: true}), more...)
	}
	return items
}

// markMenuItems adds a separator and shared marks to feed-row menus: Favorites for library entries, and Read Later.
func (a *app) markMenuItems(id int) []menuItem {
	items := append(a.favoriteMenuItem(id), a.laterMenuItem(id)...)
	if len(items) == 0 {
		return nil
	}
	return append([]menuItem{{separator: true}}, items...)
}

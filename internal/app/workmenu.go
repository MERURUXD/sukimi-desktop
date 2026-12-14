package app

// 作品右键菜单的条目。书库、首页、更新、历史、浏览共用同一套文字、图标与开关状态，各处按上下文挑：
// 书库是全套，别处只列适用的。开关类（特别关心、稍后再看、搁置、NSFW）文字不随状态变，开着时右侧打勾。

// resumeItem 打开详情并接着读；多来源作品的续读起点由详情按会话路径定。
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

// removeItem 是移出书库；第一次点只提示，提示还在时再点才移出（askRemoveLibrary）。
func (a *app) removeItem(ids []int, label, confirm string) menuItem {
	if a.removalConfirmed(ids) {
		label = confirm
	}
	return menuItem{label: label, icon: iconTrash, danger: true, do: func() { a.askRemoveLibrary(ids) }}
}

// tileMenu 是书库作品卡的菜单。多来源作品与单来源共用，另有「作品来源」；低频的整理操作收进二级菜单。
//   - 在不在书库：作品卡本身就在书库里，首选来源没收藏时也是；别的卡看条目自己。
//   - 能不能改书库：服务端不能按作品改书库（没有 workEditor）时，多来源作品卡不列改书库的操作，
//     它们会退回只动首选来源，却显得是在动整部作品。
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
		// 稍后再看里没入库的作品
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
		{label: msgs.LibraryMarkAllRead(), icon: iconCheckAll, do: func() { a.markLibrary(a.pickedSources([]int{m.id}), true) }},
		{label: msgs.LibraryMarkAllUnread(), icon: iconCircle, do: func() { a.markLibrary(a.pickedSources([]int{m.id}), false) }},
	}
	if !m.work.multi() {
		organize = append(organize, menuItem{label: msgs.LibraryDownloadUnread(), icon: iconDownloads, do: func() {
			a.runDownload(downloadCommand{kind: downloadUnread, ids: a.pickedSources([]int{m.id})})
		}})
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

// markMenuItems 是更新、历史这类列表右键里的作品标记：特别关心（仅书库内）和稍后再看，前面空一段。
func (a *app) markMenuItems(id int) []menuItem {
	items := append(a.favoriteMenuItem(id), a.laterMenuItem(id)...)
	if len(items) == 0 {
		return nil
	}
	return append([]menuItem{{separator: true}}, items...)
}

package app

import (
	"errors"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Shiki creates the numeric source on the first registration. This key is
// only for the browse row and its transition, never a backend query.
const localSetupID = "local-setup"

type folderPanel struct {
	open, island  bool
	motion        popMotion
	path, confirm string
}

func (a *app) syncLocalSource(b *browse) {
	b.setup = nil
	if _, ok := a.conn.(backend.LocalComics); !ok || !a.admin() {
		return
	}
	name := a.messages().LocalShelfTitle()
	for i := range b.sources {
		s := &b.sources[i]
		if !s.managed {
			continue
		}
		s.name = name
		if p := b.open; p != nil && p.src.id == localSetupID {
			p.src = *s
			a.loadSourcePage(p, true)
		}
		return
	}
	b.setup = &source{id: localSetupID, name: name, lang: "all", managed: true}
}

func (a *app) refreshLocalShelf() {
	b := a.browse
	if b == nil {
		return
	}
	for _, s := range b.sources {
		if !s.managed {
			continue
		}
		if r := b.pins[s.id]; r != nil {
			a.loadPinRow(b, s, r)
		}
		if p := b.open; p != nil && p.src.id == s.id {
			a.loadSourcePage(p, true)
		}
		return
	}
	b.pendingLocalSource = true
	a.loadSources()
}

func localFolderIcon() {
	ui.Box().Style(style.Width(36), style.Height(36), style.Radius(10), style.Background(kitTokens().SurfaceSubtle), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Icon(iconLocalFolders).Style(style.Width(21), style.Height(21), style.TextColor(style.Palette.Accent))
	})
}

func (st *localComicsState) problem(m locales.Messages) string {
	switch st.state {
	case localComicsUnsupported:
		return m.LocalShelfOld()
	case localComicsDisabled:
		return m.LocalShelfDisabled()
	case localComicsForbidden:
		return m.LocalShelfDenied()
	case localComicsFailed:
		return m.LocalShelfLoadError()
	}
	return ""
}

func (st *localComicsState) busy() bool {
	return st.adding || st.picking || len(st.removing) > 0 || st.state == localComicsLoading
}

func (a *app) localEmpty(p *sourcePage, m locales.Messages) {
	st := a.localComics
	if st == nil {
		return
	}
	if msg := st.problem(m); msg != "" {
		failBlockCentered(msg, act(a.reloadLocalRoots))
		return
	}
	for _, scan := range st.scans {
		if scan.active() {
			spinner()

			return
		}
	}
	if st.state == localComicsLoading || st.adding || p.src.id == localSetupID && a.browse != nil && a.browse.srcState.loading {
		spinner()
		return
	}
	if p.src.id == localSetupID && len(st.roots) > 0 && a.browse != nil && a.browse.srcState.err != nil {
		failBlockCentered(m.LocalShelfLoadError(), act(a.loadSources))
		return
	}
	ui.Box().Style(style.Height(28))
	localFolderIcon()
	emptyBlock(m.LocalShelfEmpty(), m.LocalShelfFormats())
	if len(st.roots) == 0 && st.embedded {
		kitButton(m.LocalShelfAdd(), kitButtonOpts{Icon: iconPlus, Variant: btnPrimary, DisabledFn: live(st.busy)}).OnClick(act(func() { a.pickComicFolder(st) }))
		if st.opErr != nil {
			problemLine(st.operationProblem(m), nil)
		}
		return
	}
	label := m.LocalShelfFolders()
	if !st.embedded {
		label = m.LocalShelfRemote()
	}
	softButton(label).OnClick(act(func() { a.openFolders(p, false) }))
}

func (a *app) pickComicFolder(st *localComicsState) {
	if a.localComics != st || !st.embedded || st.busy() || st.accessError() != nil {
		return
	}
	st.picking = true
	st.opErr = nil
	st.removedErr = false
	dialog, title := a.openDialog(), a.messages().LocalShelfAdd()
	a.later(func() func() {
		files, err := dialog(mygo.OpenDialogOptions{Title: title, Directory: true})
		return func() {
			if a.localComics != st {
				return
			}
			st.picking = false
			lc, ok := a.conn.(backend.LocalComics)
			if !ok || !lc.LocalComicsEmbedded() || a.quitting != quitRunning {
				return
			}
			if err != nil {
				st.opErr = err
				return
			}
			if len(files) > 0 {
				a.registerLocalRoot(files[0], func(r backend.LocalRoot) { a.scanLocalRoot(r.ID) })
			}
		}
	})
}

func (a *app) openFolders(p *sourcePage, island bool) {
	f := &p.folders
	f.island = island
	f.confirm = ""
	f.open = true
	a.menu = nil
	a.reloadLocalRoots()
}

func (a *app) folderButton(p *sourcePage, island bool) ui.Element {
	m := locales.In(ui.Current().Locale())
	f := &p.folders
	label := m.LocalShelfFolders()
	if a.localComics != nil && !a.localComics.embedded {
		label = m.LocalShelfRemote()
	}
	var b ui.Element
	if island {
		b = barIcon(label, iconSettings2, 15, false)
	} else {
		b = iconPill(label, iconSettings2).Style(style.Width(ctrlH), style.Height(ctrlH), style.NoShrink(true))
	}
	press := act(func() {
		if f.open {
			f.open = false
		} else {
			a.openFolders(p, island)
		}
	})
	b.OnClick(press)
	ui.Show(live(func() bool { return f.island == island }), func() {
		var closeBtn, last ui.Element
		src := popSource{glass: !island, modal: true, reopen: press, glyph: func() { ui.Icon(iconSettings2).Style(style.Width(15), style.Height(15)) }, focusEnd: func(end bool) ui.Element {
			if end && last.Valid() && a.localComics != nil && !a.localComics.busy() && (a.localComics.embedded || strings.TrimSpace(f.path) != "") {
				return last
			}
			return closeBtn
		}}
		popMorph(b, &f.open, &f.motion, src, sheetR,
			func() ui.Placement { return morphPlacement(&f.motion, b, style.AnchorTopEnd) },
			func(panel ui.Element) {
				win := ui.Current().Size()
				panel.Label(label).Style(style.Width(func() float32 { return min(364, max(200, win.Get().Width-24)) }))
			},
			func() { a.folderPanelBody(m, label, f, &closeBtn, &last) },
		)
	})
	return b
}

func (a *app) folderPanelBody(m locales.Messages, label string, f *folderPanel, closeBtn, last *ui.Element) {
	st := a.localComics
	if st == nil {
		return
	}
	win := ui.Current().Size()
	ui.Column().Style(style.Padding(16), style.Gap(12), style.MaxHeight(func() float32 { return filterBodyMaxHeight(win.Get()) })).Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(label).Style(style.FontSize(fontTitle), style.FontWeight(600), style.Grow(1), style.MinWidth(0))
			kitIconButton(m.LocalShelfRefresh(), iconRefresh, kitButtonOpts{Variant: btnGhost, Size: sizeSM, DisabledFn: live(st.busy)}).OnClick(act(func() { st.opErr = nil; a.reloadLocalRoots() }))
			*closeBtn = kitIconButton(m.CommonClose(), iconClose, kitButtonOpts{Variant: btnGhost, Size: sizeSM}).OnClick(act(func() { f.open = false }))
		})
		ui.ScrollView().Style(style.MinHeight(0), style.Shrink(1), barLane(0, 16)).Children(func() {
			ui.Column().Style(style.Gap(12)).Children(func() {
				ui.DynamicOn(live(func() string { return st.problem(m) }), func(msg string) {
					if msg != "" {
						problemLine(msg, act(a.reloadLocalRoots))
					}
				})
				ui.For(live(func() []backend.LocalRoot { return st.roots }), func(r backend.LocalRoot) string { return r.ID }, func(r backend.LocalRoot) { a.folderRow(st, f, r, m) })
				ui.Show(live(func() bool { return st.state == localComicsLoading && len(st.roots) == 0 }), func() { spinner() })
				ui.DynamicOn(live(func() string { return st.operationProblem(m) }), func(msg string) {
					if msg != "" {
						problemLine(msg, nil)
					}
				})
			})
		})
		ui.Show(live(func() bool { return st.accessError() == nil && st.state != localComicsFailed }), func() {
			a.folderActions(st, f, m, last)
		})
	})
}

func (a *app) folderActions(st *localComicsState, f *folderPanel, m locales.Messages, last *ui.Element) {
	if !st.embedded {
		_, input := kitTextInput(&f.path, kitInputOpts{Label: m.LocalShelfPath(), Placeholder: m.LocalShelfPath(), DisabledFn: live(func() bool { return st.adding })})
		input.OnSubmit(act(func() { a.submitServerFolder(st, f) }))
	}
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Show(live(func() bool { return len(st.roots) > 1 }), func() {
			quietButton(m.LocalShelfScanAll(), sizeSM).Disabled(live(func() bool {
				if st.busy() {
					return true
				}
				for _, s := range st.scans {
					if s.active() {
						return true
					}
				}
				return false
			})).OnClick(act(func() {
				for _, r := range st.roots {
					a.scanLocalRoot(r.ID)
				}
			}))
		})
		ui.Box().Style(style.Grow(1))
		add := m.LocalShelfAdd()
		if !st.embedded {
			add = m.LocalShelfAddRemote()
		}
		*last = kitButton(add, kitButtonOpts{Variant: btnPrimary, Icon: iconPlus, Size: sizeSM, DisabledFn: live(func() bool { return st.busy() || !st.embedded && strings.TrimSpace(f.path) == "" })}).OnClick(act(func() {
			if st.embedded {
				a.pickComicFolder(st)
			} else {
				a.submitServerFolder(st, f)
			}
		}))
	})
}

func (a *app) submitServerFolder(st *localComicsState, f *folderPanel) {
	if a.localComics != st || st.embedded || st.busy() || strings.TrimSpace(f.path) == "" {
		return
	}
	a.registerLocalRoot(f.path, func(r backend.LocalRoot) { f.path = ""; a.scanLocalRoot(r.ID) })
}

func (st *localComicsState) operationProblem(m locales.Messages) string {
	if st.opErr == nil || st.accessError() != nil {
		return ""
	}
	if errors.Is(st.opErr, errLocalRootDuplicate) {
		return m.LocalShelfDuplicate()
	}
	if st.removedErr {
		return m.LocalShelfRemoveError()
	}
	if !st.embedded {
		return m.LocalShelfRemoteError()
	}
	return m.LocalShelfAddError()
}

func (a *app) folderRow(st *localComicsState, f *folderPanel, r backend.LocalRoot, m locales.Messages) {
	id := r.ID
	disabled := live(func() bool { return st.busy() || st.scan(id).active() })
	ui.Column().Style(style.Gap(6)).Children(func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Text(r.Path).Style(style.FontSize(fontBody), style.FontWeight(500), style.Wrap(true))
				ui.Text(live(func() string { root, _ := st.root(id); return localFolderStatus(m, root, st.scan(id)) })).Role(ui.RoleStatus).Style(style.Wrap(true), style.FontSize(fontSmall), style.TextColor(panelMuted()))
			})
			ui.Show(live(func() bool { return st.scan(id).active() }), func() { spinner() })
			ui.Show(live(func() bool { return !st.scan(id).active() }), func() {
				kitIconButton(m.LocalShelfScan(r.Path), iconRefresh, kitButtonOpts{Variant: btnSecondary, Size: sizeSM, DisabledFn: disabled}).OnClick(act(func() { f.confirm = ""; a.scanLocalRoot(id) }))
			})
			kitIconButton(m.LocalShelfRemove(r.Path), iconTrash, kitButtonOpts{Variant: btnGhost, Size: sizeSM, DisabledFn: disabled}).OnClick(act(func() { f.confirm = id }))
		})
		ui.Show(live(func() bool { return f.confirm == id }), func() {
			ui.Text(m.LocalShelfKeep()).Style(style.Wrap(true), style.FontSize(fontBody))
			ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
				textButton(m.CommonCancel(), kitButtonOpts{Size: sizeSM}).OnClick(act(func() { f.confirm = "" }))
				kitButton(m.LocalShelfConfirm(), kitButtonOpts{Variant: btnDanger, Size: sizeSM, DisabledFn: disabled}).OnClick(act(func() { f.confirm = ""; a.removeLocalRoot(id) }))
			})
		})
	})
}

func localFolderStatus(m locales.Messages, r backend.LocalRoot, s *localScanState) string {
	if s.active() {
		return joinDot(m.LocalShelfScanning(), m.LocalShelfDone(s.done))
	}
	if r.Offline {
		return m.LocalShelfOffline()
	}
	if s != nil {
		switch s.phase {
		case localScanFailed, localScanCanceled, localScanSessionChanged:
			return m.LocalShelfFailed()
		case localScanSucceeded:
			if s.failed > 0 {
				return joinDot(m.LocalShelfBooks(s.books), m.LocalShelfPartial(s.failed))
			}
		}
	}
	return m.LocalShelfBooks(r.Books)
}

func (a *app) localSummary(m locales.Messages) {
	ui.Text(live(func() string {
		st := a.localComics
		if st == nil {
			return ""
		}
		var books, done, failed int
		active := false
		for _, r := range st.roots {
			books += r.Books
			scan := st.scan(r.ID)
			if scan.active() {
				active = true
				done += scan.done
				continue
			}
			if r.Offline {
				return m.LocalShelfOffline()
			}
			if scan != nil {
				if scan.phase == localScanFailed {
					return m.LocalShelfFailed()
				}
				failed += scan.failed
			}
		}
		if active {
			return joinDot(m.LocalShelfScanning(), m.LocalShelfDone(done))
		}
		if failed != 0 {
			return joinDot(m.LocalShelfBooks(books), m.LocalShelfPartial(failed))
		}
		if books > 0 {
			return m.LocalShelfBooks(books)
		}
		return ""
	})).Role(ui.RoleStatus).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
}

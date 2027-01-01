package app

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type source struct {
	id, name, lang, icon string
	ext, version         string
	latest, managed      bool
	rating               backend.ContentRating
}

func (s source) local() bool { return s.id == "0" || s.managed }

func (s source) displayName(m locales.Messages) string {
	if s.managed {
		return m.LocalShelfTitle()
	}
	return s.name
}

type extension struct {
	origin                         backend.ExtensionOrigin
	pkg, name, lang, version, icon string // pkg is the server's extension ID.
	installed, update              bool
	rating                         backend.ContentRating
}

type browse struct {
	tab     int
	srcLang langFilter
	extLang langFilter // Language selection filters only installable extensions. Installed extensions stay available for uninstalling.
	query   string

	pendingLocalSource bool    // A scan finished during an older directory request.
	setup              *source // Entry before Shiki creates a source ID. Never part of global search or snapshots.
	sources            []source
	unavailable        []source
	exts               []extension
	srcState           loadState
	extState           loadState
	extCached          bool // exts came from a local snapshot (browsesnap.go) and are for display only.
	extAction          extensionAction
	actionStatus       actionMessage

	list   legacyListState
	bar    pageBar
	search ui.Element

	open *sourcePage
	win  ui.Size            // Window size, for handlers that place the page before it is built.
	pins map[string]*pinRow // Pinned strips keyed by source ID.
}

type loadState struct {
	loading, loaded bool
	err             catalogError
}

type browseRow struct {
	group string
	count int
	all   bool
	src   *source
	pin   bool // This row shows the pinned source's books.
	ext   *extension
}

const (
	browseGroupPinned    = "pinned"
	browseGroupUpdates   = "updates"
	browseGroupInstalled = "installed"
	browseGroupAvailable = "available"

	browseLanguageGroupPrefix     = "language:"
	browseLanguageNSFWGroupPrefix = "language-nsfw:"
)

func (a *app) openBrowse() *browse {
	if a.browse == nil {
		a.browse = &browse{srcLang: loadLangFilter(a.cfg.SourceLangs), extLang: loadLangFilter(a.cfg.ExtLangs)}
		a.loadSources()
		if a.admin() {
			a.loadExtensions() // The tab label shows the number of available extension updates.
		}
		a.showBrowseSnap(a.browse)
	}
	return a.browse
}

func browseSources(ctx context.Context, s backend.Extensions) ([]backend.Source, error) {
	if d, ok := s.(interface {
		SourceDirectory(context.Context) ([]backend.Source, error)
	}); ok {
		return d.SourceDirectory(ctx)
	}
	return s.Sources(ctx)
}

func (a *app) loadSources() {
	b, s, ctx := a.browse, a.conn, a.sessionCtx
	if b == nil || s == nil || b.srcState.loading || b.extAction != "" || a.extensionStores != nil && a.extensionStores.action != extensionStoreIdle {
		return
	}
	b.pendingLocalSource = false
	b.srcState.loading = true
	a.later(func() func() {
		r, err := browseSources(ctx, s)
		return func() { a.takeSources(b, r, err) }
	})
}

func (a *app) loadExtensions() {
	b, s, ctx := a.browse, a.conn, a.sessionCtx
	if b == nil || s == nil || b.extState.loading || b.extAction != "" || a.extensionStores != nil && a.extensionStores.action != extensionStoreIdle {
		return
	}
	b.extState.loading = true
	a.later(func() func() {
		r, err := s.Extensions(ctx)
		return func() { a.takeExtensions(b, r, err) }
	})
}

func langGroup(lang string) string {
	l := strings.ToLower(lang)
	switch {
	case strings.HasPrefix(l, "zh"):
		return "zh"
	case l == "all", l == "other", l == "localsourcelang", l == "":
		return "all"
	}
	return l
}

func languageName(m locales.Messages, g string) string {
	switch g {
	case "zh":
		return m.BrowseLanguageChinese()
	case "ja":
		return m.BrowseLanguageJapanese()
	case "en":
		return m.BrowseLanguageEnglish()
	case "ko":
		return m.BrowseLanguageKorean()
	case "all":
		return m.BrowseLanguageMultiple()
	}
	return strings.ToUpper(g)
}

func browseLanguageGroup(g string, nsfw bool) string {
	prefix := browseLanguageGroupPrefix
	if nsfw {
		prefix = browseLanguageNSFWGroupPrefix
	}
	return prefix + g
}

func browseGroupTitle(m locales.Messages, code string) string {
	switch code {
	case browseGroupPinned:
		return m.BrowseGroupPinned()
	case browseGroupUpdates:
		return m.BrowseGroupUpdates()
	case browseGroupInstalled:
		return m.BrowseGroupInstalled()
	case browseGroupAvailable:
		return m.BrowseGroupAvailable()
	}
	if g, ok := strings.CutPrefix(code, browseLanguageGroupPrefix); ok {
		return languageName(m, g)
	}
	if g, ok := strings.CutPrefix(code, browseLanguageNSFWGroupPrefix); ok {
		return m.BrowseLanguageNSFW(languageName(m, g))
	}
	return code
}

func langOrder(groups []string) []string {
	rank := func(g string) int {
		switch g {
		case "zh":
			return 0
		case "ja":
			return 1
		case "en":
			return 2
		case "all":
			return 4
		}
		return 3
	}
	slices.SortStableFunc(groups, func(x, y string) int {
		if d := rank(x) - rank(y); d != 0 {
			return d
		}
		return strings.Compare(x, y)
	})
	return slices.Compact(groups)
}

func (b *browse) sourceLangs() []langCount {
	ls := make([]string, len(b.sources))
	for i, s := range b.sources {
		ls[i] = s.lang
	}
	if b.setup != nil {
		ls = append(ls, b.setup.lang)
	}
	return countLangs(ls)
}

func (b *browse) extLangs() []langCount {
	var ls []string
	for _, e := range b.exts {
		if !e.installed {
			ls = append(ls, e.lang)
		}
	}
	return countLangs(ls)
}

// Preselect only language groups with installable extensions, matching the web client and avoiding empty results from default selections.
func (a *app) defaultExtLangs(b *browse) []string {
	want := slices.Clone(a.sysLangs)
	for _, e := range b.exts {
		if e.installed {
			want = append(want, e.lang)
		}
	}
	// Match a regional system locale such as pt-BR against both its full tag and its base language.
	var groups []string
	for _, l := range want {
		base, _, _ := strings.Cut(l, "-")
		groups = append(groups, langGroup(l), langGroup(base))
	}
	var out []string
	for _, lc := range b.extLangs() {
		if slices.Contains(groups, lc.lang) {
			out = append(out, lc.lang)
		}
	}
	return out
}

func (b *browse) match(name string) bool {
	q := strings.ToLower(strings.TrimSpace(b.query))
	return q == "" || strings.Contains(strings.ToLower(name), q)
}

// Group unpinned, nonlocal sources by the effective whole-source NSFW rule. Badges show the source's own rating, not that rule.
func (b *browse) rows(pins, extLangs []string, nsfw marks.NSFWMarks) []browseRow {
	var out []browseRow
	group := func(code string, rows []browseRow, all bool) {
		if len(rows) > 0 {
			out = append(out, browseRow{group: code, count: len(rows), all: all})
			out = append(out, rows...)
		}
	}
	if b.tab == 0 {
		var pinned []browseRow
		byLang, nsfwByLang := map[string][]browseRow{}, map[string][]browseRow{}
		var order, nsfwOrder []string
		for i := range len(b.sources) + 1 {
			s := b.setup
			if i < len(b.sources) {
				s = &b.sources[i]
			} else if s == nil {
				break
			}
			if !langPass(b.srcLang.current(nil), langGroup(s.lang)) {
				continue
			}
			if s != b.setup && slices.Contains(pins, s.id) {
				pinned = append(pinned, browseRow{src: s, pin: true})
				continue
			}
			g := langGroup(s.lang)
			if nsfw.SourceMarked(s.id) && !s.local() {
				nsfwByLang[g] = append(nsfwByLang[g], browseRow{src: s})
				nsfwOrder = append(nsfwOrder, g)
				continue
			}
			byLang[g] = append(byLang[g], browseRow{src: s})
			order = append(order, g)
		}
		group(browseGroupPinned, pinned, false)
		for _, g := range langOrder(order) {
			group(browseLanguageGroup(g, false), byLang[g], false)
		}
		for _, g := range langOrder(nsfwOrder) {
			group(browseLanguageGroup(g, true), nsfwByLang[g], false)
		}
		return out
	}
	var upd, inst, avail []browseRow
	for i := range b.exts {
		e := &b.exts[i]
		switch {
		case !b.match(e.name):
		case e.installed && e.update:
			upd = append(upd, browseRow{ext: e})
		case e.installed:
			inst = append(inst, browseRow{ext: e})
		case langPass(extLangs, langGroup(e.lang)):
			avail = append(avail, browseRow{ext: e})
		}
	}
	group(browseGroupUpdates, upd, len(upd) > 1)
	group(browseGroupInstalled, inst, false)
	group(browseGroupAvailable, avail, false)
	return out
}

func (b *browse) tabLoadState() (loadState, bool) {
	if b.tab == 1 {
		return b.extState, len(b.exts) > 0
	}
	return b.srcState, len(b.sources) > 0
}

func (b *browse) updates() int {
	n := 0
	for _, e := range b.exts {
		if e.installed && e.update {
			n++
		}
	}
	return n
}

type browseListRow struct {
	key  browseRowKey
	kind uint8 // 0=header, 1=data, 2=footer
	data browseRow
	idx  int
}

// browseRowKey identifies a row by type and position, not by source ID. Pinned strips and ordinary source rows
// use separate key spaces, as do extension rows and group headers.
type browseRowKey struct {
	tag uint8 // 0=header, 1=source, 2=extension, 3=group, 4=other, 5=footer, 6=pinned source strip.
	i   int
}

func (a *app) browseView() {
	b := a.openBrowse()
	win := ui.Current().Size()
	ui.Effect(func() { b.win = win.Get() })
	enter := a.swapEnter(b)
	ui.Show(live(func() bool { return b.open != nil }), func() {
		// Rebuild only when the open source page changes. Remounting on every touch would lose scroll position, input focus, and open menus.
		ui.DynamicOn(live(func() *sourcePage { return b.open }), func(p *sourcePage) {
			if p != nil {
				ui.Column().Style(style.Grow(1), style.MinHeight(0), enter(p)).Children(func() { a.sourceView(p) })
			}
		})
	})
	ui.Show(live(func() bool { return b.open == nil }), func() {
		c := ui.Current()
		m := locales.In(c.Locale())
		scroll := b.list.state()
		rowsMemo := ui.NewMemoFunc(func() []browseListRow {
			contentEpoch.Get()
			data := b.rows(a.cfg.PinnedSources, b.extLang.current(a.defaultExtLangs(b)), a.nsfwMarks())
			out := make([]browseListRow, 0, 2+len(data))
			out = append(out, browseListRow{key: browseRowKey{tag: 0}, kind: 0})
			for i, r := range data {
				key := browseRowKey{tag: 4, i: i}
				if r.pin {
					key.tag = 6
				} else if r.src != nil {
					key.tag = 1
				} else if r.ext != nil {
					key.tag = 2
				} else if r.group != "" {
					key.tag = 3
				}
				out = append(out, browseListRow{key: key, kind: 1, data: r, idx: i})
			}
			out = append(out, browseListRow{key: browseRowKey{tag: 5}, kind: 2})
			return out
		}, slices.Equal)

		ui.Box().Style(style.Grow(1), enter(nil)).Children(func() {
			list := ui.List(rowsMemo.Get, func(r browseListRow) browseRowKey { return r.key }, func(r browseListRow, _ ui.ListRow) {
				switch r.kind {
				case 0:
					ui.Column().Style(style.Padding(a.pagePad(shelfTop, shelfRight, 0, 0)), style.Gap(14)).Children(func() {
						pageTitle(m.BrowseTitle(), "")
						ui.DynamicOn(live(func() loadErrKey {
							state, hasStale := b.tabLoadState()
							if !hasStale || state.err == nil || state.loading {
								return loadErrKey{}
							}
							return loadErrKey{true, state.err(locales.In(c.Locale()))}
						}), func(k loadErrKey) {
							if !k.failed {
								return
							}
							pageProblem(k.text, act(func() {
								if b.tab == 0 {
									a.loadSources()
								} else {
									a.loadExtensions()
								}
							})).Disabled(live(a.extensionBusy))
						})
						ui.Show(live(func() bool { return b.actionStatus != nil }), func() {
							ui.Text(live(func() string { return b.actionStatus.text(m) })).Style(style.FontSize(fontBody), style.Wrap(true))
						})
						// Keep the toolbar mounted as state changes, or each keystroke would replace the search box.
						b.bar.inFlow(&b.list, "browse-ctrl", func() { a.browseTabs(b) }, func() { a.browseTools(b) })
					})
				case 2:
					type footKey struct {
						failed    loadErrKey
						loading   bool
						empty     bool
						tab       int
						noSrcLang bool
						admin     bool
					}
					ui.Column().Style(style.Padding(a.pagePad(40, shelfRight, 64, 0)), style.Align(style.Center), style.Gap(12)).Children(func() {
						ui.DynamicOn(live(func() footKey {
							state, hasStale := b.tabLoadState()
							switch {
							case state.err != nil && !hasStale:
								return footKey{failed: loadErrKey{true, state.err(locales.In(c.Locale()))}, tab: b.tab}
							case state.loading:
								return footKey{loading: true}
							case len(rowsMemo.Get()) <= 2:
								return footKey{
									empty:     true,
									tab:       b.tab,
									noSrcLang: b.tab == 0 && len(b.srcLang.current(nil)) == 0,
									admin:     b.tab == 0 && a.admin(),
								}
							}
							return footKey{}
						}), func(fk footKey) {
							switch {
							case fk.failed.failed:
								failBlock(fk.failed.text, act(func() {
									if fk.tab == 0 {
										a.loadSources()
									} else {
										a.loadExtensions()
									}
								})).Disabled(live(a.extensionBusy))
							case fk.loading:
								spinner()
							case fk.empty && fk.tab == 0 && fk.noSrcLang:
								body := m.BrowseNoSourcesBody()
								if !fk.admin {
									body = m.BrowseNoSourcesBodyUser()
								}
								emptyBlock(m.BrowseNoSourcesTitle(), body)
							case fk.empty && fk.tab == 0:
								emptyBlock(m.BrowseNoMatchingSources(), "")
							case fk.empty:
								emptyBlock(m.BrowseNoMatchingExtensions(), "")
							}
						})
					})
				default:
					if r.data.pin {
						// Do not rebuild the strip on epoch; preserve its horizontal scroll, hover state, and card focus.
						a.pinRowView(m, b, r.data.src)
						return
					}
					// Rows remake only when their own visible data changes; icons, pin state, and busy state bind their own.
					ui.DynamicOn(live(func() browseCellKey {
						rows := rowsMemo.Get()
						pos := r.idx + 1
						if pos < 1 || pos >= len(rows)-1 {
							return browseCellKey{}
						}
						return browseCellKeyOf(rows[pos].data)
					}), func(k browseCellKey) {
						switch k.kind {
						case 1:
							var right func()
							if k.all {
								right = func() {
									primarySmall("update-all", m.BrowseUpdateAll()).
										Disabled(live(a.extensionLocked)).
										OnClick(act(a.upgradeExtensions))
								}
							}
							title := browseGroupTitle(m, k.group)
							sectionHead(title, strconv.Itoa(k.count), right).Label(title).Style(style.Padding(a.pagePad(26, shelfRight, 6, 10)))
						case 2:
							s := k.src
							ui.Column().Style(style.Padding(a.pagePad(0, shelfRight, 2, 0))).Children(func() {
								a.sourceRow(m, b, &s)
							})
						case 3:
							e := k.ext
							ui.Column().Style(style.Padding(a.pagePad(0, shelfRight, 2, 0))).Children(func() {
								a.extRow(m, &e)
							})
						}
					})
				}
			}).Style(style.Width(style.Fill), style.Height(style.Fill))
			list.TrackScroll(scroll)
			b.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		})
	})
}

// browseCellKey snapshots what a non-pinned browse list row shows so unrelated touches do not remake it.
type browseCellKey struct {
	kind  uint8 // 0=empty, 1=group, 2=source, 3=extension
	group string
	count int
	all   bool
	src   source
	ext   extension
}

func browseCellKeyOf(row browseRow) browseCellKey {
	switch {
	case row.group != "":
		return browseCellKey{kind: 1, group: row.group, count: row.count, all: row.all}
	case row.src != nil && !row.pin:
		return browseCellKey{kind: 2, src: *row.src}
	case row.ext != nil:
		return browseCellKey{kind: 3, ext: *row.ext}
	}
	return browseCellKey{}
}

// swapEnter fades in the content of p, or of the source list for nil, when it replaces what the view was built with.
// The first build has the section's own entrance.
func (a *app) swapEnter(b *browse) func(p *sourcePage) style.Attr {
	last := b.open
	return func(p *sourcePage) style.Attr {
		if p == last {
			return style.Of()
		}
		last = p
		if a.zoom != nil {
			return fadeEnter(zoomPageAnim)
		}
		return fadeEnter(pageEnterAnim)
	}
}

func primarySmall(key, label string) ui.Element {
	b := ui.ButtonBase().Key(key).Label(label).Style(style.Height(28), style.Padding(0, 12), style.Radius(14)).
		Children(func() {
			ui.Text(label).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
		})
	return solidFace(b, style.Palette.Accent, 14)
}

func (a *app) iconTile(path, name, extension string, size, r float32) {
	if bmp := sourceSiteIcon(extension, name); bmp != nil {
		siteIconTile(bmp, size, r)
		return
	}
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := a.iconRef(path)
	ui.Box().Style(style.Width(size), style.Height(size), style.Radius(r), style.NoShrink(true), style.Overflow(style.Clip), style.Align(style.Center), style.Justify(style.Center), style.Background(fillColor(t))).Children(func() {
		ui.Show(live(func() bool { return a.cover(m) != nil }), func() {
			ui.Image(live(func() ui.ImageSource { return m.image })).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
		ui.Show(live(func() bool { return a.cover(m) == nil }), func() {
			if rs := []rune(name); len(rs) > 0 {
				ui.Text(string(rs[0])).Style(style.FontSize(size*0.42), style.FontWeight(700), style.TextColor(style.Palette.TextMuted))
			}
		})
	})
}

// iconRef reuses the manga cover cache for source and extension icons.
func (a *app) iconRef(path string) *manga {
	if m := a.icons[path]; m != nil {
		return m
	}
	if a.icons == nil {
		a.icons = map[string]*manga{}
	}
	// The icon URL contains the extension's APK filename and changes with the version, so use the URL as the disk cache stamp.
	m := &manga{path: path, coverDisk: true, coverStamp: path}
	a.icons[path] = m
	return m
}

func ratingLabel(m locales.Messages, rating backend.ContentRating) string {
	switch rating {
	case backend.Mixed:
		return m.BrowseRatingMixed()
	case backend.Adult:
		return m.BrowseRatingAdult()
	default:
		return m.BrowseRatingSafe()
	}
}

func ratingTag(m locales.Messages, rating backend.ContentRating) {
	if rating != backend.Mixed && rating != backend.Adult {
		return
	}
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	ui.Box().Style(style.Height(18), style.Padding(0, 7), style.Radius(9), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(fillColor(t))).Children(func() {
		ui.Text(ratingLabel(m, rating)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
	})
}

func (a *app) sourceRow(m locales.Messages, b *browse, s *source) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	hov := ui.NewSignal(false)
	srcName := s.displayName(m)
	row := accessibleListItem(m.BrowseOpenSource(srcName)).Key("src" + s.id)
	row.Style(
		style.Height(56), style.Padding(0, rowPadX), style.Gap(14), style.Radius(rowR), style.Align(style.Center),
		style.Background(func() style.Color {
			if hov.Get() || row.FocusWithin() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	show := func() bool { return hov.Get() || row.FocusWithin() }
	row.Children(func() {
		if s.managed {
			localFolderIcon()
		} else {
			a.iconTile(s.icon, srcName, s.ext, 36, 8)
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				name := ui.Text(srcName).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
				a.zoomingName(s.id, zoomRow, name, fontBody, 500)
				ratingTag(m, s.rating)
			})
			lang := languageName(m, langGroup(s.lang))
			sub := m.BrowseSourceSubtitle(lang, s.ext)
			if s.ext == "" || strings.EqualFold(strings.TrimSpace(s.ext), strings.TrimSpace(srcName)) {
				sub = lang
			}
			if s.managed {
				return
			}
			if s.local() {
				sub = m.BrowseLocalSource()
			}
			ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
		if s.managed && s.id == localSetupID {
			return
		}
		ui.Show(show, func() {
			onPageRowHover(func() {
				link := func(key, label string, kind backend.Listing) {
					l := glassButton(ui.ButtonBase().Key(key).Label(m.BrowseOpenSourceAction(srcName, label)).Style(style.Height(28), style.Padding(0, 12), style.Radius(14)), t, false).
						Children(func() { ui.Text(label).Style(style.FontSize(fontSmall), style.SingleLine(true)) })
					l.OnClick(act(func() { a.openSource(*s, kind) }))
				}
				label := m.BrowseActionPopular()
				if s.managed {
					label = m.LocalShelfAll()
				}
				link("popular", label, backend.Popular)
				if s.latest {
					link("latest", m.BrowseActionLatest(), backend.Latest)
				}
			})
		})
		a.pinToggle(m, s.id, srcName, show)
	})
	row.OnClick(act(func() { a.openSource(*s, backend.Popular) }))
}

// Source pins are stored only in local configuration, not synced to the server.
func (a *app) togglePin(id string) {
	if i := slices.Index(a.cfg.PinnedSources, id); i >= 0 {
		a.cfg.PinnedSources = slices.Delete(a.cfg.PinnedSources, i, i+1)
		a.dropPinRow(a.browse, id)
	} else {
		a.cfg.PinnedSources = append(a.cfg.PinnedSources, id)
	}
	a.saveConfig()
}

func (a *app) extRow(m locales.Messages, e *extension) {
	t := ui.Untrack(ui.Current().Theme)
	hov := ui.NewSignal(false)
	row := accessibleListItem(e.name).Key("ext" + e.pkg)
	row.Style(
		style.Height(56), style.Padding(0, rowPadX), style.Gap(14), style.Radius(rowR), style.Align(style.Center),
		style.Background(func() style.Color {
			if hov.Get() || row.FocusWithin() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	show := func() bool { return hov.Get() || row.FocusWithin() }
	row.Children(func() {
		a.iconTile(e.icon, e.name, e.pkg, 36, 8)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(e.name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
				ratingTag(m, e.rating)
			})
			// The server reports whether an update exists, not its version number.
			sub := m.BrowseExtensionSubtitle(languageName(m, langGroup(e.lang)), e.version)
			if e.installed && e.update {
				sub = m.BrowseExtensionSubtitleWithUpdate(languageName(m, langGroup(e.lang)), e.version)
			}
			ui.Text(sub).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
		switch {
		case e.installed && e.update:
			b := ui.ButtonBase().Key("act").Label(m.BrowseActionUpdateNamed(e.name)).Disabled(live(a.extensionLocked)).Style(style.Height(32), style.Padding(0, 14), style.Radius(16)).
				Children(func() {
					ui.Text(m.BrowseActionUpdate()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
				})
			solidFace(b, style.Palette.Accent, 16)
			b.OnClick(act(func() { a.changeExtension(*e, extensionUpdate) }))
			ui.Show(show, func() {
				onPageRowHover(func() {
					softButton(m.BrowseActionUninstall()).Label(m.BrowseActionUninstallNamed(e.name)).Disabled(live(a.extensionLocked)).
						OnClick(act(func() { a.changeExtension(*e, extensionUninstall) }))
				})
			})
		case e.installed:
			ui.Show(func() bool { return !show() }, func() {
				ui.Box().Style(style.Height(32))
			})
			ui.Show(show, func() {
				onPageRowHover(func() {
					softButton(m.BrowseActionUninstall()).Label(m.BrowseActionUninstallNamed(e.name)).Disabled(live(a.extensionLocked)).
						OnClick(act(func() { a.changeExtension(*e, extensionUninstall) }))
				})
			})
		default:
			onPage(func() {
				b := softButton(m.BrowseActionInstall()).Label(m.BrowseActionInstallNamed(e.name)).Disabled(live(a.extensionLocked))
				onPageRow(b, t, show)
				b.OnClick(act(func() { a.changeExtension(*e, extensionInstall) }))
			})
		}
	})
}

func (a *app) browseBar() {
	b := a.browse
	if b == nil {
		return
	}
	enter := a.swapEnter(b)
	ui.Show(live(func() bool { return b.open != nil }), func() {
		ui.DynamicOn(live(func() *sourcePage { return b.open }), func(p *sourcePage) {
			if p != nil {
				ui.Box().PassThrough(true).Style(
					style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), enter(p),
				).Children(func() { a.sourceBar(p) })
			}
		})
	})
	ui.Show(live(func() bool { return b.open == nil }), func() {
		stuck := live(func() bool { return b.bar.stuck(&b.list) })
		ui.Watch(stuck, func(on, _ bool) {
			if b.srcLang.open && b.srcLang.fromIsland != on {
				b.srcLang.open = false
				touch()
			}
			if b.extLang.open && b.extLang.fromIsland != on {
				b.extLang.open = false
				touch()
			}
		})
		a.floatIslandLive("browse-island", stuck, func() { a.browseIsland(b) })
	})
}

func (a *app) browseIsland(b *browse) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Show(a.admin, func() {
		type islandTabKey struct {
			tab, updates int
		}
		ui.DynamicOn(live(func() islandTabKey { return islandTabKey{b.tab, b.updates()} }), func(k islandTabKey) {
			labels := []string{m.BrowseSourcesTab(), m.BrowseExtensionsTab(k.updates)}
			items := make([]menuChoice, len(labels))
			for i, label := range labels {
				i := i
				items[i] = menuChoice{
					label: label,
					on:    k.tab == i,
					do: func() {
						b.tab = i
						b.query = ""
						b.bar.scrollTop(&b.list)
					},
				}
			}
			a.islandChoiceButton("browse-tab", m.BrowseContent(), labels[min(max(k.tab, 0), len(labels)-1)], items)
		})
	})
	ui.Show(func() bool { return !a.admin() }, func() {
		ui.Row().Style(style.Height(barBtn), style.Padding(0, 10, 0, 14), style.Align(style.Center)).Children(func() {
			ui.Text(m.BrowseSourcesTab()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
		})
	})
	ui.Show(live(func() bool { return b.tab == 1 }), func() {
		barIconLive(m.BrowseSearchExtensions(), iconSearch, 15, live(func() bool { return b.query != "" })).OnClick(act(func() {
			b.bar.toSearch(&b.list)
		}))
	})
	ui.Show(live(func() bool { return b.tab == 0 }), func() {
		langPickerIsland(&b.srcLang, nil, b.sourceLangs, act(func() {
			a.cfg.SourceLangs = b.srcLang.saved()
			a.saveConfig()
		}))
	})
	ui.Show(live(func() bool { return b.tab != 0 }), func() {
		langPickerIsland(&b.extLang, func() []string { return a.defaultExtLangs(b) }, b.extLangs, act(func() {
			a.cfg.ExtLangs = b.extLang.saved()
			a.saveConfig()
		}))
	})
	islandBackToTop(func() { b.bar.scrollTop(&b.list) })
}

// browseTabs rebuilds only when the connected account's admin status changes. Language pickers update their own options as data loads.
func (a *app) browseTabs(b *browse) {
	ui.DynamicOn(live(a.admin), func(bool) { onPage(func() { a.browseTabsRow(b) }) })
}

func (a *app) browseTabsRow(b *browse) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Show(func() bool { return !a.admin() }, func() {
		b.tab = 0
		onPage(func() {
			langPicker(&b.srcLang, nil, b.sourceLangs, act(func() {
				a.cfg.SourceLangs = b.srcLang.saved()
				a.saveConfig()
			}))
		})
	})
	ui.Show(a.admin, func() {
		// Rebuild the tab labels only when the update count changes; an epoch-driven rebuild could discard a selection before writeback.
		ui.DynamicOn(live(func() int { return b.updates() }), func(int) {
			sel := b.tab
			capsuleTabsWith(&sel, capsuleTabsOpts{TrailingCount: true}, m.BrowseSourcesTab(), m.BrowseExtensionsTab(b.updates())).Label(m.BrowseContent()).Style(style.NoShrink(true), style.Margin(0, 8, 0, 0)).OnChange(func() {
				// Apply the selection within the click. Waiting until the next touch could rebuild with the old tab first.
				if sel == b.tab {
					return
				}
				b.tab = sel
				b.query = ""
				b.bar.scrollTop(&b.list)
				touch()
			})
			ui.Watch(live(func() int { return b.tab }), func(tab, _ int) {
				if tab != sel {
					sel = tab
					touch()
				}
			})
		})
		ui.Show(live(func() bool { return b.tab == 0 }), func() {
			onPage(func() {
				langPicker(&b.srcLang, nil, b.sourceLangs, act(func() {
					a.cfg.SourceLangs = b.srcLang.saved()
					a.saveConfig()
				}))
			})
		})
		ui.Show(live(func() bool { return b.tab != 0 }), func() {
			onPage(func() {
				langPicker(&b.extLang, func() []string { return a.defaultExtLangs(b) }, b.extLangs, act(func() {
					a.cfg.ExtLangs = b.extLang.saved()
					a.saveConfig()
				}))
			})
		})
	})
}

// browseTools is only for the Extensions tab. There is no source-name search box; search for titles from the sidebar.
func (a *app) browseTools(b *browse) {
	m := locales.In(ui.Current().Locale())
	// Keep the search input mounted while typing so it retains focus; the tab controls its lifetime.
	ui.Show(live(func() bool { return b.tab == 1 }), func() {
		onPage(func() {
			in := searchReveal(&b.query, searchRevealOpts{Label: m.BrowseSearchExtensions()}, func() { a.extensionActions(b) })
			in.Ref(&b.search)
			b.bar.claimSearch(&b.list, in)
		})
	})
}

// extensionActions are the controls that an open search covers.
func (a *app) extensionActions(b *browse) {
	c := ui.Current()
	m := locales.In(c.Locale())
	win := c.Size()
	ui.DynamicOn(func() bool { return win.Get().Width < 1100 }, func(compact bool) {
		onPage(func() {
			button := func(label string, icon *ui.SVG, disabled func() bool) ui.Element {
				opts := kitButtonOpts{Variant: btnGlass, Size: sizeMD, DisabledFn: disabled}
				if compact {
					return kitIconButton(label, icon, opts)
				}
				opts.Icon = icon
				return kitButton(label, opts)
			}
			button(m.BrowseExtensionRepositories(), iconRepo, nil).OnClick(act(func() { a.section, a.settingsTab = sectionSettings, "sources" }))
			ui.Show(live(a.canUploadExtension), func() {
				onPage(func() {
					button(m.BrowseExtensionFromFile(), iconFilePlus, live(a.extensionLocked)).OnClick(act(a.pickExtensionFile))
				})
			})
		})
	})
}

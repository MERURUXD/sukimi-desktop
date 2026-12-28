package app

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Screen specimens cover detail headers, update and download rows, browse source and extension rows, and reader bars and overlays.
// Reuse production renderers with fictional data. Their actions can contact the server, open a reader, or change settings,
// so only local specimen toggles accept pointer input.
//
// Use the host for detail headers because it holds the tracking fixtures. Give other specimens a separate app,
// keeping singleton download, reader, and pinned source state from overwriting the host's Home specimens.
type labScreenData struct {
	host *app

	hero      *detail
	heroStack int // 0 for three columns with the normal responsive two-column fallback, 1 for forced two columns.

	upd     *updates
	updDay  time.Time
	updRows [][]int
	favs    map[int]bool

	dl     *downloads
	paused int // 0 for downloading and 1 for paused.

	browse  *browse
	sources []source
	exts    []extension

	readers   [2]*reader // 0 for segmented progress and 1 for the long-chapter slider.
	readerIdx int
}

const labScreenBaseID = 995001

var labScreenWorks = []struct {
	title, source string
	hue           float32
}{
	{"星屑食堂", "青空漫画", 28}, {"雨夜邮差", "竹林书屋", 196}, {"钟楼之海", "青空漫画", 168},
	{"白昼观测员", "MangaHarbor", 48}, {"猫町物语", "月見書房", 330}, {"第七书房", "青空漫画", 262},
}

func (l *labState) screens() *labScreenData {
	if l.screenData != nil {
		return l.screenData
	}
	host := newApp(&config{NSFWHide: "off", NSFWBlur: "off"}, &backend.MemoryKeyring{}, l.host.post)
	host.screen = screenMain
	sd := &labScreenData{host: host}
	// Keep fictional dates fixed independently of the test clock or current day.
	at := time.Date(2026, 11, 28, 20, 0, 0, 0, time.Local)
	now := at.Unix()

	works := make([]*manga, len(labScreenWorks))
	host.strays = map[int]*manga{}
	for i, w := range labScreenWorks {
		m := &manga{id: labScreenBaseID + i, title: w.title, sourceName: w.source, source: "lab", hue: w.hue, sat: 0.6, tinted: true,
			total: 40 + i*9, requested: true, image: l.sampleCovers[i%len(l.sampleCovers)]}
		host.strays[m.id] = m
		works[i] = m
	}
	ch := func(w, n int) int { return works[w].id*1000 + n }

	// The update-row download badges also look up this queue.
	dl := func(w, n int, state backend.DownloadState, progress float64, tries int) download {
		m := works[w]
		return download{chapter: ch(w, n), manga: m.id, title: m.title, source: m.source,
			name: "第 " + strconv.Itoa(n) + " 话", pages: 18 + n%7, progress: progress, state: state, tries: tries}
	}
	sd.dl = &downloads{running: true, loaded: true, queue: []download{
		dl(0, 52, backend.DownloadDownloading, 0.45, 0),
		dl(2, 31, backend.DownloadDownloading, 0.8, 0),
		dl(0, 53, backend.DownloadQueued, 0, 0),
		dl(0, 54, backend.DownloadQueued, 0, 0),
		dl(4, 9, backend.DownloadQueued, 0, 0),
		dl(3, 12, backend.DownloadFailed, 0, 3),
		dl(3, 13, backend.DownloadFailed, 0, 1),
		dl(5, 40, backend.DownloadFinished, 1, 0),
		dl(5, 41, backend.DownloadFinished, 1, 0),
		dl(1, 7, backend.DownloadFinished, 1, 0),
	}}
	sd.dl.open = map[dlCell]*ui.Signal[bool]{{section: backend.DownloadQueued, manga: works[0].id}: ui.NewSignal(true)}
	host.downloads = sd.dl

	// One update day includes unread, read and downloaded, expanded multi-chapter, cross-source matching chapter, and failed-download examples.
	upd := func(w, n int, name string, minutes int, read, downloaded bool) update {
		m := works[w]
		return update{id: ch(w, n), manga: m.id, name: name, title: m.title, source: m.sourceName,
			fetched: now - int64(minutes)*60, read: read, downloaded: downloaded}
	}
	sd.upd = &updates{rows: []update{
		upd(0, 52, "第 52 话 海图", 20, false, false),
		upd(5, 40, "第 40 话 终点站", 95, true, true),
		upd(4, 9, "第 9 话", 130, false, false),
		upd(4, 10, "第 10 话 小插曲", 128, false, false),
		upd(4, 11, "第 11 话 再会", 126, true, false),
		upd(2, 31, "第 31 话", 200, false, false),
		upd(1, 31, "第31話", 210, false, false),
		upd(3, 12, "第 12 话 夜航", 300, false, false),
	}}
	sd.updDay = at
	// Chapter 31 comes from two sources of one work and shows once.
	sd.upd.copies = copiesOf(sd.upd.rows, map[int]int{works[1].id: works[2].id, works[2].id: works[2].id})
	sd.updRows = [][]int{{0}, {1}, {2, 3, 4}, {5}, {7}}
	sd.favs = map[int]bool{works[4].id: true}
	sd.upd.open = map[string]*feedSheet{host.updateSlot(at, works[4].id): newFeedSheet(true)}

	// Pin one browse source and populate its icon cache with generated covers so no request is needed.
	sd.sources = []source{
		{id: "1", name: "青空漫画", lang: "zh", ext: "青空漫画", icon: "/lab/icon/1", latest: true},
		{id: "2", name: "MangaHarbor", lang: "en", ext: "MangaHarbor", icon: "/lab/icon/2", latest: true, rating: backend.Mixed},
		{id: "3", name: "月見書房", lang: "ja", ext: "月見書房", icon: "/lab/icon/3", rating: backend.Adult},
		{id: "0", name: "Local source", lang: "localsourcelang"},
	}
	sd.exts = []extension{
		{pkg: "lab.aozora", name: "青空漫画", lang: "zh", version: "1.4.12", icon: "/lab/icon/1", installed: true, update: true},
		{pkg: "lab.harbor", name: "MangaHarbor", lang: "en", version: "1.4.3", icon: "/lab/icon/2", installed: true, rating: backend.Mixed},
		{pkg: "lab.bamboo", name: "竹林书屋", lang: "zh", version: "1.4.7", icon: "/lab/icon/4"},
	}
	host.icons = map[string]*manga{}
	for k, path := range []string{"/lab/icon/1", "/lab/icon/2", "/lab/icon/3", "/lab/icon/4"} {
		host.icons[path] = &manga{path: path, requested: true, image: l.sampleCovers[(k+2)%len(l.sampleCovers)]}
	}
	sd.browse = &browse{sources: sd.sources, exts: sd.exts, srcState: loadState{loaded: true}, extState: loadState{loaded: true}}
	host.browse = sd.browse
	host.cfg.PinnedSources = []string{"1"}

	// Preview an 18-page chapter on page 8 with nearby pages loaded, plus a 120-page chapter using the slider.
	read := func(upTo int) func(int, *chapter) {
		return func(n int, c *chapter) {
			c.read = n < upTo
			if n == upTo {
				c.lastPage, c.lastReadAt = 7, now-3600
			}
		}
	}
	short := &detail{m: works[1], chapters: labChapters(works[1].id, labNamed("第%d话 %s", 1, 32), now, read(12))}
	long := &detail{m: works[2], chapters: labChapters(works[2].id, labNumbered("第%d話", 1, 31), now, read(31))}
	for k, d := range []*detail{short, long} {
		cur := 0
		for i, c := range d.chapters {
			if c.lastReadAt != 0 {
				cur = i
			}
		}
		total := [2]int{18, 120}[k]
		r := host.newReader(d)
		r.path = []step{{d, d.chapters[cur].id}}
		for n := range total {
			p := page{num: n, total: total, aspect: 0.7}
			if n >= 4 && n <= 11 {
				p.data = []byte{0}
			}
			r.pages = append(r.pages, p)
		}
		r.index = [2]int{7, 63}[k]
		r.seek = float64(r.index + 1)
		r.viewW, r.viewH = 960, 640
		sd.readers[k] = r
	}
	host.reader = sd.readers[0]

	l.screenData = sd
	return sd
}

// screensPage shows the screen-component specimens.
func (l *labState) screensPage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	sd := l.screens()
	sd.host.now, sd.host.reduceMotion = l.host.now, l.host.reduceMotion

	l.labSpecimen(m.LabScreenHero(), "heroCover · detailInfo · tagRow · heroActions · trackRow · trackAside · descSheet", func() {
		l.heroSpecimen(sd)
	})
	l.labSpecimen(m.LabScreenUpdates(), "updateRowView · updateSingle · updateGroup · updateNested · updateActions", func() {
		a := sd.host
		page := ui.Column().Style(s.MaxWidth(560), s.Gap(feedGapY)).IgnoreInput(true)
		sd.upd.sheets = newFeedSheets(&sd.upd.list, page, func() bool { return a.reduceMotion }, func() map[string]*feedSheet { return sd.upd.open })
		page.Children(func() {
			for _, g := range sd.updRows {
				row := ui.Row().Key("lab-upd-" + strconv.Itoa(g[0]))
				if len(g) > 1 {
					row.Style(s.Margin(0, 0, sheetHeight(len(g)), 0)) // Show the open sheet clear of the next rows.
				}
				row.Children(func() {
					a.updateRowView(sd.upd, sd.updDay, g, sd.favs, sd.updDay, glides[string]{}, a.newGridDeal(ui.Current()))
				})
			}
		})
		l.screensInertNote()
	})
	l.labSpecimen(m.LabScreenDownloads(), "downloadsStatus · downloadsTools · downloadSectionHead · downloadCell · downloadGroupView · downloadRowView", func() {
		l.downloadsSpecimen(sd)
	})
	l.labSpecimen(m.LabScreenBrowse(), "sourceRow · extRow · iconTile · ratingTag · pinToggle", func() {
		a, b := sd.host, sd.browse
		ui.Column().Style(s.MaxWidth(620)).IgnoreInput(true).Children(func() {
			for i := range sd.sources {
				a.sourceRow(m, b, &sd.sources[i])
			}
			ui.Box().Style(s.Height(space4))
			for i := range sd.exts {
				a.extRow(m, &sd.exts[i])
			}
		})
		l.screensInertNote()
	})
	l.labSpecimen(m.LabScreenReaderBars(), "readerTop · readerDock · chapterButton · pageProgress", func() {
		l.readerBarsSpecimen(sd)
	})
	l.labSpecimen(m.LabScreenReaderPanels(), "chapterMenuBody · readerSettingsBody", func() {
		l.readerPanelsSpecimen(sd)
	})
}

func (l *labState) screensInertNote() {
	c := ui.Current()
	labMutedNote(locales.In(c.Locale()).LabScreensInertHint())
}

// readerInertNote explains that the disconnected fixtures omit the page bookmark button and mark chapters not stored locally.
func (l *labState) readerInertNote() {
	c := ui.Current()
	labMutedNote(locales.In(c.Locale()).LabScreenReaderInertHint())
}

func labMutedNote(text string) {
	ui.Text(text).Style(s.FontSize(fontSmall), s.TextColor(kitTokens().InkMuted))
}

// heroDetail reuses the linked tracking fixture so the two-column rating row and three-column tracking panel have data.
func (l *labState) heroDetail(sd *labScreenData) *detail {
	if sd.hero != nil {
		return sd.hero
	}
	w := l.tracks().works[0]
	now := time.Date(2026, 11, 28, 20, 0, 0, 0, time.Local).Unix()
	sd.hero = &detail{m: w, title: w.title, author: "山野 灯", status: backend.StatusOngoing, source: "青空漫画",
		genres: []string{"奇幻", "冒险", "剧情", "治愈"},
		desc: "勇者一行打倒魔王之后，精灵魔法使踏上了重新认识同伴的旅途。她在各地收集早已被人遗忘的魔法，" +
			"也一点点记起十年旅程里那些当时没放在心上的对话。每到一处，她都会在旧地图上补一笔，" +
			"把同伴们留下的痕迹和新认识的人写进同一本笔记里。故事不急着赶路，常常在一顿饭、一场雨里停下来。",
		chapters: labChapters(w.id, labNamed("第%d话 %s", 1, 42), now, func(n int, c *chapter) {
			c.read = n < 12
			if n == 12 {
				c.lastPage, c.lastReadAt = 9, now-3600
			}
		})}
	return sd.hero
}

func (l *labState) heroSpecimen(sd *labScreenData) {
	c := ui.Current()
	m := locales.In(c.Locale())
	a, d := l.host, l.heroDetail(sd)
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		capsuleTabs(&sd.heroStack, m.LabScreenHeroWide(), m.LabScreenHeroStacked())
		softButton(m.LabScreenHeroDesc()).Key("lab-hero-desc").OnClick(act(func() { d.sheet = true }))
	})
	ui.DynamicOn(live(func() int { return sd.heroStack }), func(stacked int) {
		row := ui.Row().Key("lab-hero-"+strconv.Itoa(stacked)).Style(s.Height(coverH), s.Align(s.Stretch)).IgnoreInput(true)
		rowSize := row.Size()
		columns := func() (gap, aside float32) {
			if stacked == 1 {
				return gapStack, 0
			}
			return heroColumns(rowSize.Get().Width)
		}
		shape := heroShape{
			stack: func() float32 {
				if _, aside := columns(); aside == 0 {
					return 1
				}
				return 0
			},
			infoW: func() float32 { return rowSize.Get().Width - coverW - gapStack },
		}
		row.Children(func() {
			a.heroCover(d)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4), s.MarginLeft(func() float32 { gap, _ := columns(); return gap })).
				Children(func() { a.detailInfo(d, shape) })
			ui.Show(func() bool { return shape.stack() == 0 }, func() {
				ui.Column().Style(s.NoShrink(true), s.Width(func() float32 { _, w := columns(); return w }), s.MarginLeft(func() float32 { gap, _ := columns(); return gap })).
					Children(func() { a.trackAside(d) })
			})
		})
	})
	a.descSheet(d)
	l.screensInertNote()
}

func (l *labState) downloadsSpecimen(sd *labScreenData) {
	c := ui.Current()
	m := locales.In(c.Locale())
	a, q := sd.host, sd.dl
	ui.Row().Children(func() {
		capsuleTabs(&sd.paused, m.LabScreenRunning(), m.LabScreenPaused()).OnChange(act(func() { q.running = sd.paused == 0 }))
	})
	box := ui.Column().Style(s.Gap(feedGapY)).IgnoreInput(true)
	size := box.Size()
	box.Children(func() {
		ui.Row().Style(s.Height(ctrlH), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() { a.downloadsStatus(q) })
			a.downloadsTools(q)
		})
		ui.DynamicOn(live(func() int { return dlColsFor(size.Get().Width) }), func(cols int) {
			for _, r := range q.listRows(cols) {
				switch r.kind {
				case 1:
					// Cancel the page margins normally applied to section headings because the specimen has none.
					ui.Column().Key(r.key()).Style(s.Margin(-14, -shelfRight, 0, -a.pageLeft())).Children(func() { a.downloadSectionHead(q, r) })
				case 2:
					ui.Row().Key(r.key()).Style(s.Gap(feedGapX), s.Align(s.Start)).Children(func() {
						for _, k := range r.cells[:r.cols] {
							cell := ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0))
							if k != (dlCell{}) {
								cell.Key(k).Children(func() { a.downloadCell(q, k) })
							}
						}
					})
				}
			}
		})
	})
	l.screensInertNote()
}

// readerBarsSpecimen positions the reader's top controls and dock over a page, anchored to the specimen instead of the window.
// Do not reserve space for window buttons at the top right.
func (l *labState) readerBarsSpecimen(sd *labScreenData) {
	c := ui.Current()
	m := locales.In(c.Locale())
	a := sd.host
	ui.Row().Children(func() {
		capsuleTabs(&sd.readerIdx, m.LabScreenReaderShort(), m.LabScreenReaderLong())
	})
	ui.DynamicOn(live(func() int { return sd.readerIdx }), func(k int) {
		r := sd.readers[k]
		a.reader = r
		stage := ui.Box().Key("lab-reader-"+strconv.Itoa(k)).Style(s.Height(260), s.Radius(coverR), s.Overflow(s.Clip), s.Background(s.Hex("#111111"))).IgnoreInput(true)
		size := stage.Size()
		ui.Watch(func() ui.Size { return size.Get() }, func(sz, _ ui.Size) {
			if sz.Width > 0 && (sz.Width != r.viewW || sz.Height != r.viewH) {
				r.viewW, r.viewH = sz.Width, sz.Height
				touch()
			}
		})
		stage.Children(func() {
			ui.Row().Style(s.Height(s.Fill), s.Justify(s.Center)).Children(func() {
				ui.Image(l.sampleCovers[(k+1)%len(l.sampleCovers)]).Fit(ui.Cover).Style(s.Width(195), s.Height(s.Fill))
			})
			top, _, _ := a.readerTop()
			top.Style(s.Left(edge), s.Right(edge))
			a.readerDock(ui.NewSignal(false))
		})
	})
	l.readerInertNote()
}

func (l *labState) readerPanelsSpecimen(sd *labScreenData) {
	c := ui.Current()
	m := locales.In(c.Locale())
	a := sd.host
	ui.Row().Children(func() {
		capsuleTabs(&a.readerTab, m.ReaderTabReading(), m.ReaderTabPicture(), m.ReaderTabControls())
	})
	ui.Row().Style(s.Gap(space5), s.Align(s.Start), s.Wrap(true)).Children(func() {
		ui.DynamicOn(live(func() *reader { return a.reader }), func(r *reader) {
			if r == nil {
				return
			}
			menu := ui.Column().Key("lab-chapter-menu").Style(s.Width(menuW), s.Radius(menuR), s.Overflow(s.Clip)).IgnoreInput(true)
			panelGlass(menu).Children(a.chapterMenuBody)
		})
		ui.DynamicOn(live(func() int { return a.readerTab }), func(tab int) {
			panel := ui.Column().Key("lab-reader-settings-"+strconv.Itoa(tab)).Style(s.Width(readerPanelW), s.Radius(sheetR)).IgnoreInput(true)
			panelGlass(panel).Children(a.readerSettingsBody)
		})
	})
	l.readerInertNote()
}

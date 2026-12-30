package app

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The bar at the top of Settings › Storage. Solid blocks are data kept on this device, striped ones are caches that can be rebuilt.
// Opening a category zooms the bar into it while its name flies into the title, and going back returns the same way. See storagemotion.go for the motion.

// storageFace drives one mounted page. Its loop runs only while storageMotion moves.
type storageFace struct {
	c    *ui.Context
	tick *ui.Signal[int]
	loop *ui.FrameLoop

	title, bar ui.Element
	names      map[string]ui.Element // By page.
}

func (f *storageFace) reduce() bool { return ui.Untrack(f.c.Preferences).ReduceMotion }

// storageInk has the grays of a block. Weight falls from left to right, so that no block outweighs both of its neighbors.
type storageInk struct{ fill, step, stripe, text style.Color }

func storageInkOf(dark bool, page string) storageInk {
	fills, stripe := [2]string{"#b4b4bc", "#c6c6cc"}, style.RGBA(0, 0, 0, 0.09)
	text := style.Hex("#171717")
	if dark {
		fills, stripe, text = [2]string{"#5e5e67", "#4b4b53"}, style.RGBA(255, 255, 255, 0.1), style.Hex("#ffffff")
	}
	switch page {
	case pageOfflineStorage:
		fills = [2]string{"#c4c4ca", "#c4c4ca"}
		if dark {
			fills = [2]string{"#4d4d55", "#4d4d55"}
		}
	case pageBookmarkStorage:
		fills = [2]string{"#d0d0d5", "#dadade"}
		if dark {
			fills = [2]string{"#404047", "#36363c"}
		}
	case pageImageStorage:
		fills = [2]string{"#dcdce0", "#e7e7ea"}
		if dark {
			fills = [2]string{"#34343a", "#28282d"}
		}
	case pageAIStorage:
		fills = [2]string{"#e7e7ea", "#e7e7ea"}
		if dark {
			fills = [2]string{"#2a2a2f", "#2a2a2f"}
		}
	}
	return storageInk{fill: style.Hex(fills[0]), step: style.Hex(fills[1]), stripe: stripe, text: text}
}

const storageStripe = 10 // Distance between stripes along the bar.

// storageStripes covers r with 45-degree strokes on a grid from x, so that stripes run on across blocks.
func storageStripes(pt *ui.Painter, r ui.Rect, radii [2]float32, x float32, col style.Color) {
	path := &ui.Path{}
	at := x - float32(int((x-r.X+r.H)/storageStripe)+1)*storageStripe
	for ; at < r.X+r.W; at += storageStripe {
		if at+r.H > r.X {
			path.MoveTo(at, r.Y+r.H).LineTo(at+r.H, r.Y)
		}
	}
	pt.Clip(r, min(radii[0], radii[1]), func() { pt.StrokePath(path, 1.2, col) })
}

func storageBlockFill(pt *ui.Painter, r ui.Rect, radii [2]float32, from, step, alpha float32, ink storageInk, cache bool, edge style.Color) {
	corners := [4]float32{radii[0], radii[1], radii[1], radii[0]}
	pt.FillRadii(r, corners, fadeColor(ink.fill.Mix(ink.step, step), alpha))
	if cache {
		storageStripes(pt, r, radii, from, fadeColor(ink.stripe, alpha))
	}
	if edge.A > 0 { // High contrast cannot rely on the grays alone.
		pt.Border(r, edge, 1, min(radii[0], radii[1]))
	}
}

func storageEdge(tk uiTokens) style.Color {
	if tk.HighContrast {
		return tk.BorderStrong
	}
	return style.Transparent
}

// storageSwatch repeats a block's look before the row it belongs to.
func storageSwatch(page string, cache bool, step float32) {
	tk := kitTokens()
	ink := storageInkOf(tk.Dark, page)
	ui.Box().AccessHidden(true).Style(style.Width(10), style.Height(20), style.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
		storageBlockFill(pt, r, [2]float32{3, 3}, r.X, step, 1, ink, cache, storageEdge(tk))
	})
}

// storageLeafSwatch marks a folder's row, where its category has several to tell apart.
func (a *app) storageLeafSwatch(path string) func() {
	for _, p := range a.storageParts(a.messages()) {
		for i, l := range p.leaves {
			if l.path == path && len(p.leaves) > 1 {
				return func() { storageSwatch(p.page, p.cache, float32(i%2)) }
			}
		}
	}
	return nil
}

// storageTitle takes the title of a page as an end of the flight.
func (a *app) storageTitle(el ui.Element) {
	f, mo := a.storage.face, &a.storage.motion
	f.title = el
	el.Style(style.Opacity(func() float32 { f.tick.Get(); return boolF(mo.titled()) }))
}

// storageRowName takes the name in a row of the overview as the other end.
func (a *app) storageRowName(page string) func(ui.Element) {
	f, mo := a.storage.face, &a.storage.motion
	return func(el ui.Element) {
		f.names[page] = el
		el.Style(style.AlignSelf(style.Start), style.Opacity(func() float32 { f.tick.Get(); return boolF(!mo.flying(page)) }))
	}
}

// storageFlight draws the name flying over the page, behind the bar. The zoom drives it, so it turns around with the bar.
func (a *app) storageFlight(root ui.Element, m locales.Messages) {
	names := map[string]string{}
	for _, p := range a.storageParts(m) {
		names[p.page] = p.label
	}
	f, mo := a.storage.face, &a.storage.motion
	ink := kitTokens().Ink
	ui.Watch(f.tick.Get, func(_, _ int) { root.Repaint() })
	root.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		if mo.page != "" && f.title.Valid() {
			mo.titleAt = f.title.Bounds()
		}
		if mo.rowAt == nil {
			mo.rowAt = map[string]ui.Rect{}
		}
		for page, el := range f.names {
			if el.Valid() {
				mo.rowAt[page] = el.Bounds()
			}
		}
		page := mo.focus
		from, ok := mo.rowAt[page]
		if !ok || !mo.flying(page) || mo.page != "" && mo.page != page {
			return
		}
		to, k := mo.titleAt, clamp01(float32(mo.zoom.x))
		x, y := rsLerp(from.X, to.X, k), rsLerp(from.Y, to.Y, k)
		size := rsLerp(fontBody, fontPage, k)
		name := func(font float32, face style.Attr, alpha float32) {
			t := pt.ShapeText(names[page], style.Of(style.Font(appFont), face), 0)
			pt.Transform(ui.Scaling(size/font, size/font).Then(ui.Translation(x, y)), func() { pt.Text(t, 0, 0, fadeColor(ink, alpha)) })
		}
		draw := func() {
			name(fontBody, style.Of(style.FontSize(fontBody), style.FontWeight(500)), clamp01(2-2*k))
			name(fontPage, style.Of(style.FontSize(fontPage), style.FontWeight(style.Bold)), clamp01(2*k))
		}
		bar := f.bar.Bounds()
		pt.Clip(ui.Rect{X: r.X - settingsRowPadX, Y: r.Y, W: r.W + 2*settingsRowPadX, H: bar.Y - r.Y}, 0, draw)
		pt.Clip(ui.Rect{X: r.X - settingsRowPadX, Y: bar.Y + bar.H, W: r.W + 2*settingsRowPadX, H: max(r.Y+r.H-bar.Y-bar.H, 0)}, 0, draw)
	})
}

// storageMount runs before a Storage page is built.
func (a *app) storageMount(page string) {
	c := ui.Current()
	st := &a.storage
	mo := &st.motion
	f := &storageFace{c: c, tick: ui.NewSignal(0), names: map[string]ui.Element{}}
	st.face = f
	mo.mount(page, c.Now())
	ui.OnCleanup(func() { mo.unmount(c.Now()) })
	f.loop = ui.OnFrame(func(fr ui.Frame) bool {
		on := mo.advance(fr.Now, f.reduce())
		f.tick.Update(func(n int) int { return n + 1 })
		return on
	})
	measure := func() { mo.measure(a.storageParts(a.messages()), st.shown) }
	measure()
	if f.reduce() {
		mo.advance(c.Now(), true)
	}
	ui.Watch(epoch.Get, func(_, _ int) {
		measure()
		a.storageWake()
	})
}

func (a *app) storageWake() {
	if f := a.storage.face; f != nil {
		a.storage.motion.wake(f.c.Now())
		f.loop.Start()
	}
}

// storagePoint lights the block of a row the pointer moves over. A row that appears under a resting pointer does not count.
func (a *app) storagePoint(row ui.Element, key string) ui.Element {
	mo := &a.storage.motion
	return row.OnPointerMove(func(_, _ float32) { a.storageLight(key, false) }).OnHover(func(in bool) {
		if !in && mo.hover == key {
			a.storageLight("", false)
		}
	})
}

func (a *app) storageLight(key string, fromBar bool) {
	mo := &a.storage.motion
	if mo.hover == key && mo.fromBar == (fromBar && key != "") {
		return
	}
	mo.point(key, fromBar)
	a.storageWake()
}

// storageRowRise brings in row i of the overview. The row a page returns to shows at once, for its name to land on.
func (a *app) storageRowRise(row ui.Element, i int, page string) {
	mo, f := &a.storage.motion, a.storage.face
	home := page != "" && !mo.drillAt.IsZero() && mo.focus == page
	in := func() float32 {
		f.tick.Get()
		if home {
			return 1
		}
		return mo.rowIn(i)
	}
	row.Style(ui.LiveOpacity(in), ui.LivePose(func() style.Transform { return style.Transform{Y: (1 - in()) * storageRowRise} }))
}

// storageDrawn reports whether page has a part in the bar. Offline reading without a folder of its own has none.
func storageDrawn(parts []storagePart, page string) bool {
	return page == "" || slices.ContainsFunc(parts, func(p storagePart) bool { return p.page == page })
}

// storageTotal is the number at the right of the title. It counts with the blocks, so both always tell the same amount.
func (a *app) storageTotal(m locales.Messages) {
	mo, f := &a.storage.motion, a.storage.face
	parts := a.storageParts(m)
	if !storageDrawn(parts, mo.page) {
		return
	}
	text := func() (n, unit string) {
		f.tick.Get()
		now, target := mo.total(parts)
		s := m.OfflineSizeMB("0")
		if now == target || now >= 1<<20 {
			s = sizeText(m, int64(now))
		}
		if i := strings.LastIndex(s, " "); i >= 0 {
			return s[:i], s[i+1:]
		}
		return s, ""
	}
	ui.Row().Style(style.Gap(6), style.Align(style.Baseline), style.NoShrink(true), style.Padding(live(func() style.Edges { return style.Pad(0, max(a.capsRoom()-shelfRight, 0), 0, 0) }))).Children(func() {
		ui.Text(live(func() string { n, _ := text(); return n })).Key("storage-total").Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.SingleLine(true))
		ui.Text(live(func() string { _, u := text(); return u })).Style(style.FontSize(fontTitle), style.FontWeight(600), mutedTextStyle(kitTokens()), style.SingleLine(true))
	})
}

func storageShare(n, all int64) string {
	if all <= 0 || n <= 0 {
		return "0%"
	}
	k := float64(n) / float64(all) * 100
	if k < 1 {
		return "<1%"
	}
	return strconv.Itoa(int(k+0.5)) + "%"
}

// caption explains the number above it. That number has every folder that could be read, so only the others are named.
func (st *storageView) caption(m locales.Messages, parts []storagePart, page string) string {
	var all, cached, one int64
	var failed, here []string
	pending := false
	for _, p := range parts {
		var lost []string
		for _, l := range p.leaves {
			n, ok := st.shown[l.path]
			pending = pending || !ok
			if n < 0 {
				lost = append(lost, l.label)
			}
			n = max(n, 0)
			all += n
			if p.cache {
				cached += n
			}
			if p.page == page {
				one += n
			}
		}
		all := len(lost) == len(p.leaves)
		if p.page == page {
			if all {
				return m.SettingsStorageUnknown()
			}
			here = lost
		}
		if all {
			lost = []string{p.label}
		}
		failed = append(failed, lost...)
	}
	switch {
	case pending && page != "":
		return m.SettingsStorageBusy()
	case pending:
		return m.SettingsStorageCounted()
	case len(here) > 0:
		return m.SettingsStorageTotalExcept(strings.Join(here, m.SettingsListSeparator()))
	case page != "":
		return m.SettingsStorageShare(storageShare(one, all))
	case len(failed) > 0:
		return m.SettingsStorageTotalExcept(strings.Join(failed, m.SettingsListSeparator()))
	case cached > 0:
		return m.SettingsStorageTotalCached(sizeText(m, cached))
	}
	return m.SettingsStorageTotal()
}

func (a *app) storageBar(m locales.Messages) {
	st := &a.storage
	mo, f := &st.motion, st.face
	page := mo.page
	parts := a.storageParts(m)
	if !storageDrawn(parts, page) {
		return
	}
	ui.Row().Style(style.Gap(settingsCtrlGap), style.Align(style.Center), style.Padding(4, settingsRowPadX, 0, settingsRowPadX)).Children(func() {
		ui.Text(live(func() string { return st.caption(m, parts, page) })).Style(style.FontSize(fontBody), mutedTextStyle(kitTokens()), style.Grow(1), style.Shrink(1), style.MinWidth(0),
			ui.LiveOpacity(func() float32 { f.tick.Get(); return mo.captionIn() }))
		settingsTextButtonEnd(m.SettingsStorageRefresh()).Style(style.NoShrink(true)).Disabled(live(func() bool { return st.usage == nil })).OnClick(act(func() {
			if !f.reduce() {
				mo.sweep(f.c.Now())
				a.storageWake()
			}
			a.scanStorage()
		}))
	})

	tk := kitTokens()
	sizeOf := func(key string) (name, size string, ok bool) {
		for _, p := range parts {
			if p.page == key {
				return p.label, st.partSize(m, p), true
			}
			for _, l := range p.leaves {
				if l.path == key && p.page == page {
					return l.label, st.partSize(m, storagePart{leaves: []storageLeaf{l}}), true
				}
			}
		}
		return "", "", false
	}
	box := ui.Box().Key("storage-bar").Role(ui.RoleImage).Label(live(func() string {
		var says []string
		for _, p := range parts {
			switch {
			case page == "":
				says = append(says, p.label+" "+st.partSize(m, p))
			case page == p.page:
				for _, l := range p.leaves {
					says = append(says, l.label+" "+st.partSize(m, storagePart{leaves: []storageLeaf{l}}))
				}
			}
		}
		return strings.Join(says, m.SettingsListSeparator())
	})).Style(style.Height(storageBarH), style.Margin(space3, 0, 0, 0))
	f.bar = box
	size := box.Size()
	width := func() float32 { return ui.Untrack(size.Get).Width }
	block := func(key string) (x, w float32) {
		blocks, _ := mo.layout(parts, width())
		for _, b := range blocks {
			if b.key(parts) == key {
				return b.x, b.w
			}
		}
		return 0, 0
	}
	hit := func(x float32) string {
		if mo.zoom.x != mo.zoom.t { // Blocks still slide past the pointer.
			return ""
		}
		blocks, _ := mo.layout(parts, width())
		for _, b := range blocks {
			if x >= b.x-storageBarGap && x < b.x+b.w+storageBarGap {
				return b.key(parts)
			}
		}
		return ""
	}
	box.OnPointerMove(func(x, _ float32) {
		a.storageLight(hit(x), true)
	})
	box.OnHover(func(in bool) {
		if !in && mo.fromBar {
			a.storageLight("", true)
		}
	})
	pressed := ""
	box.OnPointer(func(e ui.PointerEvent) {
		switch {
		case page != "" || e.Button != 0:
		case e.Kind == ui.PointerPress:
			pressed = hit(e.X)
		case e.Kind == ui.PointerRelease:
			if key := pressed; key != "" && key == hit(e.X) && e.Y >= 0 && e.Y < storageBarH {
				act(func() { a.openSettingsPage(key) })()
			}
			pressed = ""
		}
	})
	box.Style(style.Cursor(func() style.CursorShape {
		f.tick.Get()
		if page == "" && mo.fromBar {
			return style.CursorPointer
		}
		return style.CursorDefault
	}))
	ui.Watch(f.tick.Get, func(_, _ int) { box.Repaint() })
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		blocks, labels := mo.layout(parts, r.W)
		pt.Clip(r, settingsGroupR, func() {
			// What the blocks leave free is a track. The gaps between them show the canvas, as between rows.
			end := float32(0)
			for _, b := range blocks {
				end = max(end, b.x+b.w+2*storageBarGap)
			}
			pt.Fill(ui.Rect{X: r.X + end, Y: r.Y, W: max(r.W-end, 0), H: r.H}, tk.SurfaceSubtle, settingsTileR)
			lit := func(part, leaf int) float32 {
				return float32(mo.light(storageBlock{part: part, leaf: leaf}.key(parts)).x)
			}
			for _, b := range blocks {
				p := parts[b.part]
				storageBlockFill(pt, ui.Rect{X: r.X + b.x, Y: r.Y, W: b.w, H: r.H}, [2]float32{b.rl, b.rr}, r.X+b.from, b.step, b.alpha*lit(b.part, b.leaf), storageInkOf(tk.Dark, p.page), p.cache, storageEdge(tk))
			}
			if !mo.sweepAt.IsZero() {
				if k := float32(mo.now.Sub(mo.sweepAt)) / float32(storageSweepDur); k < 1 {
					w := r.W * 0.3
					edge := fadeColor(tk.Ink, 0)
					pt.FillGradient(ui.Rect{X: r.X - w + (r.W+w)*kitEaseInOut(k), Y: r.Y, W: w, H: r.H},
						ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{{Color: edge}, {Color: fadeColor(tk.Ink, 0.1), At: 0.5}, {Color: edge, At: 1}}}, 0)
				}
			}
			for _, l := range labels {
				a.storageLabel(pt, r, parts, l, l.alpha*lit(l.part, l.leaf), storageInkOf(tk.Dark, parts[l.part].page).text)
			}
		})
	})
	box.Children(func() {
		ui.Show(func() bool { f.tick.Get(); return mo.fromBar }, func() {
			key := mo.hover
			at := func() string {
				f.tick.Get()
				if mo.fromBar {
					key = mo.hover
				}
				return key
			}
			rsTip(live(func() string {
				name, n, ok := sizeOf(at())
				if !ok {
					return ""
				}
				return name + " · " + n
			}), func() float32 { x, w := block(at()); return x + w/2 },
				func() float32 { return 0 }, func() float32 { return size.Get().Width })
		})
	})
}

// storageLabel writes a name and share on a block, upright where only a short Chinese name fits, or nothing.
func (a *app) storageLabel(pt *ui.Painter, r ui.Rect, parts []storagePart, l storageLabel, alpha float32, ink style.Color) {
	const pad, padY, lead, fade = 14, 12, 18, 14
	mo := &a.storage.motion
	p := parts[l.part]
	name := p.label
	n, all := int64(mo.sum(p, true)), int64(0)
	if l.leaf >= 0 {
		name = p.leaves[l.leaf].label
		n, all = int64(mo.size(p.leaves[l.leaf].path).t), n
	} else {
		for _, q := range parts {
			all += int64(mo.sum(q, true))
		}
	}
	face := style.Of(style.FontSize(fontSmall), style.FontWeight(600))
	shape := func(s string, attr style.Attr) *ui.TextLayout {
		return pt.ShapeText(s, style.Of(style.Font(appFont), attr), 0)
	}
	text := shape(name, face)
	need := text.Width + 2*pad
	if k := alpha * clamp01((l.w-need)/fade); k > 0 {
		pt.Text(text, r.X+l.x+pad, r.Y+padY, fadeColor(ink, k))
		pt.Text(shape(storageShare(n, all), style.Of(style.FontSize(fontSmall), style.FontFeatures("tnum"))), r.X+l.x+pad, r.Y+padY+lead, fadeColor(ink, k))
	}
	k := alpha * clamp01((l.w-24)/8) * clamp01((need-l.full)/fade)
	if k <= 0 {
		return
	}
	runes := []rune(name)
	if float32(len(runes))*18+2*padY > r.H {
		return
	}
	for _, c := range runes {
		if !unicode.Is(unicode.Han, c) {
			return
		}
	}
	for i, c := range runes {
		t := shape(string(c), face)
		pt.Text(t, r.X+l.x+(l.w-t.Width)/2, r.Y+padY+float32(i)*18, fadeColor(ink, k))
	}
}

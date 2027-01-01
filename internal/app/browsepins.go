package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// pinRow shows the first page of a pinned source's titles on Browse. Open the source to see more.
// Each row costs a server fetch from an external source, so defer loading until the row is built near the viewport.
// Refetch only when the row is built again after pinRowStale. Keep displaying the previous results and suppress refresh failures.
type pinRow struct {
	items   []*manga
	inLib   map[int]bool
	listing backend.Listing // What items hold.
	more    bool
	loading bool
	err     catalogError
	gen     int
	at      time.Time // Time of the last successful fetch.
	cancel  context.CancelFunc
	stripState
}

const pinRowStale = 15 * time.Minute

func (a *app) isPinned(id string) bool {
	return a.cfg != nil && slices.Contains(a.cfg.PinnedSources, id)
}

// dropPinRow cancels any in-flight request for id, deletes its browse.pins entry,
// and triggers stray/cover reclamation without touching offline copies.
func (a *app) dropPinRow(b *browse, id string) {
	if b == nil {
		return
	}
	r, ok := b.pins[id]
	if !ok {
		return
	}
	if r != nil && r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	delete(b.pins, id)
	a.pruneStrays()
	a.trimCovers()
}

// pruneBrowsePins removes pinned rows whose sources are no longer available or no longer pinned.
func (a *app) pruneBrowsePins(b *browse) {
	if b == nil || len(b.pins) == 0 {
		return
	}
	valid := make(map[string]bool, len(b.sources))
	for _, s := range b.sources {
		valid[s.id] = true
	}
	pruned := false
	for id, r := range b.pins {
		if valid[id] && a.isPinned(id) {
			continue
		}
		if r != nil && r.cancel != nil {
			r.cancel()
			r.cancel = nil
		}
		delete(b.pins, id)
		pruned = true
	}
	if pruned {
		a.pruneStrays()
		a.trimCovers()
	}
}

// pinListing prefers Latest and falls back to Popular for sources without a Latest listing.
func (s source) pinListing() backend.Listing {
	if s.latest {
		return backend.Latest
	}
	return backend.Popular
}

// pinRowOf gets or refreshes a pinned row when it is built, guarding against duplicate requests.
func (a *app) pinRowOf(b *browse, s source) *pinRow {
	if r := b.pins[s.id]; r != nil {
		if !r.loading && !r.at.IsZero() && time.Since(r.at) > pinRowStale {
			a.loadPinRow(b, s, r)
		}
		return r
	}
	if b.pins == nil {
		b.pins = map[string]*pinRow{}
	}
	r := &pinRow{}
	b.pins[s.id] = r
	a.loadPinRow(b, s, r)
	return r
}

func (a *app) loadPinRow(b *browse, s source, r *pinRow) {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	if a.conn == nil || a.sessionCtx == nil {
		r.loading, r.err = false, locales.Messages.BrowseConnectBeforeBrowse
		return
	}
	r.gen++
	gen := r.gen
	r.loading, r.err = true, nil
	q := backend.BrowseQuery{Source: s.id, Listing: s.pinListing(), Cursor: "1"}
	rowCtx, rowCancel := context.WithCancel(a.sessionCtx)
	r.cancel = rowCancel
	conn := a.conn
	a.later(func() func() {
		ctx, cancel := context.WithTimeout(rowCtx, sourceTimeout)
		defer cancel()
		defer rowCancel()
		res, err := conn.Browse(ctx, q)
		if errors.Is(err, backend.ErrIncomplete) {
			err = catalogError(locales.Messages.BrowseSourceResponseIncomplete)
		}
		return func() {
			if gen != r.gen || a.browse != b || b.pins[s.id] != r || !a.isPinned(s.id) {
				return
			}
			r.cancel = nil
			r.loading = false
			if err != nil {
				if len(r.items) == 0 {
					r.err = func(m locales.Messages) string { return m.BrowseSourceNoResponse(errorDetail(m, err)) }
				}
				return
			}
			r.at = time.Now()
			r.items, r.inLib, r.listing, r.more = nil, map[int]bool{}, q.Listing, res.Next != ""
			seen := map[int]bool{}
			for _, n := range res.Items {
				if seen[n.ID] {
					continue
				}
				seen[n.ID] = true
				r.items = append(r.items, a.strayFrom(a.mangaRef(n.ID, n.Title, n.Cover), s.id))
				r.inLib[n.ID] = n.InLibrary
			}
		}
	})
}

// pinRowView keeps the heading in the content area above a horizontally scrolling strip.
func (a *app) pinRowView(m locales.Messages, b *browse, s *source) {
	src := *s
	r := a.pinRowOf(b, src)
	listing := m.BrowseActionLatest()
	if src.pinListing() == backend.Popular {
		listing = m.BrowseActionPopular()
		if src.managed {
			listing = m.LocalShelfAll()
		}
	}
	srcName := src.displayName(m)
	ui.Column().Key("pin" + src.id).Style(style.Padding(0, 0, 18, 0)).Children(func() {
		ui.Row().Style(style.Height(32), style.Gap(10), style.Align(style.Center), style.Padding(a.pagePad(0, shelfRight, 0, 10))).Children(func() {
			a.iconTile(src.icon, srcName, src.ext, 24, 6)
			name := ui.Text(srcName).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
			a.zoomingName(src.id, zoomRow, name, fontTitle, float32(style.Bold))
			ui.Text(joinDot(languageName(m, langGroup(src.lang)), listing)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			ui.Box().Style(style.Grow(1))
			a.pinToggle(m, src.id, srcName, func() bool { return true })
			all := ui.ButtonBase().Key("all").Label(m.BrowseViewAllIn(srcName)).Style(
				style.Height(28), style.Padding(0, 4), style.Gap(2), style.Align(style.Center), style.NoShrink(true),
				style.TextColor(style.Palette.TextMuted),
			).Children(func() {
				ui.Text(m.BrowseViewAll()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
			})
			allHov := ui.NewSignal(false)
			all.OnHover(allHov.Set)
			all.Children(func() {
				animIcon(iconChevronRight, 14, iconAnimOpts{Hovered: allHov.Get, Color: style.Palette.TextMuted})
			})
			all.OnClick(act(func() { a.openSource(src, src.pinListing()) }))
		})

		type mode int
		const (
			pinStrip mode = iota
			pinFailed
			pinEmpty
		)
		modeOf := live(func() mode {
			switch {
			case r.loading && len(r.items) == 0:
				return pinStrip
			case r.err != nil && len(r.items) == 0:
				return pinFailed
			case len(r.items) == 0:
				return pinEmpty
			default:
				return pinStrip
			}
		})
		ui.DynamicOn(modeOf, func(md mode) {
			switch md {
			case pinFailed:
				ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(a.pagePad(10, shelfRight, 12, 0))).Children(func() {
					ui.Box().Style(style.Width(style.Fill), style.MinWidth(0), style.Height(stripCoverH)).Children(func() {
						problemLine(r.err(m), func() { a.loadPinRow(b, src, r) })
					})
				})
			case pinEmpty:
				ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(a.pagePad(10, shelfRight, 12, 0))).Children(func() {
					ui.Box().Style(style.Width(style.Fill), style.MinWidth(0), style.Height(stripCoverH)).Children(func() {
						emptyBlock(m.BrowseSourceEmpty(), "")
					})
				})
			default:
				a.coverStrip(&r.stripState, joinDot(srcName, listing), srcName, func() {
					type shape struct {
						n       int
						loading bool
					}
					ui.DynamicOn(live(func() shape { return shape{len(r.items), r.loading} }), func(sh shape) {
						var sweep coverSweep
						if sh.loading && sh.n == 0 {
							for range 8 {
								sk := ui.Box().Style(style.Width(stripTileW), style.Height(stripCoverH), style.NoShrink(true), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
								sk.Children(func() {
									if !a.reduceMotion {
										sweep.shimmer(nil)
									}
								})
							}
							return
						}
						type card struct {
							item *manga
							mark cardMark
						}
						stripList(joinDot(srcName, listing), func() {
							for i := range sh.n {
								stripTile(func() {
									ui.DynamicOn(live(func() card {
										if i >= len(r.items) {
											return card{}
										}
										item := r.items[i]
										return card{item, a.cardMarkOf(item, r.inLib[item.id])}
									}), func(cd card) {
										if cd.item != nil {
											a.coverCard(cd.item, pinSlot(src.id), cd.mark, "", 1, &sweep)
										}
									})
								})
							}
						})
					})
				})
			}
		})
	})
}

// pinToggle shows on hover or when already pinned in a source row, and stays visible in a pinned strip's heading.
func (a *app) pinToggle(m locales.Messages, id, name string, show func() bool) {
	pinned := live(func() bool { return slices.Contains(a.cfg.PinnedSources, id) })
	pinHov := ui.NewSignal(false)
	pinLabel := live(func() string {
		if pinned() {
			return m.BrowseUnpinSource(name)
		}
		return m.BrowsePinSource(name)
	})
	pin := ui.ButtonBase().Key("pin").Label(pinLabel).Tooltip(pinLabel).Style(
		style.Width(32), style.Height(32), style.Radius(16), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		style.Background(func() style.Color {
			if pinHov.Get() {
				return style.RGBA(128, 128, 128, 0.2)
			}
			return style.Transparent
		}),
	)
	pin.OnHover(pinHov.Set)
	pin.Children(func() {
		ui.Show(func() bool { return pinned() || show() }, func() {
			ui.DynamicOn(pinned, func(isPinned bool) {
				icon, op := iconPin, float32(0.6)
				if isPinned {
					icon, op = iconPinned, 1
				}
				animIcon(icon, 15, iconAnimOpts{Hovered: pinHov.Get, Opacity: op})
			})
		})
	})
	pin.OnClick(act(func() { a.togglePin(id) }))
}

package app

import (
	"math"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The detail strip ends with the way to the Similar page. Opening a detail sends nothing to AniList, so the number and the
// covers appear only once the page has been opened for this work.

const (
	similarEntryCovers = 3
	similarEntryCoverW = 36
	similarEntryCoverH = 48
)

// The strip compares cells by value. Track the visible works even when their count stays the same.
type similarCell struct {
	show   bool
	count  int
	covers int
	art    [similarEntryCovers]*anilist.Media
	urls   [similarEntryCovers]string
}

func (a *app) buildSimilarCell(d *detail) similarCell {
	cell := similarCell{show: a.conn != nil}
	if !cell.show || a.similarInfo == nil {
		return cell
	}
	if match, ok := a.similarInfo.matched[d.m.id]; ok {
		if got := a.similarInfo.results[match.id]; got != nil {
			a.similarInfo.resultsLRU.touch(match.id)
			items := a.similarEntryItems(got)
			cell.count = len(items)
			cell.covers = min(cell.count, similarEntryCovers)
			for i, it := range items[:cell.covers] {
				cell.art[i], cell.urls[i] = it.media, it.media.Cover
			}
		}
	}
	return cell
}

func (a *app) similarEntryItems(got *anilist.Similar) []similarItem {
	return a.similarItems(&similarStep{seed: got.Media, state: loadState{loaded: true}})
}

func stripSimilarWidthWith(measure func(string, stripMeasureAttr) float32, cell similarCell, covers int, m locales.Messages) float32 {
	text := max(13+6+measure(m.SimilarTitle(), stripMeasureSmall), measure(m.SimilarEntryOpen(), stripMeasureSmall)+2+12)
	if cell.count > 0 {
		text = max(text, measure(m.SimilarEntryCount(cell.count), stripMeasureValue))
	}
	if covers > 0 {
		text += 12 + float32(covers)*similarEntryCoverW + float32(covers-1)*6
	}
	return float32(math.Ceil(float64(24 + text)))
}

func (s *stripMemory) clearEntryCovers() {
	s.entryCovers.clear()
	s.entryURLs = [similarEntryCovers]string{}
}

// When one thumbnail changes, reuse the other images and pending requests.
// Old elements must no longer update the new strip's visibility counts.
func (s *stripMemory) keepEntryCovers(urls [similarEntryCovers]string) {
	if s.entryURLs == urls {
		return
	}
	keep := make(map[string]bool, len(urls))
	for _, url := range urls {
		keep[url] = true
	}
	c := &s.entryCovers
	c.generation++
	clear(c.use)
	c.prune(keep)
	s.entryURLs = urls
}

func (a *app) similarEntryArt(d *detail, cell similarCell) {
	d.strip.keepEntryCovers(cell.urls)
	for _, media := range cell.art[:cell.covers] {
		a.similarCoverIn(&d.strip.entryCovers, media, similarEntryCoverW, similarEntryCoverH, radiusSM-2)
	}
}

func (a *app) stripSimilarCell(d *detail, cell similarCell, m locales.Messages, tk uiTokens, fullWidth bool) {
	btn := ui.ButtonBase().Key("strip-similar").Label(m.SimilarEntryAria()).Style(
		style.Padding(6, 12), style.Gap(12), style.Radius(radiusMD), style.Align(style.Center), style.Hover(style.Background(tk.SurfaceHover)))
	if fullWidth {
		btn.Style(style.Grow(1), style.MinWidth(0), style.Justify(style.Start))
	} else {
		btn.Style(style.NoShrink(true))
	}
	btn.OnClick(act(func() { a.openSimilar(d) }))
	btn.Children(func() {
		ui.Column().Style(style.Gap(2), style.NoShrink(true)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Icon(iconSimilar).Style(style.Width(13), style.Height(13), style.TextColor(tk.InkMuted), style.NoShrink(true))
				ui.Text(m.SimilarTitle()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
			})
			if cell.count > 0 {
				ui.Text(m.SimilarEntryCount(cell.count)).Style(style.FontSize(fontBody), style.FontWeight(style.Bold), style.TextColor(tk.Ink), style.SingleLine(true), style.FontFeatures("tnum"))
			}
			ui.Row().Style(style.Gap(2), style.Align(style.Center)).Children(func() {
				ui.Text(m.SimilarEntryOpen()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
				ui.Icon(iconChevron).Style(style.Width(12), style.Height(12), style.TextColor(tk.InkMuted), style.NoShrink(true))
			})
		})
		if cell.covers > 0 {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() { a.similarEntryArt(d, cell) })
		}
	})
}

// stripSimilarPill is the entry where the strip has at most one other thing to show.
func (a *app) stripSimilarPill(d *detail, cell similarCell, m locales.Messages, tk uiTokens) {
	btn := ui.ButtonBase().Key("strip-similar").Label(m.SimilarEntryAria()).Style(
		style.Height(ctrlH-2), style.Padding(0, 14), style.Gap(8), style.Align(style.Center), style.Radius(ctrlH/2-1), style.Hover(style.Background(tk.SurfaceHover)))
	btn.OnClick(act(func() { a.openSimilar(d) }))
	btn.Children(func() {
		ui.Icon(iconSimilar).Style(style.Width(14), style.Height(14), style.TextColor(tk.InkMuted), style.NoShrink(true))
		ui.Text(m.SimilarTitle()).Style(style.FontSize(fontBody), style.FontWeight(500), style.TextColor(tk.Ink), style.SingleLine(true))
		if cell.count > 0 {
			ui.Text(m.SimilarEntryCount(cell.count)).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true), style.FontFeatures("tnum"))
		}
		ui.Icon(iconChevron).Style(style.Width(12), style.Height(12), style.TextColor(tk.InkMuted), style.NoShrink(true))
	})
}

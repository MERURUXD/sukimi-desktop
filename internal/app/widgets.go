package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// On macOS, the app writes desktop widget snapshots through internal/widgetsnap, then requests a timeline refresh via a.shell.reloadWidget.
// Skip widgets when a.widgets is nil, including Windows, demo mode, or missing storage.
//
// Continue Reading shares Home's data and writes when fillHome completes. Leaving the reader, completing a chapter, or entering the main UI
// refreshes stale Home data only, rather than writing a snapshot on each page turn.

// syncWidgets fetches missing or stale Home data. fillHome writes the snapshot when the fetch arrives.
// Avoid openHome: its widget registry refers back here through the reader, which would create an initialization cycle.
func (a *app) syncWidgets() {
	if a.widgets == nil {
		return
	}
	a.syncWidgetStatus()
	if a.conn == nil {
		return
	}
	a.freshenHome()
	if p := a.homePage; p.stats.gen != p.gen {
		a.loadStats(p) // Home stats load when the card appears, but the widget needs them independently of its visibility.
	}
}

// clearWidgets clears shared widget snapshots on logout or server/account switch, invalidates pending writes including snapshots still loading covers, and requests a reload.
func (a *app) clearWidgets() {
	if a.widgets == nil {
		return
	}
	a.widgetLast, a.updatesLast, a.statsLast, a.randomLast, a.randomData = widgetWritten{}, "", "", "", ""
	a.randomFor = widgetInputs{}
	if err := a.widgets.Clear(); err != nil {
		log.Printf("Could not remove the widget snapshot: %v", err)
	}
	a.reloadWidgets(widgetKinds...)
}

// syncWidgetStatus follows disconnect, recovery, offline mode, expired authorization, and connection to the main UI.
// Keep the last content and mark it offline when disconnected or when reauthentication is required.
func (a *app) syncWidgetStatus() {
	if a.widgets == nil {
		return
	}
	status := widgetsnap.OK
	if a.conn == nil || a.outage || a.screen == screenLogin {
		status = widgetsnap.Offline
	}
	changed, err := a.widgets.SetStatus(status)
	if err != nil {
		log.Printf("Could not update the widget snapshot state: %v", err)
	}
	if changed {
		a.reloadWidgets(widgetKinds...)
	}
}

// widgetsBeforeQuit refreshes Home before quitting from the reader, whose normal exit has not run. Quit waits for the refresh and snapshot write through widgetsPending.
// Once the pending progress save finishes, readprogress starts another refresh and invalidates the in-flight fetch through homeStale.
func (a *app) widgetsBeforeQuit() {
	if a.widgets != nil && a.screen == screenReader {
		a.homeStale()
		a.syncWidgets()
	}
}

// widgetsPending reports whether required Home data is being fetched or any snapshot is still writing.
func (a *app) widgetsPending() bool {
	return a.widgets != nil && (a.widgetWrites > 0 || a.homePage != nil && (a.homePage.loading || a.homePage.week.loading || a.homePage.stats.loading))
}

var widgetKinds = []widgetsnap.Kind{widgetsnap.Continue, widgetsnap.Updates, widgetsnap.Stats, widgetsnap.Random}

func (a *app) reloadWidgets(kinds ...widgetsnap.Kind) {
	if a.shell.reloadWidget == nil {
		return
	}
	for _, k := range kinds {
		a.shell.reloadWidget(string(k))
	}
}

type continueWrite struct {
	item widgetsnap.ContinueItem
	src  coverSrc
	blur bool
}

// widgetWritten records the last Continue Reading payload before covers and the Home fetch that produced it.
// If payload and fetch are both unchanged, skip cover requests, disk writes, and reload requests. Page saves can bump the library revision without refreshing recent reads.
// A reader exit or app quit refreshes recent reads. Still write for a new Home fetch even if the payload matches, to keep snapshot timestamps current.
type widgetWritten struct {
	home  *homePage
	rev   int
	acct  string
	lang  string
	empty string
	works []continueWrite
}

func (w widgetWritten) same(o widgetWritten) bool {
	return w.home == o.home && w.rev == o.rev && w.acct == o.acct && w.lang == o.lang && w.empty == o.empty &&
		slices.Equal(w.works, o.works)
}

// widgetInputs holds non-Home data dependencies that can invalidate snapshots without a Home reload.
// day and bgm affect Random Picks only: midnight changes the batch and a Bangumi association edit invalidates the snapshot.
type widgetInputs struct {
	hide, blur bool // NSFW preferences.
	marks      int
	shelves    shelfDisplayRev
	lang, day  string
	bgm        int
}

func (a *app) widgetInputs() widgetInputs {
	return widgetInputs{a.nsfwHides(), a.nsfwBlurs(), a.marks.rev, a.shelfDisplay().rev, a.widgetLang(), a.now.Format(time.DateOnly), a.bangumiRev}
}

// widgetsWait reports whether it is still unknown what widgets must hide.
func (a *app) widgetsWait(in widgetInputs) bool {
	return (in.hide || in.blur) && (a.nsfwPending() || !a.personalMarksKnown()) || a.shelfDisplayPending()
}

// widgetsFeedback tracks privacy, NSFW markers, library, and locale, rewriting from already fetched data when those change.
func (a *app) widgetsFeedback() {
	p := a.homePage
	if a.widgets == nil {
		return
	}
	// Random Picks depends only on the library and has a separate freshness check from widgets that use Home fetches.
	// Do not let Continue Reading's newer widgetsFor checkpoint hide a library change that excludes a now-started work.
	if a.randomFor != a.widgetInputs() {
		a.writeRandomWidget()
	}
	if p == nil {
		return
	}
	// When Home becomes stale outside Home, fetch it for the widgets rather than waiting for navigation. fillHome then writes snapshots.
	// Reader saves can mark Home stale without fetching; syncWidgets catches up when the reader closes.
	if p.stale && a.screen == screenMain {
		a.syncWidgets()
		return
	}
	if a.widgetsFor != a.widgetInputs() {
		a.writeContinueWidget(p)
		a.writeUpdatesWidget(p)
		a.writeStatsWidget(p)
	}
}

// writeContinueWidget selects recent reads the same way as Home, but ignores the session reveal override.
// Replace hidden works with later eligible entries, include only blurred covers under blur, and wait until NSFW marks arrive.
// Resolve and downscale covers off the UI thread, reusing local files when available.
func (a *app) writeContinueWidget(p *homePage) {
	if a.widgets == nil || a.account.Key() == "" || p.recent == nil {
		return
	}
	in := a.widgetInputs()
	if a.widgetsWait(in) {
		return
	}
	a.widgetsFor = in
	var nodes []backend.Read
	for _, n := range p.recent {
		if !a.offHome(a.strayFrom(a.mangaRef(n.Manga.ID, n.Manga.Title, n.Manga.Cover), n.Manga.SourceID)) {
			nodes = append(nodes, n)
		}
	}
	picked := &homePage{}
	picked.fill(nodes, len(p.recent) >= backend.RecentReadsLimit, a.now.Unix(), a.personalRepresentative)
	msgs := locales.In(in.lang)
	var works []continueWrite
	for _, r := range picked.reads {
		m := a.homeManga(r)
		pr := progressOf(r)
		blur := a.coverHidden(m)
		works = append(works, continueWrite{
			item: widgetsnap.ContinueItem{
				Manga: r.Manga, Chapter: r.Target.Chapter.ID, Title: r.title, ChapterName: r.Target.Chapter.Name,
				Next: r.Target.Next, Page: pr.page, Pages: pr.pages, Unread: r.unread, ReadAt: r.at,
				Meta: joinDot(r.author, r.sourceName, homeMangaStatus(msgs, r.status)), Sensitive: blur,
			},
			src:  m.coverSrc(),
			blur: blur,
		})
	}
	data := widgetsnap.ContinueData{Items: make([]widgetsnap.ContinueItem, 0, len(works))}
	if len(works) == 0 {
		data.Empty = widgetsnap.AllRead
		if !picked.anyRead {
			data.Empty = widgetsnap.NeverRead
		}
	}
	next := widgetWritten{home: p, rev: p.recentRev, acct: linkAccount(a.account), lang: in.lang, empty: data.Empty, works: works}
	if next.same(a.widgetLast) {
		return
	}
	a.widgetLast = next
	covers := make([]widgetCover, len(works))
	for i, w := range works {
		covers[i] = widgetCover{w.item.Manga, w.src, w.blur}
	}
	a.writeWidget(widgetsnap.Continue, covers, func(got []coverGot) any {
		for i, w := range works {
			it := w.item
			it.Cover, it.Tint = got[i].name, got[i].tint
			it.Sensitive = it.Sensitive && it.Cover != ""
			data.Items = append(data.Items, it)
		}
		return data
	})
}

type widgetCover struct {
	manga int
	src   coverSrc
	blur  bool
}

// coverGot holds the saved cover filename and its dominant #rrggbb; color is empty if too pale, both empty when no cover was obtained.
type coverGot struct{ name, tint string }

// writeWidget resolves covers in the background, reusing disk files. fill builds the payload for kind from the individual cover results.
// Request the system reload only after a successful write; wait for widgetWrites on quit.
func (a *app) writeWidget(kind widgetsnap.Kind, covers []widgetCover, fill func([]coverGot) any) {
	head := widgetsnap.Head{Account: linkAccount(a.account), UpdatedAt: a.now.Unix(), Lang: a.widgetLang()}
	store, s, ctx, disk := a.widgets, a.conn, a.sessionCtx, a.coverCache()
	stamp := store.Stamp(kind)
	a.widgetWrites++
	reload := a.shell.reloadWidget
	go func() {
		got := make([]coverGot, len(covers))
		var pics []widgetsnap.Picture
		for i, c := range covers {
			if c.src.path == "" {
				continue
			}
			img, err := readCover(ctx, s, disk, c.src, func(b []byte) (image.Image, error) { return decodeImage(b) })
			if err != nil {
				continue
			}
			got[i].name = widgetCoverName(c.manga, c.src, c.blur)
			pics = append(pics, widgetsnap.Picture{Name: got[i].name, Image: img, Blur: c.blur})
			if hue, sat, ok := coverTint(img); ok {
				col := hsl(hue, sat, 0.5)
				got[i].tint = fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B)
			}
		}
		written, err := store.Write(kind, stamp, head, fill(got), pics)
		if err != nil {
			log.Printf("Could not write the %s widget snapshot: %v", kind, err)
		}
		if written && reload != nil {
			reload(string(kind))
		}
		a.post(func() {
			a.widgetWrites--
			a.finishTrackingQuit()
		})
	}()
}

// widgetCoverName reuses names for unchanged covers, but changes the name when stamp changes even if the URL is unchanged.
// Use a separate blurred name so changing the setting never reuses the other variant.
func widgetCoverName(manga int, src coverSrc, blur bool) string {
	sum := sha256.Sum256([]byte(src.path + "\x00" + src.stamp))
	name := fmt.Sprintf("%d-%s", manga, hex.EncodeToString(sum[:6]))
	if blur {
		name += "-b"
	}
	return name + ".jpg"
}

// widgetLang keeps widgets in the UI locale, including the system locale in automatic mode.
func (a *app) widgetLang() string {
	if a.shell.locale != nil && strings.HasPrefix(a.shell.locale(), "en") {
		return "en"
	}
	return "zh-Hans"
}

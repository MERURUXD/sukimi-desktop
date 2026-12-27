package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/rewind"
	"github.com/MERURUXD/sukimi-desktop/internal/seam"
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type page struct {
	step            int // Index into the reader's chapter path.
	num             int // Zero-based page number within the chapter.
	total           int
	path            string
	local           bool       // Use the local copy; path is empty.
	image           *ui.Bitmap // Keep decoded bitmaps near the current screen and release distant ones to limit memory use.
	aspect          float32    // Retain the aspect ratio after releasing the bitmap so strip placeholders keep their height.
	width           float32    // Processed pixel width for Original Size.
	orig            float32    // Original aspect ratio: cropping can change aspect, but spread pairing uses the original dimensions.
	data            []byte     // Keep original bytes in a separate preload window so decoding, filter changes, and cropping can reuse them without another download.
	reload          int        // Reload generation; discard results from earlier loads of this page.
	look            pageLook   // Processing settings used to produce image.
	loading         bool
	err             catalogError // While set, block automatic retries until the user retries, except as errFetch and errShown allow.
	errFetch        bool         // err came from fetching the bytes, not from processing them.
	errShown        bool         // err arrived while the page was on screen. A failed prefetch gets one more try when the page is shown.
	upscaled        *ui.Bitmap
	upscaleKey      string
	upscaleDecision upscale.Decision
	upscalePending  bool
	upscaleDone     bool
	upscaleErr      catalogError
	upscaleRev      uint64
	upscaleTargetH  int
	upscaleLook     pageLook
	edges           *seam.Edges // Compact pre-crop border summary for split-spread detection; retained after bitmap trim.
	edgesLoading    bool
}

// step identifies a chapter by its detail and chapter ID. A refreshed chapter list can move its index.
type step struct {
	d  *detail
	id int
}

// chapter returns the current chapter entry, or an ID-only entry if it left the list.
func (s step) chapter() chapter {
	if i := s.d.indexOf(s.id); i >= 0 {
		return s.d.chapters[i]
	}
	return chapter{id: s.id}
}

// beside moves one chapter in the direction of delta in this title's source order, passing over uploads the source has replaced.
// From such an upload, move relative to its replacement.
func (s step) beside(delta int) (step, bool) {
	replaced := s.d.replacements()
	id := s.id
	if to, ok := replaced[id]; ok {
		id = to
	}
	i := s.d.indexOf(id)
	if i < 0 {
		return step{}, false
	}
	for j := i + delta; j >= 0 && j < len(s.d.chapters); j += delta {
		if to := s.d.chapters[j].id; replaced[to] == 0 {
			return step{s.d, to}, true
		}
	}
	return step{}, false
}

// Use onward, after, before, and ahead for chapter navigation and ordering.
// With one source, use its chapter order; with multiple sources, use the session path (readerroute.go).
func (r *reader) after(s step) (step, bool) {
	o := r.onward(s)
	return o.to, o.kind == onGo
}

func (r *reader) before(s step) (step, bool) {
	if r.rt != nil {
		_, to, ok := r.rt.back(s)
		return to, ok
	}
	return s.beside(-1)
}

func (r *reader) ahead(from, to step) bool {
	if r.rt != nil {
		return r.rt.ahead(from, to)
	}
	return from.d.indexOf(from.id) < to.d.indexOf(to.id)
}

func (r *reader) stepOf(p page) step { return r.path[p.step] }

func (r *reader) here() step { return r.stepOf(r.pages[r.index]) }

// pageKey pairs a chapter ID with a page number. It survives index shifts when chapters are joined and anchors scrolling in strip mode.
type pageKey [2]int

func (r *reader) key(p page) pageKey { return pageKey{r.path[p.step].id, p.num} }

// find returns the page's current index or -1 if it is gone. Async callbacks and retained controls must resolve the key instead of reusing an old index.
func (r *reader) find(k pageKey) int {
	return slices.IndexFunc(r.pages, func(p page) bool { return r.key(p) == k })
}

type upscaleViewKey struct {
	viewW, viewH float32
	scale        float32
	zoom         float32
	stripWidth   float64
	fit          string
	mode         string
	twoUp        bool
}

type reader struct {
	cfg *config
	// d is the opening detail: use it for the title, cover, and saved layout. Chapter data and the chapter menu follow the page's step.
	d      *detail
	layout // Start with the default reading layout, then apply saved per-work settings where enabled.
	// path lists the loaded chapters in reading order. page.step indexes it.
	// Prepending chapters shifts indices, so callbacks keep a step or pageKey,
	// not an index.
	path  []step
	pages []page
	index int
	// revived counts the reconnects seen (see retryFailedLoads). A load that began before the
	// latest one may still fail because of the outage, so its failure gets one more try.
	revived int
	// Page elements by key; pageAt uses their bounds to find the page under a context click.
	pageEls map[pageKey][]ui.Element
	// In-flight chapter loads by join mode. A higher-priority join request upgrades the existing load instead of starting another.
	// replaceSeq and replaceReq tag joinReplace loads so stale chapter jumps are discarded.
	fetching   map[step]int
	replaceSeq uint64
	replaceReq map[step]uint64
	// ctx is canceled when leaving the reader or resetting the session. loads
	// tracks individual image requests so removing or reloading a page can
	// cancel it without stopping the other requests (see cancelStaleLoads).
	ctx   context.Context
	stop  context.CancelFunc
	loads map[pageKey]*pageLoad
	// home is the work detail that supplies the members; it can be nil when no such detail is attached.
	// rt is the multi-source session path, nil for single-source reading. reroute holds path changes to apply when a chapter load succeeds.
	// hint describes the source change in the toolbar; ask holds the open candidate panel.
	home    *detail
	rt      *route
	reroute map[step]rerouted
	// unfinished is the chapter a route change leaves without finishing it
	// (see rerouted.finish). Do not mark it read when moving forward. Clear
	// after the chapter change reaches trackProgress.
	unfinished    step
	hint          routeHint
	ask           *routeAsk
	notice        string
	bookmarkError string
	// cross holds the current chapter transition and crossSeq changes on each replacement (readercross.go).
	// ended records local completion from trackProgress or stripEnds for the completion notice, not server acknowledgment. miss holds a failed next-chapter prefetch.
	// pushed is a pending advance from chapter end, including Continue Reading in strip mode. Leaving the end invalidates it (stillPushed).
	// pulled is the symmetric pending turn backward from chapter start. Leaving page 0 half 0 invalidates it (stillPulled).
	cross    crossing
	crossSeq uint64
	ended    map[step]bool
	miss     missed
	pushed   bool
	pulled   bool
	// Strip-end blocks with buttons. stripTap must not turn a page in these hit areas.
	edgeEls map[pageKey]ui.Element
	// end is nil unless the completion view is open (readerend.go). pull measures the extra drag past the strip's end.
	// Use a signal so the end indicator updates even when pull resets to zero; pullAt records the last drag.
	end    *readerEnd
	pull   *ui.Signal[float32]
	pullAt time.Time
	// endAsked records each list's generation when confirmEnd starts checking it. An unchanged list, pending check, or newer chapter cannot verify the end.
	endAsked map[*detail]uint64

	// cur is the chapter receiving progress; a nil detail means tracking has not started. readprogress uses openedPage, openedHalf, turned, and back to interpret navigation.
	cur         step
	curTotal    int
	openedPage  int
	openedHalf  int
	turned      bool
	back        bool
	landingOnly bool // Read-only landing page (e.g. timeline jump); skip progress writes until the user turns a page or switches chapters.
	tracked     spot
	tapX, tapY  float32 // Strip pointer-down position; only a nearby release counts as a tap.
	tapDown     bool
	reloading   bool
	savingPages bool
	reloads     int

	preload     int
	look        pageLook // Current page processing settings.
	accelerated bool
	previewing  bool  // Preview only on visible pages, without changing prefetch or super-resolution settings.
	pin         []int // Pinned two-page spread; see spreads.go.
	pinEnd      bool  // Keep a provisional joinPrepend spread anchored to the chapter's last page until its dimensions are known.
	half        int   // Half of a split wide page in reading order, with zero first. Ignored when the page is not split.
	// Last displayed dimensions of the spread. settlePan corrects the offset after loading, cropping, a pin change, or window resize.
	layoutKnown    bool // At least one page aspect is known, so the spread has usable dimensions.
	shapeKnown     bool // All page aspects in the spread are known.
	shownW, shownH float32
	// Filter slider values initialized from settings when the reader opens.
	bright, warm float64

	zoom, panX, panY float32
	dragging         bool
	dragX, dragY     float32
	viewW, viewH     float32 // Image viewport dimensions from the previous frame.
	click            pageClick
	glide            zoomGlide
	swipe            pageSwipe
	gauge            zoomGauge
	wheelAcc         float32
	wheelAt          time.Time

	list        legacyListState
	stripWidth  float64 // Match ui.Slider's float64 binding.
	lastVisible int

	barSince time.Time
	barHeld  bool // Hold the bars while hovered, keyboard-focused, seeking, or using a toolbar popover or non-page menu. Restart the idle timeout afterward.
	px, py   float32

	pop       readerPop
	chList    legacyListState
	chMotion  popMotion
	setMotion popMotion
	// Chapter search text, the last query applied to scrolling, and the matching source indices (newest first; nil without a search).
	chQuery, chMatched string
	chShown            []int
	// Hide the layout and direction buttons if the title does not fit; settings still offers them. Measure toolsW only while all toolbar controls are visible.
	topNarrow bool
	toolsW    float32
	// Update seek during reader shifts, not on every frame; a frame update could replace a drag value before OnChange sees it.
	seek        float64
	compareOrig bool // Hold O to show the original while image enhancement is enabled.
	// A look-back at earlier chapters (readerrewind.go): the saved original place, a chapter pick that may start one, and the top-centre note.
	rewind        *rewind.Entry
	rewindPending *rewind.Entry // a look-back held apart, so reading on meanwhile neither moves nor saves it, until its chapter replaces the pages
	rewindPick    *rewind.Entry
	returned      rewind.Spot
	returning     *rewind.Spot // the original place being returned to, until its chapter loads
	continuing    *rewind.Spot // the look-back place being continued, until its chapter loads
	landing       *rewind.Spot // a read-only timeline landing, until its chapter replaces the pages; trackProgress applies it after the chapter change
	lookBackAt    *rewind.Spot // a timeline landing still choosing its look-back, until sibling editions load
	scrolled      bool         // user input moved the strip since the position was last tracked
	resume        resumeNote
	resumeSeq     uint64
	peek          bool // Held from the settings panel: fade the panel out to check the page underneath without closing it.
	scrub         int  // One-based page under the finger on the Touch Bar scrubber, or zero when not scrubbing.
	upscaleRev    uint64
	upscaleView   upscaleViewKey
	// Increment for each committed crop or filter change, independently of the super-resolution revision.
	lookRev uint64
	// Split-spread detection cache and Route A merged bitmaps / upscale state (stitch.go).
	seams          map[seamKey]seam.Result
	stitched       map[stitchKey]*stitchedEntry
	stitchToast    stitchToast
	stitchToastSeq uint64
	stitchToasted  map[pageKey]bool
}

type readerPop uint8

const (
	popNone readerPop = iota
	popChapters
	popSettings
)

// List chapters from the current chapter's source, not necessarily the source that opened the reader.
func (r *reader) listed() *detail { return r.here().d }

// chapterAt maps a menu row to its source index, using search matches or the newest-first order.
func (r *reader) chapterAt(row int) int {
	if r.chShown != nil {
		return r.chShown[row]
	}
	return len(r.listed().chapters) - 1 - row
}

// Row of the current chapter in the unfiltered, newest-first menu.
func (r *reader) chapterRow() int {
	d := r.listed()
	return len(d.chapters) - 1 - d.indexOf(r.here().id)
}

// Toggling the chapter menu resets the search and centers the current chapter.
func (r *reader) openChapterMenu() {
	r.rewindPick = nil // A pick armed by an earlier, cancelled 「选择章节…」.
	r.toggle(popChapters)
	r.chQuery, r.chMatched, r.chShown = "", "", nil
	r.chList.ScrollTo(r.chapterRow(), style.Center)
}

func (r *reader) toggle(p readerPop) {
	if r.pop == p {
		r.pop = popNone
	} else {
		r.pop = p
	}
}

const barIdle = 3 * time.Second

// Match the web reader: pointer movement near the top or bottom wakes the toolbar, but movement in the middle does not.
const barWake = 96

// Use separate retention windows for original compressed bytes (roughly 1 MB per page) and decoded bitmaps (tens of MB, more after super-resolution).
// Keep original bytes by preload screens. Retain bitmaps separately with tighter, page-based limits and decode them as needed.
const (
	keepBehind   = 2 // Screens of original bytes kept behind the current screen.
	decodeBehind = 2 // Decoded pages kept behind the current screen.
	decodeAhead  = 4 // Maximum decoded pages kept ahead of the current screen.
	// Bitmaps beyond the current screen also have to fit these budgets, or large pages would hold hundreds of MB.
	// One screen on each side stays regardless of size, so a single page turn never waits for a decode.
	decodeBudget  = 96 << 20
	upscaleBudget = 128 << 20
	upscaleArea   = 4 // Every upscaling model doubles both dimensions.
	// Cap in-flight loads before starting background work. Pages on the current screen can bypass the cap.
	loadLimit    = 6
	maxZoom      = 5
	stripDefault = 50
	stripMin     = 20
	stripMax     = 100
	segMax       = 60 // Above this chapter length, use a slider instead of overly narrow page segments.
)

func (a *app) newReader(d *detail) *reader {
	r := &reader{d: d, preload: a.cfg.readerPreload(),
		fetching: map[step]int{}, replaceReq: map[step]uint64{}, zoom: 1, stripWidth: stripDefault, pull: ui.NewSignal(float32(0))}
	r.useCfg(a.readerCfgFor(r))
	r.list.Key = func(i int) any { return r.key(r.pages[i]) }
	r.chList.Key = func(row int) any { return r.listed().chapters[r.chapterAt(row)].id }
	return r
}

// readerOrigin records where opening began. Once the loading reader is visible, validate that it is still the active reader instead.
type readerOrigin struct {
	screen  screen
	section string
	detail  *detail
}

func (a *app) readerOrigin() readerOrigin {
	o := readerOrigin{screen: a.screen, section: a.section, detail: a.detail}
	if a.screen == screenOffline && a.off != nil {
		o.detail = a.off.open
	}
	return o
}

const readerOpenWait = 350 * time.Millisecond

// openChapter opens chapter i in d from details, including a member of a combined work, or from Offline.
// from identifies the entrance animation anchor. If the page list is slow, reveal the reader first and wait there.
func (a *app) openChapter(d *detail, i int, from string) { a.openReaderAt(d, i, from, readerStart{}) }

// openChapterAlone opens a detail loaded for reading from Home, History, Updates, or Downloads.
// With multiple sources, the reader can own the work detail, load its members, and follow the same session path used when opening from details.
func (a *app) openChapterAlone(d *detail, i int, from string) {
	a.openReaderAt(d, i, from, readerStart{alone: true})
}

// readerStart selects the work detail and optional preplanned route for opening the reader.
type readerStart struct {
	alone bool // Open without an existing detail view; the reader can own the multi-source work detail.
	// When resumeWork already chose the next chapter, home is the planning detail and path ends at the chapter being opened.
	// hint is the toolbar notice to show on entry.
	home *detail
	path workch.Path
	hint routeHint
	// landingPage, when hasLandingPage is true, opens directly on that zero-based page
	// without mutating chapter lastPage or abusing rewind state.
	landingPage    int
	hasLandingPage bool
	// lookBack, when non-nil, installs a look-back entry on entry so jumping back
	// to an earlier chapter preserves the saved reading place via rewind protection.
	lookBack *rewind.Entry
	// lookBackLater asks the reader to choose the look-back once the work's
	// sibling editions load (settleTimelineLookBack), for a timeline jump that
	// found no saved place in its own edition.
	lookBackLater bool
}

func (a *app) openReaderAt(d *detail, i int, from string, st readerStart) {
	m := a.messages()
	// If opening fails, cancel the separate work detail prepared for resume.
	abandon := func() {
		if h := st.home; h != nil && h != a.detail {
			h.cancelWorkDetail()
		}
	}
	if i < 0 || i >= len(d.chapters) {
		abandon()
		return
	}
	if a.libraryWriting {
		abandon()
		a.say(m.ReaderLibraryUpdating())
		return
	}
	a.enterFrom(from)
	ch := d.chapters[i]
	a.cancelReaderRequest()
	a.readerRequest++
	request := a.readerRequest
	origin := a.readerOrigin()
	reqCtx, reqCancel := context.WithCancel(a.sessionCtx)
	a.readerReqCancel = reqCancel
	a.readerReqDetail = origin.detail
	load, ctx, loadMeta := a.pageLoader(), reqCtx, a.metaLoader(d)
	// Record pending metadata writes and the current sequence. Writes that complete during opening may be absent from both the fetched result and the pending set.
	inFlight, stamp, clears, acks := a.metaWrites.pending(d.m.id), a.metaWrites.seq, a.metaWrites.clears, a.metaWrites.acks
	// A restore during opening cannot mark this detail for bookmark refresh yet: it is not installed in the reader.
	restores := a.restoreMark()
	gen, post := a.gen, a.post
	var opening *reader
	finished := false
	valid := func() bool {
		if gen != a.gen || request != a.readerRequest {
			return false
		}
		if opening != nil {
			return a.reader == opening && a.screen == screenReader
		}
		return a.readerOrigin() == origin
	}
	a.later(func() func() {
		defer reqCancel()
		// Share the same opening delay between showing a loading reader and waiting for work settings. The page list can take longer; on a settings timeout, keep the saved layout.
		metaCtx, cancel := context.WithTimeout(ctx, readerOpenWait)
		defer cancel()
		type metaResult struct {
			meta map[string]string
			err  error
		}
		got := make(chan metaResult, 1)
		go func() {
			m, err := loadMeta(metaCtx)
			got <- metaResult{m, err}
		}()
		timer := time.AfterFunc(readerOpenWait, func() {
			post(func() {
				if finished || !valid() || d.indexOf(ch.id) < 0 {
					return
				}
				opening = &reader{d: d}
				a.enterReader(opening)
			})
		})
		paths, err := load(ctx, ch.id)
		timer.Stop()
		var mr metaResult
		if err == nil {
			// Even if the page list takes longer, use a settings result already available before checking the timeout.
			select {
			case mr = <-got:
			default:
				select {
				case mr = <-got:
				case <-metaCtx.Done():
					mr.err = metaCtx.Err()
				}
			}
		}
		meta, metaErr := mr.meta, mr.err
		return func() {
			finished = true
			if request == a.readerRequest {
				a.readerReqCancel = nil
				a.readerReqDetail = nil
			}
			if !valid() {
				abandon()
				return
			}
			if err != nil {
				abandon()
				if opening != nil {
					a.closeReader()
				}
				if !errors.Is(err, context.Canceled) {
					a.fail(readerLoadMessage(a.messages(), err))
				}
				return
			}
			// A live refresh may have replaced the snapshot and moved the chapter index. Look it up again by ID.
			i := d.indexOf(ch.id)
			if i < 0 {
				abandon()
				if opening != nil {
					a.closeReader()
				}
				return
			}
			fetched := false
			var server map[string]string // What the server confirmed, without unconfirmed writes.
			if w := &a.metaWrites; w.clears != clears {
				// If settings were cleared during opening, discard the fetched metadata and keep only writes since clearing began.
				d.readerMeta = w.since(d.m.id, w.clearedAt)
			} else if metaErr != nil {
				log.Printf("Could not fetch this title's reading settings; using the settings kept on this device: %v", metaErr)
			} else if meta != nil {
				// Writes confirmed while opening are the server's too, though the fetch may predate them.
				server = maps.Clone(meta)
				maps.Copy(server, a.metaWrites.ackedSince(d.m.id, acks))
				maps.Copy(meta, inFlight)
				maps.Copy(meta, a.metaWrites.since(d.m.id, stamp))
				d.readerMeta, fetched = meta, true
			}
			ch := d.chapters[i]
			r := a.newReader(d)
			r.home = st.home
			if r.home == nil {
				r.home = a.workHome(d)
			}
			_, works := a.conn.(backend.Works)
			own := st.alone && r.home == nil && works
			if own {
				r.home = d
			}
			// The record is keyed by the work home, known only now.
			if fetched {
				a.mergeServerPrefs(r, server)
			}
			r.useCfg(a.readerCfgFor(r))
			a.readerScope, a.prefsConfirm, a.prefsDone = scopeWork, false, ""
			r.path, r.pages = []step{{d, ch.id}}, pagesOf(0, paths)
			if st.hasLandingPage && st.landingPage >= 0 && st.landingPage < len(r.pages) {
				r.index = st.landingPage
				r.landingOnly = true
			} else if ch.inProgress() && ch.lastPage < len(r.pages) {
				r.index = ch.lastPage
			}
			if opening == nil {
				a.enterReader(r)
			} else {
				a.reader = r
			}
			if fetched {
				a.pushPrefs()
			}
			if own {
				// After the reader hosts the detail, load membership and any member chapter lists.
				a.initWorkDetail(d)
			}
			if a.restoredSince(restores) {
				// A restore may have made the held page bookmarks stale. Now that the reader hosts this detail, mark it for refresh.
				a.refetchLivePageMarks()
			}
			if st.home != nil {
				r.rt = &route{home: st.home, path: st.path, dupes: map[int]bool{}}
				a.setHint(st.hint)
			}
			a.loadReaderPace()
			// Restore a saved look-back first, so tracking the opening page already leaves progress alone.
			if st.lookBack != nil {
				r.rewind = st.lookBack
				a.saveRewind()
				a.note(resumeStarted)
			} else {
				a.offerResume()
				if st.lookBackLater && r.rewind == nil && r.home != nil && r.home.work != nil {
					at := rewind.Spot{Manga: d.m.id, Chapter: ch.id, Page: r.pages[r.index].num, Name: ch.name}
					r.lookBackAt = &at
				}
			}
			a.readerMoved()
			a.settleTimelineLookBack()
			if r.mode == "strip" {
				r.list.ScrollTo(r.index, style.Start)
			}
		}
	})
}

func (a *app) enterReader(r *reader) {
	// Animate expansion only from the main screen. An active theme transition takes priority over the root camera.
	a.dropMotion()
	if a.screen == screenMain && !a.reduceMotion && a.shift == nil {
		a.motion = &readerMotion{screenShot: screenShot{taken: a.markDoor}}
		a.bookmarkZoomDoor(a.motion)
	}
	a.reader, a.screen = r, screenReader
	a.syncAwake()
}

func chapterPages(ctx context.Context, s backend.Books, id int) ([]string, error) {
	pages, err := s.ChapterPages(ctx, id)
	if err != nil {
		return nil, readerPagesError{cause: err}
	}
	if len(pages) == 0 {
		return nil, readerPagesError{cause: errReaderNoPages}
	}
	return pages, nil
}

var errReaderNoPages = errors.New("reader: chapter has no pages")

type readerPagesError struct{ cause error }

func (e readerPagesError) Error() string { return e.text(locales.In("en")) }

func (e readerPagesError) Unwrap() error { return e.cause }

func (e readerPagesError) text(m locales.Messages) string {
	if errors.Is(e.cause, errReaderNoPages) {
		return m.ReaderNoPages()
	}
	return m.ReaderPagesLoadFailed(errorDetail(m, e.cause))
}

func readerLoadMessage(m locales.Messages, err error) string {
	if errors.Is(err, errReaderNoPages) {
		return m.ReaderNoPages()
	}
	var pagesErr readerPagesError
	if errors.As(err, &pagesErr) {
		return pagesErr.text(m)
	}
	return m.ReaderPagesLoadFailed(errorDetail(m, err))
}

func pagesOf(at int, l pageList) []page {
	out := make([]page, len(l.paths))
	for k, p := range l.paths {
		out[k] = page{step: at, num: k, total: len(l.paths), path: p, local: l.local}
	}
	return out
}

// Larger join modes supersede smaller ones for the same in-flight chapter load.
const (
	joinAppend   = iota // Append without leaving the current page.
	joinAppendGo        // Append and enter its first page after the reader tries to turn past the end before the next chapter is ready.
	joinPrepend         // Prepend and land on its last page.
	joinReplace         // Replace the page list and start at a saved in-progress page when available, or the first page.
)

func (a *app) fetchChapter(r *reader, s step, how int) {
	markReplace := func() {
		if how != joinReplace {
			return
		}
		r.replaceSeq++
		if r.replaceReq == nil {
			r.replaceReq = map[step]uint64{}
		}
		r.replaceReq[s] = r.replaceSeq
	}
	if old, ok := r.fetching[s]; ok {
		r.fetching[s] = max(old, how)
		markReplace()
		return
	}
	r.fetching[s] = how
	markReplace()
	load, ctx, revived := a.pageLoader(), a.readerCtx(r), r.revived
	a.later(func() func() {
		paths, err := load(ctx, s.id)
		return func() {
			how := r.fetching[s]
			delete(r.fetching, s)
			reqSeq := r.replaceReq[s]
			delete(r.replaceReq, s)
			re, rerouting := r.reroute[s]
			delete(r.reroute, s)
			if a.reader != r {
				return
			}
			// Clear the matching loading capsule before applying the result; a discarded result or silent append needs no replacement capsule.
			if r.cross.kind == crossLoading && r.cross.to == s {
				r.cross = crossing{}
			}
			// Recheck adjacency and request freshness before applying success or failure: the path or target may have changed while in flight.
			// Otherwise an append can skip intervening chapters, a stale jump or prepend can hijack the reader, or a failure can show on the wrong chapter.
			switch how {
			case joinAppend, joinAppendGo:
				if next, _ := r.after(r.path[len(r.path)-1]); next != s {
					return
				}
			case joinPrepend:
				if prev, _ := r.before(r.path[0]); prev != s || !r.stillPulled() {
					return
				}
			case joinReplace:
				if reqSeq != r.replaceSeq {
					// A superseded jump must not leave its target's pending look-back or landing state for a later jump to consume.
					if r.rewindPending != nil && r.rewindPending.At.Chapter == s.id {
						r.rewindPending = nil
						if r.continuing != nil && r.continuing.Chapter == s.id {
							r.continuing = nil
						}
					}
					if r.landing != nil && r.landing.Chapter == s.id {
						r.landing = nil
						if r.continuing != nil && r.continuing.Chapter == s.id {
							r.continuing = nil
						}
					}
					if r.returning != nil && r.returning.Chapter == s.id {
						r.returning = nil
					}
					return
				}
			}
			// Leaving the end invalidates the pending turn (stillPushed). A late success only appends;
			// a late failure is recorded without a capsule, so another turn past the end can retry.
			gone := how == joinAppendGo && !r.stillPushed()
			if err != nil {
				if gone {
					how = joinAppend
				}
				if r.rewindPending != nil && r.rewindPending.At.Chapter == s.id {
					r.rewindPending = nil
					if r.continuing != nil && r.continuing.Chapter == s.id {
						r.continuing = nil
					}
				}
				if r.landing != nil && r.landing.Chapter == s.id {
					r.landing = nil
				}
				if r.returning != nil && r.returning.Chapter == s.id {
					r.returning = nil
				}
				if how == joinAppend && revived != r.revived {
					a.fetchChapter(r, s, how)
					return
				}
				a.crossFail(s, how, re, rerouting, err)
				return
			}
			if r.miss.to == s {
				r.miss = missed{}
			}
			// In strip mode, appending makes the chapter reachable by scrolling; respect auto-advance being turned off while loading.
			if how == joinAppend && r.mode == "strip" && !a.cfg.autoNext() {
				return
			}
			if gone {
				how = joinAppend
			}
			left := r.here()
			switch how {
			case joinAppend, joinAppendGo:
				if how == joinAppendGo {
					r.index = len(r.pages)
				}
				r.path = append(r.path, s)
				r.pages = append(r.pages, pagesOf(len(r.path)-1, paths)...)
			case joinPrepend:
				r.path = slices.Insert(r.path, 0, s)
				for i := range r.pages {
					r.pages[i].step++
				}
				add := pagesOf(0, paths)
				r.pages = append(add, r.pages...)
				r.index = len(add) - 1
			case joinReplace:
				from := r.rewindSpot()
				r.path, r.pages, r.index = []step{s}, pagesOf(0, paths), 0
				if c := s.chapter(); c.inProgress() && c.lastPage < len(r.pages) {
					r.index = c.lastPage
				}
				if p := r.returnPage(s); p >= 0 && p < len(r.pages) {
					r.index = p
				}
				if e := r.rewindPending; e != nil {
					r.rewindPending = nil
					if e.At.Chapter == s.id {
						if from.Manga == e.Origin.Manga && from.Chapter == e.Origin.Chapter {
							e.Origin = from // Pages turned there while this loaded move the way back with them.
						}
						r.rewind = e
						a.saveRewind()
						a.note(resumeStarted)
					}
				}
				if rerouting && r.rt != nil {
					r.rt.path = re.path
					a.setHint(re.hint)
					if !re.finish {
						r.unfinished = r.cur
					}
				}
			}
			// A silent append leaves the current page, zoom, and notices alone.
			if how != joinAppend {
				r.lastVisible = r.index
				r.pin = nil // Clear the old spread pin on chapter entry; prepending can also shift page indices.
				r.pinEnd = false
				r.half = 0
				if how == joinPrepend {
					r.half = 1 // Enter a split last page at its second half when going backward.
					if r.double() {
						sp := r.spread()
						r.index, r.pin = sp[0], slices.Clone(sp)
						r.pinEnd = len(sp) > 1
					}
				}
				r.notice = ""
				r.stitchToast = stitchToast{}
				r.pushed = false
				r.pulled = false
				r.end = nil // The completion view belonged to the old end of the page table.
				a.resetZoom()
			}
			switch how {
			case joinAppendGo:
				a.crossed(left, s, true)
			case joinPrepend:
				a.crossed(left, s, false)
			case joinReplace:
				a.cross(crossing{kind: crossJump, from: left, to: s})
			}
			if r.mode == "strip" && how != joinAppend {
				r.list.ScrollTo(r.index, style.Start)
			}
			// A user-directed chapter change counts as input; background prefetch does not.
			a.readerShift(how != joinAppend)
		}
	})
}

// shownRange returns the current spread in paged mode, or the visible rows in strip mode.
func (r *reader) shownRange() (first, last int) {
	if r.mode == "strip" {
		if first, last := r.list.Visible(); last >= first && first == r.index && last < len(r.pages) {
			return first, last
		}
		if r.lastVisible >= r.index && r.lastVisible < len(r.pages) {
			return r.index, r.lastVisible
		}
		return r.index, r.index
	}
	sp := r.spread()
	return sp[0], sp[len(sp)-1]
}

// perScreen converts preload screens to page slots: two-up mode counts two pages per screen.
func (r *reader) perScreen() int {
	if r.double() {
		return 2
	}
	return 1
}

// window bounds the page slots for which we retain the original image bytes.
func (r *reader) window() (lo, hi int) {
	first, last := r.shownRange()
	return first - keepBehind*r.perScreen(), last + r.preload*r.perScreen()
}

// decodeWindow bounds retained bitmaps; decoded images use a tighter window than the original bytes.
func (r *reader) decodeWindow() (lo, hi int) {
	return r.fitWindow(decodeBudget, 1)
}

// upscaleWindow bounds upscaled bitmaps. Its budget per page area is smaller, so it stays within decodeWindow.
// Pages leaving it reload from the disk cache.
func (r *reader) upscaleWindow() (lo, hi int) {
	return r.fitWindow(upscaleBudget, upscaleArea)
}

// fitWindow extends the shown range within decodeBehind and decodeAhead while the added pages fit budget.
// A page costs its decoded size times area. It keeps one screen on each side, then favors pages ahead.
func (r *reader) fitWindow(budget, area int) (lo, hi int) {
	first, last := r.shownRange()
	minLo, maxHi := first-decodeBehind, last+min(r.preload*r.perScreen(), decodeAhead)
	lo, hi = max(minLo, first-r.perScreen()), min(maxHi, last+r.perScreen())
	guess := r.decodedBytes(first, 0)
	cost := func(i int) int { return area * r.decodedBytes(i, guess) }
	for i := lo; i <= hi; i++ {
		if i < first || i > last {
			budget -= cost(i)
		}
	}
	for lo > minLo || hi < maxHi {
		next := hi + 1
		if hi == maxHi || lo > minLo && hi-last > first-lo+1 {
			next = lo - 1
		}
		if budget -= cost(next); budget < 0 {
			break
		}
		lo, hi = min(lo, next), max(hi, next)
	}
	return lo, hi
}

// decodedBytes returns the bitmap size of page i, guess until its dimensions are known, or 0 outside the loaded pages.
func (r *reader) decodedBytes(i, guess int) int {
	if i < 0 || i >= len(r.pages) {
		return 0
	}
	p := &r.pages[i]
	if p.aspect <= 0 || p.width <= 0 {
		return guess
	}
	return int(4 * float64(p.width) * float64(p.width) / float64(p.aspect))
}

// trimBitmaps drops the bitmaps outside their windows. Call it after the shown range or page dimensions change.
func (r *reader) trimBitmaps() {
	dlo, dhi := r.decodeWindow()
	ulo, uhi := r.upscaleWindow()
	for i := range r.pages {
		p := &r.pages[i]
		if i < dlo || i > dhi {
			p.image = nil
		}
		if i < ulo || i > uhi {
			p.clearUpscale()
		}
	}
	r.trimStitched(dlo, dhi, ulo, uhi)
}

func (a *app) readerMoved() { a.readerShift(true) }

// readerSettled updates the view after passive changes, such as prefetch or a member list arriving, without recording reader input.
func (a *app) readerSettled() { a.readerShift(false) }

func (a *app) readerShift(input bool) {
	r := a.reader
	if r.double() {
		if len(r.pin) == 0 {
			r.pin = slices.Clone(r.spread())
		}
	} else {
		r.pin = nil
		r.pinEnd = false
	}
	lo, hi := r.window()
	for i := range r.pages {
		if i < lo || i > hi {
			r.pages[i].data = nil
		}
	}
	r.trimBitmaps()
	a.followRoute()
	a.recheckReadAheadSources()
	a.holdOpenChapters()
	a.loadPages()
	a.ensureWindowEdges()
	a.prepareStitchedSpreads()
	a.scheduleReaderUpscale()
	// While offline, do not prefetch an unsaved chapter. Report its absence only when the reader tries to continue.
	// Strip mode requires auto-advance to append, and a failed prefetch waits for an explicit retry or a turn past the end.
	if next, ok := r.after(r.path[len(r.path)-1]); hi >= len(r.pages)-1 && ok && r.miss.to != next &&
		(r.mode != "strip" || a.cfg.autoNext()) && (a.conn != nil || a.offlineHas(next.id)) {
		a.fetchChapter(r, next, joinAppend)
	}
	if hi >= len(r.pages)-1 {
		a.confirmEnd(false)
	}
	a.settleCross()
	if input {
		a.noteForcedSoloForStitch()
	}
	r.seek = float64(r.pages[r.index].num + 1)
	a.trackProgress(input)
}

// pageLoad tracks an in-flight image request and the page's reload generation when it started.
type pageLoad struct {
	reload int
	cancel context.CancelFunc
}

// readerCtx lazily derives a reader download context from the session.
func (a *app) readerCtx(r *reader) context.Context {
	if r.ctx == nil {
		r.ctx, r.stop = context.WithCancel(a.sessionCtx)
	}
	return r.ctx
}

// stopLoads cancels outstanding page lists and images. The old reader would
// discard their results anyway, so do not keep using network or decoding time.
func (r *reader) stopLoads() {
	if r.stop != nil {
		r.stop()
	}
}

// cancelStaleLoads stops requests for removed pages, superseded reloads, or
// pages outside the retention window, and resets loading state for remaining
// pages so they can reload if visited again. Their results would be discarded
// anyway, but without cancellation they could continue using resources outside
// loadLimit and starve prefetch for the current window.
func (r *reader) cancelStaleLoads() {
	if len(r.loads) == 0 {
		return
	}
	lo, hi := r.window()
	for key, l := range r.loads {
		k := r.find(key)
		if k < 0 || r.pages[k].reload != l.reload || k < lo || k > hi {
			l.cancel()
			delete(r.loads, key)
			if k >= 0 && r.pages[k].reload == l.reload {
				r.pages[k].loading = false
			}
		}
	}
}

// loadPages fills missing pages in this order: visible, ahead, then behind.
// Defer background work at loadLimit; visible pages can start without waiting for a slot.
func (a *app) loadPages() {
	r := a.reader
	r.cancelStaleLoads()
	first, last := r.shownRange()
	lo, hi := r.window()
	dlo, dhi := r.decodeWindow()
	busy := 0
	for _, p := range r.pages {
		if p.loading {
			busy++
		}
	}
	start := func(i int, shown bool) {
		if i < 0 || i >= len(r.pages) || !shown && busy >= loadLimit {
			return
		}
		p := r.pages[i]
		look := r.look
		if shown && r.previewing {
			// Baked-in brightness and warmth cannot be undone losslessly. During a live preview, use a neutral base if supported.
			if r.canPreviewTone() {
				look.bright, look.warm = 100, 0
			} else {
				look.bright, look.warm = int(r.bright), int(r.warm)
			}
		}
		retry := shown && p.errFetch && !p.errShown
		if p.loading || p.err != nil && !retry || p.image != nil && p.look == look || p.data != nil && (i < dlo || i > dhi) {
			return
		}
		busy++
		a.loadPage(i, look)
	}
	for i := first; i <= last; i++ {
		start(i, true)
	}
	for i := last + 1; i <= hi; i++ {
		start(i, false)
	}
	for i := first - 1; i >= lo; i-- {
		start(i, false)
	}
}

// loadPage reuses original bytes when available, processes the image off-thread, and retains data according to the windows at completion.
func (a *app) loadPage(i int, look pageLook) {
	r := a.reader
	p := &r.pages[i]
	p.loading, p.err = true, nil
	want, key, base := *p, r.key(*p), r.look
	needEdges := r.stitching() && p.edges == nil
	ctx, cancel := context.WithCancel(a.readerCtx(r))
	l := &pageLoad{want.reload, cancel}
	if r.loads == nil {
		r.loads = map[pageKey]*pageLoad{}
	}
	r.loads[key] = l
	read, revived := a.pageReader(r.stepOf(want), want), r.revived
	a.later(func() func() {
		// Process pages even outside the bitmap window to learn their dimensions and catch decode errors before they are shown.
		var shown shownPage
		var edges *seam.Edges
		process := func(data []byte) (err error) {
			shown, edges, err = processPageWithEdges(data, look, needEdges)
			return err
		}
		data, err := want.data, error(nil)
		if data == nil {
			data, err = read(ctx, process)
		} else {
			err = process(data)
		}
		processing := err != nil && data != nil // Bytes arrived but image processing failed.
		// Do not report failures from canceled page loads.
		if err != nil && ctx.Err() == nil {
			log.Printf("Could not load the page: %v", err)
		}
		return func() {
			if r.loads[key] == l {
				delete(r.loads, key)
			}
			// Canceled work is no longer needed: the reader closed, the page
			// was removed, or a reload replaced it. Do not set a page error.
			stale := ctx.Err() != nil
			cancel()
			if a.reader != r || stale {
				return
			}
			// Resolve by key because adjoining chapter loads can move page indices.
			k := r.find(key)
			if k < 0 || r.pages[k].reload != want.reload {
				return
			}
			p := &r.pages[k]
			p.loading = false
			lo, hi := r.window()
			keep := k >= lo && k <= hi
			// A preview base remains valid only while the same committed settings are active.
			if look != r.look && (!r.previewing || base != r.look) {
				// Keep fetched bytes in the retention window so the new settings can be applied without another download.
				if keep && data != nil {
					p.data = data
				}
				a.loadPages()
				return
			}
			if err != nil {
				if !processing && revived != r.revived {
					a.loadPages()
					return
				}
				if processing {
					// Keep only the format and size so the error does not retain image bytes.
					format, size := sniff(data), len(data)
					p.err = func(m locales.Messages) string {
						return m.ReaderImageDecodeFailed(readerMediaFormat(m, format), size, errorDetail(m, err))
					}
				} else {
					p.err = detailOf(err)
				}
				first, last := r.shownRange()
				p.errFetch, p.errShown = !processing, k >= first && k <= last
				if r.double() && r.pinEnd {
					if sp := r.spread(); slices.Equal(r.pin, sp) && r.canClearPinEnd(sp) {
						r.pinEnd = false
					}
				}
				a.loadPages()
				return
			}
			p.aspect, p.width, p.orig = float32(shown.w)/float32(shown.h), float32(shown.w), shown.orig
			if edges != nil {
				p.edges = edges
				r.updateSeamsAround(k)
			}
			a.syncPinnedSpread()
			if keep {
				p.data = data
			}
			r.trimBitmaps() // Pages can arrive in any order, and these dimensions may shrink the windows around earlier ones.
			if dlo, dhi := r.decodeWindow(); k >= dlo && k <= dhi {
				p.image, p.look = shown.bmp, look
				if look == r.look {
					a.scheduleReaderUpscale()
				}
			}
			a.ensureWindowEdges()
			a.prepareStitchedSpreads()
			a.loadPages()
			a.trackProgress(false) // Once dimensions are known, reassess whether the two-up spread includes the last page.
		}
	})
}

// canClearPinEnd reports whether a provisional joinPrepend spread has enough decoded
// dimensions and same-chapter preceding seam information to release its last-page anchor.
func (r *reader) canClearPinEnd(sp []int) bool {
	if len(sp) == 0 || slices.ContainsFunc(sp, func(i int) bool { return r.pages[i].orig == 0 }) {
		return false
	}
	if !r.stitching() {
		return true
	}
	prev := sp[0] - 1
	if prev < 0 || r.pages[prev].step != r.pages[sp[0]].step {
		return true
	}
	p := r.pages[prev]
	if p.err != nil {
		return true
	}
	if _, ok := r.seamResult(prev); ok {
		return true
	}
	return p.orig != 0 && p.edges != nil
}

// syncPinnedSpread reconciles a pinned two-up spread after page dimensions or seams arrive,
// returning true if the pinned spread changed.
func (a *app) syncPinnedSpread() bool {
	r := a.reader
	if !r.double() {
		return false
	}
	prevIndex := r.index
	prevPin := slices.Clone(r.pin)
	sp := r.spread()
	if !slices.Equal(r.pin, sp) {
		if r.pinEnd && len(r.pin) > 1 {
			if last := r.pin[len(r.pin)-1]; last < len(r.pages) {
				r.index, r.pin = last, nil
				sp = r.spread()
			}
		} else if len(r.pin) > 1 && r.index >= 0 && r.index < len(r.pages) {
			// Keep a forward-anchored spread at r.index instead of adopting a global chapterSpreads pair that could pull an earlier page back on screen.
			sp = spreadFromStitched(r.pages, true, r.cfg.offsetFirst(), r.stitchFn(), r.index)
		}
		r.pin = slices.Clone(sp)
		r.pinEnd = false
		if len(sp) > 0 {
			r.index = sp[0]
			if r.index != prevIndex {
				r.seek = float64(r.pages[r.index].num + 1)
				if !r.turned {
					r.openedPage = r.pages[r.index].num
				}
			}
		}
		a.maybeToastStitchRepin(prevPin, sp)
		return true
	}
	if r.pinEnd && r.canClearPinEnd(sp) {
		r.pinEnd = false
	}
	return false
}

func decodePage(data []byte) (*ui.Bitmap, error) {
	if err := checkImagePixels(data); err != nil {
		return nil, err
	}
	return ui.DecodeBitmap(data)
}

// readerMediaFormat localizes detected ISO media brands for display.
func readerMediaFormat(m locales.Messages, format string) string {
	if brand, ok := strings.CutPrefix(format, "iso:"); ok {
		return m.ReaderMediaBrand(brand)
	}
	return format
}

func sniff(data []byte) string {
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		return "iso:" + string(data[8:12]) // AVIF / HEIC
	}
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0x0a {
		return "JPEG XL"
	}
	return http.DetectContentType(data)
}

func (a *app) retryPage(k pageKey) {
	r := a.reader
	if i := r.find(k); i >= 0 {
		r.pages[i].err = nil
		a.readerMoved()
	}
}

// retryFailedLoads reloads what failed while the server was unreachable: page images and the next-chapter prefetch.
// Loads still in flight are retried if they fail. Images that arrived but could not be processed, and chapter changes
// the reader asked for, still wait for a retry.
func (a *app) retryFailedLoads() {
	r := a.reader
	if r == nil || len(r.pages) == 0 {
		return
	}
	r.revived++
	failed := false
	for i := range r.pages {
		if p := &r.pages[i]; p.err != nil && p.errFetch {
			p.err, failed = nil, true
		}
	}
	if r.miss.to != (step{}) && r.miss.how == joinAppend {
		r.miss, failed = missed{}, true
	}
	if failed {
		a.readerSettled()
	}
}

func (a *app) turn(delta int) {
	r := a.reader
	if r == nil {
		return
	}
	// Treat completion as a screen after the final page: turn backward to return; there is nowhere to turn forward.
	if r.end != nil {
		if delta < 0 {
			a.unfinish()
		}
		return
	}
	r.notice, r.bookmarkError = "", ""
	autoNext := r.allowAutoNext(delta, a.cfg.autoNext())
	from := r.here()
	t := r.target(delta, autoNext)
	switch {
	case t.past < 0:
		if prev, ok := r.before(r.path[0]); ok {
			r.pulled = true
			a.fetchChapter(r, prev, joinPrepend)
		}
	case t.past > 0:
		// A turn counts only once the end is visible. Scroll a tall strip page to its bottom first; a loading last page cannot count yet.
		if !r.seesEnd() {
			if r.mode == "strip" {
				r.list.ScrollToEnd()
			}
			return
		}
		r.pushed = true
		// Retry an inconclusive end check when the reader explicitly turns past the last page.
		a.confirmEnd(true)
		// Stay on the same spread and keep the strip's scroll position so the waiting capsule stays anchored.
		a.pastEnd(autoNext)
		return
	}
	if t.held {
		a.cross(crossing{kind: crossHeld, from: from, to: r.path[slices.Index(r.path, from)+1]})
		if r.mode == "strip" && r.seesEnd() {
			return
		}
	}
	a.showSpread(t.index, t.pin, t.half)
	if to := r.here(); to != from {
		a.crossed(from, to, delta > 0)
	}
}

// turnTarget describes the destination spread without moving the reader. A past value of -1 or 1 means the turn would leave the page table.
// held means the next chapter is appended, but auto-advance is off and the forward turn stops on this chapter's last spread.
type turnTarget struct {
	index int
	pin   []int
	half  int
	past  int
	held  bool
}

// allowAutoNext reports whether a turn in delta may cross into the next chapter.
// If auto-advance held at the last page, another forward turn explicitly requests continuation.
func (r *reader) allowAutoNext(delta int, autoNext bool) bool {
	return autoNext || delta > 0 && r.cross.kind == crossHeld
}

// target computes a turn without changing state, so a trackpad gesture can preview the same neighboring spread.
func (r *reader) target(delta int, autoNext bool) turnTarget {
	// Visit both halves of a split page before leaving it.
	if h := r.half + delta; r.halved() && (delta == 1 || delta == -1) && h >= 0 && h <= 1 {
		return turnTarget{index: r.index, half: h}
	}
	// When the strip is already at the bottom with multiple short pages visible, r.index trails the last page;
	// treat a forward turn as past-end (or hold at an appended chapter boundary) instead of scrolling in place.
	if r.mode == "strip" && delta > 0 && len(r.pages) > 0 && r.seesEnd() {
		if !autoNext && r.pages[r.index].step != r.pages[len(r.pages)-1].step {
			return turnTarget{index: r.index, half: r.half, held: true}
		}
		return turnTarget{index: r.index, pin: r.pin, half: r.half, past: 1}
	}
	// Continue from the current spread in two-up mode; do not pair pages again from the start of the chapter.
	cur := r.spread()
	t := turnTarget{index: cur[len(cur)-1] + 1}
	if delta < 0 {
		t.index = cur[0] - 1
		if prev := prevOfStitched(r.pages, r.double(), r.cfg.offsetFirst(), r.stitchFn(), cur); prev != nil {
			t.index, t.pin = prev[0], prev
		}
	} else if t.index < len(r.pages) {
		t.pin = spreadFromStitched(r.pages, r.double(), r.cfg.offsetFirst(), r.stitchFn(), t.index)
	}
	// A turn beyond either end leaves the spread intact. Clamping to the final page could change its two-up pairing.
	switch {
	case t.index < 0:
		return turnTarget{index: r.index, pin: r.pin, half: r.half, past: -1}
	case t.index >= len(r.pages):
		return turnTarget{index: r.index, pin: r.pin, half: r.half, past: 1}
	}
	// Even if the next chapter is prefetched, stop at the current chapter when auto-advance is off.
	if delta > 0 && !autoNext && r.pages[t.index].step != r.pages[r.index].step {
		t.index, t.pin, t.held = r.index, cur, true
	}
	if !r.double() || !slices.Contains(t.pin, t.index) {
		t.pin = nil
	}
	// When turning backward, remember the second half even if the new page is still loading and its width is unknown.
	switch {
	case t.index == r.index:
		t.half = r.half // No move: keep the current half.
	case delta < 0:
		t.half = 1
	}
	return t
}

// splits separates a wide page only in split mode. In two-up mode wide pages already stand alone; splitting a gapless strip would disrupt the seams.
func (r *reader) splits(i int) bool {
	return r.maySplit() && pageWide(r.pages[i])
}

func (r *reader) maySplit() bool {
	if !r.cfg.ReaderSplit {
		return false
	}
	if r.mode == "strip" {
		return r.gap
	}
	return !r.double()
}

// halved reports whether paged mode shows one half of the current page.
func (r *reader) halved() bool { return r.mode != "strip" && r.splits(r.index) }

// firstHalfLeft follows the paged reading direction, including the saved paged direction in strip mode.
func (r *reader) firstHalfLeft() bool {
	dir := r.mode
	if dir == "strip" {
		dir = r.dir
	}
	return dir != "rtl"
}

func (r *reader) double() bool { return r.mode != "strip" && r.twoUp }

// spread returns the displayed page indices. Single-page mode uses only the current index.
func (r *reader) spread() []int {
	return pickSpreadStitched(r.pages, r.double(), r.cfg.offsetFirst(), r.stitchFn(), r.index, r.pin)
}

func (a *app) show(i int) { a.showSpread(i, nil, 0) }

// showSpread resets zoom and updates prefetch and reading progress for a page jump.
// Apply the pinned pairing before readerMoved so it uses the spread actually shown.
func (a *app) showSpread(i int, pin []int, half int) {
	r := a.reader
	// Waiting UI and a pending turn past the end belong to the old page and half.
	if i != r.index || half != r.half {
		r.dropWait()
	}
	r.index, r.lastVisible, r.pin, r.pinEnd, r.half = i, i, pin, false, half
	// Dismiss the page menu on navigation so it cannot act on a different spread.
	if a.pageMenuOpen() {
		a.menu = nil
	}
	a.resetZoom()
	if r.mode == "strip" {
		r.list.ScrollTo(i, style.Start)
	}
	a.readerMoved()
}

func (r *reader) forward(left bool) int {
	if left == (r.mode == "rtl") {
		return 1
	}
	return -1
}

// goChapter replaces the page table with chapter s only after its pages load successfully.
func (a *app) goChapter(s step) {
	r := a.reader
	if s == r.here() {
		r.replaceSeq++
		return
	}
	a.fetchChapter(r, s, joinReplace)
}

func (a *app) setMode(mode string) {
	a.setModeFor(a.perWork(), mode)
}

func (a *app) setWorkMode(mode string) {
	a.setModeFor(a.canPerWork(), mode)
}

func (a *app) setModeFor(perWork bool, mode string) {
	cfg := a.cfg
	if perWork {
		cfg = a.rc()
	}
	if mode == cfg.layout().mode {
		return
	}
	a.editPrefsFor(perWork, func(c *config) { c.setReading(mode) }, "dir", "strip")
}

// reflow rebuilds the layout for the new mode while keeping the current page.
func (a *app) reflow() {
	r := a.reader
	a.trimAhead()
	a.syncLook()
	a.show(r.index)
}

func (a *app) resetZoom() {
	r := a.reader
	r.zoom, r.dragging, r.glide = 1, false, zoomGlide{}
	r.stopSlide()
	r.click.cancel() // Do not carry a pending click into a new page or layout.
	r.homePan()
	// Record the size used for the initial pan. settlePan restores the starting corner as unknown dimensions arrive.
	aspect, _ := r.layoutShape(r.spread(), r.halved())
	r.layoutKnown = aspect > 0
	aspect, _ = r.spreadShape()
	r.shapeKnown = aspect > 0
	r.shownW, r.shownH = r.shownSize()
}

// If the spread overflows, start at the top and at the leading edge of the reading direction.
func (r *reader) homePan() {
	w, h := r.shownSize()
	r.panX, r.panY = r.homeOf(w, h)
}

func (r *reader) homeOf(w, h float32) (x, y float32) {
	if r.fit == "screen" {
		return 0, 0
	}
	y = max(0, (h-r.viewH)/2)
	if x = max(0, (w-r.viewW)/2); r.mode == "rtl" {
		x = -x
	}
	return x, y
}

func (r *reader) zoomAt(x, y, scale float32) { r.zoomTo(x, y, r.zoom*scale) }

// zoomTo keeps the image point under (x, y) fixed unless the new pan reaches a boundary.
func (r *reader) zoomTo(x, y, z float32) {
	z = min(maxZoom, max(1, z))
	cx, cy := x-r.viewW/2, y-r.viewH/2
	r.panX = cx - (cx-r.panX)*z/r.zoom
	r.panY = cy - (cy-r.panY)*z/r.zoom
	r.zoom = z
	r.clampPan()
	r.glide = zoomGlide{}
}

func (r *reader) clampPan() {
	w, h := r.shownSize()
	mx, my := max(0, (w-r.viewW)/2), max(0, (h-r.viewH)/2)
	r.panX, r.panY = min(mx, max(-mx, r.panX)), min(my, max(-my, r.panY))
}

// spreadShape returns the aspect ratio and pixel width of the spread, or zeros until every page has known dimensions.
func (r *reader) spreadShape() (aspect, width float32) { return r.shapeOf(r.spread(), r.halved()) }

// pageFrame is the fitted spread frame. Both pages share its height and derive their widths from their aspect ratios.
type pageFrame struct {
	width, height float32
}

func (r *reader) frameOf(sp []int, halved bool) pageFrame {
	w, h := r.fitSize(r.layoutShape(sp, halved))
	return pageFrame{width: w, height: h}
}

func (f pageFrame) pageWidth(aspect float32, pages int) float32 {
	if aspect > 0 {
		return f.height * aspect
	}
	return f.width / float32(max(1, pages))
}

// layoutShape estimates an unloaded page's dimensions from the mean of the known pages.
// This keeps the first page at the shared height while the other page's decode or crop is pending.
func (r *reader) layoutShape(sp []int, halved bool) (aspect, width float32) {
	if !halved {
		if e := r.readyStitched(sp); e != nil && e.aspect > 0 {
			return e.aspect, float32(e.w)
		}
	}
	var known, missing int
	for _, i := range sp {
		p := r.pages[i]
		if p.aspect == 0 {
			missing++
			continue
		}
		known++
		aspect, width = aspect+p.aspect, width+p.width
	}
	if known == 0 {
		return 0, 0
	}
	if missing > 0 {
		n := float32(known)
		aspect += float32(missing) * aspect / n
		width += float32(missing) * width / n
	}
	if halved {
		return aspect / 2, width / 2
	}
	return aspect, width
}

func (r *reader) shapeOf(sp []int, halved bool) (aspect, width float32) {
	if !halved {
		if e := r.readyStitched(sp); e != nil && e.aspect > 0 {
			return e.aspect, float32(e.w)
		}
	}
	for _, i := range sp {
		p := r.pages[i]
		if p.aspect == 0 {
			return 0, 0
		}
		aspect, width = aspect+p.aspect, width+p.width
	}
	if halved {
		return aspect / 2, width / 2
	}
	return aspect, width
}

func (r *reader) shownSize() (float32, float32) {
	f := r.frameOf(r.spread(), r.halved())
	return f.width * r.zoom, f.height * r.zoom
}

// fitSize applies the chosen fit mode to the spread before interactive zoom.
func (r *reader) fitSize(aspect, width float32) (float32, float32) {
	if aspect == 0 || r.viewW == 0 || r.viewH == 0 {
		return r.viewW, r.viewH
	}
	w, h := r.viewW, r.viewW/aspect
	switch {
	case r.fit == "height" || r.fit == "screen" && h > r.viewH:
		w, h = r.viewH*aspect, r.viewH
	case r.fit == "original" && width > 0:
		w, h = width, width/aspect
	}
	return w, h
}

// settlePan resets an unzoomed spread to its starting corner at first layout and when all dimensions arrive; otherwise it clamps pan to the new bounds.
func (r *reader) settlePan() {
	layoutAspect, _ := r.layoutShape(r.spread(), r.halved())
	layoutKnown := layoutAspect > 0
	aspect, _ := r.spreadShape()
	known := aspect > 0
	w, h := r.shownSize()
	if layoutKnown == r.layoutKnown && known == r.shapeKnown && w == r.shownW && h == r.shownH {
		return
	}
	firstLayout := layoutKnown && !r.layoutKnown
	fullArrived := known && !r.shapeKnown
	if r.zoom == 1 && (firstLayout || fullArrived) {
		r.homePan()
	} else {
		r.clampPan()
	}
	r.layoutKnown, r.shapeKnown, r.shownW, r.shownH = layoutKnown, known, w, h
}

// An overflowing fitted spread should pan before the wheel turns the page, even without interactive zoom.
func (r *reader) overflows() bool {
	w, h := r.shownSize()
	return w > r.viewW+0.5 || h > r.viewH+0.5
}

func (a *app) stripScroll(ev ui.ScrollEvent) bool {
	r := a.reader
	if ev.Mods&zoomMods() == 0 {
		return false
	}
	if !isZoomMods(ev.Mods) || ev.Momentum {
		return true
	}
	before := r.stripWidth
	switch {
	case ev.DY < 0:
		r.stripWidth += 10
	case ev.DY > 0:
		r.stripWidth -= 10
	default:
		return false
	}
	r.stripWidth = min(stripMax, max(stripMin, r.stripWidth))
	r.noteGauge(before, r.stripWidth)
	return true
}

func (a *app) stripPinch(p ui.Pinch) {
	if p.Scale == 1 {
		return
	}
	r := a.reader
	before := r.stripWidth
	r.stripWidth = min(stripMax, max(stripMin, r.stripWidth*float64(p.Scale)))
	r.noteGauge(before, r.stripWidth)
}

const (
	readerBarW = 920
	sideGap    = 8
	menuW      = 280
	panelPad   = 18
)

func (a *app) readerView() {
	c := ui.Current()
	size := c.Size()
	ui.DynamicOn(live(func() *reader { return a.reader }), func(r *reader) {
		if r == nil {
			return
		}
		bg := func() style.Color {
			epoch.Get()
			return readerBackground(c.Theme(), a.rc().readerBg())
		}
		// Reserve the reader stage and keep Back available while the page list loads.
		ui.Show(live(func() bool { return len(r.pages) > 0 }), func() {
			a.readerActiveView(r, size, bg)
		}, func() {
			m := locales.In(c.Locale())
			ui.Shortcut(0, ui.KeyEscape, act(a.closeReader))
			a.readerStage(bg, func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).
					Children(func() { a.readerThemed(nil, func() { spinner().Label(m.CommonLoading()) }) })
				ui.Show(live(func() bool { return !a.motion.entering() }), func() {
					a.dragStrip()
					navGlass(ui.Row().Style(style.Position(style.Absolute), style.Top(edge), style.Left(func() float32 { return pastLights(edge) }), style.Height(barH), style.Padding(barPad-1), style.Radius(capsR), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
						barIcon(m.ReaderBack(), iconBack, 22, false).Tooltip(m.ReaderBackShortcut()).OnClick(act(a.closeReader))
					})
					a.windowButtons()
				})
			})
		})
	})
	a.menuView(0, 0)
}

// readerTakesKeys keeps page shortcuts away from open overlays, except during the incoming animation.
// Do not route keys to the outgoing reader. The completion screen handles its own shortcuts in endView.
func (a *app) readerTakesKeys(r *reader) bool {
	return r.end == nil && a.readerKeysFree(r)
}

// readerKeysFree allows keys during the incoming animation; otherwise require no overlay or active transition.
func (a *app) readerKeysFree(r *reader) bool {
	return r.pop == popNone && r.ask == nil && !a.anyMenuOpen() && a.motion == nil || a.motion.entering()
}

// readerEscape handles the Touch Bar's virtual Escape without passing through keyboard dispatch.
// Dismiss menus and reader popovers before exiting the reader. The candidate panel uses system Touch Bar controls.
func (a *app) readerEscape(r *reader) {
	switch {
	case a.menu != nil:
		a.menu = nil
	case a.anyMenuOpen():
		for _, m := range a.menus {
			m.open = false
		}
	case r.pop != popNone:
		r.pop = popNone
	case a.readerKeysFree(r):
		a.closeReader()
	}
}

func (a *app) readerActiveView(r *reader, size ui.Reader[ui.Size], bg func() style.Color) {
	c := ui.Current()
	m := locales.In(c.Locale())

	guard := func(fn func()) func() {
		return act(func() {
			if a.readerTakesKeys(r) {
				fn()
				a.readingSeen(true) // Record keyboard scrolling here; visible-row synchronization is passive.
			}
		})
	}
	ui.Shortcut(0, ui.KeyDown, guard(func() {
		if r.mode == "strip" {
			a.turn(1)
		}
	}))
	ui.Shortcut(0, ui.KeyUp, guard(func() {
		if r.mode == "strip" {
			a.turn(-1)
		}
	}))
	ui.Shortcut(0, ui.KeyRight, guard(func() {
		if r.mode != "strip" {
			a.turn(r.forward(false))
		}
	}))
	ui.Shortcut(0, ui.KeyLeft, guard(func() {
		if r.mode != "strip" {
			a.turn(r.forward(true))
		}
	}))
	ui.Shortcut(0, ui.KeyPageDown, guard(func() { a.turn(1) }))
	ui.Shortcut(0, ui.KeySpace, guard(func() { a.turn(1) }))
	ui.Shortcut(ui.Shift, ui.KeySpace, guard(func() { a.turn(-1) }))
	ui.Shortcut(0, ui.KeyPageUp, guard(func() { a.turn(-1) }))
	ui.Shortcut(0, ui.KeyBracketLeft, guard(func() { a.stepChapter(-1) }))
	ui.Shortcut(0, ui.KeyBracketRight, guard(func() { a.stepChapter(1) }))
	ui.Shortcut(0, ui.KeyM, guard(a.toggleMode))
	ui.Shortcut(0, ui.KeyD, guard(a.flipDir))
	ui.Shortcut(0, ui.KeyF, guard(a.toggleFullScreen))
	ui.Shortcut(0, ui.KeyB, guard(func() { a.toggleCurrentBookmark(false) }))
	ui.Shortcut(ui.Shift, ui.KeyB, guard(func() { a.toggleCurrentBookmark(true) }))
	ui.Shortcut(0, ui.KeyContextMenu, guard(func() { a.openPageMenuByKey(c) }))
	ui.Shortcut(ui.Shift, ui.KeyF10, guard(func() { a.openPageMenuByKey(c) }))
	ui.Shortcut(0, ui.KeyZ, guard(func() {
		if r.mode != "strip" {
			a.setWorkFit(cycleOption(readerFits, r.fit))
		}
	}))
	ui.Shortcut(0, ui.KeyEscape, guard(a.closeReader))
	// Reconcile pan and the upscale viewport when the window size or displayed spread changes.
	place := func(v ui.Size) {
		if v.Width > 0 && v.Height > 0 {
			r.viewW, r.viewH = v.Width, v.Height
			r.settlePan()
		}
	}
	place(ui.Untrack(size.Get))
	ui.Watch(size.Get, func(v, _ ui.Size) {
		place(v)
		touch()
	})
	ui.Watch(epoch.Get, func(_, _ int) {
		if !a.motion.entering() && isAIEnhance(a.rc().readerEnhance()) && r.viewW > 0 && r.viewH > 0 {
			vk := upscaleViewKey{
				viewW:      r.viewW,
				viewH:      r.viewH,
				scale:      a.scale,
				zoom:       r.zoom,
				stripWidth: r.stripWidth,
				fit:        r.fit,
				mode:       r.mode,
				twoUp:      r.twoUp,
			}
			if vk != r.upscaleView {
				r.upscaleView = vk
				a.scheduleReaderUpscale()
			}
		}
	})

	// Opening, moving near either edge, or pressing Tab while hidden wakes the bars. Hover, keyboard focus, seeking, and open non-page menus or popovers hold them until the idle timeout can restart.
	now := c.Now()
	if r.barSince.IsZero() || a.motion.entering() {
		r.barSince = now
	}
	barWakeSig := ui.NewSignal(now.Sub(r.barSince) < barIdle)
	topHover := ui.NewSignal(false)
	bottomHover := ui.NewSignal(false)
	capsHover := ui.NewSignal(false)
	topFocus := ui.NewSignal(false)
	bottomFocus := ui.NewSignal(false)
	capsFocus := ui.NewSignal(false)
	seeking := ui.NewSignal(false)

	var cancelHide func()
	scheduleHide := func(d time.Duration) {
		if cancelHide != nil {
			cancelHide()
			cancelHide = nil
		}
		if d <= 0 {
			barWakeSig.Set(false)
			return
		}
		cancelHide = c.After(d, func() {
			cancelHide = nil
			if c.Now().Sub(r.barSince) >= barIdle {
				barWakeSig.Set(false)
			}
		})
	}
	if barWakeSig.Peek() {
		scheduleHide(barIdle - now.Sub(r.barSince))
	}
	ui.OnCleanup(func() {
		if cancelHide != nil {
			cancelHide()
			cancelHide = nil
		}
	})

	barBusy := func() bool {
		epoch.Get()
		return topHover.Get() || bottomHover.Get() || capsHover.Get() ||
			topFocus.Get() || bottomFocus.Get() || capsFocus.Get() ||
			seeking.Get() || r.pop != popNone || a.anyMenuOpen() && !a.pageMenuOpen()
	}
	ui.Watch(barBusy, func(busy, wasBusy bool) {
		r.barHeld = busy
		if wasBusy && !busy {
			r.barSince = c.Now()
			barWakeSig.Set(true)
			scheduleHide(barIdle)
		}
	})
	ui.Watch(live(func() time.Time { return r.barSince }), func(since, prev time.Time) {
		if since.After(prev) {
			barWakeSig.Set(true)
			scheduleHide(barIdle)
		}
	})

	// Briefly show the click-zone arrows after pointer movement.
	turnWake := ui.NewSignal(true)
	var cancelTurn func()
	hideTurn := func() {
		if cancelTurn != nil {
			cancelTurn()
		}
		cancelTurn = c.After(barIdle, func() { turnWake.Set(false) })
	}
	hideTurn()
	ui.OnCleanup(func() { cancelTurn() })
	showTurn := func() bool {
		epoch.Get()
		return r.end == nil && !a.motion.entering() && turnWake.Get()
	}

	showBar := func() bool {
		epoch.Get()
		if a.motion.entering() || r.end != nil {
			return false
		}
		return barWakeSig.Get() || barBusy()
	}

	type barFocusTarget uint8
	const (
		barFocusNone barFocusTarget = iota
		barFocusStart
		barFocusEnd
	)
	var pendingBarFocus barFocusTarget
	// Only intercept Tab/Shift+Tab while the bars are hidden and no overlay, menu, dialog, or transition owns keyboard navigation.
	canTabRevealBar := func() bool {
		epoch.Get()
		return !showBar() && a.readerTakesKeys(r) && !a.motion.entering() && a.closeAsk == nil
	}
	revealBarForKey := func(target barFocusTarget) {
		if !canTabRevealBar() || c.FocusTakesText() || c.FocusInOverlay() {
			return
		}
		pendingBarFocus = target
		r.barSince = c.Now()
		barWakeSig.Set(true)
		scheduleHide(barIdle)
		a.readingSeen(true)
	}
	ui.Show(canTabRevealBar, func() {
		ui.Shortcut(0, ui.KeyTab, act(func() { revealBarForKey(barFocusStart) }))
		ui.Shortcut(ui.Shift, ui.KeyTab, act(func() { revealBarForKey(barFocusEnd) }))
	})

	compareOrig := func() bool {
		epoch.Get()
		held := a.holdingOriginal(c)
		r.compareOrig = held
		return held
	}

	// A strip only scrolls down, so a sideways swipe is free to leave the reader. Paged modes turn pages with it.
	leave := func() func() {
		if a.reader != r || r.mode != "strip" || a.motion != nil || a.closeAsk != nil || !a.readerKeysFree(r) {
			return nil
		}
		return a.closeReader
	}
	ui.Show(live(func() bool { return r.mode == "strip" }), func() {
		ui.Shortcut(0, ui.KeyBack, act(func() { run(leave()) }))
	})
	var swiped func(ui.ScrollEvent) bool

	view := a.readerStage(bg, func() {
		ui.Box().Style(style.Position(style.Absolute), style.Width(1), style.Height(1)).IgnoreInput(true).Draw(func(p *ui.Painter, _ ui.Rect) {
			a.noteScale(p.Scale())
			r.accelerated = p.Accelerated()
		})
		ui.DynamicOn(live(func() string {
			if r.mode == "strip" {
				return "strip"
			}
			return "paged"
		}), func(mode string) {
			if mode == "strip" {
				a.stripView()
			} else {
				a.pagedView(showTurn)
			}
		})
		a.crossCapsule(showBar)
		a.resumeCapsule(showBar)
		a.stitchCapsule(showBar)
		a.gaugeView(r)
		ui.DynamicOn(live(func() *readerEnd { return r.end }), func(e *readerEnd) {
			if e != nil {
				a.endKeys()
				if r.mode == "strip" {
					a.endView(e)
				}
			}
		})
		ui.Show(compareOrig, func() {
			ui.Row().Style(
				style.Position(style.Absolute), style.Left(0), style.Right(0), style.Justify(style.Center),
				style.Top(func() float32 {
					if showBar() {
						return edge + barH + 10
					}
					return edge
				}),
			).IgnoreInput(true).Children(func() {
				navGlass(ui.Box().Style(style.Height(32), style.Padding(0, 14), style.Radius(16), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
					ui.Text(m.ReaderComparingOriginal()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
				})
			})
		})
		a.touchBarScrub(r)
		// Window controls normally follow the bars, but stay visible on the completion screen and are only built here.
		// Keep the draggable region behind the toolbar buttons.
		ui.Show(func() bool { return showBar() || r.end != nil }, func() {
			ui.Show(showBar, func() {
				// Consume an outside click to dismiss the popover instead of also turning the page. Leave the layer mounted but noninteractive when closed.
				ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).
					IgnoreInput(live(func() bool { return r.pop == popNone })).
					OnClick(act(func() { r.pop = popNone }))
			})
			a.dragStrip()
			ui.Show(showBar, func() {
				top, topFirst := a.readerTopBar()
				top.KeepFocus()
				top.OnHover(topHover.Set)
				ui.Watch(top.FocusWithin, func(in, _ bool) { topFocus.Set(in) })
				bottom, bottomLast := a.readerBottomBar(seeking)
				bottom.KeepFocus()
				bottom.OnHover(bottomHover.Set)
				ui.Watch(bottom.FocusWithin, func(in, _ bool) { bottomFocus.Set(in) })
				switch pendingBarFocus {
				case barFocusStart:
					pendingBarFocus = barFocusNone
					if topFirst.Valid() {
						topFirst.AutoFocus(ui.FocusOptions{FocusVisible: true, PreventScroll: true})
					}
				case barFocusEnd:
					pendingBarFocus = barFocusNone
					if target := bottomLast(); target.Valid() {
						target.AutoFocus(ui.FocusOptions{FocusVisible: true, PreventScroll: true})
					} else if topFirst.Valid() {
						topFirst.AutoFocus(ui.FocusOptions{FocusVisible: true, PreventScroll: true})
					}
				}
				ui.OnCleanup(func() {
					topHover.Set(false)
					bottomHover.Set(false)
					topFocus.Set(false)
					bottomFocus.Set(false)
					seeking.Set(false)
				})
			})
			a.windowButtonsWith(func(caps ui.Element) {
				caps.OnHover(capsHover.Set)
				caps.KeepFocus()
				ui.Watch(caps.FocusWithin, func(in, _ bool) { capsFocus.Set(in) })
				ui.OnCleanup(func() {
					capsHover.Set(false)
					capsFocus.Set(false)
				})
			})
		})
		swiped = a.backHint(noSide, leave, func() *detail { return r.d })
		// Keep the chapter-choice panel independent of toolbar auto-hide.
		a.routeSheet(r)
	})
	view.OnScroll(swiped)
	view.OnPointerMove(func(x, y float32) {
		if a.motion.entering() {
			return
		}
		if x == r.px && y == r.py {
			return
		}
		now := c.Now()
		r.px, r.py = x, y
		a.readingSeen(true)
		turnWake.Set(true)
		hideTurn()
		if y < barWake || y >= r.viewH-barWake {
			r.barSince = now
			barWakeSig.Set(true)
			scheduleHide(barIdle)
		}
	})
}

func (a *app) pageBody(i int) {
	c := ui.Current()
	if msg := a.reader.pages[i].err; msg != nil {
		// Rebuild the page slot on image or error changes; background and theme styling update independently.
		ink := func() style.Color {
			epoch.Get()
			ink, _ := readerInk(ui.Untrack(c.Theme), a.rc().readerBg())
			return ink
		}
		muted := func() style.Color {
			epoch.Get()
			_, muted := readerInk(ui.Untrack(c.Theme), a.rc().readerBg())
			return muted
		}
		m := locales.In(c.Locale())
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(80, 24)).Children(func() {
			a.readerThemed([]style.Attr{style.Align(style.Center), style.Gap(12)}, func() {
				ui.Text(m.ReaderPageLoadFailed()).Style(style.TextColor(ink))
				ui.Text(msg(m)).Style(style.TextColor(muted), style.MaxWidth(560), style.TextAlign(style.Center))
				at := a.reader.key(a.reader.pages[i])
				ui.Button(m.ReaderRetry()).OnClick(act(func() { a.retryPage(at) }))
			})
		})
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		a.readerThemed(nil, func() { spinner() })
	})
}

func (a *app) pagedView(showTurn func() bool) {
	r := a.reader
	c := ui.Current()

	// Zoom and swipe animation have per-frame signals independent of epoch.
	frame := ui.NewSignal(0)
	moving := func(now time.Time) bool {
		_, zooming := r.shownPose(now)
		_, sliding := r.shift(now, a.reduceMotion)
		return zooming || sliding
	}
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if r.swipe.following() && r.swipe.stale(f.Now) {
			a.quietRelease(f.Now)
			touch()
		}
		frame.Update(func(n int) int { return n + 1 })
		return moving(f.Now)
	})
	ui.Effect(func() {
		epoch.Get()
		if moving(c.Now()) {
			loop.Start()
		}
	})

	// Pinch and wheel input have no shared end event. Restore filters after a short idle interval.
	zoomInput := ui.NewSignal(false)
	var cancelZoom func()
	noteZoom := func(before float32) {
		r.noteGauge(float64(before), float64(r.zoom))
		if r.zoom == before || a.rc().readerEnhance() == enhanceOff {
			return
		}
		if cancelZoom != nil {
			cancelZoom()
		}
		zoomInput.Set(true)
		cancelZoom = c.After(80*time.Millisecond, func() {
			cancelZoom = nil
			zoomInput.Set(false)
		})
	}
	ui.OnCleanup(func() {
		if cancelZoom != nil {
			cancelZoom()
		}
	})

	stage := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
	stage.OnScroll(func(ev ui.ScrollEvent) bool {
		before := r.zoom
		took := a.pagedScroll(ev, c.Now())
		if isZoomMods(ev.Mods) && !ev.Momentum && ev.DY != 0 && r.end == nil {
			noteZoom(before)
		}
		a.readingSeen(true)
		touch()
		return took
	})
	stage.OnPinch(act1(func(p ui.Pinch) {
		if r.end != nil {
			return
		}
		now := c.Now()
		a.yieldSwipe(now)
		r.settleGlide(now)
		if p.Scale == 1 {
			return
		}
		before := r.zoom
		r.zoomAt(p.X, p.Y, p.Scale)
		noteZoom(before)
	}))
	stage.OnPointer(func(e ui.PointerEvent) {
		if r.end != nil {
			return
		}
		// A secondary click opens the menu for the hit page instead of turning the spread.
		if e.Kind == ui.PointerPress && e.Button == 1 {
			a.openPageMenuAt(c, e.Window)
			touch()
			return
		}
		a.pagedPointer(e, c.Now())
	})
	stage.Children(func() {
		shown := func() []pageScreen {
			epoch.Get()
			frame.Get()
			return r.screens(c.Now(), a.reduceMotion)
		}
		// The animation can finish without changing epoch; restore filters on that frame.
		interacting := ui.NewMemo(func() bool {
			epoch.Get()
			frame.Get()
			now := c.Now()
			off, _ := r.shift(now, a.reduceMotion)
			_, zooming := r.shownPose(now)
			return off != 0 || zooming || zoomInput.Get()
		})
		ids := func() []screenID {
			ss := shown()
			out := make([]screenID, len(ss))
			for i, s := range ss {
				out[i] = s.id
			}
			return out
		}
		ui.For(ids, func(id screenID) screenID { return id }, func(id screenID) {
			find := func() (pageScreen, bool) {
				for _, s := range shown() {
					if s.id == id {
						return s, true
					}
				}
				return pageScreen{}, false
			}
			// Clip each spread to its own viewport so overflow cannot cover the neighboring spread during a swipe.
			ui.Box().Style(style.Position(style.Absolute), style.Overflow(style.Clip), style.Dynamic(func() style.Attr {
				s, _ := find()
				off, _ := r.shift(c.Now(), a.reduceMotion)
				vertical := r.swipe.shownVertical()
				at := off + float32(s.k)*r.stride(vertical)
				x, y := at, float32(0)
				if vertical {
					x, y = 0, at
				}
				return style.Of(style.Left(x), style.Top(y), style.Width(r.viewW), style.Height(r.viewH))
			})).Children(func() {
				if id == completionID {
					ui.DynamicOn(func() *readerEnd { s, _ := find(); return s.end }, func(e *readerEnd) {
						if e != nil {
							a.endView(e)
						}
					})
					return
				}
				a.screenView(find, interacting)
			})
		})
		ui.DynamicOn(live(func() string {
			if r.zoom > 1 {
				return "off"
			}
			return a.cfg.tapZones(false)
		}), func(zones string) {
			if zones == "off" {
				return
			}
			// first indicates the left or upper piece.
			for _, first := range []bool{true, false} {
				turnZone(zones, first, showTurn)
			}
		})
		a.edgeHintView(func() float32 {
			frame.Get()
			off, _ := r.shift(c.Now(), a.reduceMotion)
			return off
		})
	})
}

// screenView applies zoom and pan only to the current spread; the neighboring swipe preview uses its unzoomed starting corner.
func (a *app) screenView(find func() (pageScreen, bool), interacting *ui.Memo[bool]) {
	r := a.reader
	c := ui.Current()
	m := locales.In(c.Locale())
	slots := func() []pageSlot {
		s, ok := find()
		if !ok {
			return nil
		}
		return r.slots(s)
	}
	// Key each row by page identity because adding chapters can shift the page indices.
	index := r.find
	shown := func() (zoomPose, pageFrame) {
		s, ok := find()
		switch {
		case !ok:
			return zoomPose{zoom: 1}, pageFrame{}
		case s.k != 0 && r.end == nil:
			f := r.frameOf(s.sp, s.halved)
			x, y := r.homeOf(f.width, f.height)
			return zoomPose{1, x, y}, f
		}
		// Reconcile the pan just before use; the aspect ratio can arrive asynchronously.
		if r.viewW > 0 && r.viewH > 0 {
			r.settlePan()
		}
		pose, _ := r.shownPose(c.Now())
		f := r.frameOf(s.sp, s.halved)
		return pose, pageFrame{width: f.width * pose.zoom, height: f.height * pose.zoom}
	}
	type stitchedState struct {
		on bool
		sk stitchKey
	}
	stitched := func() stitchedState {
		epoch.Get()
		s, ok := find()
		if !ok || s.halved {
			return stitchedState{}
		}
		sk, ok := r.stitchedKeyFor(s.sp)
		if !ok || r.readyStitched(s.sp) == nil {
			return stitchedState{}
		}
		return stitchedState{on: true, sk: sk}
	}
	ui.Row().Style(style.Position(style.Absolute), style.Dynamic(func() style.Attr {
		pose, f := shown()
		return style.Of(style.Left((r.viewW-f.width)/2+pose.x), style.Top((r.viewH-f.height)/2+pose.y), style.Width(f.width), style.Height(f.height))
	})).Children(func() {
		ui.DynamicOn(stitched, func(st stitchedState) {
			if st.on {
				fill := style.Of(style.Width(style.Fill), style.Height(style.Fill))
				leftKey := pageKey{st.sk.ch, st.sk.num1}
				rightKey := pageKey{st.sk.ch, st.sk.num2}
				if st.sk.rtl {
					leftKey, rightKey = rightKey, leftKey
				}
				ui.Box().Style(fill).Children(func() {
					a.stitchedPageImage(st.sk, m.ReaderPage(st.sk.num1+1), interacting).Style(fill)
					// Transparent half overlays align with the actual joined/cropped seam so per-page right-click and dimming match the artwork boundary.
					seamPct := func() float32 {
						epoch.Get()
						if e := r.stitched[st.sk]; e != nil && e.seamFrac > 0 && e.seamFrac < 1 {
							return e.seamFrac * 100
						}
						return 50
					}
					for idx, k := range []pageKey{leftKey, rightKey} {
						idx, k := idx, k
						halfBox := ui.Box().IgnoreInput(true).Style(
							style.Position(style.Absolute), style.Top(0), style.Bottom(0),
							style.Dynamic(func() style.Attr {
								pct := seamPct()
								if idx == 0 {
									return style.Of(style.Left(style.Percent(0)), style.Width(style.Percent(pct)))
								}
								return style.Of(style.Left(style.Percent(pct)), style.Width(style.Percent(100-pct)))
							}),
							style.Dynamic(func() style.Attr {
								epoch.Get()
								if a.pageDimmed(k) {
									return style.Background(style.RGBA(0, 0, 0, 1-dimmedPage))
								}
								return style.Background(style.Transparent)
							}),
						)
						r.trackPage(k, halfBox)
					}
				})
				return
			}
			ui.For(slots, func(s pageSlot) [2]int { return s.at }, func(sl pageSlot) {
				box := ui.Box()
				r.trackPage(sl.at, box)
				box.Style(style.NoShrink(true), style.Dynamic(func() style.Attr {
					epoch.Get()
					// A loaded page dims its own artwork (pageArtView).
					return dimOpacity(sl.image == nil && a.pageDimmed(sl.at))
				}), style.Dynamic(func() style.Attr {
					_, f := shown()
					s, _ := find()
					i := index(sl.at)
					switch aspect, _ := r.shapeOf(s.sp, s.halved); {
					case sl.halved:
						return style.Of(style.Width(f.width), style.Height(f.height))
					case aspect > 0 && i >= 0:
						return style.Of(style.Width(f.pageWidth(r.pages[i].aspect, len(s.sp))), style.Height(f.height))
					default:
						return style.Of(style.Width(f.pageWidth(0, len(s.sp))), style.Height(f.height))
					}
				})).Children(func() {
					i := index(sl.at)
					if i < 0 {
						return
					}
					q := r.pages[i]
					fill := style.Of(style.Width(style.Fill), style.Height(style.Fill))
					switch {
					case q.image != nil && sl.halved:
						a.halfImage(q, sl.half, interacting).Style(fill)
					case q.image != nil:
						a.pageImage(q, m.ReaderPage(q.num+1), interacting).Style(fill)
					default:
						a.pageBody(i)
					}
				})
			})
		})
	})
}

func turnZone(zones string, first bool, show func() bool) {
	attrs := []style.Attr{style.Position(style.Absolute)}
	var icon *ui.SVG
	if zones == "tb" {
		attrs = append(attrs, style.Left(0), style.Right(0), style.Height(style.Percent(30)), style.Padding(24, 0), style.Align(style.Center))
		if first {
			attrs, icon = append(attrs, style.Top(0), style.Justify(style.Start)), iconUp
		} else {
			attrs, icon = append(attrs, style.Bottom(0), style.Justify(style.End)), iconDown
		}
	} else {
		attrs = append(attrs, style.Top(0), style.Bottom(0), style.Width(style.Percent(30)), style.Padding(0, 24), style.Justify(style.Center))
		if first {
			attrs, icon = append(attrs, style.Left(0), style.Align(style.Start)), iconBack
		} else {
			attrs, icon = append(attrs, style.Right(0), style.Align(style.End)), iconChevron
		}
	}
	hovered := ui.NewSignal(false)
	ui.Column().Style(attrs...).OnHover(hovered.Set).Children(func() {
		ui.Show(func() bool { return hovered.Get() && show() }, func() {
			navGlass(ui.Box().Style(style.Width(52), style.Height(52), style.Radius(26), style.Align(style.Center), style.Justify(style.Center))).Children(func() {
				barGlyph(icon, 22, iconAnimOpts{Hovered: hovered.Get, PlayOnMount: true})
			})
		})
	})
}

// Strip click zones observe presses and releases without intercepting scroll or zoom input.
func (a *app) stripTap(ev ui.InputEvent) {
	r := a.reader
	switch {
	case ev.Kind == ui.InputPointerDown && ev.Button == 0:
		r.tapDown, r.tapX, r.tapY = true, ev.X, ev.Y
	case ev.Kind == ui.InputPointerUp && r.tapDown:
		r.tapDown = false
		// Movement beyond click slop is a drag; exclude the scrollbar on the right.
		if math.Hypot(float64(ev.X-r.tapX), float64(ev.Y-r.tapY)) > 6 || ev.X > r.viewW-16 {
			return
		}
		pos, size := ev.Y, r.viewH
		if a.cfg.tapZones(true) == "lr" {
			pos, size = ev.X, r.viewW
		}
		switch z := a.cfg.tapZones(true); {
		case z == "off":
		case pos < size*0.3:
			a.turn(-1)
		case pos > size*0.7:
			a.turn(1)
		}
	}
}

func (a *app) stripView() {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	keys := ui.NewMemoFunc(func() []pageKey {
		epoch.Get()
		out := make([]pageKey, len(r.pages))
		for i, p := range r.pages {
			out[i] = r.key(p)
		}
		return out
	}, slices.Equal)
	index := r.find

	lst := ui.List(keys, func(at pageKey) pageKey { return at }, func(at pageKey, _ ui.ListRow) {
		row := ui.Column().Style(
			style.Width(style.Fill), style.Align(style.Center),
			style.Dynamic(func() style.Attr {
				epoch.Get()
				var attrs []style.Attr
				if r.gap {
					attrs = append(attrs, style.Padding(8, 0)) // Use the web reader's 16 DIP gap between strip pages.
				}
				if i := index(at); i >= 0 && r.splits(i) {
					attrs = append(attrs, style.Gap(16))
				}
				return style.Of(attrs...)
			}),
		)
		// Handle zoom on each row so unconsumed wheel input can bubble to the enclosing scroll list.
		row.OnScroll(func(ev ui.ScrollEvent) bool {
			// Scrolling within one tall image still counts as reading even if visible page indices do not change.
			a.readingSeen(true)
			// Give modified wheel input to zoom first, even at the bottom of the strip.
			if a.stripScroll(ev) {
				touch()
				return true
			}
			if a.stripPull(ev, c.Now()) {
				touch()
				// The list is at its end and cannot move down anyway. Taking the scroll would also cancel a sideways swipe
				// whose first movement slipped down a little.
				return ev.DY <= 0
			}
			return false
		})
		row.OnPinch(act1(a.stripPinch))

		type stripSlot struct {
			image  *ui.Bitmap
			failed bool
			split  bool
			aspect float32
		}
		row.Children(func() {
			ui.DynamicOn(live(func() stripSlot {
				i := index(at)
				if i < 0 {
					return stripSlot{}
				}
				p := r.pages[i]
				return stripSlot{
					image:  p.image,
					failed: p.err != nil,
					split:  r.splits(i),
					aspect: p.aspect,
				}
			}), func(s stripSlot) {
				i := index(at)
				if i < 0 {
					return
				}
				p := r.pages[i]
				boxStyle := func(aspect float32) style.Attr {
					return style.Dynamic(func() style.Attr {
						epoch.Get()
						pct := float32(r.stripWidth)
						if r.viewW > 0 {
							w := r.viewW * pct / 100
							return style.Of(style.Width(w), style.Height(w/aspect))
						}
						return style.Of(style.Width(style.Percent(pct)), style.AspectRatio(aspect))
					})
				}
				// Stack both halves in one row so progress, bookmarks, and page jumps keep using the original page number.
				// Base the row layout on known dimensions, not bitmap residency, so evicting an offscreen image cannot shift the scroll position.
				if s.split {
					halfAspect := s.aspect / 2
					if halfAspect <= 0 {
						halfAspect = 2.0 / 3
					}
					// Register only the actual image regions for the context menu, including both halves; row padding and gutters are not pages.
					for h := range 2 {
						if s.image != nil {
							r.trackPage(at, a.halfImage(p, h, nil).Style(boxStyle(halfAspect)))
						} else if box := ui.Box().Style(boxStyle(halfAspect)); h == 0 {
							r.trackPage(at, box)
							box.Children(func() { a.pageBody(i) }) // Use one loading indicator or error for the entire source page.
						} else {
							r.trackPage(at, box)
						}
					}
					return
				}
				aspect := s.aspect
				if aspect <= 0 {
					aspect = 2.0 / 3
				}
				if s.image != nil {
					r.trackPage(at, a.pageImage(p, m.ReaderPage(p.num+1), nil).Style(boxStyle(aspect)))
					return
				}
				r.trackPage(at, ui.Box().Style(boxStyle(aspect)).Children(func() { a.pageBody(i) }))
			})
			a.stripEdgeView(at, style.Dynamic(func() style.Attr {
				epoch.Get()
				pct := float32(r.stripWidth)
				if r.viewW > 0 {
					return style.Width(r.viewW * pct / 100)
				}
				return style.Width(style.Percent(pct))
			}))
		})
	})
	lst.Style(style.Width(style.Fill), style.Height(style.Fill))
	lst.TrackScroll(r.list.state())
	// On macOS, a list with focus inside it takes Page Up and Page Down to scroll itself before window shortcuts run.
	// Focus lands there after an end-block button is used, so turn pages here instead. turn also leaves the completion screen.
	pageKey := func(delta int) func() {
		return act(func() {
			if a.readerKeysFree(r) {
				a.turn(delta)
				a.readingSeen(true)
			}
		})
	}
	lst.OnShortcut(0, ui.KeyPageDown, pageKey(1))
	lst.OnShortcut(0, ui.KeyPageUp, pageKey(-1))
	contrast := live(func() bool { _ = c.Preferences(); return kitPrefs().HighContrast })
	lst.ScrollbarStyle(readerScrollbar(ui.Untrack(contrast)))
	ui.Watch(contrast, func(on, _ bool) { lst.ScrollbarStyle(readerScrollbar(on)) })
	lst.ObserveInput(act1(func(ev ui.InputEvent) {
		b := lst.Bounds()
		at := ui.Point{X: b.X + ev.X, Y: b.Y + ev.Y}
		if ev.Kind == ui.InputPointerDown && ev.Button == 1 {
			a.openPageMenuAt(c, at)
			return
		}
		// End-panel buttons handle their own clicks; do not treat them as turn zones.
		if ev.Kind == ui.InputPointerDown && r.onEdgeControls(at) {
			return
		}
		a.stripTap(ev)
	}))
	r.list.jump = func(i int, al style.Alignment) { lst.ScrollTo(i, al) }
	r.list.visible = func() (int, int) {
		f, e := lst.Visible()
		if e > f {
			return f, e - 1
		}
		return -1, -1
	}
	ui.OnCleanup(func() {
		r.list.jump = nil
		r.list.visible = nil
	})
	if r.index > 0 {
		target := r.index
		ui.OnFrame(func(_ ui.Frame) bool {
			lst.ScrollTo(target, style.Start)
			return false
		}).Start()
	}
	// Both ends of the visible range drive progress, prefetch, and chapter continuation. A single tall page may span many viewports.
	sync := func() {
		first, last := r.list.Visible()
		if last < first || first < 0 {
			return
		}
		if first != r.index || last != r.lastVisible {
			r.index, r.lastVisible = first, last
			// Layout changes can move visible rows without user input. Scroll and keyboard handlers record input separately.
			a.readerSettled()
			touch()
		}
		// Recheck the chapter end even when the visible row indices are unchanged.
		if a.stripEnds() {
			touch()
		}
	}
	// Scroll state updates after layout, so read the visible range immediately and track continuous scrolling frame by frame.
	ui.Watch(func() [2]float32 {
		s := r.list.state()
		return [2]float32{s.Y(), s.MaxY()}
	}, func(_, _ [2]float32) {
		sync()
		// Leaving the bottom invalidates the pending turn, including when the last image grows and moves the bottom below the viewport.
		if r.pushed && !r.seesEnd() {
			r.dropWait()
		}
		if r.pulled {
			r.stillPulled()
		}
	})
	// Recheck after layout: resizing, joining chapters, or loading image dimensions can change the visible range without changing the scroll offset.
	type stripLayout struct {
		win                 ui.Size
		rows, shaped, split int
		width               float64
		gap                 bool
	}
	win := c.Size()
	afterLayout(func() stripLayout {
		l := stripLayout{win: win.Get(), rows: len(keys.Get())}
		epoch.Get()
		l.width, l.gap = r.stripWidth, r.gap
		for i, q := range r.pages {
			if q.aspect > 0 {
				l.shaped++
			}
			if r.splits(i) {
				l.split++
			}
		}
		return l
	}, sync)
}

func barGlyph(icon *ui.SVG, size float32, opts iconAnimOpts) {
	animIcon(icon, size, opts)
}

func barIcon(label string, icon *ui.SVG, size float32, on bool) ui.Element {
	return barIconBase(label, icon, size, on).Tooltip(label)
}

func barIconLive(label string, icon *ui.SVG, size float32, on func() bool) ui.Element {
	return barIconBaseLive(label, icon, size, on).Tooltip(label)
}

func barIconBase(label string, icon *ui.SVG, size float32, on bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(label).Label(label).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
		style.Align(style.Center), style.Justify(style.Center),
	)
	if on {
		b.Style(style.Background(navSelected(t)))
	} else {
		b.Style(style.Hover(style.Background(rowHover)))
	}
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.Children(func() {
		barGlyph(icon, size, iconAnimOpts{Hovered: hovered.Get, Active: func() bool { return on }})
	})
	return b
}

func barIconBaseLive(label string, icon *ui.SVG, size float32, on func() bool) ui.Element {
	c := ui.Current()
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(label).Label(label).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(func() style.Color {
			if on() {
				return navSelected(c.Theme())
			}
			if hovered.Get() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.Children(func() {
		barGlyph(icon, size, iconAnimOpts{Hovered: hovered.Get, Active: on})
	})
	return b
}

func barDivider() {
	ui.Box().Style(style.Width(1), style.Height(22), style.NoShrink(true), style.Margin(0, 4), style.Background(style.Palette.Border))
}

func (a *app) readerTop() ui.Element {
	row, _ := a.readerTopBar()
	return row
}

func (a *app) readerTopBar() (ui.Element, ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	var left, back, chapters, tools, settings ui.Element
	const gap = 12
	right := live(func() float32 {
		if macUI || a.isFullScreen() {
			return edge
		}
		return 14 + capsW + sideGap
	})
	row := ui.Row().Style(style.Position(style.Absolute), style.Top(edge), style.Left(func() float32 { return pastLights(edge) }), style.Right(right), style.Height(barH), style.Gap(gap)).DragWindow()
	rowSize := row.Size()
	row.Children(func() {
		// Reduce the padding by one to account for the glass border.
		left = ui.Row().Style(style.MaxWidth(readerLeftMaxW), style.MinWidth(0), style.Shrink(1), style.Height(barH), style.Padding(barPad-1), style.Gap(4), style.Radius(capsR), style.Align(style.Center)).DragWindow()
		navGlass(left).Children(func() {
			back = barIcon(m.ReaderBack(), iconBack, 22, false).Tooltip(m.ReaderBackShortcut()).OnClick(act(a.closeReader))
			ui.Box().Style(style.Width(27), style.Height(36), style.NoShrink(true), style.Radius(miniR), style.Overflow(style.Clip), style.Background(style.Palette.Surface)).Children(func() {
				ui.DynamicOn(live(func() *ui.Bitmap { return a.cover(r.d.m) }), func(img *ui.Bitmap) {
					if img != nil {
						ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
					}
				})
			})
			// Anchor the morph to the icon-only button, separate from the title text.
			chName := live(func() string { return r.here().chapter().name })
			ui.Column().Label(func() string { return r.d.name() + " · " + chName() }).Style(style.MinWidth(0), style.Shrink(1), style.Padding(0, 6), style.Gap(1)).Children(func() {
				ui.Text(r.d.name()).Style(style.FontSize(fontBody), style.FontWeight(700), style.SingleLine(true))
				ui.Text(chName).Style(style.FontSize(fontSmall), style.TextColor(glassMuted()), style.SingleLine(true), style.MinWidth(0))
			})
			chapters = barIconBaseLive(m.ReaderChapters(), iconChapters, 20, live(func() bool { return r.pop == popChapters })).
				Style(style.NoShrink(true)).
				// Suppress the tooltip while the popover is open or morphing: MyGo otherwise hides the popover on the same anchor.
				Tooltip(live(func() string {
					if r.chMotion.closed() {
						return m.ReaderChapters()
					}
					return ""
				})).
				OnClick(act(r.openChapterMenu))
			ui.Show(live(func() bool { return r.rt != nil }), func() { a.routeButton(r) })
			a.rewindButton(m)
			noticeText := live(func() string {
				if r.bookmarkError != "" {
					return r.bookmarkError
				}
				return r.notice
			})
			ui.Show(func() bool { return noticeText() != "" }, func() {
				ui.Row().Style(
					style.Height(28), style.MinWidth(0), style.Shrink(1), style.Padding(0, 12), style.Margin(0, 6, 0, 0),
					style.Radius(14), style.Align(style.Center),
					style.Background(func() style.Color { return fillColor(c.Theme()) }),
				).Children(func() {
					ui.Text(noticeText).Style(style.FontSize(fontSmall), style.SingleLine(true), style.MinWidth(0)).TooltipTruncated()
				})
			})
			a.readerHint(r)
		})
		ui.Spacer()
		tools = ui.Row().Style(style.NoShrink(true), style.Height(barH), style.Padding(barPad-1), style.Gap(4), style.Radius(capsR), style.Align(style.Center)).DragWindow()
		navGlass(tools).Children(func() {
			if a.conn != nil {
				type bmKey struct {
					ch      step
					num     int
					rev     uint64
					pending bool
					trusted bool
					unknown bool
				}
				ui.DynamicOn(live(func() bmKey {
					p := r.pages[r.index]
					s := r.stepOf(p)
					a.bookmarkSnapshot()
					return bmKey{
						ch:      s,
						num:     p.num,
						rev:     a.bookmarks.revision,
						pending: a.bookmarks.pages[s.id].pending,
						trusted: a.pageMarksWritable(s.d),
						unknown: s.d.pageMarksUnknown,
					}
				}), func(_ bmKey) {
					a.pageBookmarkButton(r, r.pages[r.index])
				})
			}
			ui.Show(live(func() bool { return !r.topNarrow }), func() {
				a.readerModeButtons(r)
				barDivider()
			})
			settings = barIconBaseLive(m.ReaderSettings(), iconSettings2, 20, live(func() bool { return r.pop == popSettings })).
				Tooltip(live(func() string {
					if r.setMotion.closed() {
						return m.ReaderSettings()
					}
					return ""
				})).
				OnClick(act(func() { r.toggle(popSettings) }))
		})
	})

	// Compare the toolbar width with the stored expanded tool width so hiding the mode buttons cannot change the cutoff.
	toolsSize := tools.Size()
	type narrowInput struct {
		rowW, toolsW float32
		ch           step
	}
	ui.Watch(func() narrowInput {
		epoch.Get()
		return narrowInput{rowW: rowSize.Get().Width, toolsW: toolsSize.Get().Width, ch: r.here()}
	}, func(in, _ narrowInput) {
		if !r.topNarrow && in.toolsW > 0 {
			r.toolsW = in.toolsW
		}
		if in.rowW > 0 && r.toolsW > 0 {
			chName := in.ch.chapter().name
			narrow := in.rowW-2*gap-r.toolsW < readerTitleNeed(r.d.name(), chName, r.rt != nil)
			if narrow != r.topNarrow {
				r.topNarrow = narrow
				touch()
			}
		}
	})

	a.chapterMenu(left, chapters)
	a.readerSettings(tools, settings)
	return row, back
}

const readerLeftMaxW = 520

// readerTitleNeed estimates the width for the full series and chapter titles plus their neighboring controls and padding.
// Multi-source reading adds the route-correction button; the estimate is capped at readerLeftMaxW.
func readerTitleNeed(name, chapter string, route bool) float32 {
	nw := shapeText(name, style.Of(style.FontSize(fontBody), style.FontWeight(700)), 0).Width
	cw := shapeText(chapter, style.Of(style.FontSize(fontSmall)), 0).Width
	need := 2*barPad + barBtn + 27 + 12 + max(nw, cw) + barBtn + 3*4
	if route {
		need += barBtn + 4
	}
	return min(readerLeftMaxW, need)
}

func (a *app) readerModeButtons(r *reader) {
	c := ui.Current()
	m := locales.In(c.Locale())
	paged := live(func() bool { return r.mode != "strip" })
	barIconLive(m.ReaderPaged(), iconPaged, 20, paged).OnClick(act(func() { a.setWorkMode(r.dir) }))
	barIconLive(m.ReaderStrip(), iconStrip, 20, func() bool { return !paged() }).OnClick(act(func() { a.setWorkMode("strip") }))
	barDivider()
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key("翻页方向").Label(m.ReaderPageDirection()).Tooltip(m.ReaderSwitchPageDirection()).
		Disabled(func() bool { return !paged() }).
		Style(
			style.Height(barBtn), style.Padding(0, 14), style.Radius(barBtn/2),
			style.Hover(style.Background(rowHover)),
			style.Disabled(style.Opacity(0.4)),
		)
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.OnClick(act(func() {
		if r.dir == "rtl" {
			a.setWorkMode("ltr")
		} else {
			a.setWorkMode("rtl")
		}
	})).Children(func() {
		face := ui.Row().Style(style.Gap(6), style.Align(style.Center))
		face.Children(func() {
			animIcon(iconDir, 18, iconAnimOpts{Hovered: hovered.Get})
			directions := readerDirectionOptions(m)
			ui.Text(live(func() string { return directions[pick(directions, r.dir)].label })).
				Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
		})
	})
}

// Sync outside-click and Escape dismissal back to reader state; slide and fade the popover from below the toolbar.
func (r *reader) popover(which readerPop, anchor, focusAnchor ui.Element, m *popMotion, radius float32, peek func() bool,
	place func() ui.Placement, panel func(p ui.Element), body func(focusEnd *func(last bool) ui.Element)) {
	open := r.pop == which
	lastPop, lastOpen := r.pop, open
	ui.Watch(epoch.Get, func(_, _ int) {
		switch {
		case open != lastOpen:
			if !open && r.pop == which {
				r.pop = popNone
			}
		case r.pop != lastPop:
			open = r.pop == which
		}
		lastPop, lastOpen = r.pop, open
	})
	var focusEnd func(last bool) ui.Element
	popMorph(anchor, &open, m, popSource{
		slide:       true,
		modal:       true,
		focusAnchor: focusAnchor,
		reopen:      act(func() { r.pop = which }),
		peek:        peek,
		focusEnd: func(last bool) ui.Element {
			if focusEnd != nil {
				return focusEnd(last)
			}
			return ui.Element{}
		},
	}, radius, place, panel, func() { body(&focusEnd) })
}

func (a *app) chapterMenu(left, anchor ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	r.popover(popChapters, left, anchor, &r.chMotion, menuR, nil, func() ui.Placement {
		return ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 8}
	}, func(panel ui.Element) {
		panel.Style(style.Width(menuW)).Label(m.ReaderChapterMenu())
	}, a.chapterMenuBodyWithFocus)
}

func (a *app) chapterMenuBody() { a.chapterMenuBodyWithFocus(nil) }

// chapterMenuBodyWithFocus adds search when the list would overflow, lists newest first, and initially centers the current chapter in the unfiltered list.
func (a *app) chapterMenuBodyWithFocus(focusEnd *func(last bool) ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	d := r.listed()
	chs := d.chapters
	listH := float32(menuMaxH - 2*menuPad)
	search := float32(len(chs)*menuItemH) > listH
	var searchIn ui.Element
	if search {
		listH -= menuItemH + menuPad - 1
		searchIn = menuSearch(&r.chQuery, act(func() {
			if len(r.chShown) > 0 {
				r.pop = popNone
				a.pickListed(step{d, chs[r.chShown[0]].id})
			}
		}))
	}
	rows := ui.NewMemoFunc(func() []int {
		epoch.Get()
		if search && r.chQuery != "" {
			matched := menuMatches(len(chs), func(row int) string { return chs[len(chs)-1-row].name }, r.chQuery)
			out := make([]int, len(matched))
			for k, row := range matched {
				out[k] = len(chs) - 1 - row
			}
			r.chShown = out
			return out
		}
		r.chShown = nil
		out := make([]int, len(chs))
		for row := range chs {
			out[row] = len(chs) - 1 - row
		}
		return out
	}, slices.Equal)

	mounted := map[int]ui.Element{}
	ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
		lst := ui.List(rows, func(i int) int { return chs[i].id }, func(i int, _ ui.ListRow) {
			ch := chs[i]
			s := step{d, ch.id}
			cur := live(func() bool { return r.here() == s })
			statusOf := func() (string, bool) {
				status := m.ReaderStatusUnread()
				showStatus := cur() || ch.inProgress() || ch.read
				switch {
				case cur():
					status = m.ReaderCurrentReading()
				case ch.inProgress():
					status = m.ReaderStatusAtPage(ch.lastPage + 1)
				case ch.read:
					status = m.ReaderStatusRead()
				}
				if a.conn == nil && !a.offlineHas(ch.id) {
					status, showStatus = m.ReaderStatusLocalMissing(), true
				}
				return status, showStatus
			}
			hovered := ui.NewSignal(false)
			var item ui.Element
			ui.Row().Style(style.Padding(0, menuPad-1, 0, 0)).Children(func() { item = ui.ButtonBase() })
			item.Label(func() string {
				st, _ := statusOf()
				return ch.name + " · " + st
			}).Style(
				style.Grow(1), style.MinWidth(0), style.Height(menuItemH), style.Padding(0, menuRowX), style.Gap(menuRowX),
				style.Radius(menuItemR), style.Justify(style.Start),
				style.Background(func() style.Color {
					if cur() {
						return navSelected(c.Theme())
					}
					if hovered.Get() {
						return rowHover
					}
					return style.Transparent
				}),
			)
			item.OnHover(func(in bool) { hovered.Set(in) })
			chID := ch.id
			mounted[chID] = item
			ui.OnCleanup(func() {
				if mounted[chID] == item {
					delete(mounted, chID)
				}
			})
			item.OnClick(act(func() {
				r.pop = popNone
				a.pickListed(s)
			})).Children(func() {
				dot := ui.Box().Style(style.Width(6), style.Height(6), style.NoShrink(true), style.Radius(3))
				if !ch.read {
					dot.Style(style.Background(style.Palette.Text))
				}
				ui.Text(ch.name).Style(
					style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0),
					style.FontWeight(func() style.Weight {
						if cur() {
							return 600
						}
						return 400
					}),
				)
				ui.Show(func() bool {
					_, show := statusOf()
					return show
				}, func() {
					ui.Text(func() string {
						st, _ := statusOf()
						return st
					}).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true), style.NoShrink(true))
				})
			})
		})
		lst.RowHeight(menuItemH)
		lst.ScrollbarStyle(ui.ScrollbarStyle{TrackWidth: menuPad - 1, ThumbWidth: menuScrollbarW})
		lst.Style(
			style.Height(func() float32 { return min(float32(len(rows.Get())*menuItemH), listH) }),
			// Each row leaves the right inset itself, so the scroll bar has it to itself.
			style.Margin(menuPad-1, 0, menuPad-1, menuPad-1),
		)
		r.chList.jump = func(row int, al style.Alignment) { lst.ScrollTo(row, al) }
		ui.OnCleanup(func() { r.chList.jump = nil })
		ui.Watch(live(func() string { return r.chQuery }), func(q, _ string) {
			if q != r.chMatched {
				r.chMatched = q
				lst.ScrollTo(0, style.Start)
			}
		})
		if r.chQuery == "" {
			target := r.chapterRow()
			ui.OnFrame(func(_ ui.Frame) bool {
				lst.ScrollTo(target, style.Center)
				return false
			}).Start()
		}
	}, func() {
		ui.Column().Style(style.Padding(menuPad - 1)).Children(func() {
			ui.DynamicOn(live(func() string { return r.chQuery }), func(q string) {
				menuNoMatch(q)
			})
		})
	})
	if focusEnd != nil {
		*focusEnd = func(last bool) ui.Element {
			rs := rows.Peek()
			if !last {
				if searchIn.Valid() {
					return searchIn
				}
				for _, idx := range rs {
					if el, ok := mounted[chs[idx].id]; ok && el.Valid() {
						return el
					}
				}
				return ui.Element{}
			}
			for k := len(rs) - 1; k >= 0; k-- {
				if el, ok := mounted[chs[rs[k]].id]; ok && el.Valid() {
					return el
				}
			}
			if searchIn.Valid() {
				return searchIn
			}
			return ui.Element{}
		}
	}
}

func (a *app) readerSettings(tools, anchor ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	peek := live(func() bool { return r.peek && r.pop == popSettings })
	r.popover(popSettings, tools, anchor, &r.setMotion, sheetR, peek, func() ui.Placement {
		return ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 8}
	}, func(panel ui.Element) {
		panel.Style(style.Width(readerPanelW)).Label(m.ReaderSettings())
	}, a.readerSettingsBodyWithFocus)
	wasOpen, closing := r.pop == popSettings, false
	ui.Watch(epoch.Get, func(_, _ int) {
		open := r.pop == popSettings
		if open {
			closing = false
		} else if wasOpen {
			closing = true
		}
		// Reset only after the closing animation finishes so the scope capsule and footer do not jump while fading out.
		if closing && r.setMotion.closed() {
			a.readerScope, a.prefsConfirm, a.prefsDone = scopeWork, false, ""
			closing = false
		}
		wasOpen = open
	})
}

type segState uint8

const (
	segPending segState = iota
	segLoaded
	segRead
	segCurrent
)

func segOf(k int, cur []int, p page) segState {
	switch {
	case slices.Contains(cur, k):
		return segCurrent
	case k < cur[0]:
		return segRead
	case p.data != nil:
		return segLoaded
	}
	return segPending
}

func segColor(s segState, t *ui.Theme, accent style.Color) style.Color {
	switch s {
	case segCurrent:
		return accent
	case segRead:
		return t.Text.Alpha(0.55)
	case segLoaded:
		return t.Text.Alpha(0.3)
	}
	return trackColor(t)
}

// Keep the bottom bar visible during a seek drag even after the pointer leaves its hover area.
func (a *app) readerBottom(seeking *ui.Signal[bool]) ui.Element {
	bar, _ := a.readerBottomBar(seeking)
	return bar
}

func (a *app) readerBottomBar(seeking *ui.Signal[bool]) (ui.Element, func() ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	a.raiseFloor(18 + barBtn + 16)
	bar := ui.Row().Style(
		style.Position(style.Absolute), style.Bottom(18),
		style.Padding(8-1, 10-1), style.Gap(12), style.Radius(barBtn/2+8), style.Align(style.Center),
		style.Dynamic(func() style.Attr {
			epoch.Get()
			w := min(readerBarW, r.viewW-32)
			if w <= 0 {
				return style.Of(style.Width(0), style.Opacity(0))
			}
			return style.Of(style.Left((r.viewW-w)/2), style.Width(w))
		}),
	)
	var firstBtn, lastBtn ui.Element
	var firstOn, lastOn func() bool
	var progressLast func() ui.Element
	navGlass(bar).Children(func() {
		ui.DynamicOn(live(func() bool { return r.mode == "rtl" }), func(rtl bool) {
			prevOn := live(func() bool { _, ok := r.before(r.here()); return ok })
			nextOn := live(func() bool {
				k := r.onward(r.here()).kind
				return k == onGo || r.rt != nil && k != onEnd
			})
			prev := func() ui.Element {
				return chapterButton(m.ReaderPreviousChapter(), prevOn, rtl, func() {
					a.stepChapter(-1)
				})
			}
			next := func() ui.Element {
				// Multi-source navigation stays actionable while pending, uncertain, or awaiting a choice so the reader can see why it cannot continue.
				return chapterButton(m.ReaderNextChapter(), nextOn, !rtl, func() {
					a.stepChapter(1)
				})
			}
			if rtl {
				firstBtn, firstOn = next(), nextOn
			} else {
				firstBtn, firstOn = prev(), prevOn
			}
			// The estimated time left sits under the counter, within the bar's height, and only when there is enough data.
			ui.Column().Style(style.MinWidth(72), style.NoShrink(true), style.Height(barBtn), style.Align(style.Center), style.Justify(style.Center)).
				Tooltip(live(func() string {
					pace, ch, up, ok := a.readerRemaining()
					if !ok {
						return ""
					}
					return readerRemainTip(m, pace, readerMode(r), ch, up)
				})).
				Children(func() {
					ui.Text(live(func() string {
						p := r.pages[r.index]
						counter := strconv.Itoa(p.num + 1)
						if sp := r.spread(); len(sp) > 1 {
							counter = fmt.Sprintf("%d-%d", r.pages[sp[0]].num+1, r.pages[sp[len(sp)-1]].num+1)
						}
						return fmt.Sprintf("%s / %d", counter, p.total)
					})).Style(style.TextAlign(style.Center), style.FontSize(fontBody), style.FontWeight(700), style.FontFeatures("tnum"))
					ui.DynamicOn(live(func() string {
						if _, ch, _, ok := a.readerRemaining(); ok {
							return remainText(m, ch)
						}
						return ""
					}), func(left string) {
						if left != "" {
							ui.Text(left).Style(style.FontSize(fontSmall), style.TextColor(glassMuted()), style.SingleLine(true), style.FontFeatures("tnum"))
						}
					})
				})
			progressLast = a.pageProgress(rtl, seeking)
			ui.Text(live(func() string {
				if r.double() {
					return m.ReaderPreloadScreens(r.preload)
				}
				return m.ReaderPreload(r.preload)
			})).Style(style.FontSize(fontSmall), style.TextColor(glassMuted()), style.SingleLine(true), style.NoShrink(true))
			if rtl {
				lastBtn, lastOn = prev(), prevOn
			} else {
				lastBtn, lastOn = next(), nextOn
			}
		})
	})
	bottomLast := func() ui.Element {
		if lastBtn.Valid() && lastOn != nil && ui.Untrack(lastOn) {
			return lastBtn
		}
		if progressLast != nil {
			if p := progressLast(); p.Valid() {
				return p
			}
		}
		if firstBtn.Valid() && firstOn != nil && ui.Untrack(firstOn) {
			return firstBtn
		}
		return ui.Element{}
	}
	return bar, bottomLast
}

func chapterButton(label string, enabled func() bool, after bool, do func()) ui.Element {
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(label).Label(label).Disabled(func() bool { return !enabled() }).Style(
		style.Height(barBtn), style.Padding(0, 14), style.Radius(barBtn/2),
		style.Hover(style.Background(rowHover)),
		style.Disabled(style.Opacity(0.4)),
	)
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.OnClick(act(do)).Children(func() {
		ui.DynamicOn(enabled, func(on bool) {
			face := ui.Row().Style(style.Gap(6), style.Align(style.Center))
			face.Children(func() {
				if !after {
					animIcon(iconBack, 18, iconAnimOpts{Hovered: hovered.Get, Disabled: !on})
				}
				ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
				if after {
					animIcon(iconChevron, 18, iconAnimOpts{Hovered: hovered.Get, Disabled: !on})
				}
			})
		})
	})
	return b
}

func (a *app) pageProgress(rtl bool, seeking *ui.Signal[bool]) func() ui.Element {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	dir := ui.LeftToRight
	if rtl {
		dir = ui.RightToLeft
	}
	type chSpan struct {
		ch        step
		lo, total int
	}
	var last ui.Element
	// Set direction on the parent before creating the slider; otherwise its hit testing still assumes left-to-right.
	ui.Row().Direction(dir).Style(style.Grow(1), style.MinWidth(0), style.Height(barBtn), style.Gap(3), style.Align(style.Center)).Children(func() {
		ui.DynamicOn(live(func() chSpan {
			p := r.pages[r.index]
			lo := slices.IndexFunc(r.pages, func(q page) bool { return q.step == p.step })
			return chSpan{ch: r.stepOf(p), lo: lo, total: p.total}
		}), func(sp chSpan) {
			last = ui.Element{}
			if sp.lo < 0 || sp.total <= 0 {
				return
			}
			if sp.total > segMax {
				sl := slider(&r.seek, 1, float64(sp.total), ui.SliderOptions{Step: 1}).Style(style.Grow(1), style.MinWidth(0)).Label(m.ReaderJumpPage()).
					OnChange(act(func() { a.show(sp.lo + min(sp.total-1, max(0, int(math.Round(r.seek))-1))) }))
				sl.OnPointer(func(e ui.PointerEvent) {
					switch e.Kind {
					case ui.PointerPress:
						if e.Button == 0 {
							seeking.Set(true)
						}
					case ui.PointerRelease, ui.PointerCancel:
						seeking.Set(false)
					}
				})
				last = sl
				return
			}
			for k := sp.lo; k < sp.lo+sp.total; k++ {
				k := k
				hovered := ui.NewSignal(false)
				seg := ui.ButtonBase().Label(m.ReaderJumpToPage(r.pages[k].num+1)).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(barBtn))
				seg.OnHover(func(in bool) { hovered.Set(in) })
				seg.OnClick(act(func() { a.show(k) })).Children(func() {
					ui.Box().Style(style.Grow(1), style.Radius(4), style.Dynamic(func() style.Attr {
						epoch.Get()
						t := c.Theme()
						accent := t.Text
						if r.d.m.tinted {
							accent, _ = coverAccent(r.d.m, t)
						}
						if k >= len(r.pages) {
							return style.Of(style.Height(6), style.Background(trackColor(t)))
						}
						s := segOf(k, r.spread(), r.pages[k])
						h := float32(6)
						switch {
						case s == segCurrent:
							h = 14
						case hovered.Get():
							h = 12
						}
						return style.Of(style.Height(h), style.Background(segColor(s, t, accent)))
					}))
				})
				last = seg
			}
		})
	})
	return func() ui.Element { return last }
}

// halfImage shows one half of a wide page. Ordinary images use Cover and edge alignment; enhanced images draw the matching source rectangle.
func (a *app) halfImage(p page, half int, interacting *ui.Memo[bool]) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	label := m.ReaderPageFirstHalf(p.num + 1)
	if half == 1 {
		label = m.ReaderPageSecondHalf(p.num + 1)
	}
	return ui.Box().Label(label).Children(func() {
		a.pageArtView(p, half, interacting, func(k pageArt) ui.Element {
			if !k.enhanced {
				x := float32(1)
				if k.left {
					x = 0
				}
				return ui.Image(k.bmp).Fit(ui.Cover).ObjectPosition(x, 0.5).Style(style.Width(style.Fill), style.Height(style.Fill))
			}
			bw, bh := k.bmp.Size()
			src := ui.Rect{W: float32(bw / 2), H: float32(bh)}
			if !k.left {
				src.X, src.W = float32(bw/2), float32(bw-bw/2)
			}
			return drawPageArt(k, src, false)
		})
	})
}

// pageSlot keys the visual element; changes to page identity, image, failure, or split state require rebuilding it.
type pageSlot struct {
	at     pageKey
	image  *ui.Bitmap
	failed bool
	halved bool
	half   int
}

// pagedScroll applies zoom or pan before ordinary page turns. Trackpad swipes (and all precise vertical input when
// vertical swipe turns are enabled) delegate to swipeScroll; when vertical swipe is off, unphased vertical
// high-resolution wheels pan when zoomed/overflowing and otherwise accumulate toward a page turn.
func (a *app) pagedScroll(ev ui.ScrollEvent, now time.Time) bool {
	r := a.reader
	useSwipe := func() bool {
		if !ev.Precise {
			return false
		}
		if a.cfg.swipeVertical() {
			return true
		}
		if ev.Phase == ui.ScrollNoPhase && !ev.Momentum && ev.DX == 0 && r.swipe.stale(now) {
			a.quietRelease(now)
		}
		return ev.Phase != ui.ScrollNoPhase || ev.Momentum || ev.DX != 0 || r.swipe.down
	}
	if r.end != nil {
		if useSwipe() {
			return a.swipeScroll(ev, now)
		}
		if ev.Precise {
			if r.wheelStep(ev.DY, now) < 0 {
				a.unfinish()
				return true
			}
			return false
		}
		if !ev.Momentum && ev.DY < 0 {
			a.unfinish()
		}
		return true
	}
	turnBy := func(dy float32) {
		switch {
		case dy > 0:
			a.turn(1)
		case dy < 0:
			a.turn(-1)
		}
	}
	hasDelta := ev.DX != 0 || ev.DY != 0
	switch {
	case ev.Mods&zoomMods() != 0:
		if !isZoomMods(ev.Mods) || ev.Momentum {
			return true
		}
		a.yieldSwipe(now)
		if ev.DY == 0 {
			return true
		}
		r.settleGlide(now)
		switch {
		case ev.DY < 0:
			r.zoomAt(ev.X, ev.Y, 1.25)
		case ev.DY > 0:
			r.zoomAt(ev.X, ev.Y, 0.8)
		}
	case useSwipe():
		if hasDelta && ev.Phase != ui.ScrollEnded && ev.Phase != ui.ScrollCanceled && (!ev.Momentum || r.swipe.kind == swipePan) {
			r.settleGlide(now)
		}
		return a.swipeScroll(ev, now)
	case ev.Precise:
		if !hasDelta {
			return true
		}
		r.settleGlide(now)
		switch {
		case r.zoom > 1:
			r.resetWheel()
			r.scrollPan(0, ev.DY)
		case r.overflows() && r.scrollPan(0, ev.DY):
			r.resetWheel()
		default:
			if step := r.wheelStep(ev.DY, now); step != 0 {
				turnBy(float32(step))
				return true
			}
			return false
		}
	case !hasDelta:
		return true
	default:
		r.settleGlide(now)
		switch {
		case r.zoom > 1:
			r.scrollPan(ev.DX, ev.DY)
		case r.overflows():
			// At base zoom, turn only when an overflowing spread can no longer pan.
			if !r.scrollPan(ev.DX, ev.DY) {
				turnBy(ev.DY)
			}
		default:
			turnBy(ev.DY)
		}
	}
	return true
}

// In paged mode, drag to pan when zoomed or overflowing; a primary release within click slop of its press counts as a click.
func (a *app) pagedPointer(e ui.PointerEvent, now time.Time) {
	r := a.reader
	switch {
	case e.Kind == ui.PointerPress && e.Button == 0:
		r.tapDown, r.tapX, r.tapY = true, e.X, e.Y
		if p, _ := r.shownPose(now); p.zoom > 1 || r.overflows() {
			r.dragging, r.dragX, r.dragY = true, e.X, e.Y
		}
	case e.Kind == ui.PointerMove && r.dragging:
		r.settleGlide(now)
		r.panX, r.panY = r.panX+e.X-r.dragX, r.panY+e.Y-r.dragY
		r.dragX, r.dragY = e.X, e.Y
		r.clampPan()
		touch()
	case e.Kind == ui.PointerRelease || e.Kind == ui.PointerCancel:
		r.dragging = false
		if e.Button == 0 && r.tapDown {
			r.tapDown = false
			if e.Kind == ui.PointerRelease && math.Hypot(float64(e.X-r.tapX), float64(e.Y-r.tapY)) <= clickSlop {
				a.pagedClick(e.X, e.Y, now)
				touch()
			}
		}
	}
}

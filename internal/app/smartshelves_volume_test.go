package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

type volumeShelfServer struct {
	*reconnectShelfServer
	files    []backend.CompletedDownload
	filesErr error
}

func (s *volumeShelfServer) CompletedDownloads(context.Context) ([]backend.CompletedDownload, error) {
	return s.files, s.filesErr
}

func volumeShelfApp(t *testing.T) (*app, *smartShelfQueue, *volumeShelfServer) {
	t.Helper()
	a, callbacks, base := reconnectShelfApp(t)
	if err := a.offStore().Delete(21); err != nil {
		t.Fatal(err)
	}
	a.deviceDownloadsChanged(a.offStore())
	a.cfg.NSFWHide, a.cfg.NSFWBlur = "off", "off"
	a.acceptLibrarySnapshot([]*manga{{id: 1}, {id: 2}, {id: 3}, {id: 4}}, nil, nil, 0, 0)
	server := &volumeShelfServer{reconnectShelfServer: base, files: []backend.CompletedDownload{{Chapter: 21, Manga: 2}}}
	a.conn, a.downloads = server, &downloads{polling: true}
	a.acceptDownloadCollection(a.downloads, server.files, false, nil)
	return a, callbacks, server
}

func TestSmartShelfVolumeUnknownKeepsConfirmedWorks(t *testing.T) {
	for _, first := range []string{"queue", "inventory"} {
		t.Run(first, func(t *testing.T) {
			a, callbacks, server := volumeShelfApp(t)
			server.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
				list := reconnectShelfResults()
				r := &list[0]
				r.Policy[backend.ShelfPolicyBlurCovers] = true
				r.Match = shelves.MatchAny
				r.Rules = append(r.Rules, backend.SmartShelfRule{Field: shelves.FieldFavorite, Op: shelves.OpIs})
				r.Matched = append(r.Matched, 4) // A confirmed favorite regardless of the volume.
				if server.filesErr != nil {
					r.Unknown = []int{2}
				} else {
					r.Matched = append(r.Matched, 2)
				}
				list[1].Policy = r.Policy
				list[1].Matched, list[1].Unknown = nil, []int{3}
				return list, nil
			}
			server.previewFn = func(context.Context, int64, string, []backend.SmartShelfRule) (backend.SmartShelfPreview, error) {
				t.Error("favorite status cannot be the source of an unknown")
				return backend.SmartShelfPreview{}, backend.ErrServerBusy
			}
			a.loadSmartShelves()
			callbacks.drainAll(t, a)
			q := a.downloads
			key := shelfKey{shelfSmart, 7}
			server.filesErr = backend.ErrDownloadsMissing
			if first == "queue" {
				a.applyDownloads(q, backend.DownloadQueue{FilesMissing: true})
			} else {
				a.refreshDownloadCollection(q)
			}
			callbacks.drainAll(t, a)
			if !q.missing || server.loadCalls != 2 || !slices.Equal(mangaIDs(a.shelfCards(key)), []int{1, 4}) ||
				a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown || a.mangaSmartShelfStatus(7, 3) != shelves.MatchNo {
				t.Fatalf("lost a manual or proven match, or promoted an unknown: %+v", a.smartShelves.raw)
			}
			if errorDetail(zh, a.shelfDownloadProblem(key)) != zh.ShelfDownloadsUnverified() ||
				!slices.ContainsFunc(a.tabs(), func(row tab) bool { return row.shelf.key == key && row.partial && row.count == 2 }) {
				t.Fatal("a partial shelf looked complete")
			}
			m := a.mangaByID(2)
			if !a.homeHidden(m) || a.nsfwCoverState(m) != nsfwCoverPending || !a.shelfDisplayPending() || a.noticeCoverShown(m) {
				t.Fatal("lost privacy for a previously downloaded work")
			}
			if a.homeHidden(a.mangaByID(3)) || a.nsfwBlurred(a.mangaByID(3)) || a.shelfDownloadProblem(shelfKey{shelfSmart, 8}) != nil {
				t.Fatal("an unrelated unknown or explicit exclusion was treated as a download")
			}
			server.filesErr = backend.ErrServerBusy
			a.applyDownloads(q, backend.DownloadQueue{})
			callbacks.drainAll(t, a)
			if !q.collection.checkVolume || !a.homeHidden(m) || a.shelfDownloadProblem(key) == nil || server.loadCalls != 2 {
				t.Fatal("queue recovery alone discarded protection")
			}
			server.filesErr = nil
			a.refreshDownloadCollection(q)
			callbacks.drainAll(t, a)
			if server.loadCalls != 3 || a.shelfDownloadProblem(key) != nil || a.shelfDisplayPending() ||
				a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes || a.nsfwCoverState(m) != nsfwCoverBlur {
				t.Fatal("an unchanged recovered inventory did not restore confirmed membership")
			}
		})
	}
}

func TestSmartShelfVolumeEvidenceBeforeQueue(t *testing.T) {
	a, callbacks, server := volumeShelfApp(t)
	q := a.downloads
	a.downloads = nil
	server.loadFn = func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
		list := reconnectShelfResults()
		r := &list[0]
		r.Policy[backend.ShelfPolicyBlurCovers] = true
		r.Rules = append(r.Rules, backend.SmartShelfRule{Field: shelves.FieldLastReadDays, Op: shelves.OpGte, Number: 7})
		r.Unknown = []int{2, 4}
		r.UnverifiedDownloads = []int{}
		if call == 1 {
			// Extraneous IDs must not override the include or exclude.
			r.UnverifiedDownloads = []int{1, 2, 3}
		}
		return list, nil
	}
	server.previewFn = func(context.Context, int64, string, []backend.SmartShelfRule) (backend.SmartShelfPreview, error) {
		t.Error("requested a preview despite explicit server evidence")
		return backend.SmartShelfPreview{}, backend.ErrServerBusy
	}
	a.loadSmartShelves()
	callbacks.drainAll(t, a)
	key := shelfKey{shelfSmart, 7}
	m := a.mangaByID(2)
	if !a.homeHidden(m) || !a.nsfwBlurred(m) || !a.shelfDisplayPending() ||
		a.homeHidden(a.mangaByID(4)) || a.nsfwBlurred(a.mangaByID(4)) || a.homeHidden(a.mangaByID(3)) ||
		!slices.Equal(mangaIDs(a.shelfCards(key)), []int{1}) || errorDetail(zh, a.shelfDownloadProblem(key)) != zh.ShelfDownloadsUnverified() {
		t.Fatal("the first shelf read did not protect just the affected unknown work")
	}
	a.downloads = q
	a.applyDownloads(q, backend.DownloadQueue{})
	callbacks.drainAll(t, a)
	if !a.homeHidden(m) || server.loadCalls != 1 {
		t.Fatal("a healthy queue overruled explicit shelf evidence")
	}
	a.refreshDownloadCollection(q)
	callbacks.drainAll(t, a)
	if server.loadCalls != 2 || a.homeHidden(m) || a.nsfwBlurred(m) || a.shelfDisplayPending() ||
		a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown || a.shelfDownloadProblem(key) != nil {
		t.Fatal("recovery without a queue transition retained the previous verdict")
	}
	q.missing = true
	a.smartShelvesChanged()
	callbacks.drainAll(t, a)
	if a.smartShelves.raw[0].UnverifiedDownloads == nil || a.homeHidden(m) || a.nsfwBlurred(m) ||
		a.shelfDownloadProblem(key) != nil || a.smartShelfEmptyText(zh, 7) != zh.ShelfPreviewUnknown(2) {
		t.Fatal("an explicit empty report was treated as legacy data")
	}
}

func TestSmartShelfVolumeClientRuleIntersection(t *testing.T) {
	a, _, _ := volumeShelfApp(t)
	s := a.ensureSmartShelves()
	s.raw = reconnectShelfResults()[:1]
	r := &s.raw[0]
	r.Policy = map[string]bool{backend.ShelfPolicyBlurCovers: true}
	r.Rules = append(r.Rules, backend.SmartShelfRule{Field: shelves.FieldEstimatedMinutes, Op: shelves.OpLte, Number: 5})
	r.Matched, r.Unknown = []int{1, 4}, []int{2}
	r.UnverifiedDownloads = []int{2, 4}
	s.rebuildViews()
	m := a.mangaByID(2)
	if a.homeHidden(m) || !a.nsfwBlurred(m) || a.nsfwBlurred(a.mangaByID(4)) ||
		a.mangaSmartShelfStatus(7, 4) != shelves.MatchUnknown || a.smartShelfEmptyText(zh, 7) != zh.ShelfDownloadsUnverified() {
		t.Fatal("a missing client estimate was treated as an unreadable download, or blur implied hiding")
	}
	a.setSmartShelfDurationFunc(func(id int) (time.Duration, bool) { return 10 * time.Minute, id == 2 })
	if a.mangaSmartShelfStatus(7, 2) != shelves.MatchNo || a.nsfwBlurred(m) || a.shelfDisplayPending() ||
		a.smartShelfEmptyText(zh, 7) != zh.ShelfPreviewUnknown(1) || a.mangaSmartShelfStatus(7, 1) != shelves.MatchYes {
		t.Fatal("a decisive client rule did not retire the pending download")
	}
}

func TestSmartShelfVolumePartialTitle(t *testing.T) {
	h := isolatedLibraryHarness(t)
	a := h.a
	manual, unknown := a.mangas[0].id, a.mangas[1].id
	act(func() {
		a.screen, a.section = screenMain, sectionLib
		s := a.ensureSmartShelves()
		s.raw = reconnectShelfResults()[:1]
		r := &s.raw[0]
		r.Matched, r.Included, r.Excluded = []int{manual}, []int{manual}, nil
		r.Unknown, r.UnverifiedDownloads = []int{unknown}, []int{unknown}
		s.rebuildViews()
		a.shelf.key = shelfKey{shelfSmart, r.ID}
	})()
	h.settle()
	if !slices.Equal(mangaIDs(a.visible), []int{manual}) || !h.tt.HasExactText(zh.ShelfConfirmedCount(1)) ||
		!h.tt.HasText(zh.ShelfDownloadsUnverified()) {
		t.Fatalf("manual inclusion hid the incomplete result: %q", h.tt.Texts())
	}
	act(func() {
		a.smartShelves.raw[0].UnverifiedDownloads = []int{}
		a.smartShelves.rebuildViews()
	})()
	h.settle()
	if h.tt.HasText(zh.ShelfDownloadsUnverified()) || h.tt.HasExactText(zh.ShelfConfirmedCount(1)) ||
		!h.tt.HasExactText(zh.LibraryResultCount(1)) || !slices.Equal(mangaIDs(a.visible), []int{manual}) {
		t.Fatalf("an ordinary unknown changed the shelf title: %q", h.tt.Texts())
	}
}

func TestSmartShelfLegacyVolumeMixedUnknowns(t *testing.T) {
	a, callbacks, server := volumeShelfApp(t)
	server.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
		list := reconnectShelfResults()
		r := &list[0]
		r.Policy[backend.ShelfPolicyBlurCovers] = true
		r.Match = shelves.MatchAny
		r.Rules = []backend.SmartShelfRule{{Field: shelves.FieldDownloaded, Op: shelves.OpEq}, {Field: shelves.FieldLastReadDays, Op: shelves.OpGte, Number: 7}}
		r.Unknown = []int{2, 4}
		other := shelves.CloneResult(*r)
		other.ID = 9
		other.Rules[1] = backend.SmartShelfRule{Field: shelves.FieldUnread, Op: shelves.OpEq}
		return append(list, other), nil
	}
	previews := 0
	server.previewFn = func(_ context.Context, id int64, match string, rules []backend.SmartShelfRule) (backend.SmartShelfPreview, error) {
		previews++
		if id != 0 || match != shelves.MatchAny || len(rules) != 1 || rules[0].Field != shelves.FieldDownloaded || rules[0].Op != shelves.OpEq {
			t.Errorf("unexpected condition check: %d %s %+v", id, match, rules)
		}
		return backend.SmartShelfPreview{Unknown: []int{1, 2, 3}, Rules: []backend.SmartShelfRulePreview{{Unknown: 3}}}, nil
	}
	a.loadSmartShelves()
	callbacks.drainAll(t, a)
	if previews != 1 || a.shelfDownloadProblem(shelfKey{shelfSmart, 9}) == nil ||
		!a.homeHidden(a.mangaByID(2)) || !a.nsfwBlurred(a.mangaByID(2)) ||
		a.homeHidden(a.mangaByID(4)) || a.nsfwBlurred(a.mangaByID(4)) || a.homeHidden(a.mangaByID(3)) ||
		a.mangaSmartShelfStatus(7, 4) != shelves.MatchUnknown || a.mangaSmartShelfStatus(7, 1) != shelves.MatchYes {
		t.Fatal("a non-download unknown or override was misclassified")
	}
	a.applyDownloads(a.downloads, backend.DownloadQueue{})
	if !a.homeHidden(a.mangaByID(2)) {
		t.Fatal("the queue alone released an unverified legacy work")
	}
	callbacks.drainAll(t, a)
	if a.homeHidden(a.mangaByID(2)) || a.shelfDisplayPending() || server.loadCalls != 2 {
		t.Fatal("the first healthy queue did not resolve legacy uncertainty with one fresh read")
	}
	a.smartShelvesChanged()
	callbacks.drainAll(t, a)
	if previews != 1 || a.shelfDisplayPending() || a.homeHidden(a.mangaByID(2)) || a.nsfwBlurred(a.mangaByID(2)) {
		t.Fatal("ordinary missing metadata triggered a download check or retained volume protection")
	}
}

func TestSmartShelfDownloadEventBeforeQueue(t *testing.T) {
	for _, library := range []bool{false, true} {
		a, callbacks, server := volumeShelfApp(t)
		// Keep the library reload from initializing a background inventory.
		a.conn, a.downloads = server.reconnectShelfServer, nil
		server.loadFn = func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
			if call > 1 {
				return nil, backend.ErrServerBusy
			}
			return reconnectShelfResults(), nil
		}
		a.loadSmartShelves()
		callbacks.drainAll(t, a)
		for range 2 {
			a.changes.Change = backend.Change{Downloads: true, Library: library}
			a.applyChanges()
			callbacks.drainAll(t, a)
		}
		if server.loadCalls != 2 || a.smartShelves.state != smartShelvesFailed ||
			a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown || !a.homeHidden(a.mangaByID(2)) ||
			a.mangaSmartShelfStatus(7, 1) != shelves.MatchYes || a.mangaSmartShelfStatus(8, 2) != shelves.MatchYes {
			t.Fatalf("library=%v: lost the download invalidation or repeated a failed read", library)
		}
	}
}

func TestSmartShelfServerDeletionFailedRefresh(t *testing.T) {
	for _, source := range []string{"delete response", "inventory", "already failed"} {
		t.Run(source, func(t *testing.T) {
			a, callbacks, server := volumeShelfApp(t)
			server.loadFn = func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
				if call == 2 {
					return nil, backend.ErrServerBusy
				}
				list := reconnectShelfResults()
				r := &list[0]
				r.Policy[backend.ShelfPolicyBlurCovers] = true
				r.Rules = []backend.SmartShelfRule{{Field: shelves.FieldDownloaded, Op: shelves.OpEq}}
				if call > 2 {
					r.Matched = append(r.Matched, 2)
				}
				return list, nil
			}
			a.loadSmartShelves()
			callbacks.drainAll(t, a)
			m, q := a.mangaByID(2), a.downloads
			if source == "already failed" {
				a.smartShelvesChanged()
				callbacks.drainAll(t, a)
			}
			if a.homeHidden(m) || a.nsfwBlurred(m) {
				t.Fatal("lost a valid non-match before the deletion")
			}
			if source == "delete response" {
				deleted := []backend.Downloaded{{Manga: 2, Chapter: 21}}
				q.collection.removeDeleted(deleted)
				a.savedDownloads(deleted)
			}
			a.acceptDownloadCollection(q, nil, false, nil)
			callbacks.drainAll(t, a)
			key := shelfKey{shelfSmart, 7}
			if a.smartShelves.state != smartShelvesFailed || server.loadCalls != 2 ||
				a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown || !a.homeHidden(m) || !a.nsfwBlurred(m) ||
				!slices.Equal(mangaIDs(a.shelfCards(key)), []int{1}) || a.homeHidden(a.mangaByID(3)) ||
				errorDetail(zh, a.shelfDownloadProblem(key)) != zh.ShelfSmartLoadFailed(errorDetail(zh, backend.ErrServerBusy)) {
				t.Fatalf("stale zero-download result or incorrect overrides: %+v", a.smartShelves.raw)
			}
			a.smartShelvesChanged()
			a.acceptDownloadCollection(q, nil, false, nil)
			callbacks.drainAll(t, a)
			if server.loadCalls != 2 {
				t.Fatal("routine changes retried a failed read")
			}
			q.collection.checkVolume = true
			a.acceptDownloadCollection(q, nil, false, nil)
			callbacks.drainAll(t, a)
			if server.loadCalls != 3 || a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes ||
				a.shelfDownloadProblem(key) != nil || a.shelfDisplayPending() {
				t.Fatal("verified recovery did not restore the negative condition")
			}
		})
	}
}

func TestSmartShelfFailedVolumeRecoveryDoesNotLoop(t *testing.T) {
	a, callbacks, server := volumeShelfApp(t)
	server.loadFn = func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
		if call == 1 {
			list := reconnectShelfResults()
			list[0].Unknown, list[0].UnverifiedDownloads = []int{2}, []int{2}
			return list, nil
		}
		return nil, backend.ErrServerBusy
	}
	a.loadSmartShelves()
	callbacks.drainAll(t, a)
	for range 3 {
		a.refreshDownloadCollection(a.downloads)
		callbacks.drainAll(t, a)
	}
	if server.loadCalls != 2 || a.smartShelves.state != smartShelvesFailed || !a.homeHidden(a.mangaByID(2)) ||
		a.mangaSmartShelfStatus(7, 2) != shelves.MatchUnknown || a.mangaSmartShelfStatus(7, 1) != shelves.MatchYes {
		t.Fatal("a failed recovery was retried or lost privacy or a manual override")
	}
}

func TestSmartShelfVolumePrimaryChange(t *testing.T) {
	a, callbacks, server := volumeShelfApp(t)
	primary := func(id int) {
		group := &backend.WorkMarkGroup{Work: backend.Work{ID: 9, PrimaryMangaID: id, MangaIDs: []int{2, 4}}}
		a.marks.personal.ready = true
		a.marks.personal.groups = map[int]*backend.WorkMarkGroup{2: group, 4: group}
		a.marks.rev++
		a.libraryRev++
	}
	primary(2)
	server.loadFn = func(_ context.Context, call int) ([]backend.SmartShelfResult, error) {
		if call == 2 {
			return nil, backend.ErrServerBusy
		}
		list := reconnectShelfResults()
		r := &list[0]
		r.Policy[backend.ShelfPolicyBlurCovers] = true
		r.Unknown = []int{2}
		r.UnverifiedDownloads = []int{2}
		if call > 2 {
			r.Unknown = nil
			r.UnverifiedDownloads = []int{}
			r.Excluded = append(r.Excluded, 4)
		}
		return list, nil
	}
	a.loadSmartShelves()
	callbacks.drainAll(t, a)
	check := func(stage string) {
		t.Helper()
		for _, id := range []int{2, 4} {
			m := a.mangaByID(id)
			status, hidden, cover := a.mangaSmartShelfStatus(7, id), a.homeHidden(m), a.nsfwCoverState(m)
			if status != shelves.MatchUnknown || !hidden || cover != nsfwCoverPending {
				t.Errorf("%s: member=%d status=%v hidden=%v cover=%v", stage, id, status, hidden, cover)
			}
		}
		if a.homeHidden(a.mangaByID(3)) || a.nsfwBlurred(a.mangaByID(3)) {
			t.Fatal("protected an unrelated exclusion")
		}
	}
	check("before change")
	primary(4)
	a.smartShelvesChanged()
	check("loading")
	callbacks.drainAll(t, a)
	check("failed")
	key := shelfWriteKey{shelf: shelfKey{shelfSmart, 7}, ref: workMarkRef{workID: 9}}
	a.shelfWrites.entries = map[shelfWriteKey]*shelfWrite{key: {id: 4, want: false}}
	if a.homeHidden(a.mangaByID(2)) || a.nsfwBlurred(a.mangaByID(4)) {
		t.Fatal("a pending manual exclusion was ignored")
	}
	a.shelfWrites.entries = nil
	// Even while the report is stale an explicit exclusion on the new
	// primary must take precedence over another member's old uncertainty.
	excluded := &backend.WorkMarkGroup{Work: backend.Work{ID: 10, PrimaryMangaID: 3, MangaIDs: []int{2, 3}}}
	a.marks.personal.groups = map[int]*backend.WorkMarkGroup{2: excluded, 3: excluded}
	if a.homeHidden(a.mangaByID(2)) || a.nsfwBlurred(a.mangaByID(3)) {
		t.Fatal("a saved exclusion was ignored")
	}
	primary(4)
	a.loadSmartShelves()
	callbacks.drainAll(t, a)
	if a.homeHidden(a.mangaByID(2)) || a.nsfwBlurred(a.mangaByID(4)) || a.mangaSmartShelfStatus(7, 2) != shelves.MatchNo {
		t.Fatal("a confirmed exclusion did not replace the previous volume evidence")
	}
}

func TestSmartShelfVolumeBlocksCachedDownloads(t *testing.T) {
	for _, first := range []bool{true, false} {
		a, callbacks, server := volumeShelfApp(t)
		q := a.downloads
		a.shelf.filter.dl = triOnly
		check := func(serverOK, local bool) {
			t.Helper()
			a.rebuildDownloadBooks(q)
			book := q.books.byID[2]
			if a.serverFileAvailable(21) != serverOK || (book != nil) != (serverOK || local) ||
				slices.Contains(mangaIDs(a.shelfVisible()), 2) != (serverOK || local) {
				t.Fatalf("first=%v: expected server=%v device=%v, got book %+v, available=%v", first, serverOK, local, book, a.serverFileAvailable(21))
			}
			if book != nil {
				e := book.chapters[0].preferred()
				if e.Chapter != 21 || e.server != serverOK || e.device != local {
					t.Fatalf("wrong locations for chapter 21: %+v", e)
				}
			}
		}
		server.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
			list := reconnectShelfResults()
			r := &list[0]
			if server.filesErr != nil {
				r.Unknown, r.UnverifiedDownloads = []int{2}, []int{2}
			} else {
				r.Matched, r.UnverifiedDownloads = []int{1, 2}, []int{}
			}
			return list, nil
		}
		if first {
			// A library summary can precede both the first inventory and queue.
			q = &downloads{polling: true}
			a.downloads = q
		} else {
			q.loaded = true
			a.loadSmartShelves()
			callbacks.drainAll(t, a)
			check(true, false)
		}
		server.filesErr = backend.ErrServerBusy
		a.loadSmartShelves()
		callbacks.drainAll(t, a)
		check(false, false)
		a.applyDownloads(q, backend.DownloadQueue{})
		a.refreshDownloadCollection(q)
		callbacks.drainAll(t, a)
		check(false, false)
		reads := server.loadCalls
		a.acceptDownloadCollection(q, server.files, true, []downloadLookup{{downloadBook: downloadBook{id: 2}}})
		callbacks.drainAll(t, a)
		check(false, false)
		if server.loadCalls != reads {
			t.Fatal("a partial inventory triggered a recovery read")
		}
		saveOfflineChapter(t, a.offStore(), 2, "潮汐书店", 21)
		a.deviceDownloadsChanged(a.offStore())
		callbacks.drainAll(t, a)
		check(false, true)
		// The device can settle membership without proving server access.
		a.acceptDownloadCollection(q, server.files, true, []downloadLookup{{downloadBook: downloadBook{id: 2}}})
		callbacks.drainAll(t, a)
		check(false, true)
		server.filesErr = nil
		a.refreshDownloadCollection(q)
		callbacks.drainAll(t, a)
		check(true, true)
		reads = server.loadCalls
		a.refreshDownloadCollection(q)
		callbacks.drainAll(t, a)
		if server.loadCalls != reads {
			t.Fatal("the same volume report triggered another shelf read")
		}
	}
}

func TestSmartShelfDeviceMatchDoesNotVerifyServerFile(t *testing.T) {
	a, callbacks, server := volumeShelfApp(t)
	saveOfflineChapter(t, a.offStore(), 2, "潮汐书店", 21)
	a.deviceDownloadsChanged(a.offStore())
	server.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
		list := reconnectShelfResults()
		list[0].Unknown, list[0].UnverifiedDownloads = []int{2}, []int{2}
		return list, nil
	}
	a.loadSmartShelves()
	callbacks.drainAll(t, a)
	q := a.downloads
	a.rebuildDownloadBooks(q)
	book := q.books.byID[2]
	if a.mangaSmartShelfStatus(7, 2) != shelves.MatchYes || a.shelfDownloadProblem(shelfKey{shelfSmart, 7}) != nil ||
		book == nil || len(book.chapters) != 1 || !book.chapters[0].preferred().device || book.chapters[0].preferred().server {
		t.Fatal("a local match must remain readable without confirming the unavailable server copy")
	}
}

type delayedVolumeInventory struct {
	*volumeShelfServer
	started, release chan struct{}
	calls            int
}

func (s *delayedVolumeInventory) CompletedDownloads(ctx context.Context) ([]backend.CompletedDownload, error) {
	s.calls++
	if s.calls == 1 {
		close(s.started)
		select {
		case <-s.release:
			return s.files, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, backend.ErrServerBusy
}

func TestSmartShelfVolumeOlderInventoryCannotRestoreFiles(t *testing.T) {
	a, callbacks, server := volumeShelfApp(t)
	c := &delayedVolumeInventory{volumeShelfServer: server, started: make(chan struct{}), release: make(chan struct{})}
	a.conn = c
	server.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
		list := reconnectShelfResults()
		list[0].Unknown, list[0].UnverifiedDownloads = []int{2}, []int{2}
		return list, nil
	}
	a.refreshDownloadCollection(a.downloads)
	select {
	case <-c.started:
	case <-time.After(5 * time.Second):
		t.Fatal("inventory did not start")
	}
	a.loadSmartShelves()
	for len(a.smartShelves.raw) == 0 {
		callbacks.drainOne(t)
	}
	close(c.release)
	callbacks.drainAll(t, a)
	if a.serverFileAvailable(21) || !a.homeHidden(a.mangaByID(2)) || c.calls != 2 || server.loadCalls != 1 {
		t.Fatalf("pre-outage inventory was trusted or retried repeatedly: inventories=%d shelves=%d", c.calls, server.loadCalls)
	}
}

func TestSmartShelfVolumeLateReport(t *testing.T) {
	for _, tc := range []struct {
		name         string
		err          error
		stillMissing bool
		calls        int
	}{
		{"unchanged inventory", nil, false, 2},
		{"still unavailable", nil, true, 2},
		{"failed inventory", backend.ErrServerBusy, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, callbacks, server := volumeShelfApp(t)
			q := a.downloads
			q.loaded = true
			server.filesErr = tc.err
			started, release := make(chan struct{}), make(chan struct{})
			server.loadFn = func(ctx context.Context, call int) ([]backend.SmartShelfResult, error) {
				list := reconnectShelfResults()
				r := &list[0]
				if call == 1 || tc.stillMissing {
					r.Unknown, r.UnverifiedDownloads = []int{2}, []int{2}
				} else {
					r.UnverifiedDownloads = []int{}
				}
				if call == 1 {
					close(started)
					select {
					case <-release:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return list, nil
			}
			a.loadSmartShelves()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("shelf did not load")
			}
			// Restore the same server file before the older shelf read returns.
			a.refreshDownloadCollection(q)
			callbacks.drainOne(t)
			close(release)
			for len(a.smartShelves.raw) == 0 {
				callbacks.drainOne(t)
			}
			if a.serverFileAvailable(21) != (tc.err == nil) {
				t.Fatal("a late report overruled a newer inventory or a failed read verified the file")
			}
			callbacks.drainAll(t, a)
			if a.serverFileAvailable(21) == tc.stillMissing {
				t.Fatal("the latest shelf evaluation was not reflected in file availability")
			}
			if server.loadCalls != tc.calls || a.homeHidden(a.mangaByID(2)) != tc.stillMissing || (a.shelfDownloadProblem(shelfKey{shelfSmart, 7}) != nil) != tc.stillMissing {
				t.Fatalf("got %d reads, hidden=%v; want %d reads, hidden=%v", server.loadCalls, a.homeHidden(a.mangaByID(2)), tc.calls, tc.stillMissing)
			}
		})
	}
}

func TestSmartShelfDevicePrimaryChange(t *testing.T) {
	a, callbacks, server := reconnectShelfApp(t)
	// No personal marks have loaded. Keep the independent global cover
	// preference from hiding every work while testing this one shelf.
	a.cfg.NSFWHide, a.cfg.NSFWBlur = "off", "off"
	server.deviceErr = backend.ErrServerBusy
	w := backend.Work{ID: 9, PrimaryMangaID: 2, MangaIDs: []int{2, 4}}
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: w, Manga: backend.Manga{ID: 2}}}})
	a.loadSmartShelves()
	callbacks.drainAll(t, a)
	if !a.homeHidden(a.mangaByID(2)) || a.homeHidden(a.mangaByID(3)) {
		t.Fatal("fixture did not separate the pending work from the exclusion")
	}
	// The personal projection can be newer than the library, which
	// provided the primary IDs for the device-unavailable fallback.
	w.PrimaryMangaID = 4
	group := &backend.WorkMarkGroup{Work: w}
	a.marks.personal.ready = true
	a.marks.personal.groups = map[int]*backend.WorkMarkGroup{2: group, 4: group}
	if !a.homeHidden(a.mangaByID(2)) || a.mangaSmartShelfStatus(7, 4) != shelves.MatchUnknown {
		t.Fatal("a primary change made the device-unverified work visible")
	}
	if a.homeHidden(a.mangaByID(3)) {
		t.Fatal("manual exclusion ignored")
	}
}

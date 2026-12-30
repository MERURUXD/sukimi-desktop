package shiki

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Bindings belong to the current user. Sign-in via a callback URL or pasted token is part of backend.TrackerLogins.

var _ backend.TrackerLogins = (*Session)(nil)

func (s *Session) Trackers(ctx context.Context) ([]backend.Tracker, error) {
	got, err := call(ctx, s, func(c *client.Client) ([]api.Tracker, error) { return c.Trackers(ctx) })
	if err != nil {
		return nil, err
	}
	out := make([]backend.Tracker, len(got))
	for i, t := range got {
		out[i] = backend.Tracker{ID: int(t.ID), Name: t.Name, LoggedIn: t.LoggedIn, TokenExpired: t.TokenExpired, AuthURL: t.AuthURL,
			Scores: t.Scores, SupportsPrivate: t.SupportsPrivate, SupportsReadingDates: t.SupportsReadingDates,
			SupportsDeletion: t.SupportsDeletion}
		for _, st := range t.Statuses {
			out[i].Statuses = append(out[i].Statuses, backend.TrackStatus{Value: st.Value, Name: st.Name})
		}
	}
	return out, nil
}

func trackOf(t api.Track) backend.Track {
	return backend.Track{ID: int(t.ID), MangaID: int(t.MangaID), TrackerID: int(t.TrackerID),
		RemoteID: strconv.FormatInt(t.RemoteID, 10), Title: t.Title, URL: t.URL, Status: t.Status,
		LastChapterRead: backend.DecimalNumber(t.LastChapterRead), TotalChapters: t.TotalChapters, Score: t.Score, DisplayScore: t.DisplayScore,
		StartDate: t.StartDate, FinishDate: t.FinishDate, Private: t.Private}
}

func (s *Session) Tracks(ctx context.Context, manga int) ([]backend.Track, error) {
	got, err := call(ctx, s, func(c *client.Client) ([]api.Track, error) { return c.Tracks(ctx, int64(manga)) })
	if err != nil {
		return nil, err
	}
	out := make([]backend.Track, len(got))
	for i, t := range got {
		out[i] = trackOf(t)
	}
	return out, nil
}

// TrackedMangas makes no request for an empty input: omitting manga IDs from Shiki's endpoint would list all bindings.
// With work-level tracking, any member of a bound work counts as tracked; an older binding may be on a sibling only.
// Like /works/{id}/tracks, this is determined from member records. Batch the members not already checked
// through the tracking list endpoint instead of making a separate tracking request for every work.
func (s *Session) TrackedMangas(ctx context.Context, manga []int) ([]int, error) {
	if len(manga) == 0 {
		return nil, nil
	}
	bound := map[int]bool{}
	out, err := s.boundOf(ctx, manga, bound)
	if err != nil {
		return nil, err
	}
	if len(out) == len(manga) {
		return out, nil
	}
	if ok, err := s.WorkTrackingSupported(ctx); err != nil || !ok {
		return out, err
	}
	var rest []int
	for _, id := range manga {
		if !bound[id] {
			rest = append(rest, id)
		}
	}
	works, err := s.worksOf(ctx, rest)
	if err != nil {
		return nil, err
	}
	if _, err := s.boundOf(ctx, otherMembers(works, manga), bound); err != nil {
		return nil, err
	}
	for _, id := range rest {
		if w, ok := works[id]; ok && slices.ContainsFunc(w.MangaIDs, func(m int) bool { return bound[m] }) {
			out = append(out, id)
		}
	}
	return out, nil
}

// otherMembers returns the members of works that are not in manga, sorted.
func otherMembers(works map[int]backend.Work, manga []int) []int {
	asked := map[int]bool{}
	for _, id := range manga {
		asked[id] = true
	}
	var members []int
	for _, w := range works {
		for _, id := range w.MangaIDs {
			if !asked[id] {
				asked[id] = true
				members = append(members, id)
			}
		}
	}
	slices.Sort(members)
	return members
}

// trackingLookupConcurrency caps concurrent tracking-batch and per-manga work lookups
// so large syncs and 504 fallbacks finish quickly without saturating the server or reverse proxy.
const trackingLookupConcurrency = 6

// boundOf batches tracking lookups and adds bound IDs to bound, returning previously unseen IDs in response order.
func (s *Session) boundOf(ctx context.Context, manga []int, bound map[int]bool) ([]int, error) {
	got, err := s.tracksOf(ctx, manga)
	if err != nil {
		return nil, err
	}
	var out []int
	for _, t := range got {
		if id := int(t.MangaID); !bound[id] {
			bound[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// TracksOf, like TrackedMangas, counts a binding recorded for one member of a work for the others.
// A manga's own binding to a tracker comes before those of its siblings.
func (s *Session) TracksOf(ctx context.Context, manga []int) ([]backend.Track, error) {
	got, err := s.tracksOf(ctx, manga)
	if err != nil {
		return nil, err
	}
	out := make([]backend.Track, len(got))
	for i, t := range got {
		out[i] = trackOf(t)
	}
	if len(manga) == 0 {
		return out, nil
	}
	if ok, err := s.WorkTrackingSupported(ctx); err != nil || !ok {
		return out, err
	}
	works, err := s.worksOf(ctx, manga)
	if err != nil {
		return nil, err
	}
	siblings, err := s.tracksOf(ctx, otherMembers(works, manga))
	if err != nil {
		return nil, err
	}
	own := map[int][]backend.Track{}
	for _, t := range out {
		own[t.MangaID] = append(own[t.MangaID], t)
	}
	for _, t := range siblings {
		own[int(t.MangaID)] = append(own[int(t.MangaID)], trackOf(t))
	}
	for _, id := range manga {
		bound := map[int]bool{}
		for _, t := range own[id] {
			bound[t.TrackerID] = true
		}
		for _, member := range works[id].MangaIDs {
			for _, t := range own[member] {
				if !bound[t.TrackerID] {
					bound[t.TrackerID] = true
					t.MangaID = id
					out = append(out, t)
				}
			}
		}
	}
	return out, nil
}

// tracksOf batches manga IDs by encoded query length so a full library stays within server and reverse proxy request limits.
func (s *Session) tracksOf(ctx context.Context, manga []int) ([]api.Track, error) {
	if len(manga) == 0 {
		return nil, nil // Shiki would list all bindings.
	}
	chunks := slices.Collect(queryBatches("manga", manga, strconv.Itoa))
	results := make([][]api.Track, len(chunks))
	if err := runBounded(ctx, len(chunks), trackingLookupConcurrency, func(reqCtx context.Context, i int) error {
		got, err := call(reqCtx, s, func(c *client.Client) ([]api.Track, error) { return c.Tracks(reqCtx, ids64(chunks[i])...) })
		results[i] = got
		return err
	}); err != nil {
		return nil, err
	}
	return slices.Concat(results...), nil
}

// Below workLookupLibraryMin, individual lookups cost less because the library work list includes card summaries.
const workLookupLibraryMin = 8

// worksOf returns the work of each requested manga, omitting standalone manga. Large batches start with the library work list,
// then looks up any manga it did not cover individually (including works with no member in the library).
func (s *Session) worksOf(ctx context.Context, manga []int) (map[int]backend.Work, error) {
	out := map[int]backend.Work{}
	known := map[int]bool{}
	wanted := map[int]bool{}
	for _, id := range manga {
		wanted[id] = true
	}
	if len(manga) >= workLookupLibraryMin {
		lib, err := callAtAPILevel(ctx, s, worksAPILevel, func(c *client.Client) (api.WorkLibrary, error) { return c.LibraryWorks(ctx) })
		switch {
		case err != nil && ctx.Err() == nil && libraryWorksTimedOut(err):
			// The whole-library table saves calls. If that one request times out or a proxy returns 504,
			// fall back to per-manga lookups while the caller's context is still active.
			lib = api.WorkLibrary{}
		case err != nil:
			return nil, err
		}
		for _, e := range lib.Entries {
			w := workOf(e.Work)
			known[w.PrimaryMangaID] = true
			for _, id := range w.MangaIDs {
				known[id] = true
				// Keep only requested manga so the caller does not check bindings for every work in the library.
				if w.ID != 0 && wanted[id] {
					out[id] = w
				}
			}
		}
	}
	var missing []int
	for _, id := range manga {
		if known[id] {
			continue
		}
		known[id] = true
		missing = append(missing, id)
	}
	if len(missing) == 0 {
		return out, nil
	}
	if len(missing) == 1 {
		w, err := s.WorkForManga(ctx, missing[0])
		if errors.Is(err, backend.ErrNotFound) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		out[missing[0]] = w
		return out, nil
	}

	type workSlot struct {
		work  backend.Work
		found bool
	}
	slots := make([]workSlot, len(missing))
	if err := runBounded(ctx, len(missing), trackingLookupConcurrency, func(reqCtx context.Context, i int) error {
		w, err := s.WorkForManga(reqCtx, missing[i])
		if errors.Is(err, backend.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		slots[i] = workSlot{work: w, found: true}
		return nil
	}); err != nil {
		return nil, err
	}
	for i, id := range missing {
		if slots[i].found {
			out[id] = slots[i].work
		}
	}
	return out, nil
}

// runBounded executes fn for indices [0, n) with at most limit concurrent workers.
// On the first non-nil error it cancels the shared child context so in-flight requests abort promptly.
func runBounded(ctx context.Context, n, limit int, fn func(context.Context, int) error) error {
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		next     atomic.Int64
		errMu    sync.Mutex
		firstErr error
		wg       sync.WaitGroup
	)
	recordErr := func(err error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
		cancel()
	}

	workers := min(n, limit)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				if reqCtx.Err() != nil {
					return
				}
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				if err := fn(reqCtx, i); err != nil {
					recordErr(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

// libraryWorksTimedOut recognizes a missed deadline while loading the library work list, not a rejected request:
// either the local deadline elapsed or the reverse proxy returned 504.
func libraryWorksTimedOut(err error) bool {
	var ce *client.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ce) && ce.Status == http.StatusGatewayTimeout
}

func (s *Session) SearchTracker(ctx context.Context, tracker int, query string) ([]backend.TrackSearchResult, error) {
	got, err := call(ctx, s, func(c *client.Client) ([]api.TrackSearchResult, error) {
		return c.SearchTracker(ctx, int64(tracker), query)
	})
	if err != nil {
		return nil, err
	}
	out := make([]backend.TrackSearchResult, len(got))
	for i, r := range got {
		out[i] = backend.TrackSearchResult{RemoteID: strconv.FormatInt(r.RemoteID, 10), Title: r.Title,
			PublishingType: r.PublishingType, PublishingStatus: r.PublishingStatus, StartDate: r.StartDate,
			CoverURL: r.CoverURL, TotalChapters: r.TotalChapters}
	}
	return out, nil
}

// BindTrack accepts a valid tracker entry ID without a prior search in Shiki.
func (s *Session) BindTrack(ctx context.Context, manga, tracker int, remoteID string, private *bool) (backend.Track, error) {
	remote, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil {
		return backend.Track{}, backend.ErrIncomplete
	}
	return s.track(ctx, func(c *client.Client) (api.Track, error) {
		return c.BindTrack(ctx, int64(manga), api.TrackBind{TrackerID: int64(tracker), RemoteID: remote, Private: private})
	})
}

func (s *Session) UpdateTrack(ctx context.Context, track int, p backend.TrackPatch) (backend.Track, error) {
	return s.track(ctx, func(c *client.Client) (api.Track, error) {
		return c.UpdateTrack(ctx, int64(track), api.TrackPatch{Status: p.Status, LastChapterRead: p.LastChapterRead,
			Score: p.Score, Private: p.Private})
	})
}

func (s *Session) RefreshTrack(ctx context.Context, track int) (backend.Track, error) {
	return s.track(ctx, func(c *client.Client) (api.Track, error) { return c.RefreshTrack(ctx, int64(track)) })
}

func (s *Session) track(ctx context.Context, fn func(*client.Client) (api.Track, error)) (backend.Track, error) {
	t, err := call(ctx, s, fn)
	if err != nil {
		return backend.Track{}, err
	}
	return trackOf(t), nil
}

func (s *Session) UnbindTrack(ctx context.Context, track int, deleteRemote bool) error {
	return do(ctx, s, func(c *client.Client) error { return c.UnbindTrack(ctx, int64(track), deleteRemote) })
}

func (s *Session) LoginTracker(ctx context.Context, tracker int, callbackURL, token string) error {
	return do(ctx, s, func(c *client.Client) error {
		_, err := c.LoginTracker(ctx, int64(tracker), api.TrackerLogin{CallbackURL: callbackURL, Token: token})
		return err
	})
}

func (s *Session) LogoutTracker(ctx context.Context, tracker int) error {
	return do(ctx, s, func(c *client.Client) error { return c.LogoutTracker(ctx, int64(tracker)) })
}

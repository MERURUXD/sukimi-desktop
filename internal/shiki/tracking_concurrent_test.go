package shiki_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

type trackingFixture struct {
	tracks       map[int64][]api.Track
	libraryWorks api.WorkLibrary
	workByManga  map[int64]api.Work
	fallback504  bool
	rtt          time.Duration

	rpcCount atomic.Int64
}

func (f *trackingFixture) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			writeJSON(w, api.ServerInfo{Name: sk.Name, InstanceID: "synthetic-tracking", APILevel: api.Level})
			return
		}
		f.rpcCount.Add(1)
		if f.rtt > 0 {
			timer := time.NewTimer(f.rtt)
			select {
			case <-timer.C:
			case <-r.Context().Done():
				timer.Stop()
				return
			}
		}
		switch {
		case r.URL.Path == "/api/v1/tracks":
			var out []api.Track
			for _, raw := range r.URL.Query()["manga"] {
				id, err := strconv.ParseInt(raw, 10, 64)
				if err != nil {
					continue
				}
				out = append(out, f.tracks[id]...)
			}
			writeJSON(w, api.Tracks{Tracks: out})
		case r.URL.Path == "/api/v1/library/works":
			if f.fallback504 {
				http.Error(w, http.StatusText(http.StatusGatewayTimeout), http.StatusGatewayTimeout)
				return
			}
			writeJSON(w, f.libraryWorks)
		case r.URL.Path == "/api/v1/works":
			id, err := strconv.ParseInt(r.URL.Query().Get("mangaId"), 10, 64)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			work, ok := f.workByManga[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				writeJSON(w, api.Error{Code: api.CodeNotFound, Message: "standalone"})
				return
			}
			writeJSON(w, work)
		default:
			http.NotFound(w, r)
		}
	})
}

// referenceTrackedMangas computes the exact expected TrackedMangas output serially from the fixture.
func (f *trackingFixture) referenceTrackedMangas(manga []int) []int {
	if len(manga) == 0 {
		return nil
	}
	bound := map[int]bool{}
	var out []int
	for _, id := range manga {
		for _, tr := range f.tracks[int64(id)] {
			mid := int(tr.MangaID)
			if !bound[mid] {
				bound[mid] = true
				out = append(out, mid)
			}
		}
	}
	if len(out) == len(manga) {
		return out
	}
	var rest []int
	for _, id := range manga {
		if !bound[id] {
			rest = append(rest, id)
		}
	}
	works := map[int]api.Work{}
	for _, id := range rest {
		if w, ok := f.workByManga[int64(id)]; ok && w.ID != 0 {
			works[id] = w
		}
	}
	asked := map[int]bool{}
	for _, id := range manga {
		asked[id] = true
	}
	var members []int
	for _, w := range works {
		for _, m64 := range w.MangaIDs {
			m := int(m64)
			if !asked[m] {
				asked[m] = true
				members = append(members, m)
			}
		}
	}
	slices.Sort(members)
	for _, id := range members {
		for _, tr := range f.tracks[int64(id)] {
			bound[int(tr.MangaID)] = true
		}
	}
	for _, id := range rest {
		if w, ok := works[id]; ok && slices.ContainsFunc(w.MangaIDs, func(m int64) bool { return bound[int(m)] }) {
			out = append(out, id)
		}
	}
	return out
}

type trackingScenario struct {
	name    string
	ids     []int
	fixture *trackingFixture
}

func makeTrackingScenario(name string, total, nonLib int, fallback504 bool, rtt time.Duration) trackingScenario {
	f := &trackingFixture{
		tracks:      make(map[int64][]api.Track),
		workByManga: make(map[int64]api.Work),
		fallback504: fallback504,
		rtt:         rtt,
	}
	ids := make([]int, total)
	nextSibling := int64(1_000_000)
	nextWorkID := int64(1)

	for i := range total {
		id := int64(100_000 + i)
		ids[i] = int(id)
		inLib := i < total-nonLib

		switch i % 6 {
		case 0:
			// Direct binding on the requested manga.
			f.tracks[id] = []api.Track{{ID: id * 10, MangaID: id, TrackerID: 1, RemoteID: id}}
		case 1:
			// Unbound manga whose sibling in the same work has a binding.
			sib := nextSibling
			nextSibling++
			w := api.Work{ID: nextWorkID, Revision: 1, PrimaryMangaID: id, MangaIDs: []int64{id, sib}}
			nextWorkID++
			f.workByManga[id] = w
			f.tracks[sib] = []api.Track{{ID: sib * 10, MangaID: sib, TrackerID: 1, RemoteID: sib}}
			if inLib {
				f.libraryWorks.Entries = append(f.libraryWorks.Entries, api.WorkLibraryEntry{Work: w})
			}
		case 2:
			// Unbound manga in a work with an unbound sibling.
			sib := nextSibling
			nextSibling++
			w := api.Work{ID: nextWorkID, Revision: 1, PrimaryMangaID: id, MangaIDs: []int64{id, sib}}
			nextWorkID++
			f.workByManga[id] = w
			if inLib {
				f.libraryWorks.Entries = append(f.libraryWorks.Entries, api.WorkLibraryEntry{Work: w})
			}
		default:
			// Standalone unbound manga (in-library standalone has Work.ID == 0; non-library returns 404).
			if inLib {
				f.libraryWorks.Entries = append(f.libraryWorks.Entries, api.WorkLibraryEntry{
					Work: api.Work{ID: 0, PrimaryMangaID: id, MangaIDs: []int64{id}},
				})
			}
		}
	}
	return trackingScenario{name: name, ids: ids, fixture: f}
}

func trackingScenarios(rtt time.Duration) []trackingScenario {
	return []trackingScenario{
		makeTrackingScenario("empty_0", 0, 0, false, rtt),
		makeTrackingScenario("small_6", 6, 6, false, rtt),
		makeTrackingScenario("typical_50_10nonlib", 50, 10, false, rtt),
		makeTrackingScenario("typical_50_504fallback", 50, 10, true, rtt),
		makeTrackingScenario("stress_2000_50nonlib", 2000, 50, false, rtt),
	}
}

func TestPerfEquivalenceShikiTrackedMangas(t *testing.T) {
	for _, sc := range trackingScenarios(0) {
		t.Run(sc.name, func(t *testing.T) {
			se := sk.NewLocal(sc.fixture.handler())
			// Prime capability check outside RPC count for empty_0 check.
			if sc.name != "empty_0" {
				if ok, err := se.WorkTrackingSupported(t.Context()); err != nil || !ok {
					t.Fatalf("WorkTrackingSupported = (%v, %v); want (true, nil)", ok, err)
				}
			}
			sc.fixture.rpcCount.Store(0)
			got, err := se.TrackedMangas(t.Context(), sc.ids)
			if err != nil {
				t.Fatalf("TrackedMangas failed: %v", err)
			}
			want := sc.fixture.referenceTrackedMangas(sc.ids)
			if !slices.Equal(got, want) {
				t.Fatalf("TrackedMangas mismatch: got %d items, want %d items (first diff: got=%v want=%v)",
					len(got), len(want), got[:min(10, len(got))], want[:min(10, len(want))])
			}
			if sc.name == "empty_0" && sc.fixture.rpcCount.Load() != 0 {
				t.Fatalf("empty_0 made %d RPCs, want 0", sc.fixture.rpcCount.Load())
			}
		})
	}
}

func TestTrackingConcurrentBoundOfExecutesInParallel(t *testing.T) {
	// 2500 7-digit IDs span multiple 6 KiB queryBatches chunks.
	ids := make([]int, 2500)
	for i := range ids {
		ids[i] = 1_000_000 + i
	}
	var (
		inFlight    atomic.Int32
		maxInFlight atomic.Int32
		arrived     atomic.Int32
		barrier     = make(chan struct{})
		closeOnce   sync.Once
	)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			writeJSON(w, api.ServerInfo{Name: sk.Name, InstanceID: "bound-par", APILevel: api.Level})
			return
		}
		if r.URL.Path != "/api/v1/tracks" {
			http.NotFound(w, r)
			return
		}
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)

		if arrived.Add(1) >= 2 {
			closeOnce.Do(func() { close(barrier) })
		}
		select {
		case <-barrier:
		case <-r.Context().Done():
			return
		}

		// Mark every ID in the chunk as directly bound so TrackedMangas returns after boundOf.
		var out []api.Track
		for _, raw := range r.URL.Query()["manga"] {
			id, _ := strconv.ParseInt(raw, 10, 64)
			out = append(out, api.Track{ID: id, MangaID: id, TrackerID: 1, RemoteID: id})
		}
		writeJSON(w, api.Tracks{Tracks: out})
	})

	se := sk.NewLocal(handler)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	got, err := se.TrackedMangas(ctx, ids)
	if err != nil {
		t.Fatalf("TrackedMangas failed (arrived=%d, maxInFlight=%d): %v", arrived.Load(), maxInFlight.Load(), err)
	}
	if !slices.Equal(got, ids) {
		t.Fatalf("chunk merge order mismatch: len(got)=%d want=%d", len(got), len(ids))
	}
	if peak := maxInFlight.Load(); peak < 2 || peak > 6 {
		t.Fatalf("boundOf peak concurrency = %d, want in [2, 6]", peak)
	}
}

func TestTrackingConcurrentWorksOfExecutesInParallelAndCapsAt6(t *testing.T) {
	// 12 unbound manga with 504 fallback on LibraryWorks -> 12 per-manga WorkForManga calls.
	ids := make([]int, 12)
	for i := range ids {
		ids[i] = 200 + i
	}
	var (
		inFlight    atomic.Int32
		maxInFlight atomic.Int32
		arrived     atomic.Int32
		barrier     = make(chan struct{})
		closeOnce   sync.Once
	)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/info":
			writeJSON(w, api.ServerInfo{Name: sk.Name, InstanceID: "works-par", APILevel: api.Level})
		case r.URL.Path == "/api/v1/tracks":
			var out []api.Track
			for _, raw := range r.URL.Query()["manga"] {
				id, _ := strconv.ParseInt(raw, 10, 64)
				if id >= 9000 {
					out = append(out, api.Track{ID: id, MangaID: id, TrackerID: 1, RemoteID: id})
				}
			}
			writeJSON(w, api.Tracks{Tracks: out})
		case r.URL.Path == "/api/v1/library/works":
			http.Error(w, http.StatusText(http.StatusGatewayTimeout), http.StatusGatewayTimeout)
		case r.URL.Path == "/api/v1/works":
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)

			if arrived.Add(1) >= 6 {
				closeOnce.Do(func() { close(barrier) })
			}
			select {
			case <-barrier:
			case <-r.Context().Done():
				return
			}
			// Keep the first wave briefly in flight to observe any concurrency > 6.
			time.Sleep(10 * time.Millisecond)

			id, _ := strconv.ParseInt(r.URL.Query().Get("mangaId"), 10, 64)
			sib := 9000 + id
			writeJSON(w, api.Work{ID: id, Revision: 1, PrimaryMangaID: id, MangaIDs: []int64{id, sib}})
		default:
			http.NotFound(w, r)
		}
	})

	se := sk.NewLocal(handler)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	got, err := se.TrackedMangas(ctx, ids)
	if err != nil {
		t.Fatalf("TrackedMangas failed (arrived=%d, maxInFlight=%d): %v", arrived.Load(), maxInFlight.Load(), err)
	}
	if !slices.Equal(got, ids) {
		t.Fatalf("worksOf result = %v, want %v", got, ids)
	}
	if peak := maxInFlight.Load(); peak != 6 {
		t.Fatalf("worksOf peak concurrency = %d, want 6", peak)
	}
}

// awaitCanceled waits for one handler to see its request canceled. Waiting for all of them with a WaitGroup would race:
// a canceled request returns to its caller even before its handler starts, so a handler may start after the call is over.
func awaitCanceled(t *testing.T, canceled <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatalf("expected at least 1 in-flight %s to be canceled", what)
	}
}

func TestTrackingConcurrentFirstErrorCancelsInFlight(t *testing.T) {
	t.Run("boundOf", func(t *testing.T) {
		ids := make([]int, 2000)
		for i := range ids {
			ids[i] = 1_000_000 + i
		}
		var (
			arrived    atomic.Int32
			canceled   = make(chan struct{}, len(ids))
			allArrived = make(chan struct{})
			closeOnce  sync.Once
		)
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/info" {
				writeJSON(w, api.ServerInfo{Name: sk.Name, InstanceID: "bound-cancel", APILevel: api.Level})
				return
			}
			if r.URL.Path != "/api/v1/tracks" {
				http.NotFound(w, r)
				return
			}
			seq := arrived.Add(1)
			if seq >= 2 {
				closeOnce.Do(func() { close(allArrived) })
			}
			select {
			case <-allArrived:
			case <-r.Context().Done():
				canceled <- struct{}{}
				return
			}
			if seq == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				writeJSON(w, api.Error{Code: api.CodeUnavailable, Message: "down"})
				return
			}
			<-r.Context().Done()
			canceled <- struct{}{}
		})
		se := sk.NewLocal(handler)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := se.TrackedMangas(ctx, ids)
		if !errors.Is(err, backend.ErrUnavailable) {
			t.Fatalf("expected ErrUnavailable, got %v", err)
		}
		awaitCanceled(t, canceled, "boundOf chunk")
	})

	t.Run("worksOf", func(t *testing.T) {
		ids := []int{1, 2, 3, 4}
		var (
			arrived    atomic.Int32
			canceled   = make(chan struct{}, len(ids))
			allArrived = make(chan struct{})
			closeOnce  sync.Once
		)
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/api/v1/info":
				writeJSON(w, api.ServerInfo{Name: sk.Name, InstanceID: "works-cancel", APILevel: api.Level})
			case r.URL.Path == "/api/v1/tracks":
				writeJSON(w, api.Tracks{})
			case r.URL.Path == "/api/v1/works":
				seq := arrived.Add(1)
				if seq >= 2 {
					closeOnce.Do(func() { close(allArrived) })
				}
				select {
				case <-allArrived:
				case <-r.Context().Done():
					canceled <- struct{}{}
					return
				}
				if seq == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					writeJSON(w, api.Error{Code: api.CodeUnavailable, Message: "down"})
					return
				}
				<-r.Context().Done()
				canceled <- struct{}{}
			default:
				http.NotFound(w, r)
			}
		})
		se := sk.NewLocal(handler)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := se.TrackedMangas(ctx, ids)
		if !errors.Is(err, backend.ErrUnavailable) {
			t.Fatalf("expected ErrUnavailable, got %v", err)
		}
		awaitCanceled(t, canceled, "WorkForManga request")
	})

	t.Run("worksOf_ErrNotFound_does_not_cancel", func(t *testing.T) {
		ids := []int{10, 20}
		notFoundDone := make(chan struct{})
		var siblingCanceled atomic.Bool
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/info":
				writeJSON(w, api.ServerInfo{Name: sk.Name, InstanceID: "works-404", APILevel: api.Level})
			case "/api/v1/tracks":
				var out []api.Track
				for _, raw := range r.URL.Query()["manga"] {
					if raw == "200" {
						out = append(out, api.Track{ID: 1, MangaID: 200, TrackerID: 1, RemoteID: 200})
					}
				}
				writeJSON(w, api.Tracks{Tracks: out})
			case "/api/v1/works":
				switch r.URL.Query().Get("mangaId") {
				case "10":
					w.WriteHeader(http.StatusNotFound)
					writeJSON(w, api.Error{Code: api.CodeNotFound, Message: "standalone"})
					close(notFoundDone)
				case "20":
					select {
					case <-notFoundDone:
					case <-r.Context().Done():
						siblingCanceled.Store(true)
						return
					}
					writeJSON(w, api.Work{ID: 2, Revision: 1, PrimaryMangaID: 20, MangaIDs: []int64{20, 200}})
				default:
					http.NotFound(w, r)
				}
			default:
				http.NotFound(w, r)
			}
		})
		se := sk.NewLocal(handler)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		got, err := se.TrackedMangas(ctx, ids)
		if err != nil {
			t.Fatalf("TrackedMangas failed: %v", err)
		}
		if siblingCanceled.Load() {
			t.Fatal("404 ErrNotFound canceled sibling WorkForManga request")
		}
		if !slices.Equal(got, []int{20}) {
			t.Fatalf("got %v, want [20]", got)
		}
	})
}

func TestTrackingConcurrentFastPathsAndCanceledContext(t *testing.T) {
	t.Run("single_missing_work_found_and_not_found", func(t *testing.T) {
		f := &trackingFixture{
			tracks: map[int64][]api.Track{
				200: {{ID: 1, MangaID: 200, TrackerID: 1, RemoteID: 200}},
			},
			workByManga: map[int64]api.Work{
				10: {ID: 1, Revision: 1, PrimaryMangaID: 10, MangaIDs: []int64{10, 200}},
			},
		}
		se := sk.NewLocal(f.handler())
		got, err := se.TrackedMangas(t.Context(), []int{10})
		if err != nil || !slices.Equal(got, []int{10}) {
			t.Fatalf("TrackedMangas([10]) = %v, %v; want [10], nil", got, err)
		}
		got, err = se.TrackedMangas(t.Context(), []int{99})
		if err != nil || len(got) != 0 {
			t.Fatalf("TrackedMangas([99]) = %v, %v; want [], nil", got, err)
		}
	})

	t.Run("precanceled_context_multi_chunk_boundOf", func(t *testing.T) {
		var calls atomic.Int32
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			http.NotFound(w, r)
		})
		se := sk.NewLocal(handler)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		ids := make([]int, 2000)
		for i := range ids {
			ids[i] = 1_000_000 + i
		}
		_, err := se.TrackedMangas(ctx, ids)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if calls.Load() != 0 {
			t.Fatalf("expected 0 HTTP calls on pre-canceled context, got %d", calls.Load())
		}
	})
}

func BenchmarkShikiTrackedMangas(b *testing.B) {
	const simulatedRTT = 5 * time.Millisecond
	for _, sc := range trackingScenarios(simulatedRTT) {
		b.Run(sc.name, func(b *testing.B) {
			ts := httptest.NewServer(sc.fixture.handler())
			defer ts.Close()
			se := sk.NewSession(ts.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
			if sc.name != "empty_0" {
				if ok, err := se.WorkTrackingSupported(b.Context()); err != nil || !ok {
					b.Fatalf("WorkTrackingSupported = (%v, %v); want (true, nil)", ok, err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				got, err := se.TrackedMangas(b.Context(), sc.ids)
				if err != nil {
					b.Fatal(err)
				}
				if sc.name == "empty_0" && len(got) != 0 {
					b.Fatalf("expected empty result, got %v", got)
				}
			}
		})
	}
}

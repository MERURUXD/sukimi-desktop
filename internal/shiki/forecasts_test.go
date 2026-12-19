package shiki_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki"
	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func forecastSession(level int, h http.HandlerFunc) (*sk.Session, *atomic.Int32) {
	var hits atomic.Int32
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(api.ServerInfo{Name: sk.Name, InstanceID: "forecast-test", APILevel: level})
			return
		}
		hits.Add(1)
		h(w, r)
	}))
	return se, &hits
}

func TestUpdateForecastAPILevelGate(t *testing.T) {
	t.Run("level 17 rejects with zero feature requests", func(t *testing.T) {
		se, hits := forecastSession(17, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "unexpected", http.StatusTeapot)
		})
		testCtx := t.Context()
		ok, err := se.UpdateForecastsSupported(testCtx)
		if err != nil || ok {
			t.Fatalf("UpdateForecastsSupported = (%v, %v), want (false, nil)", ok, err)
		}
		since := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
		if _, err := se.UpdateForecasts(testCtx, backend.UpdateForecastQuery{Since: since, Until: since.Add(24 * time.Hour)}); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("UpdateForecasts err = %v, want ErrNotSupported", err)
		}
		if _, err := se.SmartUpdates(testCtx); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("SmartUpdates err = %v, want ErrNotSupported", err)
		}
		if _, err := se.SetSmartUpdates(testCtx, true); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("SetSmartUpdates err = %v, want ErrNotSupported", err)
		}
		if n := hits.Load(); n != 0 {
			t.Fatalf("sent %d unexpected requests on level 17", n)
		}
	})

	t.Run("level 18 reports supported", func(t *testing.T) {
		se, hits := forecastSession(18, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]api.UpdateForecast{})
		})
		testCtx := t.Context()
		ok, err := se.UpdateForecastsSupported(testCtx)
		if err != nil || !ok {
			t.Fatalf("UpdateForecastsSupported = (%v, %v), want (true, nil)", ok, err)
		}
		if n := hits.Load(); n != 0 {
			t.Fatalf("UpdateForecastsSupported sent %d feature requests", n)
		}
	})
}

func TestUpdateForecastQueryValidation(t *testing.T) {
	base := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		q    backend.UpdateForecastQuery
	}{
		{name: "calendar missing both bounds"},
		{name: "calendar missing since", q: backend.UpdateForecastQuery{Until: base.Add(24 * time.Hour)}},
		{name: "calendar missing until", q: backend.UpdateForecastQuery{Since: base}},
		{name: "calendar equal bounds", q: backend.UpdateForecastQuery{Since: base, Until: base}},
		{name: "calendar reversed bounds", q: backend.UpdateForecastQuery{Since: base.Add(time.Hour), Until: base}},
		{name: "calendar over 366 days", q: backend.UpdateForecastQuery{Since: base, Until: base.Add(366*24*time.Hour + time.Nanosecond)}},
		{name: "both workId and mangaId", q: backend.UpdateForecastQuery{WorkID: 7, MangaID: 11}},
		{name: "both workId and mangaId with dates", q: backend.UpdateForecastQuery{WorkID: 7, MangaID: 11, Since: base, Until: base.Add(time.Hour)}},
		{name: "negative workId", q: backend.UpdateForecastQuery{WorkID: -1}},
		{name: "negative mangaId", q: backend.UpdateForecastQuery{MangaID: -2}},
		{name: "detail workId single since bound", q: backend.UpdateForecastQuery{WorkID: 7, Since: base}},
		{name: "detail mangaId single until bound", q: backend.UpdateForecastQuery{MangaID: 11, Until: base}},
		{name: "detail reversed range", q: backend.UpdateForecastQuery{WorkID: 7, Since: base.Add(time.Hour), Until: base}},
		{name: "detail over 366 days", q: backend.UpdateForecastQuery{MangaID: 11, Since: base, Until: base.Add(366*24*time.Hour + time.Second)}},
	}

	var totalHits atomic.Int32
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalHits.Add(1)
		http.Error(w, "should not be called", http.StatusTeapot)
	}))
	testCtx := t.Context()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := se.UpdateForecasts(testCtx, tc.q); !errors.Is(err, backend.ErrRejected) {
				t.Fatalf("err = %v, want ErrRejected", err)
			}
		})
	}
	if n := totalHits.Load(); n != 0 {
		t.Fatalf("invalid queries sent %d HTTP requests (including /info)", n)
	}
}

func TestUpdateForecastRoundTripAndSeparation(t *testing.T) {
	jst := time.FixedZone("JST", 9*3600)
	est := time.FixedZone("EST", -5*3600)

	querySince := time.Date(2026, 1, 1, 0, 0, 0, 0, jst)
	queryUntil := querySince.Add(366 * 24 * time.Hour) // exact 366-day boundary is allowed

	h1At := time.Date(2026, 1, 10, 12, 30, 0, 0, jst)
	h2At := time.Date(2026, 1, 17, 8, 15, 0, 0, est)
	predStart := time.Date(2026, 1, 24, 9, 0, 0, 0, jst)
	predEnd := time.Date(2026, 1, 26, 9, 0, 0, 0, jst)
	nextCheck := time.Date(2026, 1, 23, 21, 0, 0, 0, est)
	const largeSourceID = int64(9007199254740993)

	var seenQuery url.Values
	var seenPath string
	se, _ := forecastSession(18, func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[
			{
				"workId": 42,
				"primaryMangaId": 100,
				"history": [
					{"mangaId": 100, "sourceId": `+strconv.FormatInt(largeSourceID, 10)+`, "chapterId": 501, "at": "`+h1At.Format(time.RFC3339)+`"},
					{"mangaId": 101, "sourceId": 88, "chapterId": 502, "at": "`+h2At.Format(time.RFC3339)+`"}
				],
				"predictions": [
					{
						"mangaId": 100,
						"sourceId": `+strconv.FormatInt(largeSourceID, 10)+`,
						"start": "`+predStart.Format(time.RFC3339)+`",
						"end": "`+predEnd.Format(time.RFC3339)+`",
						"reason": "overdue",
						"samples": 6,
						"nextCheck": "`+nextCheck.Format(time.RFC3339)+`"
					},
					{
						"mangaId": 101,
						"sourceId": 88,
						"reason": "future_reason_v99",
						"samples": 2
					}
				]
			}
		]`)
	})

	got, err := se.UpdateForecasts(t.Context(), backend.UpdateForecastQuery{Since: querySince, Until: queryUntil})
	if err != nil {
		t.Fatal(err)
	}
	if seenPath != "/api/v1/updates/forecasts" {
		t.Fatalf("path = %q", seenPath)
	}
	if seenQuery.Get("since") != querySince.Format(time.RFC3339Nano) || seenQuery.Get("until") != queryUntil.Format(time.RFC3339Nano) {
		t.Fatalf("range query = %v", seenQuery)
	}
	if seenQuery.Has("workId") || seenQuery.Has("mangaId") || seenQuery.Has("chapterId") {
		t.Fatalf("unexpected id params in calendar query: %v", seenQuery)
	}
	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1", len(got))
	}
	f := got[0]
	if f.WorkID != 42 || f.PrimaryMangaID != 100 {
		t.Fatalf("forecast identity = %+v", f)
	}
	if len(f.History) != 2 {
		t.Fatalf("len(history) = %d, want 2", len(f.History))
	}
	if f.History[0].MangaID != 100 || f.History[0].SourceID != strconv.FormatInt(largeSourceID, 10) || f.History[0].ChapterID != 501 {
		t.Fatalf("history[0] = %+v", f.History[0])
	}
	if !f.History[0].At.Equal(h1At) || offsetSeconds(f.History[0].At) != 9*3600 {
		t.Fatalf("history[0].At = %v (offset %d), want %v (+32400)", f.History[0].At, offsetSeconds(f.History[0].At), h1At)
	}
	if f.History[1].MangaID != 101 || f.History[1].SourceID != "88" || f.History[1].ChapterID != 502 {
		t.Fatalf("history[1] = %+v", f.History[1])
	}
	if !f.History[1].At.Equal(h2At) || offsetSeconds(f.History[1].At) != -5*3600 {
		t.Fatalf("history[1].At = %v (offset %d), want %v (-18000)", f.History[1].At, offsetSeconds(f.History[1].At), h2At)
	}
	if len(f.Predictions) != 2 {
		t.Fatalf("len(predictions) = %d, want 2", len(f.Predictions))
	}
	p0 := f.Predictions[0]
	if p0.MangaID != 100 || p0.SourceID != strconv.FormatInt(largeSourceID, 10) || p0.Reason != "overdue" || p0.Samples != 6 {
		t.Fatalf("prediction[0] = %+v", p0)
	}
	if !p0.Start.Equal(predStart) || offsetSeconds(p0.Start) != 9*3600 || !p0.End.Equal(predEnd) || offsetSeconds(p0.End) != 9*3600 {
		t.Fatalf("prediction[0] window = [%v, %v]", p0.Start, p0.End)
	}
	if !p0.NextCheck.Equal(nextCheck) || offsetSeconds(p0.NextCheck) != -5*3600 {
		t.Fatalf("prediction[0].NextCheck = %v (offset %d)", p0.NextCheck, offsetSeconds(p0.NextCheck))
	}
	if p0.NextCheck.Equal(p0.Start) || p0.NextCheck.Equal(p0.End) || p0.Start.Equal(h1At) {
		t.Fatalf("expected distinct At, Start/End, and NextCheck: h1=%v p0=%+v", h1At, p0)
	}
	p1 := f.Predictions[1]
	if p1.MangaID != 101 || p1.SourceID != "88" || p1.Reason != "future_reason_v99" || p1.Samples != 2 {
		t.Fatalf("prediction[1] = %+v", p1)
	}
	if !p1.Start.IsZero() || !p1.End.IsZero() || !p1.NextCheck.IsZero() {
		t.Fatalf("expected zero Start/End/NextCheck when omitted: %+v", p1)
	}

	// Verify detail query with WorkID only (no dates) and MangaID only (no dates).
	if _, err := se.UpdateForecasts(t.Context(), backend.UpdateForecastQuery{WorkID: 42}); err != nil {
		t.Fatal(err)
	}
	if seenQuery.Get("workId") != "42" || seenQuery.Has("mangaId") || seenQuery.Has("since") || seenQuery.Has("until") {
		t.Fatalf("work detail query = %v", seenQuery)
	}
	if _, err := se.UpdateForecasts(t.Context(), backend.UpdateForecastQuery{MangaID: 100}); err != nil {
		t.Fatal(err)
	}
	if seenQuery.Get("mangaId") != "100" || seenQuery.Has("workId") || seenQuery.Has("since") || seenQuery.Has("until") {
		t.Fatalf("manga detail query = %v", seenQuery)
	}
}

func offsetSeconds(t time.Time) int {
	_, off := t.Zone()
	return off
}

func TestSmartUpdatesPatchOnlySmartUpdatesField(t *testing.T) {
	var patchBody map[string]json.RawMessage
	se, _ := forecastSession(18, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/me/settings" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPatch {
			if err := json.NewDecoder(r.Body).Decode(&patchBody); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(api.UserSettings{SmartUpdates: true})
	})

	enabled, err := se.SetSmartUpdates(t.Context(), true)
	if err != nil || !enabled {
		t.Fatalf("SetSmartUpdates = (%v, %v), want (true, nil)", enabled, err)
	}
	if len(patchBody) != 1 || string(patchBody["smartUpdates"]) != "true" {
		t.Fatalf("PATCH body = %v, want only smartUpdates:true", patchBody)
	}
}

func TestSmartUpdatesInProcessShiki(t *testing.T) {
	testCtx := t.Context()
	srv, err := shiki.New(testCtx, shiki.Options{DataDir: t.TempDir(), Embedded: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	se := sk.NewLocal(srv.Handler())
	ok, err := se.UpdateForecastsSupported(testCtx)
	if err != nil || !ok {
		t.Fatalf("UpdateForecastsSupported = (%v, %v), want (true, nil)", ok, err)
	}

	before, err := se.AccountSettings(testCtx)
	if err != nil {
		t.Fatal(err)
	}
	enabled, err := se.SmartUpdates(testCtx)
	if err != nil || enabled {
		t.Fatalf("default SmartUpdates = (%v, %v), want (false, nil)", enabled, err)
	}

	enabled, err = se.SetSmartUpdates(testCtx, true)
	if err != nil || !enabled {
		t.Fatalf("SetSmartUpdates(true) = (%v, %v), want (true, nil)", enabled, err)
	}
	enabled, err = se.SmartUpdates(testCtx)
	if err != nil || !enabled {
		t.Fatalf("SmartUpdates after enable = (%v, %v), want (true, nil)", enabled, err)
	}

	// Unrelated AccountSettings fields remain untouched.
	after, err := se.AccountSettings(testCtx)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("AccountSettings changed from %+v to %+v", before, after)
	}

	// Manual library refresh stays independent of SmartUpdates.
	if _, err := se.UpdateLibrary(testCtx); err != nil {
		t.Fatalf("manual UpdateLibrary with SmartUpdates=true failed: %v", err)
	}

	enabled, err = se.SetSmartUpdates(testCtx, false)
	if err != nil || enabled {
		t.Fatalf("SetSmartUpdates(false) = (%v, %v), want (false, nil)", enabled, err)
	}
	enabled, err = se.SmartUpdates(testCtx)
	if err != nil || enabled {
		t.Fatalf("SmartUpdates after disable = (%v, %v), want (false, nil)", enabled, err)
	}

	// Empty calendar query succeeds against real in-process Shiki.
	now := time.Now().UTC().Truncate(time.Second)
	got, err := se.UpdateForecasts(testCtx, backend.UpdateForecastQuery{Since: now, Until: now.Add(7 * 24 * time.Hour)})
	if err != nil || len(got) != 0 {
		t.Fatalf("empty calendar = (%+v, %v), want (empty, nil)", got, err)
	}
}

func TestUpdateForecastErrorsAndCancellation(t *testing.T) {
	since := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	q := backend.UpdateForecastQuery{Since: since, Until: since.Add(24 * time.Hour)}

	t.Run("server error 500", func(t *testing.T) {
		se, _ := forecastSession(18, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "boom"})
		})
		if _, err := se.UpdateForecasts(t.Context(), q); !errors.Is(err, backend.ErrServer) {
			t.Fatalf("err = %v, want ErrServer", err)
		}
	})

	t.Run("server rejected 400", func(t *testing.T) {
		se, _ := forecastSession(18, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(api.Error{Code: api.CodeInvalid, Message: "bad range"})
		})
		if _, err := se.UpdateForecasts(t.Context(), q); !errors.Is(err, backend.ErrRejected) {
			t.Fatalf("err = %v, want ErrRejected", err)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		se, _ := forecastSession(18, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, "{not-json")
		})
		if _, err := se.UpdateForecasts(t.Context(), q); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
	})

	t.Run("context canceled", func(t *testing.T) {
		se, hits := forecastSession(18, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "unexpected", http.StatusTeapot)
		})
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := se.UpdateForecasts(canceled, q); !errors.Is(err, context.Canceled) {
			t.Fatalf("UpdateForecasts err = %v, want context.Canceled", err)
		}
		if _, err := se.SmartUpdates(canceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("SmartUpdates err = %v, want context.Canceled", err)
		}
		if _, err := se.SetSmartUpdates(canceled, true); !errors.Is(err, context.Canceled) {
			t.Fatalf("SetSmartUpdates err = %v, want context.Canceled", err)
		}
		if n := hits.Load(); n != 0 {
			t.Fatalf("canceled context sent %d requests", n)
		}
	})
}

func TestUpdateForecastSignOutDropsStaleResults(t *testing.T) {
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	q := backend.UpdateForecastQuery{Since: since, Until: since.Add(24 * time.Hour)}

	cases := []struct {
		name string
		call func(context.Context, *sk.Session) error
		body string
	}{
		{
			name: "UpdateForecasts",
			call: func(c context.Context, se *sk.Session) error {
				_, err := se.UpdateForecasts(c, q)
				return err
			},
			body: `[{"workId":1,"primaryMangaId":1,"history":[],"predictions":[]}]`,
		},
		{
			name: "SmartUpdates",
			call: func(c context.Context, se *sk.Session) error {
				_, err := se.SmartUpdates(c)
				return err
			},
			body: `{"smartUpdates":true}`,
		},
		{
			name: "SetSmartUpdates",
			call: func(c context.Context, se *sk.Session) error {
				_, err := se.SetSmartUpdates(c, true)
				return err
			},
			body: `{"smartUpdates":true}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entered := make(chan struct{})
			release := make(chan struct{})
			se, _ := forecastSession(18, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/auth/logout" {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				close(entered)
				<-release
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, tc.body)
			})
			// Prime the capability probe on epoch 0 so the blocked call enters the feature endpoint.
			if ok, err := se.UpdateForecastsSupported(t.Context()); err != nil || !ok {
				t.Fatalf("prime UpdateForecastsSupported = (%v, %v)", ok, err)
			}

			done := make(chan error, 1)
			go func() {
				done <- tc.call(t.Context(), se)
			}()
			<-entered
			if err := se.SignOut(); err != nil {
				close(release)
				<-done
				t.Fatalf("SignOut: %v", err)
			}
			close(release)
			if err := <-done; !errors.Is(err, backend.ErrNoToken) {
				t.Fatalf("stale %s err = %v, want ErrNoToken", tc.name, err)
			}
		})
	}
}

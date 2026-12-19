package backend

import (
	"context"
	"time"
)

// UpdateForecasts is an optional capability for server-computed release
// history, per-edition release predictions, and the per-account SmartUpdates
// scheduling preference.
//
// Desktop does not reimplement the server's prediction algorithm; it surfaces
// the server's history and estimates verbatim.
type UpdateForecasts interface {
	// UpdateForecastsSupported reports whether the connected server exposes
	// update forecasts and SmartUpdates (Shiki API level 18 or newer).
	UpdateForecastsSupported(ctx context.Context) (bool, error)

	// UpdateForecasts returns release history and per-edition estimates grouped
	// by current work membership.
	//
	// Calendar mode leaves both WorkID and MangaID zero and requires both Since
	// and Until with Until.After(Since) and a range of at most 366 days.
	// Detail mode sets exactly one positive WorkID or MangaID; dates are
	// optional, but if either bound is set both must be set and satisfy the
	// same range rules. Invalid queries return ErrRejected without contacting
	// the server.
	UpdateForecasts(ctx context.Context, q UpdateForecastQuery) ([]UpdateForecast, error)

	// SmartUpdates reads whether the server defers eligible scheduled library
	// checks outside predicted release windows. Manual library refreshes are
	// unaffected by this setting.
	//
	// SmartUpdates is stored on /api/v1/me/settings alongside AccountSettings
	// and invalidated by Change.Settings. It lives on this interface so API-18
	// gating stays self-contained and older servers never receive unknown patch
	// fields.
	SmartUpdates(ctx context.Context) (bool, error)

	// SetSmartUpdates updates the account's SmartUpdates preference and returns
	// the stored value reported by the server. Manual library refreshes are
	// unaffected by this setting.
	SetSmartUpdates(ctx context.Context, enabled bool) (bool, error)
}

// UpdateForecastQuery selects either a library calendar over [Since, Until) or
// a single work's details by WorkID or a member MangaID. For detail queries,
// Since and Until are optional; if either is non-zero, both must be set with
// Until.After(Since) and Until.Sub(Since) <= 366 days.
type UpdateForecastQuery struct {
	WorkID  int64
	MangaID int
	Since   time.Time
	Until   time.Time
}

// UpdateForecast groups actual chapter release history and per-edition release
// predictions by current work membership. Standalone manga have WorkID == 0.
type UpdateForecast struct {
	WorkID         int64
	PrimaryMangaID int
	// History records actual chapter release times in chronological order
	// (oldest first), as returned by the server.
	History     []ChapterRelease
	Predictions []UpdatePrediction
}

// ChapterRelease records an actual chapter release event returned by the server.
type ChapterRelease struct {
	MangaID   int
	SourceID  string
	ChapterID int
	At        time.Time
}

// UpdatePrediction holds the server's predicted release window for one edition
// alongside its separate scheduled refresh estimate.
//
// Do not conflate NextCheck with Start/End: Start and End bound the predicted
// chapter release window, whereas NextCheck is the next eligible scheduled
// library refresh tick for this account.
type UpdatePrediction struct {
	MangaID  int
	SourceID string
	// Start and End bound the predicted chapter release window. Both are zero
	// when the server reports no release window.
	Start time.Time
	End   time.Time
	// Reason explains an absent or suppressed release window. Known values
	// include "completed", "cancelled", "hiatus", "conflict",
	// "insufficient_samples", "behind", "missing_date", "irregular",
	// "overdue", and "stale". Unknown values are passed through verbatim so
	// newer servers never break older clients.
	Reason  string
	Samples int
	// NextCheck is the next eligible scheduled library refresh time for this
	// account. It is distinct from the release window (Start/End) and is zero
	// when scheduling is disabled, skipped, or unavailable.
	NextCheck time.Time
}

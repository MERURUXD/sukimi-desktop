package app

import "github.com/MERURUXD/sukimi-desktop/internal/backend"

// Updates and History snapshots hold the most recent successful first-page refresh; use them to populate the initial view.
// Replace the snapshot when the concurrent fetch completes. On failure retain it with the usual error and retry affordance.
// They are display-only. Notifications and pagination use fresh results; page requests wait for a successful refresh.
const (
	updatesSnapName = "updates"
	historySnapName = "history"
	feedSnapFormat  = "1"
)

func feedSnapVersion(kind backend.Kind) string { return snapVersion(kind, feedSnapFormat) }

type updatesSnap struct {
	Rows  []updateSnap `json:"rows"`
	Raw   int          `json:"raw"`
	Total int          `json:"total"`
	More  bool         `json:"more"`
}

type updateSnap struct {
	ID         int    `json:"id"`
	Manga      int    `json:"manga"`
	Name       string `json:"name"`
	Title      string `json:"title"`
	Source     string `json:"source"`
	Cover      string `json:"cover"`
	SourceID   string `json:"sourceId"`
	Fetched    int64  `json:"fetched"`
	Read       bool   `json:"read"`
	Downloaded bool   `json:"downloaded"`
}

type historySnap struct {
	Rows []readSnap `json:"rows"`
	More bool       `json:"more"`
}

type readSnap struct {
	ID       int    `json:"id"`
	Manga    int    `json:"manga"`
	Title    string `json:"title"`
	Cover    string `json:"cover"`
	Source   string `json:"source"`
	Name     string `json:"name"`
	Pages    int    `json:"pages"`
	LastPage int    `json:"lastPage"`
	Done     bool   `json:"done"`
	At       int64  `json:"at"`
	Hidden   bool   `json:"hidden"`
}

// saveUpdatesSnap is called after a fresh fetch from the start. Copy the rows because the UI mutates read and download flags in place.
func (a *app) saveUpdatesSnap(u *updates) {
	s := updatesSnap{Rows: make([]updateSnap, len(u.rows)), Raw: u.raw, Total: u.total, More: u.next != ""}
	for i, r := range u.rows {
		s.Rows[i] = updateSnap{r.id, r.manga, r.name, r.title, r.source, r.cover, r.sourceID, r.fetched, r.read, r.downloaded}
	}
	a.saveSnap(updatesSnapName, feedSnapVersion(a.kind()), s)
}

func (a *app) saveHistorySnap(h *history) {
	s := historySnap{Rows: make([]readSnap, len(h.rows)), More: h.next != ""}
	for i, r := range h.rows {
		s.Rows[i] = readSnap{r.id, r.manga, r.title, r.cover, r.source, r.name, r.pages, r.lastPage, r.done, r.at, r.hidden}
	}
	a.saveSnap(historySnapName, feedSnapVersion(a.kind()), s)
}

// showUpdatesSnap runs after the first fetch starts. Do not overwrite a fresh list if rev has already advanced.
func (a *app) showUpdatesSnap(u *updates) {
	if a.snaps == nil {
		return
	}
	snaps, server, kind := a.snaps, a.account, a.kind()
	a.later(func() func() {
		var s updatesSnap
		if !snaps.Load(updatesSnapName, server, feedSnapVersion(kind), &s) || s.Rows == nil {
			return nil
		}
		return func() {
			if a.updates == u {
				u.applySnap(s)
				a.pruneUpdatesOpen(u)
			}
		}
	})
}

// An advanced rev means the fresh list arrived first, so skip the snapshot.
func (u *updates) applySnap(s updatesSnap) {
	if u.rev != 0 {
		return
	}
	u.rows = make([]update, len(s.Rows))
	for i, r := range s.Rows {
		u.rows[i] = update{r.ID, r.Manga, r.Name, r.Title, r.Source, r.Cover, r.SourceID, r.Fetched, r.Read, r.Downloaded, 0}
	}
	u.raw, u.total, u.snapshotMore = s.Raw, s.Total, s.More
	u.rev++
}

func (a *app) showHistorySnap(h *history) {
	if a.snaps == nil {
		return
	}
	snaps, server, kind := a.snaps, a.account, a.kind()
	a.later(func() func() {
		var s historySnap
		if !snaps.Load(historySnapName, server, feedSnapVersion(kind), &s) || s.Rows == nil {
			return nil
		}
		return func() {
			if a.history == h {
				h.applySnap(s)
			}
		}
	})
}

func (h *history) applySnap(s historySnap) {
	if h.rev != 0 {
		return
	}
	h.rows = make([]read, len(s.Rows))
	for i, r := range s.Rows {
		h.rows[i] = read{r.ID, r.Manga, r.Title, r.Cover, r.Source, r.Name, r.Pages, r.LastPage, r.Done, r.At, r.Hidden}
	}
	h.rev++
}

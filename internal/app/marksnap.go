package app

import (
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// A marks snapshot holds recently fetched Read Later, favorites, NSFW, and tags together with the active account ID.
// After resuming with a saved token, use these marks for display, including blurring, Home filtering, favorite lists, and tags.
// Writes and automated actions such as removing Read Later entries, away notices, and notifications still require fresh marks (marksReady).
// Load the snapshot only for the resolved account. Use its stored marks user ID if unknown, and reject it if a known marks user ID differs.
const (
	marksSnapName   = "marks"
	marksSnapFormat = "2"
)

type marksSnap struct {
	User     int               `json:"user"`
	Features []string          `json:"features"` // Features actually loaded; only their values are trustworthy.
	Values   map[string]string `json:"values"`
}

// persistMarks saves changed marks for features that have loaded or were populated from a snapshot.
func (a *app) persistMarks() {
	m := &a.marks
	if a.snaps == nil || m.user == nil || a.personalMarksActive() {
		return
	}
	s := marksSnap{User: *m.user, Values: map[string]string{}}
	for _, f := range []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags} {
		if !a.marksShown(f) {
			continue
		}
		s.Features = append(s.Features, f)
		prefix := marks.Prefix(f)
		for k, v := range m.values {
			if strings.HasPrefix(k, prefix) {
				s.Values[k] = v
			}
		}
	}
	if len(s.Features) > 0 {
		a.saveSnap(marksSnapName, marksSnapFormat, s)
	}
}

// marksShown allows display from either fresh marks or the saved copy.
func (a *app) marksShown(feature string) bool {
	return a.personalMarksKnown() && (a.marksReady(feature) || a.marks.user != nil && a.marks.cached[feature])
}

// showMarksSnap runs on saved-token restore. Never replace fresh marks for a feature with its snapshot.
func (a *app) showMarksSnap() {
	if a.snaps == nil {
		return
	}
	snaps, server := a.snaps, a.account
	a.later(func() func() {
		var s marksSnap
		if !snaps.Load(marksSnapName, server, marksSnapFormat, &s) {
			return nil
		}
		return func() { a.applyMarksSnap(s) }
	})
}

func (a *app) applyMarksSnap(s marksSnap) {
	m := &a.marks
	if m.user == nil {
		user := s.User
		m.user, m.noUser = &user, false
	}
	if *m.user != s.User {
		return
	}
	if m.values == nil {
		m.values = map[string]string{}
	}
	if m.cached == nil {
		m.cached = map[string]bool{}
	}
	for _, f := range s.Features {
		if l := m.loads[f]; l != nil && l.ok {
			continue
		}
		prefix := marks.Prefix(f)
		for k, v := range s.Values {
			// Keep any value already written or queued during this session rather than overlaying it with a snapshot.
			if strings.HasPrefix(k, prefix) && m.wrote[k] == 0 && m.inflight[k] == 0 {
				m.values[k] = v
			}
		}
		m.cached[f] = true
	}
	m.rev++
	a.libraryRev++
	if slices.Contains(s.Features, marks.Tags) {
		a.indexTags()
	}
	// Run the pending account-dependent callbacks now that the cached account is available.
	waiting := m.waiting
	m.waiting = nil
	for _, f := range waiting {
		f()
	}
}

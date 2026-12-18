package shiki_test

import (
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/oauthcb"
)

// Bangumi redirects to a registered local port; the UI listens there. AniList displays a token for the user to paste.
// List trackers only; real login would call the tracker sites.
func TestTrackerAuthURLs(t *testing.T) {
	s := shikitest.Start(t)
	se := login(t, s, &backend.MemoryTokens{}, nil)
	trackers, err := se.Trackers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, k := range trackers {
		if k.AuthURL == "" {
			t.Errorf("%s has no login URL", k.Name)
		}
		r := oauthcb.Redirect(k.AuthURL)
		switch k.Name {
		case "Bangumi":
			if r == nil || r.Host != "127.0.0.1:4581" {
				t.Errorf("Bangumi should redirect to local port 4581: %q", k.AuthURL)
			}
		case "AniList":
			if r != nil {
				t.Errorf("AniList should not wait on a local callback: %q", k.AuthURL)
			}
		}
		seen[k.Name] = true
	}
	if !seen["Bangumi"] || !seen["AniList"] {
		t.Fatalf("Tracking sites: %+v", trackers)
	}
}

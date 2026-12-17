package shiki_test

import (
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/oauthcb"
)

// 追踪网站的登录地址：Bangumi 把用户送回本机的固定端口，界面在那里等；AniList 把令牌显示在网站上，只能贴。
// 只列网站、不登录：登录会访问真的网站。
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

package app

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestDemoDataMissingKeepsGenerated(t *testing.T) {
	fake := apitest.New("NONE")
	if err := useDemoData(fake, t.TempDir()); err == nil {
		t.Fatal("Loading an empty directory unexpectedly succeeded")
	}
	if fake.CoverImage != nil || fake.PageImage != nil || fake.Describe != nil || fake.Mangas != 3 {
		t.Fatal("Failed load changed the fake server")
	}
}

// Assets are not checked into Git. Skip if the directory is missing.
func TestDemoDataInRepoComplete(t *testing.T) {
	dir := repoPath(demoDataDir)
	if _, err := os.Stat(dir); err != nil {
		t.Skip("Demo assets are not present in the repository")
	}
	if err := useDemoData(apitest.New("NONE"), dir); err != nil {
		t.Fatal(err)
	}
}

func TestDemoDataServesAssets(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "covers"), 0755)
	os.MkdirAll(filepath.Join(dir, "pages"), 0755)
	for _, w := range demoWorks {
		os.WriteFile(filepath.Join(dir, "covers", fmt.Sprintf("%02d.webp", w.no)), fmt.Appendf(nil, "cover-%02d", w.no), 0644)
	}
	for _, n := range []string{"01", "02", "03"} {
		os.WriteFile(filepath.Join(dir, "pages", n+".webp"), []byte("page-"+n), 0644)
	}
	fake := apitest.New("NONE")
	if err := useDemoData(fake, dir); err != nil {
		t.Fatal(err)
	}
	if fake.Mangas != 45 {
		t.Fatalf("Library contains %d titles, want the 45 in-library titles", fake.Mangas)
	}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	get := func(path string) string {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	// The 14th library entry is #15 because #14 is not in the library.
	if got := get("/api/v1/manga/14/thumbnail"); got != "cover-15" {
		t.Fatalf("Cover for title 14 in the library: %q", got)
	}
	// The third work from source 1 has index (1×11 + 2) % 48 = 13, which is work #14, not in the library.
	if got := get("/api/v1/manga/603/thumbnail"); got != "cover-14" {
		t.Fatalf("Cover for a title from a source: %q", got)
	}
	if a, b := get("/api/v1/manga/0/chapter/1001/page/0"), get("/api/v1/manga/0/chapter/1002/page/0"); !strings.HasPrefix(a, "page-") || a == b {
		t.Fatalf("Interior pages %q and %q: expected demo assets with staggered starting pages for adjacent chapters", a, b)
	}
	res, err := http.Post(srv.URL, "application/json", strings.NewReader(`{"operationName":"MangaDetail","variables":{"id":14}}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body bytes.Buffer
	body.ReadFrom(res.Body)
	for _, want := range []string{"JSON的奇妙冒险", "Token 屋", "少一个逗号都不行", `"悬疑"`} {
		if !strings.Contains(body.String(), want) {
			t.Fatalf("Details did not contain %q: %s", want, body.String()[:200])
		}
	}
}

// Capture library and detail screenshots with real demo assets: SUKIMI_UI_ARTIFACTS=/path/to/output go test ./internal/app -run DemoVisual
func TestDemoVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := newHarness(t, "NONE", nil, "")
	if err := useDemoData(h.fake, repoPath(demoDataDir)); err != nil {
		t.Skip("Demo assets are unavailable:", err)
	}
	h.fake.Chapters = 8
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("白饭喵喵") })
	h.until("cover", func() bool { return h.a.visible[0].image != nil && h.a.visible[7].image != nil })
	saveShot(t, h, "demo-library.png")
	h.click("葬送的上下文")
	h.until("manga details", func() bool { return h.tt.HasText("勇者小队的冒险早已结束") && h.a.detail.m.image != nil })
	saveShot(t, h, "demo-detail.png")
}

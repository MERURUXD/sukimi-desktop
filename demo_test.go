package main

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

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

// 素材目录不在时退回色块图：资料和图片都不动。
func TestDemoDataMissingKeepsGenerated(t *testing.T) {
	fake := apitest.New("NONE")
	if err := useDemoData(fake, t.TempDir()); err == nil {
		t.Fatal("空目录也读成功了")
	}
	if fake.CoverImage != nil || fake.PageImage != nil || fake.Describe != nil || fake.Mangas != 3 {
		t.Fatal("读失败后假服务端被改了")
	}
}

// 项目里的素材要齐：48 张封面都在、至少有一张内页，开发版演示才不会退回色块图。
// 素材不进 Git，没拷过来时跳过。
func TestDemoDataInRepoComplete(t *testing.T) {
	if _, err := os.Stat(demoDataDir); err != nil {
		t.Skip("项目里没有演示素材")
	}
	if err := useDemoData(apitest.New("NONE"), demoDataDir); err != nil {
		t.Fatal(err)
	}
}

// 用一份小的假素材，确认书库、图源作品和内页都换成了素材里的。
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
		t.Fatalf("书库 %d 部，应是在库的 45 部", fake.Mangas)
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
	// 书库第 14 部跳过了不在库的 14 号，是 15 号
	if got := get("/api/v1/manga/14/thumbnail"); got != "cover-15" {
		t.Fatalf("书库第 14 部封面 %q", got)
	}
	// 图源 1 的第 3 部：下标 (1×11 + 2) % 48 = 13，是不在库的 14 号
	if got := get("/api/v1/manga/603/thumbnail"); got != "cover-14" {
		t.Fatalf("图源作品封面 %q", got)
	}
	if a, b := get("/api/v1/manga/0/chapter/1001/page/0"), get("/api/v1/manga/0/chapter/1002/page/0"); !strings.HasPrefix(a, "page-") || a == b {
		t.Fatalf("内页 %q %q：应是素材，相邻两话起点错开", a, b)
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
			t.Fatalf("详情里没有 %q：%s", want, body.String()[:200])
		}
	}
}

// 用真素材截书库和详情页，自查：SUKIMI_UI_ARTIFACTS=目录 go test -run DemoVisual
func TestDemoVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := newHarness(t, "NONE", nil, "")
	if err := useDemoData(h.fake, demoDataDir); err != nil {
		t.Skip("没有演示素材：", err)
	}
	h.fake.Chapters = 8
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("白饭喵喵") })
	h.until("封面", func() bool { return h.a.visible[0].image != nil && h.a.visible[7].image != nil })
	saveShot(t, h, "demo-library.png")
	h.click("葬送的上下文")
	h.until("详情", func() bool { return h.tt.HasText("勇者小队的冒险早已结束") && h.a.detail.m.image != nil })
	saveShot(t, h, "demo-detail.png")
}

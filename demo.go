package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// 素材不打进二进制以免增大正式版体积，默认相对项目根目录读取（可用 SUKIMI_DEMO_DATA 覆盖）。
const demoDataDir = "demo-data"

// SUKIMI_DEMO=1 启动本地虚构服务端演示，不连真服务端也不读写真实配置/令牌。
func startDemo() (string, error) {
	fake := apitest.New("NONE")
	fake.Mangas, fake.Chapters, fake.Pages = 12, 8, 24
	fake.CheckTime = 5 * time.Second
	fake.CoverWidth, fake.CoverHeight = 300, 400
	fake.PageWidth, fake.PageHeight = 1600, 2400
	fake.Delay = 150 * time.Millisecond
	fake.BadPages = map[int]bool{6: true} // 故意损坏第 7 页以演示加载失败提示
	dir := os.Getenv("SUKIMI_DEMO_DATA")
	if dir == "" {
		dir = demoDataDir
	}
	if err := useDemoData(fake, dir); err != nil {
		log.Printf("演示素材读不到，改用生成的色块图：%v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	go http.Serve(ln, fake)
	return "http://" + ln.Addr().String(), nil
}

// 在库作品进书库，图源从全部 demoWorks 轮取以展示未入库作品。
func useDemoData(fake *apitest.Server, dir string) error {
	covers := map[int][]byte{}
	for _, w := range demoWorks {
		b, err := os.ReadFile(filepath.Join(dir, "covers", fmt.Sprintf("%02d.webp", w.no)))
		if err != nil {
			return err
		}
		covers[w.no] = b
	}
	var pages [][]byte
	names, _ := filepath.Glob(filepath.Join(dir, "pages", "*.webp"))
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		pages = append(pages, b)
	}
	if len(pages) == 0 {
		return fmt.Errorf("%s 里没有内页", filepath.Join(dir, "pages"))
	}

	var lib []demoWork
	for _, w := range demoWorks {
		if w.lib {
			lib = append(lib, w)
		}
	}
	byID := map[int]demoWork{}
	for i, w := range lib {
		byID[i+1] = w
	}
	// 图源作品 id 是 500 + 图源×100 + 序号（见 apitest.sourceManga），每个图源错开起点
	for src := range len(apitest.FakeSources) {
		for k := 1; k <= apitest.SourcePages*apitest.SourcePageSize; k++ {
			byID[500+src*100+k] = demoWorks[(src*11+k-1)%len(demoWorks)]
		}
	}
	fake.Describe = func(id int, m apitest.Manga) apitest.Manga {
		if w, ok := byID[id]; ok {
			m.Title, m.Author, m.Genre, m.Description = w.title, w.author, w.genre, w.blurb
		}
		return m
	}
	fake.Mangas = len(lib)
	fake.CoverImage = func(id int) []byte { return covers[byID[id].no] }
	// 内页只有几张，按话错开起点，相邻两话翻开不是同一张
	fake.PageImage = func(chapter, page int) []byte { return pages[(chapter%1000+page)%len(pages)] }
	return nil
}

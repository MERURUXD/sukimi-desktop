package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

// demoDataDir 是项目里的宣传片素材（封面、内页），相对工作目录：mygo dev 和 go test 都在项目根目录跑。
// 可用 SUKIMI_DEMO_DATA 换别的地方。素材不打进程序：正式版不该多出十几 MB 用不上的图。
const demoDataDir = "demo-data"

// startDemo 在本机起一个虚构的服务端，给离线演示用：不连真服务端，不读写本机令牌和设置。
// 设环境变量 SUKIMI_DEMO=1 运行开发版即可。图片尺寸和延迟按真漫画页设，用来看翻页手感。
func startDemo() (string, error) {
	fake := apitest.New("NONE")
	fake.Mangas, fake.Chapters, fake.Pages = 12, 8, 24
	fake.CheckTime = 5 * time.Second // 检查更新大约 5 秒完成
	fake.CoverWidth, fake.CoverHeight = 300, 400
	fake.PageWidth, fake.PageHeight = 1600, 2400
	fake.Delay = 150 * time.Millisecond
	fake.BadPages = map[int]bool{6: true} // 第 7 页故意坏掉，看失败提示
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

// useDemoData 把宣传片素材里的书名、简介、封面和内页换进假服务端，看起来更像真书库。
// 书库里放全部在库的作品；图源里的作品从全部 48 部里轮着取，不在库的三部也能在那里看到。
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
	for _, name := range names { // Glob 按文件名排好序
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

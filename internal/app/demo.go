package app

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

// Keep the assets outside the binary to avoid enlarging releases. Read them relative to the project root unless SUKIMI_DEMO_DATA overrides it.
const demoDataDir = "demo-data"

// SUKIMI_DEMO=1 starts a local synthetic server without connecting to a real server or reading or writing real configuration or credentials.
func startDemo() (string, error) {
	fake := apitest.New("NONE")
	fake.Mangas, fake.Chapters, fake.Pages = 12, 8, 24
	fake.CheckTime = 5 * time.Second
	fake.CoverWidth, fake.CoverHeight = 300, 400
	fake.PageWidth, fake.PageHeight = 1600, 2400
	fake.Delay = 150 * time.Millisecond
	fake.BadPages = map[int]bool{6: true} // Deliberately corrupt page 7 to demonstrate the loading error.
	dir := os.Getenv("SUKIMI_DEMO_DATA")
	if dir == "" {
		dir = demoDataDir
	}
	if err := useDemoData(fake, dir); err != nil {
		log.Printf("Could not read the demo assets; using generated color placeholders: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	go http.Serve(ln, fake)
	return "http://" + ln.Addr().String(), nil
}

// Only in-library titles enter the shelf. Sources rotate through all demoWorks to show entries outside the library as well.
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
		return fmt.Errorf("no page images found in %s", filepath.Join(dir, "pages"))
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
	// ID = 500 + source*100 + index, as in apitest.sourceManga. Offset the rotation for each source.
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
	// Reuse the small image pool with a chapter-specific starting offset so neighboring chapters open with different images.
	fake.PageImage = func(chapter, page int) []byte { return pages[(chapter%1000+page)%len(pages)] }
	return nil
}

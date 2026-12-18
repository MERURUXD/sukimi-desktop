package app

import (
	"fmt"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// bookArt is the brand icon artboard's side length; all three page outlines use its coordinates.
const bookArt = 400

// bookPages orders the art from front to back: ivory, coral pink, and terracotta, matching the app icon.
var bookPages = [3]struct {
	d     string
	color s.Color
}{
	{"M109.58 333.65 C109.58 339.15 105.4 341.9 97.7 339.7 C69.1 333.1 52.6 313.3 52.6 284.7 C52.6 284.7 52.6 184.6 52.6 184.6 C52.6 148.3 71.3 121.9 104.3 106.5 C104.3 106.5 200.0 62.5 200.0 62.5 C211.0 57.88 219.8 63.6 219.8 75.7 C219.8 75.7 219.8 214.3 219.8 214.3 C219.8 234.1 211.0 244.0 194.5 250.6 C146.1 270.4 109.58 284.7 109.58 333.65 Z", s.RGB(0xF4, 0xEE, 0xE6)},
	{"M119.15 329.8 C118.424 237.378 195.6 252.833 213.332 205.588 C223.903 172.5 229.7 157.1 229.7 119.7 C229.7 116.4 229.7 115.85 233.0 114.53 C247.3 107.6 269.3 98.8 283.6 93.3 C297.9 88.35 305.05 97.7 302.85 113.1 C297.9 158.2 286.9 219.8 275.9 252.8 C257.2 312.2 152.7 263.8 119.81 329.8 C119.59 330.35 119.04 330.35 119.15 329.8 Z", s.RGB(0xF7, 0xA7, 0x9B)},
	{"M132.35 323.2 C164.8 283.6 257.2 316.6 282.5 262.7 C292.4 240.7 301.2 195.6 304.5 174.7 C305.6 167.0 308.9 163.7 316.6 161.5 C316.6 161.5 343.0 152.7 343.0 152.7 C355.1 148.85 361.15 154.9 359.28 169.2 C348.5 273.7 305.6 322.1 209.9 315.5 C183.5 313.3 153.8 313.3 132.9 323.75 C132.35 323.97 131.8 323.86 132.35 323.2 Z", s.RGB(0xA8, 0x6D, 0x68)},
}

var (
	bookPathOnce sync.Once
	bookPaths    [3]*ui.Path
	bookSVGs     [3]*ui.SVG
)

func loadBookShapes() {
	bookPathOnce.Do(func() {
		for i, pg := range bookPages {
			bookPaths[i] = ui.MustParsePath(pg.d)
			svg, err := ui.ParseSVG(fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d"><path fill="#fff" d="%s"/></svg>`, bookArt, bookArt, pg.d))
			if err != nil {
				panic(err)
			}
			bookSVGs[i] = svg
		}
	})
}

// bookPath returns page i's outline in artboard coordinates.
func bookPath(i int) *ui.Path { loadBookShapes(); return bookPaths[i] }

func bookPageSVG(i int) *ui.SVG { loadBookShapes(); return bookSVGs[i] }

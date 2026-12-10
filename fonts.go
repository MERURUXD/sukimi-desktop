package main

import (
	_ "embed"
	"log"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 字体随 exe 嵌入（mygo.json 的 resourcesExclude 不再把 ttf 复制到 exe 旁）。
// Noto Sans SC 是 scripts/subset_fonts.py 裁出的常用字子集，缺的字回退到系统字体。
var (
	//go:embed resources/fonts/spacegrotesk/SpaceGrotesk.ttf
	spaceGrotesk []byte
	//go:embed resources/fonts/notosanssc/NotoSansSC.ttf
	notoSansSC []byte
)

// 拉丁字母与数字用 Space Grotesk，中日文用 Noto Sans SC，同网页版。
const appFont = "Space Grotesk, Noto Sans SC"

// shapeText 按应用字体量一段文字：包级 ui.ShapeText 不带主题字体，量出的是系统字体的宽高。
func shapeText(s string, attrs style.Attr, width float32) ui.Size {
	l := ui.ShapeText(s, style.Of(style.Font(appFont), attrs), width)
	return ui.Size{Width: l.Width, Height: l.Height}
}

// firstFit 返回第一个放得进 w 的写法，都放不下时给最后一个；w 还没量到时给第一个。
func firstFit(w float32, attrs style.Attr, options ...string) string {
	for _, s := range options[:len(options)-1] {
		if w <= 0 || shapeText(s, attrs, 0).Width <= w {
			return s
		}
	}
	return options[len(options)-1]
}

// fillText 是占满行里剩余宽度的一行字，按这个宽度（未量到时为 0）决定写什么。
// 外面套一层定宽的盒子：量到的宽度与当前写的字无关，换写法不会反过来改宽度。
func fillText(text func(w float32) string, attrs ...style.Attr) {
	box := ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
	size := box.Size()
	box.Children(func() {
		ui.Text(func() string { return text(size.Get().Width) }).Style(append(attrs, style.SingleLine(true))...)
	})
}

func init() {
	for _, f := range []struct {
		data   []byte
		family string
	}{{spaceGrotesk, "Space Grotesk"}, {notoSansSC, "Noto Sans SC"}} {
		if err := ui.RegisterFont(f.data, f.family); err != nil {
			log.Printf("字体 %s 注册失败，改用系统字体：%v", f.family, err)
		}
	}
}

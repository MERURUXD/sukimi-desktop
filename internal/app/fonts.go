package app

import (
	"log"

	"github.com/MERURUXD/sukimi-desktop/resources"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Use Space Grotesk for Latin text and numerals and Noto Sans SC for Chinese and Japanese, matching the web app.
const appFont = "Space Grotesk, Noto Sans SC"

// shapeText measures with app fonts. Package-level ui.ShapeText uses system metrics rather than the theme fonts.
func shapeText(s string, attrs style.Attr, width float32) ui.Size {
	l := ui.ShapeText(s, style.Of(style.Font(appFont), attrs), width)
	return ui.Size{Width: l.Width, Height: l.Height}
}

// firstFit returns the first variant that fits w, or the last if none fit. Before width is known, return the first.
func firstFit(w float32, attrs style.Attr, options ...string) string {
	for _, s := range options[:len(options)-1] {
		if w <= 0 || shapeText(s, attrs, 0).Width <= w {
			return s
		}
	}
	return options[len(options)-1]
}

// fillText uses the row's remaining width to choose a single-line variant, passing zero until measured.
// The fixed-width wrapper makes measurement independent of the displayed text, preventing feedback when the variant changes.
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
	}{{resources.SpaceGrotesk, "Space Grotesk"}, {resources.NotoSansSC, "Noto Sans SC"}} {
		if err := ui.RegisterFont(f.data, f.family); err != nil {
			log.Printf("Could not register the %s font; using the system font: %v", f.family, err)
		}
	}
}

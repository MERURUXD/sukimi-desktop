package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type sheetActionKind uint8

const (
	sheetActionPrimary sheetActionKind = iota
	sheetActionSecondary
	sheetActionDanger
	sheetActionLink
)

type sheetAction struct {
	key        string
	label      string
	labelFn    func() string
	accessible string
	icon       *ui.SVG
	kind       sheetActionKind
	accent     style.Color
	onAccent   style.Color
	disabled   bool
	disabledFn func() bool
	loading    bool
	autoFocus  bool // Takes the focus as the sheet opens: the safe answer of a confirmation.
	onClick    func()
}

type sheetHeaderSpec struct {
	title      string
	titleFn    func() string
	subtitle   string
	subtitleFn func() string
	badge      func()
	leading    func()
	trailing   func()
	backKey    string
	backLabel  string
	onBack     func() // Set on a second level of the same sheet; the back button leads the title.
	focusBack  bool   // The back button takes the focus as the level opens.
	closeKey   string
	closeLabel string
	hideClose  bool
	padX       float32
	onClose    func()
}

type sheetSpec struct {
	key        string
	label      string
	width      float32
	maxHeight  float32
	padX       float32
	padY       float32
	gap        float32
	radius     float32
	form       bool // A large form, on formGlass.
	dim        float32
	header     sheetHeaderSpec
	onClose    func()
	body       func()
	footerNote func()
	leftFooter []sheetAction
	footer     []sheetAction
	footerTop  float32
	setup      func(backdrop, panel ui.Element)
}

func openSheet(open *bool, spec sheetSpec) {
	if spec.onClose == nil {
		spec.onClose = act(func() { *open = false })
	}
	openSheetOn(bridgeBool(open), spec)
}

// openSheetOn needs spec.onClose for the header close button. Esc, backdrop
// click, and onBack all close via sig.Set(false) inside openDialog, so callers
// passing *ui.Signal[bool] should intercept closure via ui.Watch(sig.Get, ...).
func openSheetOn(sig *ui.Signal[bool], spec sheetSpec) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	openDialog(sig, func(backdrop, panel ui.Element) {
		if spec.key != "" {
			backdrop.Key(spec.key)
		}
		dim := spec.dim
		if dim <= 0 {
			dim = sheetDim(t)
		}
		sheetEnter(backdrop, panel, dim)

		padX := spec.padX
		if padX <= 0 {
			padX = 12
		}
		padY := spec.padY
		if padY <= 0 {
			padY = 20
		}
		rad := spec.radius
		if rad <= 0 {
			rad = sheetR
		}
		panel.Style(
			style.Padding(padY, padX, padY, padX),
			style.Radius(rad),
			style.MaxWidth(style.Percent(92)),
		)
		if spec.width > 0 {
			panel.Style(style.Width(spec.width))
		}
		if spec.maxHeight > 0 {
			panel.Style(style.MaxHeight(spec.maxHeight))
		} else {
			panel.Style(style.MaxHeight(style.Percent(84)))
		}
		if spec.gap > 0 {
			panel.Style(style.Gap(spec.gap))
		}
		if spec.form {
			formGlass(panel)
		} else {
			panelGlass(panel)
		}
		if label := spec.label; label != "" {
			panel.Label(label)
		} else if spec.header.title != "" {
			panel.Label(spec.header.title)
		} else if spec.header.titleFn != nil {
			panel.Label(spec.header.titleFn)
		}
		if spec.setup != nil {
			spec.setup(backdrop, panel)
		}

		hdr := spec.header
		if hdr.onClose == nil {
			hdr.onClose = spec.onClose
		}
		if hdr.closeLabel == "" {
			hdr.closeLabel = m.CommonClose()
		}
		switch hdr.padX {
		case 0:
			hdr.padX = 8
		case flushHeader:
			hdr.padX = 0
		}
		sheetHeader(hdr)

		if spec.body != nil {
			spec.body()
		}
		if spec.footerNote != nil {
			spec.footerNote()
		}
		if len(spec.leftFooter) > 0 || len(spec.footer) > 0 {
			top := spec.footerTop
			if top == 0 {
				top = 18
			}
			sheetFooter(8, top, spec.leftFooter, spec.footer)
		}
	})
}

// flushHeader as a header's padX lines the title up with the sheet's own padding.
const flushHeader = -1

func sheetHeader(spec sheetHeaderSpec) {
	c := ui.Current()
	m := locales.In(c.Locale())
	closeLabel := spec.closeLabel
	if closeLabel == "" {
		closeLabel = m.CommonClose()
	}
	closeKey := spec.closeKey
	if closeKey == "" {
		closeKey = "sheet-close"
	}
	align := style.Center
	if spec.badge != nil {
		align = style.Start
	}
	ui.Row().Style(style.Gap(12), style.Align(align), style.Padding(0, spec.padX), style.NoShrink(true)).Children(func() {
		if spec.onBack != nil {
			label := spec.backLabel
			if label == "" {
				label = m.WorkBack()
			}
			back := sheetBackButton(spec.backKey, label, spec.onBack)
			if spec.focusBack {
				back.AutoFocus(ui.FocusOptions{PreventScroll: true})
			}
		}
		if spec.leading != nil {
			spec.leading()
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			switch {
			case spec.titleFn != nil:
				ui.Text(spec.titleFn).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.SingleLine(true)).TooltipTruncated()
			case spec.title != "":
				ui.Text(spec.title).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.SingleLine(true)).TooltipTruncated()
			}
			switch {
			case spec.subtitleFn != nil:
				ui.Text(spec.subtitleFn).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
			case spec.subtitle != "":
				ui.Text(spec.subtitle).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true)).TooltipTruncated()
			}
			if spec.badge != nil {
				spec.badge()
			}
		})
		if spec.trailing != nil {
			spec.trailing()
		}
		if !spec.hideClose && spec.onClose != nil {
			sheetCloseButton(closeKey, closeLabel, spec.onClose)
		}
	})
}

func sheetFooter(padX, topMargin float32, left, right []sheetAction) {
	if len(left) == 0 && len(right) == 0 {
		return
	}
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(0, padX), style.Margin(topMargin, 0, 0, 0), style.NoShrink(true)).Children(func() {
		for _, a := range left {
			sheetActionButton(a)
		}
		ui.Spacer()
		for _, a := range right {
			sheetActionButton(a)
		}
	})
}

func sheetActionButton(a sheetAction) ui.Element {
	variant := btnPrimary
	switch a.kind {
	case sheetActionSecondary:
		variant = btnSecondary
	case sheetActionDanger:
		variant = btnDanger
	case sheetActionLink:
		variant = btnLink
	}
	opts := kitButtonOpts{
		Variant:    variant,
		Size:       sizeMD,
		Icon:       a.icon,
		Text:       a.labelFn,
		Label:      a.accessible,
		Accent:     a.accent,
		OnAccent:   a.onAccent,
		Disabled:   a.disabled,
		DisabledFn: a.disabledFn,
		Loading:    a.loading,
	}
	b := kitButton(a.label, opts)
	if a.key != "" {
		b.Key(a.key)
	}
	if a.onClick != nil {
		b.OnClick(a.onClick)
	}
	if a.autoFocus {
		b.AutoFocus()
	}
	return b
}

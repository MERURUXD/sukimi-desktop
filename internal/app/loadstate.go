package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Shared rendering for load failures and empty states. Each page decides when to use them, including whether to keep stale data after an error.
// Choose by placement:
//   - Page or end of a list: failBlock and emptyBlock; the caller controls alignment and top spacing.
//   - Below a page heading: pageProblem, used when a refresh fails but stale data is still visible.
//   - Inline in a settings section, popover, or details summary: problemLine uses red text and a text button.
//   - At the right of a Home card heading: cardProblem uses small red text and a pill button.
//
// An action outcome is not a page state; show it in the bottom notice from feedback.go.

// errText adapts the theme's Danger color, which has about 4.2:1 contrast on light #efefef, below 4.5:1 for small text.
// Use a darker shade in light mode and a lighter shade in dark mode.
func errText(t *ui.Theme) style.Color {
	if t.Dark {
		return style.Hex("#ff9f8f")
	}
	return style.Hex("#b3261e")
}

// failBlock uses the body text color: this message is the only content in its area and does not need red to draw attention.
// Return the Retry button so callers can disable it.
func failBlock(msg string, retry func()) ui.Element {
	c := ui.Current()
	ui.Text(msg).Role(ui.RoleAlert).Style(style.FontSize(fontBody))
	return softButton(locales.In(c.Locale()).CommonRetry()).OnClick(retry)
}

// failBlockCentered fits centered empty areas such as popovers or full-page loading views. Center each line of a multiline error.
func failBlockCentered(msg string, retry func()) ui.Element {
	c := ui.Current()
	ui.Text(msg).Role(ui.RoleAlert).Style(style.FontSize(fontBody), style.TextAlign(style.Center))
	return softButton(locales.In(c.Locale()).CommonRetry()).OnClick(retry)
}

// panelFailBlock is failBlock on panelGlass, using a plain secondary button instead of glass.
func panelFailBlock(msg string, retry func()) ui.Element {
	c := ui.Current()
	ui.Text(msg).Role(ui.RoleAlert).Style(style.FontSize(fontBody))
	return quietButton(locales.In(c.Locale()).CommonRetry(), sizeMD).OnClick(retry)
}

// emptyBlock uses a heading and smaller hint when both are present; a single message uses muted body text.
// Return the first element so each caller can set its own top margin.
func emptyBlock(title, hint string) ui.Element {
	return emptyBlockIn(style.Palette.TextMuted, title, hint)
}

// panelEmpty is emptyBlock on panelGlass.
func panelEmpty(title, hint string) ui.Element { return emptyBlockIn(panelMuted(), title, hint) }

func emptyBlockIn(muted style.Color, title, hint string) ui.Element {
	if hint == "" {
		return ui.Text(title).Role(ui.RoleStatus).Style(style.FontSize(fontBody), style.TextColor(muted))
	}
	head := ui.Text(title).Role(ui.RoleStatus).Style(style.FontSize(fontTitle), style.FontWeight(600))
	ui.Text(hint).Style(style.FontSize(fontSmall), style.TextColor(muted))
	return head
}

// pageProblem puts red text and a Retry pill below the page heading. The caller supplies vertical spacing.
func pageProblem(msg string, retry func()) ui.Element {
	c := ui.Current()
	return pageProblemAction(msg, locales.In(c.Locale()).CommonRetry(), false, retry)
}

// pageProblemAction puts red alert text and an optional action pill below the page heading.
// Omit action (nil) to render a read-only alert without a button.
func pageProblemAction(msg, actionLabel string, disabled bool, action func()) ui.Element {
	c := ui.Current()
	return ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Text(msg).Role(ui.RoleAlert).Style(style.FontSize(fontBody), style.TextColor(errText(ui.Untrack(c.Theme))), style.MinWidth(0), style.Shrink(1))
		if action != nil && actionLabel != "" {
			softButton(actionLabel).Style(style.NoShrink(true)).Disabled(disabled).OnClick(action)
		}
	})
}

// problemLine omits the Retry link when retry is nil.
func problemLine(s string, retry func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Margin(8, 0, 0, 0)).Label(s).Children(func() {
		ui.Text(s).Role(ui.RoleAlert).Style(style.FontSize(fontBody), style.TextColor(errText(ui.Untrack(c.Theme))), style.Shrink(1), style.MinWidth(0))
		if retry != nil {
			linkButton(m.CommonRetry(), retry)
		}
	})
}

// cardProblem shows only Retry on the button. Its label identifies the card being retried.
// Render these elements inside a row supplied by the caller.
func cardProblem(msg, label string, retry func()) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	ui.Text(msg).Role(ui.RoleAlert).Style(style.FontSize(fontSmall), style.TextColor(errText(t)), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
	glassButton(ui.ButtonBase().Key(label).Label(label).Style(style.Height(ctrlH), style.Padding(0, 14), style.Radius(ctrlR), style.NoShrink(true)), t, false).
		Children(func() {
			ui.Text(locales.In(c.Locale()).CommonRetry()).Style(style.FontSize(fontBody), style.SingleLine(true))
		}).
		OnClick(act(retry))
}

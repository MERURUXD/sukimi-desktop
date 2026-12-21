package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// accessibleListItem builds a focusable list-item row with an explicit RoleListItem,
// accessible label, and optional checked state. Using RoleListItem avoids RoleGroup
// degradation (which drops accessible names when unlabeled) and avoids RoleButton
// pruning nested interactive controls in MyGo.
func accessibleListItem[S ui.StringValue](label S, checked ...func() bool) ui.Element {
	row := ui.Row().Focusable().Role(ui.RoleListItem).Label(label)
	if len(checked) > 0 && checked[0] != nil {
		row.Checked(checked[0])
	}
	return row
}

// accessibleWorkCard builds a focusable vertical card (cover + metadata) with an
// explicit RoleListItem, accessible label, and optional multi-select checked state.
func accessibleWorkCard[S ui.StringValue](label S, checked ...func() bool) ui.Element {
	card := ui.Column().Focusable().Role(ui.RoleListItem).Label(label)
	if len(checked) > 0 && checked[0] != nil {
		card.Checked(checked[0])
	}
	return card
}

type collapsibleHeadSpec struct {
	rowStyle     func(row ui.Element)
	triggerStyle func(trigger ui.Element)
	triggerBody  func(row ui.Element)
	overlay      func(row ui.Element)
}

// accessibleCollapsibleHead builds a collapsible header whose disclosure trigger spans the
// full outer row (preserving full-row pointer hit testing, context menus, rounded keyboard
// focus ring, and descendant text click targets) while keeping interactive sibling buttons
// (cover links, more-actions menus) in overlay outside RoleDisclosure so MyGo's presentational
// disclosure role does not prune them from the accessibility tree. Callers reserve matching
// space inside triggerBody and position overlay controls over their exact slots. Callers
// invoke parts.Panel(...) after this call in the parent column.
func accessibleCollapsibleHead[S ui.StringValue](open *ui.Signal[bool], label S, spec collapsibleHeadSpec) (ui.Element, *ui.CollapsibleParts) {
	var parts *ui.CollapsibleParts
	row := ui.Row()
	if spec.rowStyle != nil {
		spec.rowStyle(row)
	}
	row.Children(func() {
		parts = ui.CollapsibleBase(open)
		parts.Trigger.Label(label).Style(style.Grow(1), style.MinWidth(0))
		if spec.triggerStyle != nil {
			spec.triggerStyle(parts.Trigger)
		}
		if spec.triggerBody != nil {
			parts.Trigger.Children(func() { spec.triggerBody(row) })
		}
		if spec.overlay != nil {
			spec.overlay(row)
		}
	})
	return row, parts
}

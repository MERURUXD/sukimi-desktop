package app

import "github.com/egoist/mygo/ui"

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
	leading      func(row ui.Element)
	triggerBody  func(row ui.Element)
	trailing     func(row ui.Element)
}

// accessibleCollapsibleHead builds a collapsible header whose disclosure trigger and
// sibling action buttons live inside an outer non-presentational row. MyGo's RoleDisclosure
// is presentational and prunes all descendants from the accessibility tree, so interactive
// buttons (cover links, more-actions menus) must be placed in leading or trailing rather
// than inside triggerBody. Callers invoke parts.Panel(...) after this call in the parent column.
func accessibleCollapsibleHead[S ui.StringValue](open *ui.Signal[bool], label S, spec collapsibleHeadSpec) (ui.Element, *ui.CollapsibleParts) {
	var parts *ui.CollapsibleParts
	row := ui.Row()
	if spec.rowStyle != nil {
		spec.rowStyle(row)
	}
	row.Children(func() {
		if spec.leading != nil {
			spec.leading(row)
		}
		parts = ui.CollapsibleBase(open)
		parts.Trigger.Label(label)
		if spec.triggerStyle != nil {
			spec.triggerStyle(parts.Trigger)
		}
		if spec.triggerBody != nil {
			parts.Trigger.Children(func() { spec.triggerBody(row) })
		}
		if spec.trailing != nil {
			spec.trailing(row)
		}
	})
	return row, parts
}

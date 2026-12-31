package app

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	shelfEditorW   = 560
	shelfRuleH     = 40
	shelfWordH     = 30
	shelfWordR     = 9
	shelfNumW      = 68
	shelfWordMaxW  = 220
	shelfEditorPad = 8
	shelfWordPadX  = 7
	shelfTextPadX  = 4
	shelfDotR      = 0.75
)

var (
	shelfRuleMove = ui.Transition{Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: kitEaseOut}, Position: true, Opacity: true, ExitDuration: 120 * time.Millisecond}
	// A word that changes length pushes its neighbors along instead of jumping.
	shelfWordFlow = ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: kitEaseOut}, Width: true, Position: true, Colors: true}
	shelfFoldGrow = ui.Transition{Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: kitEaseOut}, Height: true}
)

// shelfEditor is the open dialog for a smart shelf's name, conditions and options.
type shelfEditor struct {
	open        bool
	id          int64 // Zero for a new shelf.
	revision    int64 // The stored shelf the draft was last compared with.
	draft, base shelfDraft
	match       string
	baseMatch   string
	rules       []*shelfRuleRow
	baseRules   []backend.SmartShelfRule
	rowID       int
	words       shelfRuleWords
	icons       bool // The icon choices are unfolded.
	more        bool // The options are unfolded.
	busy        bool
	ask         bool // Asking whether to drop the changes.
	problem     catalogError
	removed     *shelfRuleRow
	before      []*shelfRuleRow // The conditions before removed went.
	// After a write without a clear answer, the next read tells whether it was
	// saved. known holds the shelves from before a new one was sent.
	unsure bool
	known  map[int64]bool
	sent   backend.SmartShelfDefinition

	library bool           // Opened from the library's filter, which then shows the new shelf.
	left    []catalogError // Parts of that filter no condition covers.

	preview shelfPreview
	focus   shelfFocusReq
}

type shelfFocusKind uint8

const (
	shelfFocusNone shelfFocusKind = iota
	shelfFocusUndo
	shelfFocusRule
	shelfFocusAdd
)

type shelfFocusReq struct {
	seq     uint64
	applied uint64
	kind    shelfFocusKind
	visible bool
	rules   []int
}

func (r shelfFocusReq) opts() ui.FocusOptions {
	return ui.FocusOptions{PreventScroll: true, FocusVisible: r.visible}
}

type shelfFocusRefs struct {
	addBtn     ui.Element
	undoBtn    ui.Element
	undoNote   shelfEditorNote
	removeBtns map[int]ui.Element
}

var shelfFocusOpts = ui.FocusOptions{PreventScroll: true}

func (e *shelfEditor) requestFocus(kind shelfFocusKind, rules ...int) {
	e.focus.seq++
	e.focus.kind = kind
	e.focus.visible = false
	e.focus.rules = rules
}

func (f *shelfFocusRefs) apply(a *app, m locales.Messages, e *shelfEditor) {
	req := e.focus
	if req.seq == 0 || req.seq == req.applied {
		return
	}
	opts := req.opts()
	hasRule := func(id int) bool {
		return slices.ContainsFunc(e.rules, func(r *shelfRuleRow) bool { return r.id == id })
	}
	tryRulesOrAdd := func() {
		for _, id := range req.rules {
			if !hasRule(id) {
				continue
			}
			if el, ok := f.removeBtns[id]; ok && el.Valid() {
				el.Focus(opts)
				e.focus.applied = req.seq
				return
			}
		}
		if f.addBtn.Valid() {
			f.addBtn.Focus(opts)
			e.focus.applied = req.seq
		}
	}
	switch req.kind {
	case shelfFocusUndo:
		note := a.shelfEditorNote(m, e)
		if note.undo {
			if f.undoBtn.Valid() && f.undoNote == note {
				f.undoBtn.Focus(opts)
				e.focus.applied = req.seq
			}
			return
		}
		tryRulesOrAdd()
	case shelfFocusRule:
		for _, id := range req.rules {
			if !hasRule(id) {
				continue
			}
			if el, ok := f.removeBtns[id]; ok && el.Valid() {
				el.Focus(opts)
				e.focus.applied = req.seq
				return
			}
			return
		}
		if f.addBtn.Valid() {
			f.addBtn.Focus(opts)
			e.focus.applied = req.seq
		}
	case shelfFocusAdd:
		if f.addBtn.Valid() {
			f.addBtn.Focus(opts)
			e.focus.applied = req.seq
		}
	}
}

func (e *shelfEditor) addRule(r backend.SmartShelfRule) *shelfRuleRow {
	e.rowID++
	row := newShelfRuleRow(e.rowID, r)
	e.rules = append(e.rules, &row)
	return &row
}

func (e *shelfEditor) setRules(rules []backend.SmartShelfRule) {
	e.rules = nil
	for _, r := range rules {
		e.addRule(r)
	}
}

// values returns the conditions to save, and whether all are complete.
func (e *shelfEditor) values() ([]backend.SmartShelfRule, bool) {
	out, complete := make([]backend.SmartShelfRule, len(e.rules)), true
	for i, r := range e.rules {
		v, ok := r.value()
		out[i], complete = v, complete && ok
	}
	return out, complete
}

func (e *shelfEditor) rulesChanged() bool {
	rules, ok := e.values()
	return !ok || !slices.Equal(rules, e.baseRules)
}

func (e *shelfEditor) dirty() bool {
	return e.draft != e.base || e.match != e.baseMatch || e.rulesChanged()
}

// edited runs after each change: notes about earlier ones no longer apply.
func (e *shelfEditor) edited() {
	e.problem, e.removed, e.before, e.ask = nil, nil, nil, false
}

func (a *app) newShelfEditor() *shelfEditor {
	e := &shelfEditor{open: true, match: shelves.MatchAll, baseMatch: shelves.MatchAll, words: a.shelfRuleWords()}
	e.draft = shelfDraft{icon: "wand-sparkles", check: true}
	e.base = e.draft
	return e
}

func (a *app) openNewSmartShelf() {
	if !a.shelfManageBusy() {
		a.shelfManage.showFor(shelfKey{}, shelfRowPlain, true)
		a.shelfEditor = a.newShelfEditor()
	}
}

// newShelfInLibrary opens a new smart shelf over the library, which then shows it.
// Like editShelfInLibrary, it opens while shelves are read or written: only saving waits.
func (a *app) newShelfInLibrary() {
	if a.savesFilter() {
		a.shelfEditor = a.newShelfEditor()
		a.shelfEditor.library = true
	}
}

// editShelfInLibrary edits a shelf from the library. Only a smart shelf has a
// dialog of its own, and the others open on the shelf page. The dialog opens on
// the shelf as last read even while shelves are read again or written, or the
// click would do nothing: syncShelfEditor brings in what arrives later, and
// shelfEditorOff keeps the dialog from saving until then.
func (a *app) editShelfInLibrary(key shelfKey) {
	b, ok := a.bookshelf(key)
	if !ok {
		return
	}
	if key.kind != shelfSmart || b.system {
		a.section = sectionSettings
		a.openShelfOptions(key)
		return
	}
	if stored, ok := a.storedSmartShelf(key.id); ok {
		a.openSmartShelf(b, stored)
	}
}

func (a *app) storedSmartShelf(id int64) (backend.SmartShelfResult, bool) {
	if s := a.smartShelves; s != nil {
		if i := slices.IndexFunc(s.raw, func(r backend.SmartShelfResult) bool { return r.ID == id }); i >= 0 {
			return s.raw[i], true
		}
	}
	return backend.SmartShelfResult{}, false
}

func (a *app) editSmartShelf(b bookshelf) {
	if stored, ok := a.storedSmartShelf(b.key.id); ok && !a.shelfManageBusy() {
		a.shelfManage.showFor(shelfKey{}, shelfRowPlain, true)
		a.openSmartShelf(b, stored)
	}
}

func (a *app) openSmartShelf(b bookshelf, stored backend.SmartShelfResult) {
	e := a.newShelfEditor()
	e.id, e.revision = stored.ID, stored.Revision
	e.base = a.shelfDraftOf(b)
	e.draft = e.base
	e.match, e.baseMatch = stored.Match, stored.Match
	e.baseRules = slices.Clone(stored.Rules)
	e.setRules(stored.Rules)
	a.shelfEditor = e
	if a.smartShelves.previews && !a.smartShelves.outdated[stored.ID] && len(stored.Rules) > 0 {
		a.showShelfPreview(&e.preview, stored.Matched, stored.Unknown) // Known already, so the dialog opens at its size.
	}
}

// closeShelfEditor closes the dialog unless a save is under way or changes
// would be lost, which it asks about first. It reports whether it closed.
func (a *app) closeShelfEditor() bool {
	e := a.shelfEditor
	switch {
	case e == nil:
		return true
	case e.busy:
		return false
	case e.ask:
		e.ask = false // Escape answers the question with no.
		return false
	case e.dirty():
		e.ask = true
		return false
	}
	e.open = false
	return true
}

// syncShelfEditor moves the draft onto the shelves as last read. What the user
// left alone follows the server, and a change to the same thing is reported.
func (a *app) syncShelfEditor() (conflict bool) {
	e := a.shelfEditor
	if e == nil || !e.open || e.busy {
		return false
	}
	if e.id == 0 {
		if s := a.smartShelves; !e.unsure || s == nil || s.state != smartShelvesReady && s.state != smartShelvesEmpty {
			return false
		}
		if e.unsure = a.adoptCreatedShelf(e); !e.unsure {
			return false // It never arrived, so it can be sent again.
		}
	}
	stored, ok := a.storedSmartShelf(e.id)
	b, shown := a.bookshelf(shelfKey{shelfSmart, e.id})
	if !ok || !shown {
		if s := a.smartShelves; s != nil && (s.state == smartShelvesReady || s.state == smartShelvesEmpty) {
			e.problem = func(m locales.Messages) string { return m.ShelfSaveFailed(e.base.name, m.ShelfErrorGone()) }
		}
		return false
	}
	if stored.Revision == e.revision {
		if e.unsure && !e.dirty() {
			a.shelfEditorSaved(e, e.id)
		}
		e.unsure = false
		return false
	}
	now := a.shelfDraftOf(b)
	conflict = e.draft.rebase(e.base, now)
	conflict = rebaseField(&e.match, e.baseMatch, stored.Match) || conflict
	if rules, complete := e.values(); !e.rulesChanged() {
		if !slices.Equal(rules, stored.Rules) {
			e.setRules(stored.Rules)
			e.removed, e.before = nil, nil
		}
	} else if !slices.Equal(stored.Rules, e.baseRules) && !(complete && slices.Equal(rules, stored.Rules)) {
		conflict = true
	}
	e.revision, e.base, e.baseMatch, e.baseRules = stored.Revision, now, stored.Match, slices.Clone(stored.Rules)
	switch {
	case conflict:
		e.problem = func(m locales.Messages) string { return m.ShelfSaveFailed(now.name, m.ShelfErrorChanged()) }
	case e.unsure && !e.dirty():
		a.shelfEditorSaved(e, e.id) // The save whose answer was lost did arrive.
	}
	e.unsure = false
	return conflict
}

func (a *app) shelfEditorSaved(e *shelfEditor, id int64) {
	e.open = false
	if e.library {
		a.smartShelves.made = madeShelf{id, a.shelf.key, a.shelf.filter}
		a.showMadeShelf()
	}
}

// adoptCreatedShelf looks for the new shelf among those that appeared since it
// was sent. If it is there, the dialog goes on as an edit of it.
func (a *app) adoptCreatedShelf(e *shelfEditor) bool {
	i := slices.IndexFunc(a.smartShelves.raw, func(r backend.SmartShelfResult) bool {
		return !e.known[r.ID] && r.Name == e.sent.Name && r.Match == e.sent.Match && slices.Equal(r.Rules, e.sent.Rules)
	})
	if i < 0 {
		return false
	}
	made := a.smartShelves.raw[i]
	b, ok := a.bookshelf(shelfKey{shelfSmart, made.ID})
	if !ok {
		return false
	}
	e.id, e.revision, e.base, e.problem = made.ID, made.Revision, a.shelfDraftOf(b), nil
	e.baseMatch, e.baseRules = made.Match, slices.Clone(made.Rules)
	return true
}

// shelfEditorOff reports whether the dialog cannot save now.
func (a *app) shelfEditorOff() bool {
	e, s := a.shelfEditor, a.smartShelves
	if e == nil || !e.open || e.busy || s == nil || s.saving || s.state == smartShelvesLoading {
		return true
	}
	rules, complete := e.values()
	if shelves.HasDownloadDependentRule(rules) {
		device := a.shelfDevice()
		if n := device.count(); device.problem(n) != nil || n > 0 && !e.preview.known ||
			e.preview.known && e.preview.key != a.shelfPreviewKey(e) {
			return true
		}
	}
	return !complete || len(e.rules) == 0 || strings.TrimSpace(e.draft.name) == "" || !e.dirty()
}

func (a *app) saveShelfEditor() {
	e := a.shelfEditor
	if a.syncShelfEditor() || a.shelfEditorOff() {
		return
	}
	s := a.smartShelves
	if e.id == 0 && e.unsure {
		a.loadSmartShelves() // Sending again could make a second one.
		return
	}
	draft := e.draft
	draft.name = strings.TrimSpace(draft.name)
	rules, _ := e.values()
	def := backend.SmartShelfDefinition{Name: draft.name, Icon: draft.icon, Match: e.match, Rules: rules}
	stored, found := a.storedSmartShelf(e.id)
	switch {
	case e.id == 0:
		def.Policy, _ = shelfPolicyEdit(nil, shelfDraft{}, draft)
		e.known, e.sent = map[int64]bool{}, def
		for _, r := range s.raw {
			e.known[r.ID] = true
			def.Position = max(def.Position, r.Position+1)
		}
	case !found:
		return // syncShelfEditor said why.
	default:
		def.Position = stored.Position
		def.Policy, _ = shelfPolicyEdit(stored.Policy, e.base, draft)
		if draft.icon == e.base.icon {
			def.Icon = stored.Icon // It may have a name this version draws differently.
		}
	}
	done := func(saved backend.SmartShelf, err error) {
		if a.shelfEditor != e {
			return
		}
		e.busy = false
		if err == nil {
			if e.id != 0 {
				a.applyUpdatedSmartShelves(a.smartShelves, []backend.SmartShelf{saved})
			}
			a.shelfEditorSaved(e, saved.ID)
			return
		}
		e.problem = func(m locales.Messages) string {
			if e.id == 0 {
				return m.ShelfSmartNewFailed(shelfManageError(m, err))
			}
			return m.ShelfSaveFailed(e.base.name, shelfManageError(m, err))
		}
		if isRetryableShelfError(err) {
			e.unsure = true
			a.loadSmartShelves()
		}
	}
	e.edited()
	e.busy, e.unsure = true, false
	var err error
	if e.id == 0 {
		err = a.createSmartShelf(def, done)
	} else {
		err = a.updateSmartShelf(e.id, e.revision, def, done)
	}
	if err != nil {
		done(backend.SmartShelf{}, err)
	}
}

func (e *shelfEditor) removeRule(r *shelfRuleRow) {
	before := slices.Clone(e.rules)
	idx := slices.Index(e.rules, r)
	e.edited()
	e.removed, e.before = r, before
	e.rules = slices.DeleteFunc(slices.Clone(e.rules), func(o *shelfRuleRow) bool { return o == r })
	var fallback []int
	if idx >= 0 && idx < len(e.rules) {
		fallback = append(fallback, e.rules[idx].id)
	}
	if idx > 0 && idx-1 < len(e.rules) {
		fallback = append(fallback, e.rules[idx-1].id)
	}
	e.requestFocus(shelfFocusUndo, fallback...)
}

func (e *shelfEditor) undoRemove() {
	restored := e.removed
	rules := e.before
	e.edited()
	e.rules = rules
	if restored != nil {
		e.requestFocus(shelfFocusRule, restored.id)
	} else {
		e.requestFocus(shelfFocusAdd)
	}
}

func shelfRuleMenuKey(r *shelfRuleRow, part string) string {
	return "shelf-rule-" + strconv.Itoa(r.id) + "-" + part
}

// pickShelfRuleField turns r into a new condition on field, or adds one when r
// is nil. A condition that names something goes straight on to its value.
func (a *app) pickShelfRuleField(e *shelfEditor, r *shelfRuleRow, field, from string) {
	if r != nil && shelfRuleField(r.rule.Field) == field {
		return
	}
	e.edited()
	if r == nil {
		r = e.addRule(defaultShelfRule(field))
	} else {
		*r = newShelfRuleRow(r.id, defaultShelfRule(field))
	}
	if _, ok := r.value(); ok || shelves.FieldKind(field) == shelves.RuleNumber {
		return
	}
	if a.menus == nil {
		a.menus = map[string]*choiceMenu{}
	}
	menu := &choiceMenu{open: true, hi: -1}
	if m := a.menus[from]; m != nil {
		menu.keyboard = m.keyboard
	}
	a.menus[shelfRuleMenuKey(r, "value")] = menu
}

// shelfStarter is a ready-made set of conditions for a new shelf.
type shelfStarter struct {
	kind, icon string
	rules      []backend.SmartShelfRule
}

func (a *app) shelfStarters() []shelfStarter {
	started := defaultShelfRule(shelves.FieldStarted)
	stash := []backend.SmartShelfRule{started}
	if b, ok := a.bookshelf(shelfKey{kind: shelfDiscarded}); ok {
		if r, ok := shelfRuleOn(b); ok {
			r.Op = shelves.OpIsNot
			stash = append(stash, r)
		}
	}
	return []shelfStarter{
		{"stash", "gift", append(stash, defaultShelfRule(shelves.FieldUnread))},
		{"idle", "coffee", []backend.SmartShelfRule{started, {Field: shelves.FieldLastReadDays, Op: shelves.OpGte, Number: 30}}},
		{"recent", "zap", []backend.SmartShelfRule{defaultShelfRule(shelves.FieldUpdatedDays)}},
	}
}

func (a *app) startShelf(e *shelfEditor, st shelfStarter) {
	e.edited()
	e.setRules(st.rules)
	if strings.TrimSpace(e.draft.name) == "" {
		e.draft.name = a.messages().ShelfRuleStarter(st.kind)
	}
	if e.draft.icon == e.base.icon {
		e.draft.icon = st.icon
	}
	e.requestFocus(shelfFocusAdd)
}

func (a *app) shelfEditorSheet() {
	ui.Watch(live(func() uint64 {
		if a.smartShelves == nil {
			return 0
		}
		return a.smartShelves.rev
	}), func(_, _ uint64) {
		a.syncShelfEditor()
		touch()
	})
	ui.DynamicOn(live(func() *shelfEditor { return a.shelfEditor }), func(e *shelfEditor) {
		if e == nil {
			return
		}
		m := locales.In(ui.Current().Locale())
		open := ui.NewSignal(e.open)
		ui.Watch(open.Get, func(now, _ bool) {
			if !now && e.open && !a.closeShelfEditor() {
				open.Set(true)
			}
			touch()
		})
		ui.Watch(live(func() bool { return e.open }), func(now, _ bool) {
			open.Set(now)
			if !now && a.shelfEditor == e {
				a.shelfEditor = nil
				touch()
			}
		})
		title := live(func() string {
			if e.id == 0 {
				return m.ShelfSmartNew()
			}
			return m.ShelfEdit(e.base.name)
		})
		pane := newShelfPane(e)
		openSheetOn(open, sheetSpec{
			key: "shelf-editor", gap: 14, form: true,
			header:  sheetHeaderSpec{titleFn: title},
			onClose: act(func() { a.closeShelfEditor() }),
			body:    func() { a.shelfEditorBody(m, e, pane) },
			setup: func(_, panel ui.Element) {
				panel.Style(style.Width(func() float32 { return shelfEditorW + pane.width() }))
			},
		})
	})
}

func (a *app) shelfEditorBody(m locales.Messages, e *shelfEditor, pane *shelfPane) {
	off := live(func() bool { return e.busy }) // Changes made now would not be in the save, which closes the dialog.
	refs := &shelfFocusRefs{removeBtns: map[int]ui.Element{}}
	ui.Row().Style(style.Shrink(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
		scrollEdge(ui.ScrollView().Key("shelf-editor-body").Style(style.Grow(1), style.Basis(0), style.MinWidth(0), barLane(0, 12))).Children(func() {
			// The pane is as tall as this, which leaves room in it for the covers.
			ui.Column().Style(style.Gap(shelfEditorSpacing(14, 8)), style.Padding(2, shelfEditorPad), style.MinHeight(func() float32 { return shelfPaneMinH * pane.width() / shelfPaneW })).Children(func() {
				a.shelfEditorName(m, e, off)
				a.shelfRuleList(m, e, off, refs)
				a.shelfPreviewView(m, e, pane, off)
				shelfOptions(m, e, off)
			})
		})
		a.shelfPaneView(m, e, pane)
	})
	a.shelfEditorFooter(m, e, refs)
	ui.Watch(live(func() uint64 { return e.focus.seq }), func(_, _ uint64) {
		refs.apply(a, m, e)
	})
}

// shelfOptions folds the options away behind the names of those turned on:
// they change what a shelf does, not what it holds.
func shelfOptions(m locales.Messages, e *shelfEditor, off func() bool) {
	tk := kitTokens()
	on := live(func() string {
		var names []string
		for _, o := range []struct {
			on    bool
			label func() string
		}{
			{e.draft.remind, m.ShelfOptionRemind},
			{e.draft.pin, m.ShelfOptionPin},
			{e.draft.quick, m.ShelfOptionQuick},
			{e.draft.hide, m.ShelfOptionHide},
			{e.draft.blur, m.ShelfOptionBlur},
		} {
			if o.on {
				names = append(names, o.label())
			}
		}
		if len(names) == 0 {
			return m.ShelfOptionsNone()
		}
		return strings.Join(names, m.BrowseListSeparator())
	})
	open := live(func() bool { return e.more })
	group := ui.Column().Style(style.Margin(0, -rowPadX))
	group.Children(func() {
		head := ui.ButtonBase().Key("shelf-options").Label(m.ShelfOptions()).Description(on).Expanded(open).Style(
			style.MinHeight(52), style.Padding(8, rowPadX), style.Gap(12), style.Radius(rowR), style.Align(style.Center), ui.Animate(&kitColorTransition))
		stateFill(head, style.Transparent, tk.SurfaceHover, tk.SurfacePressed)
		if tk.HighContrast {
			head.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
		}
		// Nothing here waits for the save, so it unfolds even then.
		head.OnClick(act(func() {
			e.more = !e.more
			if e.more {
				ui.Current().After(shelfFoldGrow.Animation.Duration, func() {
					group.ScrollIntoView(ui.ScrollIntoViewOptions{Animation: &ui.Animation{Duration: 200 * time.Millisecond, Ease: kitEaseOut}, NearestContainer: true})
				})
			}
		}))
		head.Children(func() {
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text(m.ShelfOptions()).Style(style.FontSize(fontBody), style.FontWeight(500))
				shelfFold(func() bool { return !open() }, func() {
					ui.Text(on).Style(style.FontSize(fontSmall), style.TextColor(mutedTextColor(tk)))
				})
			})
			ui.Icon(iconChevronDown).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(tk.InkMuted),
				style.Rotate(live(func() float32 {
					if e.more {
						return 180
					}
					return 0
				})), ui.Animate(&shelfWordFlow))
		})
		shelfFold(open, func() {
			check := func(name, label string, on *bool) {
				checkRow(name, label, "", live(func() bool { return *on }), off, func() { *on = !*on; e.edited() }, nil)
			}
			check("shelf-remind", m.ShelfOptionRemind(), &e.draft.remind)
			shelfDisplayOptions(m, &e.draft, check)
		})
	})
}

func (a *app) shelfEditorName(m locales.Messages, e *shelfEditor, off func() bool) {
	tk := kitTokens()
	var iconBtn ui.Element
	closeIcons := func() {
		e.icons = false
		if iconBtn.Valid() {
			iconBtn.Focus(shelfFocusOpts)
		}
	}
	ui.Column().Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			b := ui.ButtonBase().Key("shelf-icon").Label(m.ShelfIconChange()).Tooltip(m.ShelfIconChange()).Expanded(live(func() bool { return e.icons })).Style(
				style.Width(shelfIconCell), style.Height(shelfIconCell), style.Radius(shelfWordR+3), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
				style.Background(tk.SurfaceSubtle), style.Hover(style.Background(tk.SurfaceHover)), ui.Animate(&kitColorTransition))
			if tk.HighContrast {
				b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
			}
			b.Disabled(off).OnClick(act(func() { e.icons = !e.icons })).OnKey(func(ev ui.KeyEvent) bool {
				if ev.Key == ui.KeyEscape && ev.Mods == 0 && e.icons {
					closeIcons()
					touch()
					return true
				}
				return false
			})
			b.Children(func() {
				ui.DynamicOn(live(func() string { return e.draft.icon }), func(name string) {
					ui.Icon(shelfSVG(name, false)).Style(style.Width(18), style.Height(18))
				})
			})
			iconBtn = b
			row, in := kitTextInput(&e.draft.name, kitInputOpts{Label: m.ShelfName(), Placeholder: m.ShelfName(), DisabledFn: off})
			row.Style(style.Grow(1))
			in.OnChange(act(e.edited)).OnSubmit(act(a.saveShelfEditor)).AutoFocus()
		})
		shelfFold(live(func() bool { return e.icons }), func() {
			ui.Column().Style(style.Padding(10, 0, 0, 0)).OnKey(func(ev ui.KeyEvent) bool {
				if ev.Key == ui.KeyEscape && ev.Mods == 0 {
					closeIcons()
					touch()
					return true
				}
				return false
			}).Children(func() {
				shelfIconPicker(m, &e.draft.icon, off, func() {
					e.edited()
					closeIcons()
				})
			})
		})
	})
}

// shelfEditorSpacing is roomy, or tight in a window so short that the count
// under a few conditions would fall below the fold.
func shelfEditorSpacing(roomy, tight float32) func() float32 {
	size := ui.Current().Size()
	return func() float32 {
		if size.Get().Height < 560 {
			return tight
		}
		return roomy
	}
}

// shelfFold unfolds body in place.
func shelfFold(open func() bool, body func()) {
	ui.Column().Style(style.Overflow(style.Clip), ui.Animate(&shelfFoldGrow)).Children(func() { ui.Show(open, body) })
}

func (a *app) shelfRuleList(m locales.Messages, e *shelfEditor, off func() bool, refs *shelfFocusRefs) {
	tk := kitTokens()
	line := func() ui.Element {
		return ui.Row().Style(style.Gap(4), style.Align(style.Center), style.MinHeight(shelfWordH), style.Margin(0, 0, 0, -shelfTextPadX))
	}
	plain := func(s string) { shelfPlainWord(func() string { return s }) }
	ui.Column().Style(ui.Animate(&shelfFoldGrow)).Children(func() {
		ui.DynamicOn(live(func() int { return min(len(e.rules), 2) }), func(n int) {
			line().Children(func() {
				switch n {
				case 0:
					ui.Text(m.ShelfRuleStart()).Style(style.FontSize(fontBody), style.TextColor(tk.InkSecondary), style.Padding(0, shelfTextPadX))
				case 1:
					plain(m.ShelfRuleMatchOne())
				default:
					plain(m.ShelfRuleMatchBefore())
					a.shelfWord("shelf-rule-match", m.ShelfRulePart("match"), live(func() string { return m.ShelfRuleMatch(e.match) }), shelfWordValue, off, func() []menuChoice {
						var out []menuChoice
						for _, match := range []string{shelves.MatchAll, shelves.MatchAny} {
							out = append(out, menuChoice{label: m.ShelfRuleMatch(match), checkable: true, on: e.match == match, do: func() { e.match = match; e.edited() }})
						}
						return out
					})
					plain(m.ShelfRuleMatchAfter())
				}
			})
		})
		if len(e.left) > 0 {
			var names []string
			for _, name := range e.left {
				names = append(names, name(m))
			}
			ui.Text(m.ShelfFilterLeft(strings.Join(names, m.BrowseListSeparator()))).Style(style.FontSize(fontBody), style.TextColor(tk.InkSecondary), style.Padding(2, 0, 6, 0))
		}
		ui.For(live(func() []*shelfRuleRow { return slices.Clone(e.rules) }), func(r *shelfRuleRow) int { return r.id }, func(r *shelfRuleRow) { a.shelfRuleLine(m, e, r, off, refs) })
		ui.DynamicOn(live(func() bool { return e.id == 0 && len(e.rules) == 0 }), func(empty bool) {
			if !empty {
				return
			}
			ui.Column().Style(style.Gap(2), style.Padding(4, 0), style.Margin(0, -rowPadX)).Children(func() {
				for _, st := range a.shelfStarters() {
					a.shelfStarterRow(m, e, st, off)
				}
			})
		})
		ui.Row().Style(style.Margin(6, 0, 0, 0)).Children(func() {
			full := live(func() bool { return off() || len(e.rules) >= shelfRuleLimit })
			var hov bool
			src := popSource{tint: tk.SurfaceSubtle, hovered: &hov}
			b := kitButton(m.ShelfRuleAdd(), kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Icon: iconPlus, DisabledFn: full, Pop: &src}).Key("shelf-rule-add")
			refs.addBtn = b
			b.OnHover(func(in bool) { hov = in })
			a.choiceMenuLive("shelf-rule-add", b, style.AnchorTopStart, m.ShelfRuleAdd(), src, func() []menuChoice {
				return a.shelfFieldChoices(m, e, nil, "shelf-rule-add")
			})
		})
	})
}

func (a *app) shelfStarterRow(m locales.Messages, e *shelfEditor, st shelfStarter, off func() bool) {
	tk := kitTokens()
	name := m.ShelfRuleStarter(st.kind)
	var parts []string
	for _, r := range st.rules {
		parts = append(parts, a.shelfRuleText(m, newShelfRuleRow(0, r)))
	}
	summary := strings.Join(parts, " · ")
	b := ui.ButtonBase().Key("shelf-start-"+st.kind).Label(name).Description(summary).Style(
		style.Gap(12), style.Align(style.Center), style.Padding(8, rowPadX), style.Radius(rowR), style.MinHeight(52), ui.Animate(&kitColorTransition))
	stateFill(b, style.Transparent, tk.SurfaceHover, tk.SurfacePressed)
	if tk.HighContrast {
		b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
	}
	b.Disabled(off).OnClick(act(func() {
		visible := b.Valid() && ui.Untrack(b.FocusVisible)
		a.startShelf(e, st)
		e.focus.visible = visible
	}))
	b.Children(func() {
		ui.Icon(shelfSVG(st.icon, false)).Style(style.Width(18), style.Height(18), style.NoShrink(true))
		rowText(name, summary, mutedTextColor(tk))
	})
}

func (a *app) shelfFieldChoices(m locales.Messages, e *shelfEditor, r *shelfRuleRow, from string) []menuChoice {
	var out []menuChoice
	for i, group := range shelfRuleFields {
		first := i > 0
		for _, field := range group {
			on := r != nil && shelfRuleField(r.rule.Field) == field
			if !on && !a.offersShelfRule(e.words, field) {
				continue
			}
			out = append(out, menuChoice{label: m.ShelfRuleField(field), gap: first, checkable: r != nil, on: on, do: func() { a.pickShelfRuleField(e, r, field, from) }})
			first = false
		}
	}
	return out
}

func (a *app) shelfRuleLine(m locales.Messages, e *shelfEditor, r *shelfRuleRow, off func() bool, refs *shelfFocusRefs) {
	line := ui.Row().Key(r.id).Style(style.Gap(4), style.Align(style.Center), style.MinHeight(shelfEditorSpacing(shelfRuleH, 36)), style.Margin(0, 0, 0, -shelfWordPadX),
		style.Enter(style.Opacity(0)), style.Exit(style.Opacity(0)), ui.Animate(&shelfRuleMove))
	line.Children(func() {
		ui.DynamicOn(live(r.known), func(known bool) {
			if !known {
				ui.Text(m.ShelfRuleUnknown()).Style(style.FontSize(fontBody), style.TextColor(kitTokens().InkMuted), style.Padding(0, shelfWordPadX))
				return
			}
			key := shelfRuleMenuKey(r, "field")
			a.shelfWord(key, m.ShelfRulePart("field"), live(func() string { return m.ShelfRuleField(shelfRuleField(r.rule.Field)) }), shelfWordField, off,
				func() []menuChoice { return a.shelfFieldChoices(m, e, r, key) })
			ui.DynamicOn(live(func() string { return shelfRuleField(r.rule.Field) }), func(field string) { a.shelfRuleRest(m, e, r, field, off) })
		})
		ui.Spacer()
		ui.Text(live(func() string { return e.shelfRuleCount(m, r) })).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkMuted),
			style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
		ui.DynamicOn(live(func() string { return a.shelfRuleText(m, *r) }), func(text string) {
			var rm ui.Element
			rm = kitIconButton(m.ShelfRuleRemove(text), iconClose, kitButtonOpts{Variant: btnGhost, Size: sizeSM, DisabledFn: off}).
				Key("remove").OnClick(act(func() {
				visible := rm.Valid() && ui.Untrack(rm.FocusVisible)
				e.removeRule(r)
				e.focus.visible = visible
			}))
			refs.removeBtns[r.id] = rm
			ui.OnCleanup(func() {
				if refs.removeBtns[r.id] == rm {
					delete(refs.removeBtns, r.id)
				}
			})
			if e.focus.seq != 0 && e.focus.seq != e.focus.applied && e.focus.kind == shelfFocusRule && slices.Contains(e.focus.rules, r.id) {
				rm.AutoFocus(e.focus.opts())
				e.focus.applied = e.focus.seq
			}
		})
	})
}

// shelfRuleRest draws a condition after its field: how it compares, and with what.
func (a *app) shelfRuleRest(m locales.Messages, e *shelfEditor, r *shelfRuleRow, field string, off func() bool) {
	if ops := shelfRuleOps(field); len(ops) > 0 {
		a.shelfWord(shelfRuleMenuKey(r, "op"), m.ShelfRulePart("op"), live(func() string { return shelfRuleOpText(m, r.rule.Field, r.rule.Op) }), shelfWordPlain, off, func() []menuChoice {
			var out []menuChoice
			for _, op := range ops {
				out = append(out, menuChoice{label: shelfRuleOpText(m, field, op), checkable: true, on: r.rule.Op == op, do: func() { r.rule.Op = op; e.edited() }})
			}
			return out
		})
	}
	if shelves.FieldKind(field) == shelves.RuleNumber {
		row, in := kitTextInput(&r.num, kitInputOpts{Size: sizeSM, Width: shelfNumW, Label: m.ShelfRuleNumber(m.ShelfRuleField(field)), DisabledFn: off,
			InvalidFn: live(func() bool { _, ok := r.value(); return !ok })})
		row.Style(style.Radius(shelfWordR), style.Height(shelfWordH))
		in.OnChange(act(e.edited)).OnSubmit(act(a.saveShelfEditor))
		in.OnKey(func(ev ui.KeyEvent) bool {
			step := int64(b2i(ev.Key == ui.KeyUp) - b2i(ev.Key == ui.KeyDown))
			if v, ok := r.value(); ok && step != 0 && ev.Mods == 0 {
				r.num = strconv.FormatInt(min(max(v.Number+step, 0), shelfRuleNumberMax), 10)
				e.edited()
				touch()
				return true
			}
			return false
		})
		shelfPlainWord(live(func() string { return shelfRuleUnit(m, *r) }))
		return
	}
	if field == shelves.FieldNSFW {
		shelfPlainWord(func() string { return a.shelfRuleValue(m, r.rule) })
		return
	}
	key := shelfRuleMenuKey(r, "value")
	a.shelfWord(key, m.ShelfRulePart("value"), live(func() string {
		if v := a.shelfRuleValue(m, r.rule); v != "" {
			return v
		}
		return m.ShelfRuleChoose()
	}), shelfWordValue, off, func() []menuChoice {
		query := ""
		if menu := a.menus[key]; menu != nil {
			query = menu.query
		}
		var out []menuChoice
		for _, o := range a.shelfRuleOptions(e.words, r.rule, query) {
			on := sameShelfRuleValue(o, r.rule) && (field != shelves.FieldStarted || o.Op == r.rule.Op)
			out = append(out, menuChoice{label: a.shelfRuleValue(m, o), checkable: true, on: on, do: func() { r.rule = o; e.edited() }})
		}
		return out
	})
}

type shelfWordKind uint8

const (
	shelfWordPlain shelfWordKind = iota
	shelfWordField
	shelfWordValue
)

func shelfPlainWord(text func() string) {
	ui.Text(text).Style(style.FontSize(fontBody), style.SingleLine(true), style.NoShrink(true), style.Padding(0, shelfTextPadX), ui.Animate(&shelfWordFlow))
}

// shelfWord is a word of a condition that opens a menu to change it. A fill
// marks what it compares with, and a dotted line the other words.
func (a *app) shelfWord(key, label string, text func() string, kind shelfWordKind, off func() bool, items func() []menuChoice) {
	m := locales.In(ui.Current().Locale())
	tk := kitTokens()
	fill := style.Transparent
	if kind == shelfWordValue {
		fill = tk.SurfaceSubtle
	}
	hov := false
	b := ui.ButtonBase().Key(key).Label(func() string { return m.SettingsPickerAria(label, text()) }).Disabled(off).Style(
		style.Height(shelfWordH), style.Padding(0, shelfWordPadX), style.Radius(shelfWordR), style.Align(style.Center), style.MinWidth(0), style.MaxWidth(shelfWordMaxW),
		style.Background(fill), style.Hover(style.Background(tk.SurfaceHover)), ui.Animate(&shelfWordFlow))
	if tk.HighContrast {
		if kind == shelfWordValue {
			b.Style(style.BorderWidth(1), style.BorderColor(tk.Border))
		} else {
			// Reserve a 1 DIP border on transparent words so hover border swaps do not shift inline phrasing.
			b.Style(style.BorderWidth(1), style.BorderColor(style.Transparent), style.Hover(style.BorderColor(tk.Border)))
		}
	}
	b.OnHover(func(in bool) { hov = in })
	word := func() {
		if kind != shelfWordValue {
			// Below the text: an underline would cut through Chinese characters.
			ui.Box().IgnoreInput(true).Style(style.Position(style.Absolute), style.Left(shelfWordPadX), style.Right(shelfWordPadX), style.Bottom(3), style.Height(shelfDotR*2)).
				Draw(func(p *ui.Painter, r ui.Rect) {
					n := max(2, int(r.W/4))
					for i := range n {
						x := r.X + shelfDotR + (r.W-2*shelfDotR)*float32(i)/float32(n-1)
						p.Fill(ui.Rect{X: x - shelfDotR, Y: r.Y, W: 2 * shelfDotR, H: 2 * shelfDotR}, tk.InkMuted, shelfDotR)
					}
				})
		}
		t := ui.Text(text).Style(style.FontSize(fontBody), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		if kind != shelfWordPlain {
			t.Style(style.FontWeight(600))
		}
	}
	b.Children(word)
	glyph := func() {
		ui.Row().Style(style.Width(glyphWidth(b)), style.Padding(0, shelfWordPadX), style.Align(style.Center)).Children(word)
	}
	a.choiceMenuLive(key, b, style.AnchorTopStart, label, popSource{tint: fill, hovered: &hov, glyph: glyph}, items)
}

type shelfEditorNote struct {
	text       string
	bad, undo  bool
	asks, wait bool
}

func (a *app) shelfEditorNote(m locales.Messages, e *shelfEditor) shelfEditorNote {
	_, complete := e.values()
	switch {
	case e.ask:
		kind := "edit"
		if e.id == 0 {
			kind = "new"
		}
		return shelfEditorNote{text: m.ShelfEditDiscard(kind), asks: true}
	case e.busy:
		return shelfEditorNote{wait: true}
	case e.problem != nil:
		return shelfEditorNote{text: e.problem(m), bad: true}
	case e.removed != nil:
		return shelfEditorNote{text: m.ShelfRuleRemoved(a.shelfRuleText(m, *e.removed)), undo: true}
	case !complete:
		return shelfEditorNote{text: m.ShelfRulesUnfinished()}
	}
	return shelfEditorNote{}
}

func (a *app) shelfEditorFooter(m locales.Messages, e *shelfEditor, refs *shelfFocusRefs) {
	c := ui.Current()
	tk := kitTokens()
	ui.DynamicOn(live(func() bool { return e.ask }), func(ask bool) {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(4, shelfEditorPad, 0, shelfEditorPad), style.MinHeight(36), style.NoShrink(true)).Children(func() {
			ui.DynamicOn(live(func() shelfEditorNote { return a.shelfEditorNote(m, e) }), func(n shelfEditorNote) {
				ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
					if n.wait {
						spinner()
						return
					}
					t := ui.Text(n.text).Style(style.FontSize(fontBody), style.MinWidth(0), style.Shrink(1))
					switch {
					case n.bad:
						t.Style(style.TextColor(errText(ui.Untrack(c.Theme))))
					case !n.asks:
						t.Style(mutedTextStyle(tk))
					}
					if n.undo {
						t.Style(style.SingleLine(true))
						var undo ui.Element
						undo = kitButton(m.SettingsActionUndo(), kitButtonOpts{Variant: btnLink, Size: sizeSM}).Key("shelf-rule-undo").Style(style.NoShrink(true)).OnClick(act(func() {
							visible := undo.Valid() && ui.Untrack(undo.FocusVisible)
							e.undoRemove()
							e.focus.visible = visible
						}))
						refs.undoBtn = undo
						refs.undoNote = n
						ui.OnCleanup(func() {
							if refs.undoBtn == undo {
								refs.undoBtn = ui.Element{}
								refs.undoNote = shelfEditorNote{}
							}
						})
						if e.focus.seq != 0 && e.focus.seq != e.focus.applied && e.focus.kind == shelfFocusUndo {
							undo.AutoFocus(e.focus.opts())
							e.focus.applied = e.focus.seq
						}
					}
				})
			})
			if ask {
				quietButton(m.ShelfEditKeep(), sizeMD).Key("shelf-editor-keep").OnClick(act(func() { e.ask = false })).AutoFocus()
				onConfirmClick(kitButton(m.ShelfEditDrop(), kitButtonOpts{Variant: btnDanger, Size: sizeMD}).Key("shelf-editor-drop"), act(func() { e.open = false }))
				return
			}
			quietButton(m.CommonCancel(), sizeMD).Key("shelf-editor-cancel").OnClick(act(func() { a.closeShelfEditor() }))
			kitButton("", kitButtonOpts{Variant: btnPrimary, Size: sizeMD, QuietOff: true, DisabledFn: live(a.shelfEditorOff), Text: live(func() string {
				if e.id == 0 {
					return m.SettingsCategoryCreate()
				}
				return m.SettingsActionSave()
			})}).Key("shelf-editor-save").Style(style.Padding(0, 18)).OnClick(act(a.saveShelfEditor))
		})
	})
}

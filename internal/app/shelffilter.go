package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// filterShelf is a library filter as the conditions of a smart shelf. left
// names what these cannot express, and shows in the dialog.
type filterShelf struct {
	match string
	rules []backend.SmartShelfRule
	left  []catalogError
}

// filterShelf turns a filter on the shelf in view into conditions. A smart
// shelf meets either all or any of its conditions, so alternatives, such as two
// sources, fit only when there is nothing else.
func (a *app) filterShelf(f shelfFilter) filterShelf {
	type choice struct {
		name  catalogError
		rules []backend.SmartShelfRule
	}
	var (
		out     = filterShelf{match: shelves.MatchAll}
		choices []choice
	)
	all := func(name catalogError, rules ...backend.SmartShelfRule) {
		next := slices.Clone(out.rules)
		for _, r := range rules {
			if !slices.Contains(next, r) {
				next = append(next, r)
			}
		}
		if len(next) > shelfRuleLimit {
			out.left = append(out.left, name)
			return
		}
		out.rules = next
	}
	anyOf := func(name catalogError, rules []backend.SmartShelfRule) {
		switch len(rules) {
		case 0:
			out.left = append(out.left, name)
		case 1:
			all(name, rules...)
		default:
			choices = append(choices, choice{name, rules})
		}
	}
	op := func(t tri) string {
		if t == triExclude {
			return shelves.OpIsNot
		}
		return shelves.OpIs
	}

	if key := a.shelf.key; key != allShelves {
		b, _ := a.bookshelf(key)
		if key.kind == shelfSmart {
			stored, _ := a.storedSmartShelf(key.id)
			if len(stored.Included)+len(stored.Excluded) > 0 {
				out.left = append(out.left, func(m locales.Messages) string { return m.ShelfFilterByHand(b.label(m)) })
			}
			if stored.Match == shelves.MatchAny {
				anyOf(b.label, stored.Rules)
			} else {
				all(b.label, stored.Rules...)
			}
		} else if rules := shelfRulesOn(b, shelves.OpIs); len(rules) > 0 && key != a.defaultShelf() {
			anyOf(b.label, rules)
		} else {
			out.left = append(out.left, a.shelfViewName)
		}
	}
	started := backend.SmartShelfRule{Field: shelves.FieldStarted, Op: shelves.OpIs}
	switch f.read {
	case 1:
		all(locales.Messages.LibraryFilterReadingProgress, backend.SmartShelfRule{Field: shelves.FieldStarted, Op: shelves.OpIsNot})
	case 2:
		all(locales.Messages.LibraryFilterReadingProgress, started, backend.SmartShelfRule{Field: shelves.FieldUnread, Op: shelves.OpGte, Number: 1})
	case 3:
		all(locales.Messages.LibraryFilterReadingProgress, started, backend.SmartShelfRule{Field: shelves.FieldUnread, Op: shelves.OpEq})
	}
	if f.done != triAny {
		out.left = append(out.left, func(m locales.Messages) string { return m.ShelfFilterCompleted(op(f.done)) })
	}
	switch f.dl {
	case triOnly:
		all(locales.Messages.LibraryFilterDownloaded, backend.SmartShelfRule{Field: shelves.FieldDownloaded, Op: shelves.OpGte, Number: 1})
	case triExclude:
		all(locales.Messages.LibraryFilterDownloaded, backend.SmartShelfRule{Field: shelves.FieldDownloaded, Op: shelves.OpEq})
	}
	if f.shelved != triAny {
		b, _ := a.bookshelf(shelfKey{kind: shelfDiscarded})
		if rules := shelfRulesOn(b, op(f.shelved)); f.shelved == triExclude && len(rules) > 0 {
			all(locales.Messages.LibraryFilterShelved, rules...)
		} else {
			anyOf(locales.Messages.LibraryFilterShelved, rules)
		}
	}
	if f.nsfw != triAny {
		all(locales.Messages.LibraryFilterNSFW, backend.SmartShelfRule{Field: shelves.FieldNSFW, Op: op(f.nsfw)})
	}

	var picked, dropped []string
	for name, pick := range f.tagPicks() {
		if pick == 1 {
			picked = append(picked, name)
		} else {
			dropped = append(dropped, name)
		}
	}
	slices.SortFunc(picked, naturalCompare)
	slices.SortFunc(dropped, naturalCompare)
	if len(picked)+len(dropped) > 0 {
		words := a.shelfRuleWords()
		for _, name := range dropped {
			rules := filterTagRules(words, name)
			for i := range rules {
				rules[i].Op = shelves.OpIsNot
			}
			all(func(locales.Messages) string { return "-" + name }, rules...) // As the panel marks it.
		}
		if len(picked) > 0 {
			var rules []backend.SmartShelfRule
			for _, name := range picked {
				rules = append(rules, filterTagRules(words, name)...)
			}
			anyOf(eitherName(picked), rules)
		}
	}
	if f.sources != "" {
		var names []string
		var rules []backend.SmartShelfRule
		for id := range strings.SplitSeq(f.sources, ",") {
			n, _ := strconv.ParseInt(id, 10, 64)
			r := backend.SmartShelfRule{Field: shelves.FieldSource, Op: shelves.OpIs, Number: n}
			names = append(names, a.shelfRuleValue(a.messages(), r))
			if n > 0 {
				rules = append(rules, r)
			}
		}
		anyOf(eitherName(names), rules)
	}

	if len(choices) == 1 && len(out.rules) == 0 && len(choices[0].rules) <= shelfRuleLimit {
		out.match, out.rules = shelves.MatchAny, slices.Clone(choices[0].rules)
		return out
	}
	for _, c := range choices {
		out.left = append(out.left, c.name)
	}
	return out
}

// shelfRulesOn returns the conditions for being on a manual shelf, or off it.
// Older clients can leave several categories behind the discarded shelf.
func shelfRulesOn(b bookshelf, op string) []backend.SmartShelfRule {
	r, ok := shelfRuleOn(b)
	if !ok {
		return nil
	}
	r.Op = op
	out := []backend.SmartShelfRule{r}
	if r.Field == shelves.FieldCategory {
		for _, id := range b.categories[1:] {
			r.Number = int64(id)
			out = append(out, r)
		}
	}
	return out
}

// filterTagRules returns the conditions that cover a tag of the filter panel.
// It lists sources' tags and the user's own together, and spellings as one.
func filterTagRules(words shelfRuleWords, name string) []backend.SmartShelfRule {
	var out []backend.SmartShelfRule
	for _, field := range []string{shelves.FieldGenre, shelves.FieldTag} {
		for _, r := range words[field] {
			if strings.EqualFold(marks.CanonicalTag(r.Text), name) {
				r.Op = shelves.OpIs
				out = append(out, r)
			}
		}
	}
	if len(out) == 0 { // No work has it any more.
		out = append(out, backend.SmartShelfRule{Field: shelves.FieldTag, Op: shelves.OpIs, Text: name})
	}
	return out
}

func eitherName(names []string) catalogError {
	return func(m locales.Messages) string {
		out := names[0]
		for _, name := range names[1:] {
			out = m.ShelfFilterEither(out, name)
		}
		return out
	}
}

// savesFilter reports whether the server can store the filter as a smart shelf.
// Reading the shelves again, as after any change on the server, does not take that away.
func (a *app) savesFilter() bool {
	s := a.smartShelves
	return a.managesShelves() && s != nil && s.supported && (s.state == smartShelvesReady || s.state == smartShelvesEmpty || s.state == smartShelvesLoading && s.rev != 0)
}

// saveFilterAsShelf applies the filter and opens a new smart shelf with its conditions.
func (a *app) saveFilterAsShelf(f shelfFilter) {
	if !a.savesFilter() || a.smartShelves.saving {
		return
	}
	a.applyFilter(f)
	from := a.filterShelf(f)
	e := a.newShelfEditor()
	e.library, e.left = true, from.left
	e.match, e.baseMatch = from.match, from.match
	e.setRules(from.rules)
	e.baseRules = slices.Clone(from.rules)
	a.shelfEditor = e
}

func (a *app) applyFilter(f shelfFilter) {
	a.shelf.filter = f
	a.filterOpen = false
	if a.filterFromIsland {
		a.filterFromIsland = false
		a.filterMotion = popMotion{}
	}
	a.shelfScrollTop()
}

// madeShelf is a shelf saved from the filter, and the view it was saved from.
type madeShelf struct {
	id     int64
	from   shelfKey
	filter shelfFilter
}

// showMadeShelf turns the library from the filter to the shelf made from it,
// once its works are known, so the view never passes through an empty shelf. It
// leaves the view alone when the user has moved on.
func (a *app) showMadeShelf() {
	s := a.smartShelves
	made := s.made
	if made.id == 0 || s.outdated[made.id] {
		return
	}
	s.made = madeShelf{}
	key := shelfKey{shelfSmart, made.id}
	if _, ok := a.bookshelf(key); !ok || a.section != sectionLib || a.shownDetail() != nil || a.picking || a.shelf.key != made.from || a.shelf.filter != made.filter {
		return
	}
	a.shelf.filter = shelfFilter{}
	a.selectShelf(key)
}

// filterSaveRow is the action at the end of the filter panel's first level.
func (a *app) filterSaveRow(m locales.Messages, d *shelfFilter) {
	ui.Show(live(a.savesFilter), func() {
		off := live(func() bool { return *d == (shelfFilter{}) || a.smartShelves == nil || a.smartShelves.saving })
		b, _ := filterRowBase("save-shelf", m.ShelfFilterSave)
		b.Disabled(off).OnClick(act(func() { a.saveFilterAsShelf(*d) }))
		b.Style(style.Opacity(func() float32 {
			if off() {
				return 0.58
			}
			return 1
		}))
		b.Children(func() {
			ui.Text(m.ShelfFilterSave()).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			ui.Icon(iconPlus).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.Opacity(0.5))
		})
	})
}

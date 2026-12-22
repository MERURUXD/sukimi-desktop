package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

const (
	shelfRuleLimit     = 32 // Rules the server accepts in one shelf.
	shelfRuleNumberMax = 1_000_000
	shelfRuleChoices   = 100 // Longer lists show the most used values and search the rest.
)

// ruleShelf stands for every field that names a manual shelf. The favorites
// and Read Later have a field each, the others share the category field.
const ruleShelf = shelves.FieldCategory

// shelfRuleFields lists the conditions the editor offers. estimatedMinutes is
// left out: nothing supplies the durations yet, so no work would ever match.
var shelfRuleFields = [][]string{
	{shelves.FieldStarted, shelves.FieldUnread, shelves.FieldLastReadDays},
	{shelves.FieldUpdatedDays, shelves.FieldGenre, shelves.FieldTag, shelves.FieldAuthor, shelves.FieldSource, shelves.FieldNSFW},
	{ruleShelf, shelves.FieldDownloaded, shelves.FieldDownloadedUnread},
}

// shelfRuleRow is a condition being edited.
type shelfRuleRow struct {
	id   int
	rule backend.SmartShelfRule
	num  string // The number as typed.
}

func newShelfRuleRow(id int, r backend.SmartShelfRule) shelfRuleRow {
	row := shelfRuleRow{id: id, rule: r}
	if shelves.FieldKind(r.Field) == shelves.RuleNumber {
		row.num = strconv.FormatInt(r.Number, 10)
	}
	return row
}

// defaultShelfRule starts a condition. Those that name something have no value yet.
func defaultShelfRule(field string) backend.SmartShelfRule {
	r := backend.SmartShelfRule{Field: field, Op: shelves.OpIs}
	switch field {
	case shelves.FieldUnread, shelves.FieldDownloadedUnread:
		r.Op, r.Number = shelves.OpGte, 5
	case shelves.FieldDownloaded:
		r.Op, r.Number = shelves.OpGte, 1
	case shelves.FieldLastReadDays:
		r.Op, r.Number = shelves.OpLte, 30
	case shelves.FieldUpdatedDays:
		r.Op, r.Number = shelves.OpLte, 7
	}
	return r
}

// value returns the condition to save, and whether it is complete.
func (r shelfRuleRow) value() (backend.SmartShelfRule, bool) {
	rule := r.rule
	if shelves.FieldKind(rule.Field) == shelves.RuleNumber {
		n, err := strconv.ParseInt(strings.TrimSpace(r.num), 10, 64)
		if err != nil || n < 0 || n > shelfRuleNumberMax {
			return rule, false
		}
		rule.Number = n
	}
	return rule, shelves.ValidateRule(rule) == nil
}

// known reports whether this version can word the condition. Others are kept as they are.
func (r shelfRuleRow) known() bool {
	return shelves.IsKnownOpForField(r.rule.Field, r.rule.Op)
}

// shelfRuleField returns the field as the user sees it, with one for all manual shelves.
func shelfRuleField(field string) string {
	if field == shelves.FieldFavorite || field == shelves.FieldLater {
		return ruleShelf
	}
	return field
}

func shelfRuleOps(field string) []string {
	switch field {
	case shelves.FieldStarted:
		return nil // Its value says it all.
	case shelves.FieldLastReadDays, shelves.FieldUpdatedDays:
		return []string{shelves.OpLte, shelves.OpGte, shelves.OpEq}
	}
	if shelves.FieldKind(field) == shelves.RuleNumber {
		return []string{shelves.OpGte, shelves.OpLte, shelves.OpEq}
	}
	return []string{shelves.OpIs, shelves.OpIsNot}
}

func shelfRuleOpText(m locales.Messages, field, op string) string {
	switch shelfRuleField(field) {
	case ruleShelf:
		return m.ShelfRuleIn(op)
	case shelves.FieldGenre, shelves.FieldTag:
		return m.ShelfRuleHas(op)
	case shelves.FieldLastReadDays, shelves.FieldUpdatedDays:
		return m.ShelfRuleDays(op)
	}
	if shelves.FieldKind(field) == shelves.RuleNumber {
		return m.ShelfRuleCompare(op)
	}
	return m.ShelfRuleIs(op)
}

// shelfRuleUnit is the word after a number.
func shelfRuleUnit(m locales.Messages, r shelfRuleRow) string {
	v, _ := r.value()
	switch r.rule.Field {
	case shelves.FieldLastReadDays, shelves.FieldUpdatedDays:
		return m.ShelfRuleDaysUnit(r.rule.Op, int(v.Number))
	case shelves.FieldEstimatedMinutes:
		return m.ShelfRuleMinutes(int(v.Number))
	}
	return m.ShelfRuleChapters(int(v.Number))
}

// shelfRuleValue names what a condition compares with. It is empty when nothing is chosen.
func (a *app) shelfRuleValue(m locales.Messages, r backend.SmartShelfRule) string {
	switch r.Field {
	case shelves.FieldStarted:
		return m.ShelfRuleStarted(r.Op)
	case shelves.FieldNSFW:
		return "NSFW"
	case shelves.FieldGenre, shelves.FieldTag, shelves.FieldAuthor:
		return r.Text
	case shelves.FieldSource:
		if r.Number == 0 {
			return ""
		}
		id := strconv.FormatInt(r.Number, 10)
		for _, w := range a.mangas {
			if w.source == id && w.sourceName != "" {
				return w.sourceName
			}
		}
		return m.ShelfRuleGoneSource()
	case shelves.FieldCategory, shelves.FieldFavorite, shelves.FieldLater:
		if r.Field == shelves.FieldCategory && r.Number == 0 {
			return ""
		}
		for _, b := range a.shelfGroup(false) {
			same, ok := shelfRuleOn(b)
			if ok && same.Field == r.Field && (same.Number == r.Number || slices.Contains(b.categories, int(r.Number))) {
				return b.label(m)
			}
		}
		return m.ShelfRuleGoneShelf()
	}
	return ""
}

// shelfRuleOn returns the condition for being on a manual shelf.
func shelfRuleOn(b bookshelf) (backend.SmartShelfRule, bool) {
	r := backend.SmartShelfRule{Op: shelves.OpIs}
	switch b.key.kind {
	case shelfFavorite:
		r.Field = shelves.FieldFavorite
	case shelfLater:
		r.Field = shelves.FieldLater
	default:
		if len(b.categories) == 0 {
			return r, false
		}
		r.Field, r.Number = shelves.FieldCategory, int64(b.categories[0])
	}
	return r, true
}

// shelfRuleText words a whole condition, as when it was removed.
func (a *app) shelfRuleText(m locales.Messages, r shelfRuleRow) string {
	if !r.known() {
		return m.ShelfRuleUnknown()
	}
	field := shelfRuleField(r.rule.Field)
	words := []string{m.ShelfRuleField(field)}
	if len(shelfRuleOps(field)) > 0 {
		words = append(words, shelfRuleOpText(m, field, r.rule.Op))
	}
	if shelves.FieldKind(field) == shelves.RuleNumber {
		words = append(words, r.num, shelfRuleUnit(m, r))
	} else {
		words = append(words, cmp.Or(a.shelfRuleValue(m, r.rule), m.ShelfRuleChoose()))
	}
	return strings.Join(words, " ")
}

// shelfRuleWords holds the values the library has for each field that names
// something, the most used first. Numbers identify sources.
type shelfRuleWords map[string][]backend.SmartShelfRule

func (a *app) shelfRuleWords() shelfRuleWords {
	type word struct {
		rule  backend.SmartShelfRule
		name  string
		count int
	}
	found := map[string]map[string]*word{}
	add := func(field, key, name string, r backend.SmartShelfRule) {
		if found[field] == nil {
			found[field] = map[string]*word{}
		}
		w := found[field][key]
		if w == nil {
			r.Field = field
			w = &word{rule: r, name: name}
			found[field][key] = w
		}
		w.count++
	}
	text := func(field, s string) {
		if s = strings.TrimSpace(s); s != "" {
			add(field, strings.ToLower(s), s, backend.SmartShelfRule{Text: s}) // The server ignores case.
		}
	}
	for _, e := range a.managedTagEdits() {
		for _, t := range e.Add {
			text(shelves.FieldTag, t)
		}
	}
	for _, w := range a.mangas {
		text(shelves.FieldAuthor, w.writer)
		for _, g := range w.genre {
			text(shelves.FieldGenre, g)
		}
		if id, err := strconv.ParseInt(w.source, 10, 64); err == nil && id > 0 && w.sourceName != "" {
			add(shelves.FieldSource, w.source, w.sourceName, backend.SmartShelfRule{Number: id})
		}
	}
	out := shelfRuleWords{}
	for field, words := range found {
		list := make([]*word, 0, len(words))
		for _, w := range words {
			list = append(list, w)
		}
		slices.SortFunc(list, func(x, y *word) int {
			return cmp.Or(cmp.Compare(y.count, x.count), cmp.Compare(x.name, y.name))
		})
		for _, w := range list {
			out[field] = append(out[field], w.rule)
		}
	}
	return out
}

// offersShelfRule reports whether a condition on field would have something to choose.
func (a *app) offersShelfRule(words shelfRuleWords, field string) bool {
	switch shelves.FieldKind(field) {
	case shelves.RuleText:
		return len(words[field]) > 0
	case shelves.RuleID:
		return len(a.shelfRuleOptions(words, defaultShelfRule(field), "")) > 0
	}
	return true
}

// shelfRuleOptions lists the values a condition can take, with the current one always among them.
func (a *app) shelfRuleOptions(words shelfRuleWords, r backend.SmartShelfRule, query string) []backend.SmartShelfRule {
	var out []backend.SmartShelfRule
	switch shelfRuleField(r.Field) {
	case shelves.FieldStarted:
		return []backend.SmartShelfRule{{Field: r.Field, Op: shelves.OpIs}, {Field: r.Field, Op: shelves.OpIsNot}}
	case ruleShelf:
		for _, b := range a.shelfGroup(false) {
			if on, ok := shelfRuleOn(b); ok {
				on.Op = r.Op
				out = append(out, on)
			}
		}
	default:
		for _, w := range words[r.Field] {
			w.Op = r.Op
			out = append(out, w)
		}
	}
	if _, ok := (shelfRuleRow{rule: r}).value(); ok && !slices.ContainsFunc(out, func(o backend.SmartShelfRule) bool { return sameShelfRuleValue(o, r) }) {
		out = slices.Insert(out, 0, r)
	}
	if len(out) <= shelfRuleChoices {
		return out
	}
	if q := strings.ToLower(strings.TrimSpace(query)); q != "" {
		m := a.messages()
		out = slices.DeleteFunc(out, func(o backend.SmartShelfRule) bool {
			return !strings.Contains(strings.ToLower(a.shelfRuleValue(m, o)), q)
		})
	}
	return out[:min(len(out), shelfRuleChoices)]
}

func sameShelfRuleValue(a, b backend.SmartShelfRule) bool {
	return a.Field == b.Field && a.Number == b.Number && strings.EqualFold(a.Text, b.Text)
}

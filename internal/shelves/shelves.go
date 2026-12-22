// Package shelves provides pure domain validation, tri-state membership
// merging, and background auto-download classification over backend smart
// shelf types.
//
// It intentionally does not reimplement Shiki's server-side rule evaluator:
// server-evaluated Matched and Unknown sets remain authoritative for every
// server-side rule, and client-side evaluation only handles estimatedMinutes.
package shelves

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Smart shelf match modes.
const (
	MatchAll = "all"
	MatchAny = "any"
)

// Known smart shelf rule operators.
const (
	OpIs    = "is"
	OpIsNot = "isNot"
	OpEq    = "eq"
	OpGte   = "gte"
	OpLte   = "lte"
)

// Known smart shelf rule fields.
const (
	FieldStarted          = "started"
	FieldFavorite         = "favorite"
	FieldLater            = "later"
	FieldNSFW             = "nsfw"
	FieldCategory         = "category"
	FieldSource           = "source"
	FieldAuthor           = "author"
	FieldGenre            = "genre"
	FieldTag              = "tag"
	FieldUnread           = "unread"
	FieldDownloaded       = "downloaded"
	FieldDownloadedUnread = "downloadedUnread"
	FieldLastReadDays     = "lastReadDays"
	FieldUpdatedDays      = "updatedDays"
	FieldEstimatedMinutes = "estimatedMinutes"
)

// Known Shiki BackgroundBlock reasons. Unknown future reasons are preserved verbatim.
const (
	BlockNone              = ""
	BlockMissingCategory   = "missingCategory"
	BlockInvalidRule       = "invalidRule"
	BlockClientOnly        = "clientOnly"
	BlockDownloadDependent = "downloadDependent"
)

// Validation errors returned by ValidateDefinition, ValidateRule, and ValidateOrder.
var (
	ErrEmptyName        = errors.New("smart shelf name must not be empty")
	ErrNegativePosition = errors.New("smart shelf position must not be negative")
	ErrInvalidMatch     = errors.New("smart shelf match must be \"all\" or \"any\"")
	ErrEmptyRules       = errors.New("smart shelf must contain at least one rule")
	ErrEmptyField       = errors.New("smart shelf rule field must not be empty")
	ErrEmptyOp          = errors.New("smart shelf rule operator must not be empty")
	ErrInvalidOp        = errors.New("smart shelf rule operator is invalid for field")
	ErrSourceIDInText   = errors.New("smart shelf \"source\" rule ID must be a positive int64 in Number, not Text")
	ErrInvalidID        = errors.New("smart shelf ID rule requires a positive Number")
	ErrEmptyText        = errors.New("smart shelf text rule requires non-empty Text")
	ErrNegativeNumber   = errors.New("smart shelf numeric rule requires a non-negative Number")
	ErrInvalidOrder     = errors.New("smart shelf reorder items are invalid")
)

// RuleError identifies which rule failed validation in a SmartShelfDefinition.
type RuleError struct {
	Index int
	Field string
	Op    string
	Err   error
}

func (e *RuleError) Error() string {
	return fmt.Sprintf("smart shelf rule %d (%q %q): %v", e.Index, e.Field, e.Op, e.Err)
}

func (e *RuleError) Unwrap() error { return e.Err }

// RuleKind categorizes known smart shelf rule fields.
type RuleKind int

const (
	RuleUnknown RuleKind = iota
	RuleBool
	RuleID
	RuleText
	RuleNumber
)

// FieldKind returns the value kind for a known rule field, or RuleUnknown for
// unrecognized future fields.
func FieldKind(field string) RuleKind {
	switch field {
	case FieldStarted, FieldFavorite, FieldLater, FieldNSFW:
		return RuleBool
	case FieldCategory, FieldSource:
		return RuleID
	case FieldAuthor, FieldGenre, FieldTag:
		return RuleText
	case FieldUnread, FieldDownloaded, FieldDownloadedUnread,
		FieldLastReadDays, FieldUpdatedDays, FieldEstimatedMinutes:
		return RuleNumber
	default:
		return RuleUnknown
	}
}

// IsKnownField reports whether field is one of the fields understood by this client.
func IsKnownField(field string) bool { return FieldKind(field) != RuleUnknown }

// IsKnownOpForField reports whether op is valid for a known field.
func IsKnownOpForField(field, op string) bool {
	switch FieldKind(field) {
	case RuleBool, RuleID, RuleText:
		return op == OpIs || op == OpIsNot
	case RuleNumber:
		return op == OpEq || op == OpGte || op == OpLte
	default:
		return false
	}
}

// IsClientOnlyField reports whether field must be evaluated on the client.
func IsClientOnlyField(field string) bool { return field == FieldEstimatedMinutes }

// IsDownloadDependentField reports whether field depends on server download state.
func IsDownloadDependentField(field string) bool {
	return field == FieldDownloaded || field == FieldDownloadedUnread
}

// HasClientOnlyRule reports whether rules contains a client-only field.
func HasClientOnlyRule(rules []backend.SmartShelfRule) bool {
	return slices.ContainsFunc(rules, func(r backend.SmartShelfRule) bool {
		return IsClientOnlyField(r.Field)
	})
}

// HasDownloadDependentRule reports whether rules contains a download-dependent field.
func HasDownloadDependentRule(rules []backend.SmartShelfRule) bool {
	return slices.ContainsFunc(rules, func(r backend.SmartShelfRule) bool {
		return IsDownloadDependentField(r.Field)
	})
}

// HasUnknownRule reports whether rules contains any unknown future Field or any
// unknown future Op on a known Field.
func HasUnknownRule(rules []backend.SmartShelfRule) bool {
	return slices.ContainsFunc(rules, func(r backend.SmartShelfRule) bool {
		return !IsKnownField(r.Field) || !IsKnownOpForField(r.Field, r.Op)
	})
}

// IsKnownBackgroundBlock reports whether block is empty or a recognized Shiki
// BackgroundBlock reason.
func IsKnownBackgroundBlock(block string) bool {
	switch block {
	case BlockNone, BlockMissingCategory, BlockInvalidRule, BlockClientOnly, BlockDownloadDependent:
		return true
	default:
		return false
	}
}

// ValidateRule validates one smart shelf rule.
//
// Known fields must pair with their valid operators and value constraints.
// In particular, "source" IDs must be passed as a positive int64 in Number,
// never as a string in Text. Unknown future fields (with non-empty Field and
// Op) are accepted verbatim without rejecting or dropping them.
func ValidateRule(r backend.SmartShelfRule) error {
	if strings.TrimSpace(r.Field) == "" {
		return ErrEmptyField
	}
	if strings.TrimSpace(r.Op) == "" {
		return ErrEmptyOp
	}
	switch FieldKind(r.Field) {
	case RuleUnknown:
		// Preserve unrecognized future fields verbatim.
		return nil
	case RuleBool:
		if !IsKnownOpForField(r.Field, r.Op) {
			return ErrInvalidOp
		}
		return nil
	case RuleID:
		if !IsKnownOpForField(r.Field, r.Op) {
			return ErrInvalidOp
		}
		if r.Field == FieldSource && strings.TrimSpace(r.Text) != "" {
			return ErrSourceIDInText
		}
		if r.Number <= 0 {
			return ErrInvalidID
		}
		return nil
	case RuleText:
		if !IsKnownOpForField(r.Field, r.Op) {
			return ErrInvalidOp
		}
		if strings.TrimSpace(r.Text) == "" {
			return ErrEmptyText
		}
		return nil
	case RuleNumber:
		if !IsKnownOpForField(r.Field, r.Op) {
			return ErrInvalidOp
		}
		if r.Number < 0 {
			return ErrNegativeNumber
		}
		return nil
	default:
		return nil
	}
}

// ValidateDefinition validates a complete SmartShelfDefinition before sending
// a create or update request. Unknown future rules are preserved verbatim.
func ValidateDefinition(def backend.SmartShelfDefinition) error {
	if strings.TrimSpace(def.Name) == "" {
		return ErrEmptyName
	}
	if def.Position < 0 {
		return ErrNegativePosition
	}
	if def.Match != MatchAll && def.Match != MatchAny {
		return ErrInvalidMatch
	}
	if len(def.Rules) == 0 {
		return ErrEmptyRules
	}
	for i, r := range def.Rules {
		if err := ValidateRule(r); err != nil {
			return &RuleError{Index: i, Field: r.Field, Op: r.Op, Err: err}
		}
	}
	return nil
}

// ValidateOrder validates inputs for ReorderSmartShelves. An empty slice is
// valid and represents a no-op.
func ValidateOrder(items []backend.SmartShelfOrder) error {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[int64]struct{}, len(items))
	for _, item := range items {
		if item.ID <= 0 || item.Revision <= 0 || item.Position < 0 {
			return ErrInvalidOrder
		}
		if _, dup := seen[item.ID]; dup {
			return ErrInvalidOrder
		}
		seen[item.ID] = struct{}{}
	}
	return nil
}

// CloneDefinition returns a deep copy of def preserving all fields verbatim.
func CloneDefinition(def backend.SmartShelfDefinition) backend.SmartShelfDefinition {
	def.Rules = slices.Clone(def.Rules)
	def.Policy = maps.Clone(def.Policy)
	return def
}

// CloneShelf returns a deep copy of s preserving all fields verbatim.
func CloneShelf(s backend.SmartShelf) backend.SmartShelf {
	s.SmartShelfDefinition = CloneDefinition(s.SmartShelfDefinition)
	return s
}

// CloneResult returns a deep copy of r preserving all fields verbatim.
func CloneResult(r backend.SmartShelfResult) backend.SmartShelfResult {
	r.SmartShelf = CloneShelf(r.SmartShelf)
	r.Matched = slices.Clone(r.Matched)
	r.Unknown = slices.Clone(r.Unknown)
	r.Included = slices.Clone(r.Included)
	r.Excluded = slices.Clone(r.Excluded)
	return r
}

// BlocksAutoDownload reports whether the server marked this shelf as blocked
// from automatic background downloads. Any nonempty BackgroundBlock (including
// unknown future reasons) blocks the entire shelf, even for "any" shelves.
func BlocksAutoDownload(s backend.SmartShelf) bool {
	return s.BackgroundBlock != ""
}

// AutoDownloadBlockReason returns s.BackgroundBlock verbatim when non-empty.
// When the server left BackgroundBlock empty, it also checks for client-only
// and download-dependent rules so callers fail closed.
func AutoDownloadBlockReason(s backend.SmartShelf) string {
	if s.BackgroundBlock != "" {
		return s.BackgroundBlock
	}
	if HasClientOnlyRule(s.Rules) {
		return BlockClientOnly
	}
	if HasDownloadDependentRule(s.Rules) {
		return BlockDownloadDependent
	}
	return BlockNone
}

// SafeForAutoDownload reports whether s can safely be selected for
// backend.DownloadScope.ShelfID.
func SafeForAutoDownload(s backend.SmartShelf) bool {
	return s.ID > 0 && AutoDownloadBlockReason(s) == BlockNone
}

// TriState represents tri-state rule evaluation where unknown observations
// never collapse to false or zero.
type TriState int

const (
	MatchUnknown TriState = iota
	MatchYes
	MatchNo
)

func (s TriState) String() string {
	switch s {
	case MatchYes:
		return "yes"
	case MatchNo:
		return "no"
	default:
		return "unknown"
	}
}

// CombineMatch combines rule outcomes using smart shelf tri-state semantics:
//   - "all": any MatchNo -> MatchNo; else any MatchUnknown -> MatchUnknown; else MatchYes.
//   - "any": any MatchYes -> MatchYes; else any MatchUnknown -> MatchUnknown; else MatchNo.
//
// Empty input or an unrecognized match mode fails closed to MatchUnknown.
func CombineMatch(match string, states ...TriState) TriState {
	if len(states) == 0 {
		return MatchUnknown
	}
	switch match {
	case MatchAll:
		hasUnknown := false
		for _, st := range states {
			switch st {
			case MatchNo:
				return MatchNo
			case MatchUnknown:
				hasUnknown = true
			case MatchYes:
			default:
				hasUnknown = true
			}
		}
		if hasUnknown {
			return MatchUnknown
		}
		return MatchYes
	case MatchAny:
		hasUnknown := false
		for _, st := range states {
			switch st {
			case MatchYes:
				return MatchYes
			case MatchUnknown:
				hasUnknown = true
			case MatchNo:
			default:
				hasUnknown = true
			}
		}
		if hasUnknown {
			return MatchUnknown
		}
		return MatchNo
	default:
		return MatchUnknown
	}
}

// WorkDurationFunc resolves a primary manga ID to an estimated remaining
// reading duration. Returning ok == false indicates unknown duration and must
// never be treated as zero minutes.
type WorkDurationFunc func(primaryMangaID int) (time.Duration, bool)

// UnknownWorkDuration is the default WorkDurationFunc when no reading-speed
// estimate is wired yet.
func UnknownWorkDuration(int) (time.Duration, bool) { return 0, false }

// EvalEstimatedMinutes evaluates one estimatedMinutes rule against a work's
// estimated reading duration.
//
// Rounding contract (matches #374 readspeed.EstimatedMinutes / rsDuration):
// exact 0 yields 0 minutes; any positive duration rounds to the nearest whole
// minute with a minimum of 1 (max(1, int64(math.Round(dur.Minutes())))), so
// 30s -> 1m, 10m20s -> 10m, and 10m30s -> 11m.
//
// Strict invariant: unknown duration (ok == false), negative duration, negative
// threshold, or unrecognized operator always returns MatchUnknown — never 0.
func EvalEstimatedMinutes(rule backend.SmartShelfRule, dur time.Duration, ok bool) TriState {
	if !ok || dur < 0 || rule.Field != FieldEstimatedMinutes || rule.Number < 0 {
		return MatchUnknown
	}
	mins := estimatedMinutesOf(dur)
	switch rule.Op {
	case OpEq:
		if mins == rule.Number {
			return MatchYes
		}
		return MatchNo
	case OpGte:
		if mins >= rule.Number {
			return MatchYes
		}
		return MatchNo
	case OpLte:
		if mins <= rule.Number {
			return MatchYes
		}
		return MatchNo
	default:
		return MatchUnknown
	}
}

// estimatedMinutesOf converts a non-negative duration to whole minutes using
// the same rounding contract as readspeed.EstimatedMinutes: exact 0 -> 0,
// positive -> max(1, int64(math.Round(dur.Minutes()))).
func estimatedMinutesOf(dur time.Duration) int64 {
	if dur == 0 {
		return 0
	}
	return max(1, int64(math.Round(dur.Minutes())))
}

// Membership holds the deduplicated Matched and Unknown primary manga IDs for
// one smart shelf, with O(1) lookups shared by Library, Home, and Auto-Download.
type Membership struct {
	Matched []int
	Unknown []int
	matched map[int]struct{}
	unknown map[int]struct{}
}

func newMembership(matched, unknown []int) Membership {
	// Fail closed if malformed input lists an ID in both Matched and Unknown:
	// Unknown entries are never confirmed matches.
	var unkSet map[int]struct{}
	var cleanUnknown []int
	if len(unknown) > 0 {
		unkSet = make(map[int]struct{}, len(unknown))
		cleanUnknown = make([]int, 0, len(unknown))
		for _, id := range unknown {
			if _, seen := unkSet[id]; seen {
				continue
			}
			unkSet[id] = struct{}{}
			cleanUnknown = append(cleanUnknown, id)
		}
	}
	var matSet map[int]struct{}
	var cleanMatched []int
	if len(matched) > 0 {
		matSet = make(map[int]struct{}, len(matched))
		cleanMatched = make([]int, 0, len(matched))
		for _, id := range matched {
			if _, isUnk := unkSet[id]; isUnk {
				continue
			}
			if _, seen := matSet[id]; seen {
				continue
			}
			matSet[id] = struct{}{}
			cleanMatched = append(cleanMatched, id)
		}
	}
	return Membership{
		Matched: cleanMatched,
		Unknown: cleanUnknown,
		matched: matSet,
		unknown: unkSet,
	}
}

// Status returns the tri-state membership for primaryMangaID.
func (m Membership) Status(primaryMangaID int) TriState {
	if _, ok := m.unknown[primaryMangaID]; ok {
		return MatchUnknown
	}
	if _, ok := m.matched[primaryMangaID]; ok {
		return MatchYes
	}
	return MatchNo
}

// Contains reports whether primaryMangaID is a confirmed match.
func (m Membership) Contains(primaryMangaID int) bool {
	return m.Status(primaryMangaID) == MatchYes
}

// IsUnknown reports whether primaryMangaID has unknown membership.
func (m Membership) IsUnknown(primaryMangaID int) bool {
	return m.Status(primaryMangaID) == MatchUnknown
}

// MatchedCount returns the number of confirmed matches.
func (m Membership) MatchedCount() int { return len(m.Matched) }

// UnknownCount returns the number of unknown entries.
func (m Membership) UnknownCount() int { return len(m.Unknown) }

// ShelfView pairs a stored SmartShelf definition (preserving unknown rules and
// BackgroundBlock verbatim) with its resolved membership and auto-download safety.
type ShelfView struct {
	backend.SmartShelf
	Membership          Membership
	ClientEvaluated     bool
	HasUnknownRules     bool
	SafeForAutoDownload bool
	BlockReason         string
}

// EvaluateResult builds a ShelfView from a server-evaluated SmartShelfResult.
//
// When the shelf contains no estimatedMinutes rules, server Matched/Unknown
// membership is preserved directly without re-evaluating server rules.
// When estimatedMinutes rules are present, client-side tri-state outcomes are
// combined with server outcomes using Match ("all" / "any").
func EvaluateResult(r backend.SmartShelfResult, durationFn WorkDurationFunc) ShelfView {
	shelf := CloneShelf(r.SmartShelf)
	hasUnknownRules := HasUnknownRule(shelf.Rules)
	blockReason := AutoDownloadBlockReason(shelf)
	safe := SafeForAutoDownload(shelf)

	var clientRules []backend.SmartShelfRule
	hasOtherUnknown := hasUnknownRules ||
		(shelf.BackgroundBlock != BlockNone &&
			shelf.BackgroundBlock != BlockClientOnly &&
			shelf.BackgroundBlock != BlockDownloadDependent)
	for _, rule := range shelf.Rules {
		if IsClientOnlyField(rule.Field) {
			clientRules = append(clientRules, rule)
			continue
		}
		// Shiki returns only aggregate Matched/Unknown sets without per-rule
		// truth values or multiple block reasons, so any non-client rule may
		// itself be the source of a server Unknown result. Only shelves composed
		// solely of estimatedMinutes rules can safely collapse server Unknown.
		hasOtherUnknown = true
	}

	base := newMembership(r.Matched, r.Unknown)
	if len(clientRules) == 0 {
		return ShelfView{
			SmartShelf:          shelf,
			Membership:          base,
			ClientEvaluated:     false,
			HasUnknownRules:     hasUnknownRules,
			SafeForAutoDownload: safe,
			BlockReason:         blockReason,
		}
	}

	if durationFn == nil {
		durationFn = UnknownWorkDuration
	}
	evalClient := func(id int) TriState {
		dur, ok := durationFn(id)
		states := make([]TriState, len(clientRules))
		for i, rule := range clientRules {
			states[i] = EvalEstimatedMinutes(rule, dur, ok)
		}
		return CombineMatch(shelf.Match, states...)
	}

	// Manual overrides take precedence over every rule, including client-only ones.
	included := make(map[int]bool, len(r.Included))
	for _, id := range r.Included {
		included[id] = true
	}
	excluded := make(map[int]bool, len(r.Excluded))
	for _, id := range r.Excluded {
		excluded[id] = true
	}
	var matched, unknown []int
	for _, id := range r.Included {
		if !excluded[id] {
			matched = append(matched, id)
		}
	}
	for _, id := range base.Matched {
		if included[id] || excluded[id] {
			continue
		}
		clientState := evalClient(id)
		switch CombineMatch(shelf.Match, MatchYes, clientState) {
		case MatchYes:
			matched = append(matched, id)
		case MatchUnknown:
			unknown = append(unknown, id)
		}
	}
	for _, id := range base.Unknown {
		if included[id] || excluded[id] {
			continue
		}
		clientState := evalClient(id)
		var final TriState
		switch shelf.Match {
		case MatchAll:
			switch clientState {
			case MatchNo:
				final = MatchNo
			case MatchYes:
				if hasOtherUnknown {
					final = MatchUnknown
				} else {
					final = MatchYes
				}
			default:
				final = MatchUnknown
			}
		case MatchAny:
			switch clientState {
			case MatchYes:
				final = MatchYes
			case MatchNo:
				if hasOtherUnknown {
					final = MatchUnknown
				} else {
					final = MatchNo
				}
			default:
				final = MatchUnknown
			}
		default:
			final = MatchUnknown
		}
		switch final {
		case MatchYes:
			matched = append(matched, id)
		case MatchUnknown:
			unknown = append(unknown, id)
		}
	}

	return ShelfView{
		SmartShelf:          shelf,
		Membership:          newMembership(matched, unknown),
		ClientEvaluated:     true,
		HasUnknownRules:     hasUnknownRules,
		SafeForAutoDownload: safe,
		BlockReason:         blockReason,
	}
}

// SortShelves sorts shelves in place by Position ascending, then ID ascending.
func SortShelves(list []backend.SmartShelf) {
	slices.SortFunc(list, func(a, b backend.SmartShelf) int {
		if c := cmp.Compare(a.Position, b.Position); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// SortResults sorts shelf results in place by Position ascending, then ID ascending.
func SortResults(list []backend.SmartShelfResult) {
	slices.SortFunc(list, func(a, b backend.SmartShelfResult) int {
		if c := cmp.Compare(a.Position, b.Position); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// BuildViews evaluates and sorts all shelf results, returning both the ordered
// slice and an ID lookup map.
func BuildViews(results []backend.SmartShelfResult, durationFn WorkDurationFunc) ([]ShelfView, map[int64]ShelfView) {
	if len(results) == 0 {
		return nil, nil
	}
	sorted := make([]backend.SmartShelfResult, len(results))
	for i, r := range results {
		sorted[i] = CloneResult(r)
	}
	SortResults(sorted)
	views := make([]ShelfView, len(sorted))
	byID := make(map[int64]ShelfView, len(sorted))
	for i, r := range sorted {
		v := EvaluateResult(r, durationFn)
		views[i] = v
		byID[v.ID] = v
	}
	return views, byID
}

// CloneMembership returns a copy of m with cloned backing slices and maps.
func CloneMembership(m Membership) Membership {
	return Membership{
		Matched: slices.Clone(m.Matched),
		Unknown: slices.Clone(m.Unknown),
		matched: maps.Clone(m.matched),
		unknown: maps.Clone(m.unknown),
	}
}

// CloneViews returns shallow copies of views (with cloned backing slices) so
// callers cannot accidentally mutate coordinator state.
func CloneViews(views []ShelfView) []ShelfView {
	if len(views) == 0 {
		return nil
	}
	out := make([]ShelfView, len(views))
	for i, v := range views {
		v.SmartShelf = CloneShelf(v.SmartShelf)
		v.Membership = CloneMembership(v.Membership)
		out[i] = v
	}
	return out
}

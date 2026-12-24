// Package workch plans reading routes over the same logical chapters that
// Shiki uses for smart shelves and download selection.
package workch

import shared "github.com/MERURUXD/shiki/workch"

type (
	Kind      = shared.Kind
	Num       = shared.Num
	Heading   = shared.Heading
	Source    = shared.Source
	Chapter   = shared.Chapter
	Ref       = shared.Ref
	MatchKind = shared.MatchKind
	Key       = shared.Key
	Entry     = shared.Entry
	Sequence  = shared.Sequence
	Unified   = shared.Unified
	Coverage  = shared.Coverage
	Scheme    = shared.Scheme
)

const (
	Unknown    = shared.Unknown
	Regular    = shared.Regular
	Decimal    = shared.Decimal
	Part       = shared.Part
	Volume     = shared.Volume
	Prologue   = shared.Prologue
	Special    = shared.Special
	Single     = shared.Single
	Same       = shared.Same
	Ambiguous  = shared.Ambiguous
	Opaque     = shared.Opaque
	Continuous = shared.Continuous
	PerVolume  = shared.PerVolume
	Volumes    = shared.Volumes
)

func Head(title, name string) Heading { return shared.Head(title, name) }
func Heads(s Source) []Heading        { return shared.Heads(s) }
func Unify(primary int, sources []Source, missing []int) Unified {
	return shared.Unify(primary, sources, missing)
}
func UnifyWithHeads(primary int, sources []Source, missing []int) (Unified, [][]Heading) {
	return shared.UnifyWithHeads(primary, sources, missing)
}

func unitClass(s Scheme) Kind {
	if s == Volumes {
		return Volume
	}
	return Regular
}

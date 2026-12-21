package shelves

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Manual overrides win over client-only rules such as estimatedMinutes.
func TestEvaluateResultAppliesOverridesToClientRules(t *testing.T) {
	durations := map[int]time.Duration{1: 90 * time.Minute, 2: 5 * time.Minute, 3: 5 * time.Minute}
	res := backend.SmartShelfResult{
		SmartShelf: backend.SmartShelf{ID: 7, Revision: 1, SmartShelfDefinition: backend.SmartShelfDefinition{
			Name: "短篇", Match: MatchAll,
			Rules: []backend.SmartShelfRule{{Field: FieldEstimatedMinutes, Op: OpLte, Number: 30}},
		}},
		Matched:  []int{1, 3},
		Unknown:  []int{2},
		Included: []int{1},
		Excluded: []int{2},
	}
	v := EvaluateResult(res, func(id int) (time.Duration, bool) { d, ok := durations[id]; return d, ok })
	if !slices.Equal(v.Membership.Matched, []int{1, 3}) || len(v.Membership.Unknown) != 0 {
		t.Fatalf("membership = %+v; want included 1 kept, excluded 2 dropped", v.Membership)
	}
}

// Cloned definitions must not share the mutable policy map.
func TestCloneDefinitionCopiesPolicy(t *testing.T) {
	def := backend.SmartShelfDefinition{Policy: map[string]bool{backend.ShelfPolicyShowOnHome: true}}
	c := CloneDefinition(def)
	c.Policy[backend.ShelfPolicyShowOnHome] = false
	if !def.Policy[backend.ShelfPolicyShowOnHome] {
		t.Fatal("changing the clone changed the original policy")
	}
	orig := backend.SmartShelfResult{Included: []int{1}, Excluded: []int{2}}
	r := CloneResult(orig)
	r.Included[0], r.Excluded[0] = 3, 4
	if orig.Included[0] != 1 || orig.Excluded[0] != 2 {
		t.Fatal("changing the clone changed the original overrides")
	}
}

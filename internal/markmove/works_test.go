package markmove

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestMakeWithGroupsRequiresEveryMemberToAllowNSFW(t *testing.T) {
	groups := []backend.WorkMarkGroup{{Work: backend.Work{ID: 500, PrimaryMangaID: 202, MangaIDs: []int{202, 201}}}}
	for _, tc := range []struct {
		name, second string
		target       int
		want         string
	}{
		{name: "duplicate target", second: "0", target: 201},
		{name: "unmarked member", target: 202},
		{name: "invalid value", second: "allow", target: 202},
		{name: "unanimous", second: "0", target: 202, want: "0"},
		{name: "manual hide prevails", second: "1", target: 202, want: "1"},
		{name: "manual hide on duplicate target prevails", second: "1", target: 201, want: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from := Side{Marks: map[string]string{"sukimi.nsfw.m.1": "0"}}
			if tc.second != "" {
				from.Marks["sukimi.nsfw.m.2"] = tc.second
			}
			p := MakeWithGroups(from, Side{}, map[int]int{1: 201, 2: tc.target}, groups)
			var want []backend.WorkMarkEdit
			if tc.want != "" {
				want = []backend.WorkMarkEdit{
					{MangaID: 201, WorkID: 500, Feature: "nsfw", Value: tc.want, RequireUnset: true},
				}
			}
			if len(p.Set) != 0 || !slices.Equal(p.WorkEdits, want) || p.Moved != len(want) {
				t.Fatalf("plan = %+v, want work edits %+v", p, want)
			}
		})
	}
}

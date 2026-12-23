// Package markmove plans which Suwayomi marks can be transferred to Shiki by remapping server-local IDs.
// Match manga entries by a shared declared Mihon source ID and exact manga URL.
// Match sources by Mihon ID, and categories by unique names or the default flag. Unrecognized or unmatched inputs produce no edits.
package markmove

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// Features lists the mark types read by prefix for migration.
var Features = []string{marks.Later, marks.Favorite, marks.Tags, marks.NSFW}

// Side holds one server's library identities, categories and their metadata, and marks keyed without an account segment.
type Side struct {
	Origins    backend.OriginIndex
	Categories []backend.Category
	Marks      map[string]string
}

// Plan holds proposed destination edits and migration counts; it does not perform writes.
type Plan struct {
	Set       []backend.MetaEntry
	WorkEdits []backend.WorkMarkEdit
	// Shelve lists destination categories that should receive the shelf metadata key.
	Shelve []int
	// Moved counts planned changes, Kept existing destination values, and Unmatched inputs with no destination match.
	// Unknown counts unrecognized keys. Count ordinary keys and shelved categories individually; count grouped edits and kept values per work and feature.
	Moved, Kept, Unmatched, Unknown int
}

// Make builds a migration plan. The found map supplies or overrides source-to-destination manga ID matches; see Unplaced.
// Existing destination keys and shelf markers are skipped. Replanning is a no-op if the destination snapshot reflects the applied edits and the matches are unchanged.
func Make(from, to Side, found map[int]int) Plan {
	return MakeWithGroups(from, to, found, nil)
}

// MakeWithGroups combines incoming marks by destination work and feature, preserving explicit values including clears. Other keys follow Make.
func MakeWithGroups(from, to Side, found map[int]int, groups []backend.WorkMarkGroup) Plan {
	var p Plan
	byManga := groupsByManga(groups)
	grouped := make(map[int64]*workImport)
	manga := mangaMap(from.Origins, to.Origins)
	for src, dst := range found {
		manga[strconv.Itoa(src)] = dst
	}
	cats := categoryMap(from.Categories, to.Categories)
	sources := sourceMap(from.Origins, to.Origins)
	type pendingMark struct {
		feature string
		target  target
		values  map[string]string
	}
	pending := make(map[string]*pendingMark)
	for _, key := range slices.Sorted(maps.Keys(from.Marks)) {
		value := from.Marks[key]
		feature, target, ok := parse(key)
		if !ok {
			p.Unknown++
			continue
		}
		var mapped string
		switch target.kind {
		case 'm':
			if id, ok := manga[target.id]; ok {
				if group := byManga[id]; group != nil {
					work := grouped[group.ID]
					if work == nil {
						work = &workImport{group: group, mangaID: id, features: make(map[string]map[string]string)}
						grouped[group.ID] = work
					}
					work.add(id, feature, key, value)
					continue
				}
				mapped = strconv.Itoa(id)
			}
		case 'c':
			if id, ok := cats[target.id]; ok {
				mapped = strconv.Itoa(id)
			}
		case 's':
			mapped = sources[target.id]
		}
		if mapped == "" {
			p.Unmatched++
			continue
		}
		dstKey := target.key(feature, mapped)
		item := pending[dstKey]
		if item == nil {
			item = &pendingMark{feature: feature, target: target, values: make(map[string]string)}
			pending[dstKey] = item
		}
		item.values[key] = value
	}
	for _, dstKey := range slices.Sorted(maps.Keys(pending)) {
		if _, ok := to.Marks[dstKey]; ok {
			p.Kept++
			continue
		}
		item := pending[dstKey]
		var value string
		if len(item.values) == 1 {
			for _, v := range item.values {
				value = v
			}
		} else {
			value = mergeDestinationValue(item.feature, item.target, item.values)
			if value == "" {
				continue
			}
		}
		p.Set = append(p.Set, backend.MetaEntry{Key: dstKey, Value: value})
		p.Moved++
	}
	shelvedDst := make(map[int]bool)
	for _, c := range from.Categories {
		if _, shelved := c.Meta[marks.ShelfKey]; !shelved {
			continue
		}
		id, ok := cats[strconv.Itoa(c.ID)]
		if !ok {
			// Shiki restores a legacy shelf category into its discarded preset,
			// whose name differs, so an existing shelf already holds the state.
			if slices.ContainsFunc(to.Categories, func(d backend.Category) bool { return shelvedOn(to.Categories, d.ID) }) {
				p.Kept++
				continue
			}
			p.Unmatched++
			continue
		}
		if shelvedDst[id] {
			continue
		}
		shelvedDst[id] = true
		if shelvedOn(to.Categories, id) {
			p.Kept++
			continue
		}
		p.Shelve = append(p.Shelve, id)
		p.Moved++
	}
	p.addWorkEdits(grouped, manga)
	return p
}

// mergeDestinationValue resolves colliding source marks mapped to the same ungrouped destination key,
// following the same feature rules as mergeWorkValue and marks.ParseNSFW.
func mergeDestinationValue(feature string, t target, values map[string]string) string {
	switch feature {
	case marks.Favorite, marks.Later:
		latest := int64(-1)
		for _, at := range marks.Times(feature, values) {
			latest = max(latest, at)
		}
		if latest >= 0 {
			return strconv.FormatInt(latest, 10)
		}
	case marks.Tags:
		return mergeWorkTags(values)
	case marks.NSFW:
		parsed := marks.ParseNSFW(values)
		switch t.kind {
		case 'm':
			for _, hidden := range parsed.Manga {
				if hidden {
					return "1"
				}
			}
			if len(parsed.Manga) == len(values) {
				return "0"
			}
		case 's':
			for _, hidden := range parsed.Sources {
				if hidden {
					return "1"
				}
			}
			if len(parsed.Sources) == len(values) {
				return "0"
			}
		case 'c':
			if len(parsed.Categories) > 0 {
				return "1"
			}
		}
	}
	return ""
}

// Unplaced returns the sorted, distinct source manga IDs referenced by recognized marks that cannot be matched using the two library indexes.
// Callers can find or create destination entries by their source identity, then pass those matches to Make.
func Unplaced(from, to Side) []int {
	manga := mangaMap(from.Origins, to.Origins)
	seen := map[int]bool{}
	for key := range from.Marks {
		_, t, ok := parse(key)
		if !ok || t.kind != 'm' {
			continue
		}
		if _, ok := manga[t.id]; ok {
			continue
		}
		if id, err := strconv.Atoi(t.id); err == nil {
			seen[id] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// target identifies what a mark key points to: a manga entry (kind m), category (c), or source (s).
type target struct {
	kind byte
	id   string
	nsfw bool // NSFW keys include an additional kind segment before the ID: m., c., or s.
}

func (t target) key(feature, id string) string {
	if t.nsfw {
		return marks.Prefix(feature) + string(t.kind) + "." + id
	}
	return marks.Prefix(feature) + id
}

// parse recognizes Features keys with canonical positive decimal IDs that fit in int64. Only NSFW keys can target categories or sources.
func parse(key string) (string, target, bool) {
	for _, f := range Features {
		rest, ok := strings.CutPrefix(key, marks.Prefix(f))
		if !ok {
			continue
		}
		t := target{kind: 'm', id: rest}
		if f == marks.NSFW {
			kind, id, ok := strings.Cut(rest, ".")
			if !ok || len(kind) != 1 || !strings.Contains("mcs", kind) {
				return "", target{}, false
			}
			t = target{kind: kind[0], id: id, nsfw: true}
		}
		if n, err := strconv.ParseInt(t.id, 10, 64); err != nil || n <= 0 || strconv.FormatInt(n, 10) != t.id {
			return "", target{}, false
		}
		return f, t, true
	}
	return "", target{}, false
}

func mangaMap(from, to backend.OriginIndex) map[string]int {
	type origin struct{ mihon, url string }
	byOrigin := map[origin]int{}
	for _, m := range to.Manga {
		for _, mihon := range to.Mihon[m.Source] {
			byOrigin[origin{mihon, m.URL}] = m.ID
		}
	}
	out := map[string]int{}
	for _, m := range from.Manga {
		for _, mihon := range from.Mihon[m.Source] {
			if id, ok := byOrigin[origin{mihon, m.URL}]; ok {
				out[strconv.Itoa(m.ID)] = id
				break
			}
		}
	}
	return out
}

func sourceMap(from, to backend.OriginIndex) map[string]string {
	byMihon := map[string]string{}
	for _, src := range slices.Sorted(maps.Keys(to.Mihon)) {
		for _, mihon := range to.Mihon[src] {
			byMihon[mihon] = src
		}
	}
	out := map[string]string{}
	for _, src := range slices.Sorted(maps.Keys(from.Mihon)) {
		for _, mihon := range from.Mihon[src] {
			if id, ok := byMihon[mihon]; ok {
				out[src] = id
				break
			}
		}
	}
	return out
}

// categoryMap pairs defaults by flag. Other category names must match exactly and be unique among non-default categories on both servers.
func categoryMap(from, to []backend.Category) map[string]int {
	names := func(cs []backend.Category) map[string]int {
		n := map[string]int{}
		for _, c := range cs {
			if !c.Default {
				n[c.Name]++
			}
		}
		return n
	}
	fromNames, toNames := names(from), names(to)
	byName := map[string]int{}
	var def = -1
	for _, c := range to {
		if c.Default {
			def = c.ID
		} else if toNames[c.Name] == 1 {
			byName[c.Name] = c.ID
		}
	}
	out := map[string]int{}
	for _, c := range from {
		switch {
		case c.Default && def >= 0:
			out[strconv.Itoa(c.ID)] = def
		case !c.Default && fromNames[c.Name] == 1:
			if id, ok := byName[c.Name]; ok {
				out[strconv.Itoa(c.ID)] = id
			}
		}
	}
	return out
}

func shelvedOn(cs []backend.Category, id int) bool {
	for _, c := range cs {
		if c.ID == id {
			_, ok := c.Meta[marks.ShelfKey]
			return ok
		}
	}
	return false
}

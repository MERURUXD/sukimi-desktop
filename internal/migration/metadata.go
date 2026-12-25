package migration

import (
	"encoding/json"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

type MetadataOptions struct {
	Later, Favorite, KeepOld bool
}

type MetadataWarning uint8

const (
	OriginalTagsInvalid MetadataWarning = iota
	TargetTagsInvalid
)

type MetadataPlan struct {
	BeforeLibrary map[string]string // Set the manual NSFW mark before adding to the library to avoid momentarily exposing the destination.
	Set           map[string]string
	Remove        []string // Clear old keys only after destination writes succeed.
	Warnings      []MetadataWarning
}

type metaKind string

const (
	metaLater    metaKind = "later"
	metaFavorite metaKind = "favorite"
	metaTags     metaKind = "tags"
	metaNSFW     metaKind = "nsfw"
)

func (kind metaKind) key(manga int) string {
	prefix := marks.Prefix(string(kind))
	if kind == metaNSFW {
		prefix += "m."
	}
	return prefix + strconv.Itoa(manga)
}

func validMetadataScope(from, to int) bool {
	return from > 0 && to > 0 && from != to
}

func MetadataKeys(from, to int) []string {
	if !validMetadataScope(from, to) {
		return nil
	}
	keys := make([]string, 0, 8)
	for _, id := range []int{from, to} {
		for _, kind := range []metaKind{metaLater, metaFavorite, metaTags, metaNSFW} {
			keys = append(keys, kind.key(id))
		}
	}
	return keys
}

func PlanMetadata(from, to int, metas map[string]string, opts MetadataOptions) MetadataPlan {
	if !validMetadataScope(from, to) {
		return MetadataPlan{}
	}
	plan := MetadataPlan{Set: make(map[string]string)}
	// A title marked sensitive on either side stays sensitive: never let the original's allow override clear the destination's mark.
	if value := metas[metaNSFW.key(from)]; value == "1" || value == "0" && metas[metaNSFW.key(to)] != "1" {
		plan.BeforeLibrary = map[string]string{metaNSFW.key(to): value}
	}
	for _, mark := range []struct {
		kind    metaKind
		enabled bool
	}{{metaLater, opts.Later}, {metaFavorite, opts.Favorite}} {
		oldKey, newKey := mark.kind.key(from), mark.kind.key(to)
		value, exists := metas[oldKey]
		if !mark.enabled || !exists {
			continue
		}
		if _, exists := metas[newKey]; !exists {
			plan.Set[newKey] = value
		}
		if !opts.KeepOld {
			plan.Remove = append(plan.Remove, oldKey)
		}
	}
	plan.mergeTags(metas, metaTags.key(from), metaTags.key(to), opts.KeepOld)
	return plan
}

type tagEdit struct {
	Add  []any `json:"add"`
	Hide []any `json:"hide"`
}

func (plan *MetadataPlan) mergeTags(metas map[string]string, oldKey, newKey string, keepOld bool) {
	oldValue, exists := metas[oldKey]
	if !exists {
		return
	}
	from, fromOK := parseTagEdit(oldValue)
	newValue, hasTarget := metas[newKey]
	var to tagEdit
	toOK := true
	if hasTarget {
		to, toOK = parseTagEdit(newValue)
	}
	if !fromOK {
		plan.Warnings = append(plan.Warnings, OriginalTagsInvalid)
	}
	if !toOK {
		plan.Warnings = append(plan.Warnings, TargetTagsInvalid)
	}
	if !fromOK || !toOK {
		return
	}

	merged := struct {
		Add  []string `json:"add"`
		Hide []string `json:"hide"`
	}{mergeTagList(to.Add, from.Add), mergeTagList(to.Hide, from.Hide)}
	if len(merged.Add) > 0 || len(merged.Hide) > 0 {
		value, _ := json.Marshal(merged)
		if string(value) != newValue {
			plan.Set[newKey] = string(value)
		}
	}
	if !keepOld {
		plan.Remove = append(plan.Remove, oldKey)
	}
}

func parseTagEdit(value string) (tagEdit, bool) {
	// Read only fields the web client recognizes. Fields may be absent, but never replace a malformed list with an empty one.
	var raw map[string]json.RawMessage
	var edit tagEdit
	if err := json.Unmarshal([]byte(value), &raw); err != nil || raw == nil {
		return edit, false
	}
	for name, list := range map[string]*[]any{"add": &edit.Add, "hide": &edit.Hide} {
		if field, exists := raw[name]; exists && json.Unmarshal(field, list) != nil {
			return edit, false
		}
	}
	return edit, true
}

func mergeTagList(to, from []any) []string {
	result := make([]string, 0, len(to)+len(from))
	seen := make(map[string]bool, cap(result))
	for _, list := range [][]any{to, from} {
		for _, item := range list {
			name, ok := item.(string)
			if !ok {
				continue
			}
			name = cleanTag(name)
			key := strings.ToLower(name)
			if name != "" && !seen[key] {
				seen[key] = true
				result = append(result, name)
			}
		}
	}
	return result
}

func cleanTag(name string) string {
	name = strings.Join(strings.FieldsFunc(name, func(r rune) bool {
		return r == '\ufeff' || (unicode.IsSpace(r) && r != '\u0085')
	}), " ")
	// The web client limits this to 30 UTF-16 code units. Do not truncate inside a surrogate pair.
	units := 0
	for i, r := range name {
		units += utf16.RuneLen(r)
		if units > 30 {
			return name[:i]
		}
	}
	return name
}

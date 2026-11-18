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
	BeforeLibrary map[string]string // 入库前先写手动 NSFW 标记，避免新版本入库后短暂暴露。
	Set           map[string]string
	Remove        []string // 目标写入成功后才清理旧键。
	Warnings      []MetadataWarning
}

type metaKind string

const (
	metaLater    metaKind = "later"
	metaFavorite metaKind = "favorite"
	metaTags     metaKind = "tags"
	metaNSFW     metaKind = "nsfw"
)

func (kind metaKind) key(user, manga int) string {
	prefix := marks.Prefix(string(kind), user)
	if kind == metaNSFW {
		prefix += "m."
	}
	return prefix + strconv.Itoa(manga)
}

func validMetadataScope(user, from, to int) bool {
	// 无登录的服务端使用账号 0。
	return user >= 0 && from > 0 && to > 0 && from != to
}

func MetadataKeys(user, from, to int) []string {
	if !validMetadataScope(user, from, to) {
		return nil
	}
	keys := make([]string, 0, 8)
	for _, id := range []int{from, to} {
		for _, kind := range []metaKind{metaLater, metaFavorite, metaTags, metaNSFW} {
			keys = append(keys, kind.key(user, id))
		}
	}
	return keys
}

func PlanMetadata(user, from, to int, metas map[string]string, opts MetadataOptions) MetadataPlan {
	if !validMetadataScope(user, from, to) {
		return MetadataPlan{}
	}
	plan := MetadataPlan{Set: make(map[string]string)}
	if value := metas[metaNSFW.key(user, from)]; value == "0" || value == "1" {
		plan.BeforeLibrary = map[string]string{metaNSFW.key(user, to): value}
	}
	for _, mark := range []struct {
		kind    metaKind
		enabled bool
	}{{metaLater, opts.Later}, {metaFavorite, opts.Favorite}} {
		oldKey, newKey := mark.kind.key(user, from), mark.kind.key(user, to)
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
	plan.mergeTags(metas, metaTags.key(user, from), metaTags.key(user, to), opts.KeepOld)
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
	// 只读取网页版认识的字段。字段可以缺省，但损坏的列表不能当成空列表覆盖。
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
	// 网页以 30 个 UTF-16 单元为上限。保留完整字符，避免截出半个代理对。
	units := 0
	for i, r := range name {
		units += utf16.RuneLen(r)
		if units > 30 {
			return name[:i]
		}
	}
	return name
}

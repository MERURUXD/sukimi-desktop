// Package markmove 把 Suwayomi 上的作品标记搬到另一台服务端（Shiki）：标记的键里带着作品、分类或图源的 ID，
// 两边的 ID 不一样，要先对上同一样东西再换键。作品按「图源答应的 Mihon 图源 ID + 作品地址」对，
// 分类按名字对（默认分类对默认分类），图源按 Mihon 图源 ID 对。认得出的键才换着写过去，别的一律不碰。
package markmove

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// Features 是要搬的标记，各读各的前缀。
var Features = []string{marks.Later, marks.Favorite, marks.Tags, marks.NSFW}

// Side 是一台服务端上要用到的：书库作品与图源的身份、分类（带名字与元数据）、标记（领域键）。
type Side struct {
	Origins    backend.OriginIndex
	Categories []backend.Category
	Marks      map[string]string
}

// Plan 是要在目标上写的与各种计数（按键数）。
type Plan struct {
	Set       []backend.MetaEntry
	WorkEdits []backend.WorkMarkEdit
	// Shelve 是目标上要标成搁置的分类。
	Shelve []int
	// Moved 是要写过去的；Kept 是目标上已经有、不覆盖的；Unmatched 是对不上的（作品不在目标书库、
	// 分类或图源没有）；Unknown 是认不出的键。归组标记按作品的属性计数。
	Moved, Kept, Unmatched, Unknown int
}

// Make 算出要写的。found 是书库对不上、另外在目标上找来的作品（来源作品号 → 目标作品号），见 Unplaced。
// 目标上已有的键不覆盖，所以搬第二次什么也不写。
func Make(from, to Side, found map[int]int) Plan {
	return MakeWithGroups(from, to, found, nil)
}

// MakeWithGroups 把目标成员的个人标记按作品合并，其余键仍按 Make 的规则处理。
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
	put := func(key, value string) {
		if _, ok := to.Marks[key]; ok {
			p.Kept++
			return
		}
		p.Set = append(p.Set, backend.MetaEntry{Key: key, Value: value})
		p.Moved++
	}
	for key, value := range from.Marks {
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
		put(target.key(feature, mapped), value)
	}
	for _, c := range from.Categories {
		if _, shelved := c.Meta[marks.ShelfKey]; !shelved {
			continue
		}
		id, ok := cats[strconv.Itoa(c.ID)]
		if !ok {
			p.Unmatched++
			continue
		}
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

// Unplaced 是标记指着、按两边书库对不上的来源作品号，从小到大：多半是书库外的作品（稍后再看常见），
// 要另外查出身份、在目标上找或建，再交给 Make。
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

// target 是标记键最后指着的东西：作品、分类或图源（kind 为 m、c、s）。
type target struct {
	kind byte
	id   string
	nsfw bool // NSFW 的键在 ID 前面还有一段 m. / c. / s.
}

func (t target) key(feature, id string) string {
	if t.nsfw {
		return marks.Prefix(feature) + string(t.kind) + "." + id
	}
	return marks.Prefix(feature) + id
}

// parse 只认 Features 里的、指向正整数作品号（NSFW 还有分类号、十进制图源号）的键。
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

// mangaMap 是来源作品号 → 目标作品号。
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

// sourceMap 是来源图源号 → 目标图源号。
func sourceMap(from, to backend.OriginIndex) map[string]string {
	byMihon := map[string]string{}
	for src, ids := range to.Mihon {
		for _, mihon := range ids {
			byMihon[mihon] = src
		}
	}
	out := map[string]string{}
	for src, ids := range from.Mihon {
		for _, mihon := range ids {
			if id, ok := byMihon[mihon]; ok {
				out[src] = id
				break
			}
		}
	}
	return out
}

// categoryMap 是来源分类号 → 目标分类号：默认对默认，别的按名字；名字在哪一边重了都不对。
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

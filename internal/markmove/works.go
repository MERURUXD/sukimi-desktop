package markmove

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

type workImport struct {
	group    *backend.WorkMarkGroup
	mangaID  int
	features map[string]map[string]string
}

func groupsByManga(groups []backend.WorkMarkGroup) map[int]*backend.WorkMarkGroup {
	byManga := make(map[int]*backend.WorkMarkGroup)
	for i := range groups {
		for _, id := range groups[i].MangaIDs {
			byManga[id] = &groups[i]
		}
	}
	return byManga
}

func (w *workImport) add(id int, feature, key, value string) {
	w.mangaID = min(w.mangaID, id)
	if w.features[feature] == nil {
		w.features[feature] = make(map[string]string)
	}
	w.features[feature][key] = value
}

func (p *Plan) addWorkEdits(grouped map[int64]*workImport, manga map[string]int) {
	for _, id := range slices.Sorted(maps.Keys(grouped)) {
		w := grouped[id]
		for _, feature := range Features {
			values := w.features[feature]
			if len(values) == 0 {
				continue
			}
			if _, explicit := w.group.Values[feature]; explicit {
				p.Kept++
				continue
			}
			value := mergeWorkValue(feature, values, manga, len(w.group.MangaIDs))
			if value == "" {
				continue
			}
			p.WorkEdits = append(p.WorkEdits, backend.WorkMarkEdit{
				MangaID: w.mangaID, WorkID: id, Feature: feature, Value: value, RequireUnset: true,
			})
			p.Moved++
		}
	}
}

func mergeWorkValue(feature string, values map[string]string, manga map[string]int, members int) string {
	switch feature {
	case marks.Favorite, marks.Later:
		latest := int64(-1)
		for _, at := range marks.Times(feature, values) {
			latest = max(latest, at)
		}
		if latest >= 0 {
			return strconv.FormatInt(latest, 10)
		}
	case marks.NSFW:
		allowed := make(map[int]bool)
		for id, hidden := range marks.ParseNSFW(values).Manga {
			if hidden {
				return "1"
			}
			allowed[manga[strconv.Itoa(id)]] = true
		}
		// Emit a manual allow only if every destination member has an imported manual allow; otherwise category and source warnings still apply.
		if len(allowed) == members {
			return "0"
		}
	case marks.Tags:
		return mergeWorkTags(values)
	}
	return ""
}

func mergeWorkTags(values map[string]string) string {
	tags := marks.ParseTags(values)
	ids := slices.Sorted(maps.Keys(tags))
	var out marks.TagEdit
	seen := make(map[string]bool)
	appendUnique := func(dst []string, names []string) []string {
		for _, name := range names {
			key := strings.ToLower(name)
			if !seen[key] {
				dst = append(dst, name)
				seen[key] = true
			}
		}
		return dst
	}
	for _, id := range ids {
		out.Add = appendUnique(out.Add, tags[id].Add)
	}
	for _, id := range ids {
		out.Hide = appendUnique(out.Hide, tags[id].Hide)
	}
	return marks.SerializeTags(out)
}

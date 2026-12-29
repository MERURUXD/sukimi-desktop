package apitest

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
)

type migrationMeta struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func (f *Server) SetGlobalMeta(key, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.globalMetas == nil {
		f.globalMetas = map[string]string{}
	}
	f.globalMetas[key] = value
}

func (f *Server) GlobalMeta(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	value, ok := f.globalMetas[key]
	return value, ok
}

func (f *Server) migrationManga(id int) (map[string]any, []map[string]any) {
	manga := f.manga(id)
	var source map[string]string
	for _, s := range FakeSources {
		if s.ID == manga.Source {
			source = map[string]string{"id": strconv.Itoa(s.ID), "displayName": s.Name}
			break
		}
	}
	categories := []map[string]any{}
	for _, id := range f.categories(id) {
		category := f.categoryState[id]
		metas := make([]migrationMeta, 0, len(category.Meta))
		for _, key := range slices.Sorted(maps.Keys(category.Meta)) {
			metas = append(metas, migrationMeta{Key: key, Value: category.Meta[key]})
		}
		categories = append(categories, map[string]any{"id": category.ID, "default": category.Default, "meta": metas})
	}
	chapters := make([]map[string]any, 0, f.count(id))
	unreadCount, downloadCount := 0, 0
	for _, chapter := range f.chapters(id) {
		number := f.chapterNumber(chapter)
		downloaded := f.isDownloaded(chapter.ID)
		if !chapter.Read {
			unreadCount++
		}
		if downloaded {
			downloadCount++
		}
		chapters = append(chapters, map[string]any{
			"id": chapter.ID, "chapterNumber": number,
			"user": map[string]bool{"isRead": chapter.Read, "isBookmarked": chapter.Bookmarked, "isDownloaded": downloaded},
		})
	}
	return map[string]any{
		"id": id, "title": manga.Title, "source": source, "sourceId": strconv.Itoa(manga.Source),
		"user":       map[string]any{"inLibrary": f.inLibrary(id), "unreadCount": unreadCount, "downloadCount": downloadCount},
		"categories": map[string]any{"nodes": categories},
	}, chapters
}

func (f *Server) serveMigration(op string, vars map[string]any) (string, bool) {
	var response map[string]any
	switch op {
	case "MigrationManga", "MigrationTarget":
		id, ok := trackInt(vars["id"])
		if !ok {
			return "!漫画编号无效（测试）", true
		}
		manga, chapters := f.migrationManga(id)
		if op == "MigrationTarget" {
			response = map[string]any{"fetchMangaAndChapters": map[string]any{"manga": manga, "chapters": chapters}}
		} else {
			response = map[string]any{"manga": manga, "chapters": map[string]any{"nodes": chapters}}
		}
	case "MigrationPair":
		from, okFrom := trackInt(vars["from"])
		to, okTo := trackInt(vars["to"])
		if !okFrom || !okTo {
			return "!漫画编号无效（测试）", true
		}
		fromManga, fromChapters := f.migrationManga(from)
		toManga, toChapters := f.migrationManga(to)
		response = map[string]any{
			"fromManga":    fromManga,
			"fromChapters": map[string]any{"nodes": fromChapters},
			"toManga":      toManga,
			"toChapters":   map[string]any{"nodes": toChapters},
		}
	case "MigrationTrackState":
		from, okFrom := trackInt(vars["from"])
		to, okTo := trackInt(vars["to"])
		if !okFrom || !okTo {
			return "!漫画编号无效（测试）", true
		}
		s := f.trackingState()
		nodes := []Tracker{}
		for _, tracker := range s.trackers {
			nodes = append(nodes, tracker)
		}
		slices.SortFunc(nodes, func(a, b Tracker) int { return a.ID - b.ID })
		response = map[string]any{
			"trackers": map[string]any{"nodes": nodes},
			"from":     map[string]any{"id": from, "trackRecords": map[string]any{"nodes": s.records(from)}},
			"to":       map[string]any{"id": to, "trackRecords": map[string]any{"nodes": s.records(to)}},
		}
	default:
		return "", false
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		return "!迁移响应无法编码（测试）", true
	}
	return string(encoded), true
}

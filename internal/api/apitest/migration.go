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

// SetMigrationMeta 预置稍后看、收藏或标签等全局元数据，不计为写入请求。
func (f *Server) SetMigrationMeta(key, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.migrationMetas == nil {
		f.migrationMetas = map[string]string{}
	}
	f.migrationMetas[key] = value
}

// MigrationMeta 读回假服务端上的全局元数据，区分空值和缺失。
func (f *Server) MigrationMeta(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	value, ok := f.migrationMetas[key]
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
		number := float64(chapter.Order)
		if f.tracking != nil {
			if n, ok := f.tracking.chapterNumbers[chapter.ID]; ok {
				number = n
			}
		}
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
	case "MigrationMarks", "RemoveMigrationMarks":
		if op == "RemoveMigrationMarks" && f.failWrites {
			return "!迁移标记写入失败（测试）", true
		}
		keys, ok := vars["keys"].([]any)
		if !ok {
			return "!迁移标记键无效（测试）", true
		}
		metas := make([]migrationMeta, 0, len(keys))
		seen := make(map[string]bool, len(keys))
		for _, raw := range keys {
			key, ok := raw.(string)
			if !ok {
				return "!迁移标记键无效（测试）", true
			}
			if value, ok := f.migrationMetas[key]; ok && !seen[key] {
				metas = append(metas, migrationMeta{Key: key, Value: value})
				seen[key] = true
			}
		}
		if op == "MigrationMarks" {
			response = map[string]any{"metas": map[string]any{"nodes": metas}}
		} else {
			removed := make([]map[string]string, 0, len(metas))
			for _, meta := range metas {
				delete(f.migrationMetas, meta.Key)
				removed = append(removed, map[string]string{"key": meta.Key})
			}
			response = map[string]any{"deleteGlobalMetas": map[string]any{"metas": removed}}
		}
	case "CopyMigrationMarks":
		if f.failWrites {
			return "!迁移标记写入失败（测试）", true
		}
		inputs, ok := vars["metas"].([]any)
		if !ok {
			return "!迁移标记无效（测试）", true
		}
		metas := make([]migrationMeta, 0, len(inputs))
		for _, raw := range inputs {
			input, _ := raw.(map[string]any)
			key, keyOK := input["key"].(string)
			value, valueOK := input["value"].(string)
			if !keyOK || !valueOK {
				return "!迁移标记无效（测试）", true
			}
			metas = append(metas, migrationMeta{Key: key, Value: value})
		}
		if f.migrationMetas == nil {
			f.migrationMetas = map[string]string{}
		}
		for _, meta := range metas {
			f.migrationMetas[meta.Key] = meta.Value
		}
		response = map[string]any{"setGlobalMetas": map[string]any{"metas": metas}}
	default:
		return "", false
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		return "!迁移响应无法编码（测试）", true
	}
	return string(encoded), true
}

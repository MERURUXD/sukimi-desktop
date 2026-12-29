package apitest

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

func (f *Server) serveLibraryWrite(op string, vars map[string]any) (string, bool) {
	switch op {
	case "LibraryChapterStates":
		var nodes []string
		for _, id := range vars["ids"].([]any) {
			manga := int(id.(float64))
			for _, c := range f.chapters(manga) {
				nodes = append(nodes, fmt.Sprintf(`{"id":%d,"mangaId":%d,"chapterNumber":%v,"user":{"isRead":%t,"lastPageRead":%d}}`, c.ID, manga, f.chapterNumber(c), c.Read, c.LastPage))
			}
		}
		return `{"chapters":{"nodes":[` + strings.Join(nodes, ",") + `]}}`, true
	case "AddLibraryManga":
		if f.failWrites {
			return "!书库写入失败（测试）", true
		}
		id := int(vars["id"].(float64))
		if !f.inLibrary(id) {
			if f.libraryAddedAt == nil {
				f.libraryAddedAt = map[int]int64{}
			}
			f.libraryAddedAt[id] = f.now().Unix()
			delete(f.removedMangas, id)
		}
		return `{"updateManga":{"manga":` + f.libraryMangaJSON(id) + `}}`, true
	case "SetLibraryCategories":
		if f.failWrites {
			return "!分类写入失败（测试）", true
		}
		add, remove := categoryIDs(vars["add"]), categoryIDs(vars["remove"])
		if slices.Contains(add, 0) || slices.Contains(remove, 0) {
			return "!默认分类不能写入（测试）", true
		}
		f.initCategories()
		for _, id := range append(slices.Clone(add), remove...) {
			category, exists := f.categoryState[id]
			if !exists || category.Default {
				return "!分类不存在或是默认分类（测试）", true
			}
		}
		if f.mangaCategories == nil {
			f.mangaCategories = map[int][]int{}
		}
		var nodes []string
		for _, id := range downloadIDs(vars) {
			cats := slices.Clone(f.categories(id))
			for _, c := range add {
				if !slices.Contains(cats, c) {
					cats = append(cats, c)
				}
			}
			cats = slices.DeleteFunc(cats, func(c int) bool { return slices.Contains(remove, c) })
			f.mangaCategories[id] = cats
			nodes = append(nodes, fmt.Sprintf(`{"id":%d,"categories":{"nodes":[%s]}}`, id, f.categoryJSON(id)))
		}
		return `{"updateMangasCategories":{"mangas":[` + strings.Join(nodes, ",") + `]}}`, true
	case "RemoveLibraryMangas":
		if f.writeFailsLocked("RemoveLibraryMangas") {
			return "!书库写入失败（测试）", true
		}
		if f.removedMangas == nil {
			f.removedMangas = map[int]bool{}
		}
		var nodes []string
		for _, id := range vars["ids"].([]any) {
			n := int(id.(float64))
			f.removedMangas[n] = true
			nodes = append(nodes, fmt.Sprintf(`{"id":%d,"user":{"inLibrary":false}}`, n))
		}
		return `{"updateMangas":{"mangas":[` + strings.Join(nodes, ",") + `]}}`, true
	}
	return "", false
}

func categoryIDs(value any) []int {
	var ids []int
	values, _ := value.([]any)
	for _, id := range values {
		ids = append(ids, int(id.(float64)))
	}
	return ids
}

func (f *Server) inLibrary(id int) bool {
	_, added := f.libraryAddedAt[id]
	return id > 0 && !f.removedMangas[id] && (id <= f.Mangas || added)
}

func (f *Server) libraryIDs() []int {
	var ids []int
	for id := 1; id <= f.Mangas; id++ {
		if f.inLibrary(id) {
			ids = append(ids, id)
		}
	}
	for id := range f.libraryAddedAt {
		if id > f.Mangas && f.inLibrary(id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (f *Server) SetManga(id int, m Manga) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.mangaState == nil {
		f.mangaState = map[int]Manga{}
	}
	f.mangaState[id] = m
}

func (f *Server) SetNow(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Now = now
}

func (f *Server) manga(id int) Manga {
	if m, ok := f.mangaState[id]; ok {
		return m
	}
	if f.Describe != nil {
		return f.Describe(id, FakeManga(id))
	}
	return FakeManga(id)
}

func (f *Server) categories(id int) []int {
	f.initCategories()
	ids, overridden := f.mangaCategories[id]
	if !overridden && f.manga(id).Category != 0 {
		ids = []int{f.manga(id).Category}
	}
	var result []int
	for _, id := range ids {
		if _, exists := f.categoryState[id]; exists {
			result = append(result, id)
		}
	}
	return result
}

func (f *Server) categoryJSON(id int) string {
	var cats []string
	for _, id := range f.categories(id) {
		var meta []string
		c := f.categoryState[id]
		for _, key := range slices.Sorted(maps.Keys(c.Meta)) {
			meta = append(meta, fmt.Sprintf(`{"key":%q,"value":%q}`, key, c.Meta[key]))
		}
		cats = append(cats, fmt.Sprintf(`{"id":%d,"meta":[%s]}`, id, strings.Join(meta, ",")))
	}
	return strings.Join(cats, ",")
}

func (f *Server) libraryMangaJSON(id int) string {
	m := f.manga(id)
	for _, write := range f.writes {
		if slices.ContainsFunc(write.IDs, func(chapter int) bool { return chapter/1000 == id }) {
			m.Unread = 0
			for _, ch := range f.chapters(id) {
				if !ch.Read {
					m.Unread++
				}
			}
			break
		}
	}
	// Manga supplies its read time separately. Use the chapter-specific name and removal mark from the chapter with the latest read time.
	chapters := f.chapters(id)
	last, latestRead := Chapter{Name: "第 1 话"}, `null`
	for _, ch := range chapters {
		if ch.LastReadAt > last.LastReadAt {
			last = ch
		}
		if ch.Read {
			latestRead = fmt.Sprintf(`{"id":%d}`, ch.ID)
		}
	}
	lastRead := `null`
	if m.LastReadAt != 0 {
		meta := ""
		if at, ok := f.hiddenHistory[last.ID]; ok && last.ID != 0 {
			meta = fmt.Sprintf(`{"key":%q,"value":"%d"}`, HiddenKey, at)
		}
		lastRead = fmt.Sprintf(`{"name":%q,"meta":[%s],"user":{"lastReadAt":"%d"}}`, last.Name, meta, m.LastReadAt)
	}
	return fmt.Sprintf(`{"id":%d,"title":%q,"thumbnailUrl":"/api/v1/manga/%d/thumbnail","thumbnailUrlLastFetched":"%d","author":%q,"artist":null,"genre":%s,`+
		`"categories":{"nodes":[%s]},"user":{"inLibrary":%t,"inLibraryAt":"%d","unreadCount":%d,"downloadCount":%d,"lastReadChapter":%s,"latestReadChapter":%s},`+
		`"latestFetchedChapter":{"fetchedAt":"%d"},"latestUploadedChapter":{"uploadDate":"%d"},`+
		`"status":%q,"source":{"id":"%d","displayName":%q},"chapters":{"totalCount":%d}}`,
		id, m.Title, id, m.ThumbStamp, m.Author, genreJSON(m), f.categoryJSON(id), f.inLibrary(id), f.inLibraryAt(id), m.Unread, f.downloadCount(id), lastRead, latestRead,
		m.FetchedAt, m.FetchedAt*1000-5000, m.Status, m.Source, sourceName(m.Source), len(chapters))
}

func sourceName(id int) string {
	for _, source := range FakeSources {
		if source.ID == id {
			return source.Name
		}
	}
	return ""
}

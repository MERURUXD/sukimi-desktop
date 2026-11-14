package apitest

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// Category 是假服务端的分类，Meta 用来模拟其他客户端创建的隐藏分类。
type Category struct {
	ID              int
	Name            string
	Order           int
	Default         bool
	IncludeInUpdate string
	// IncludeInDownload 只记搁置分类建出来时的值，书库查询不返回
	IncludeInDownload string
	Meta              map[string]string
}

func (f *Server) initCategories() {
	if f.categoryState != nil {
		return
	}
	f.categoryState = map[int]Category{
		0: {ID: 0, Name: "Default", Default: true, IncludeInUpdate: "UNSET"},
		1: {ID: 1, Name: "在追", Order: 1, IncludeInUpdate: "UNSET"},
		2: {ID: 2, Name: "完结", Order: 2, IncludeInUpdate: "UNSET"},
	}
	f.nextCategoryID = 3
}

// SetCategories 模拟服务端已有的分类顺序和元数据，不与其他实例共用数据。
func (f *Server) SetCategories(categories []Category) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.categoryState = make(map[int]Category, len(categories))
	f.nextCategoryID = 1
	for _, category := range categories {
		category.Meta = maps.Clone(category.Meta)
		if category.IncludeInUpdate == "" {
			category.IncludeInUpdate = "UNSET"
		}
		f.categoryState[category.ID] = category
		f.nextCategoryID = max(f.nextCategoryID, category.ID+1)
	}
}

func (f *Server) orderedCategories() []Category {
	f.initCategories()
	result := slices.Collect(maps.Values(f.categoryState))
	slices.SortFunc(result, func(a, b Category) int {
		if order := cmp.Compare(a.Order, b.Order); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return result
}

func (f *Server) knownMangaIDs() []int {
	ids := make(map[int]bool, f.Mangas)
	for id := 1; id <= f.Mangas; id++ {
		ids[id] = true
	}
	for id := range f.mangaState {
		ids[id] = true
	}
	for id := range f.libraryAddedAt {
		ids[id] = true
	}
	for id := range f.mangaCategories {
		ids[id] = true
	}
	return slices.Collect(maps.Keys(ids))
}

func (f *Server) categoryInfoJSON(category Category) string {
	meta := make([]map[string]string, 0, len(category.Meta))
	for _, key := range slices.Sorted(maps.Keys(category.Meta)) {
		meta = append(meta, map[string]string{"key": key, "value": category.Meta[key]})
	}
	count := 0
	for _, id := range f.knownMangaIDs() {
		cats := f.categories(id)
		if slices.Contains(cats, category.ID) || category.Default && len(cats) == 0 {
			count++
		}
	}
	b, _ := json.Marshal(map[string]any{
		"id": category.ID, "name": category.Name, "order": category.Order, "default": category.Default,
		"includeInUpdate": category.IncludeInUpdate, "meta": meta, "mangas": map[string]int{"totalCount": count},
	})
	return string(b)
}

func (f *Server) categoryListJSON() string {
	var nodes []string
	for _, category := range f.orderedCategories() {
		nodes = append(nodes, f.categoryInfoJSON(category))
	}
	return `{"nodes":[` + strings.Join(nodes, ",") + `]}`
}

func (f *Server) serveCategoryManagement(op string, vars map[string]any) (string, bool) {
	switch op {
	case "CategoriesFull", "CreateCategory", "CreateShelfCategory", "TagShelfCategory", "UpdateCategory", "DeleteCategory", "MoveCategory":
	default:
		return "", false
	}
	f.initCategories()
	if op == "CategoriesFull" {
		return `{"categories":` + f.categoryListJSON() + `}`, true
	}
	if f.failWrites {
		return "!分类管理写入失败（测试）", true
	}
	if f.FailShelfTags > 0 && op == "TagShelfCategory" {
		f.FailShelfTags--
		return "!搁置标记写入失败（测试）", true
	}
	if op == "CreateCategory" || op == "CreateShelfCategory" {
		name, _ := vars["name"].(string)
		if strings.TrimSpace(name) == "" {
			return "!分类名称不能为空（测试）", true
		}
		order := 0
		for _, category := range f.categoryState {
			order = max(order, category.Order+1)
		}
		category := Category{ID: f.nextCategoryID, Name: name, Order: order, IncludeInUpdate: "UNSET"}
		if op == "CreateShelfCategory" {
			category.IncludeInUpdate, category.IncludeInDownload = "EXCLUDE", "EXCLUDE"
		}
		f.nextCategoryID++
		f.categoryState[category.ID] = category
		return `{"createCategory":{"category":` + f.categoryInfoJSON(category) + `}}`, true
	}
	id, valid := vars["id"].(float64)
	category, exists := f.categoryState[int(id)]
	if !valid || id != float64(int(id)) || !exists {
		if op == "DeleteCategory" && valid {
			return `{"deleteCategory":{"category":null}}`, true
		}
		return "!分类不存在（测试）", true
	}
	if category.Default {
		return "!默认分类不可修改（测试）", true
	}
	switch op {
	case "TagShelfCategory":
		key, _ := vars["key"].(string)
		category.Meta = maps.Clone(category.Meta)
		if category.Meta == nil {
			category.Meta = map[string]string{}
		}
		category.Meta[key] = "1"
		f.categoryState[category.ID] = category
		b, _ := json.Marshal(map[string]any{"categoryId": category.ID, "key": key, "value": "1"})
		return `{"setCategoryMeta":{"meta":` + string(b) + `}}`, true
	case "UpdateCategory":
		patch, _ := vars["patch"].(map[string]any)
		for key, value := range patch {
			if value == nil {
				continue
			}
			switch key {
			case "name":
				name, ok := value.(string)
				if !ok || strings.TrimSpace(name) == "" {
					return "!分类名称不能为空（测试）", true
				}
				category.Name = name
			case "includeInUpdate":
				state, ok := value.(string)
				if !ok || state != "UNSET" && state != "INCLUDE" && state != "EXCLUDE" {
					return "!分类更新规则无效（测试）", true
				}
				category.IncludeInUpdate = state
			default:
				return "!不支持的分类修改（测试）", true
			}
		}
		f.categoryState[category.ID] = category
		return `{"updateCategory":{"category":` + f.categoryInfoJSON(category) + `}}`, true
	case "DeleteCategory":
		if f.mangaCategories == nil {
			f.mangaCategories = map[int][]int{}
		}
		for _, mangaID := range f.knownMangaIDs() {
			cats := f.categories(mangaID)
			f.mangaCategories[mangaID] = slices.DeleteFunc(cats, func(c int) bool { return c == category.ID })
		}
		delete(f.categoryState, category.ID)
		return `{"deleteCategory":{"category":` + f.categoryInfoJSON(category) + `}}`, true
	case "MoveCategory":
		position, ok := vars["position"].(float64)
		categories := f.orderedCategories()
		from := slices.IndexFunc(categories, func(c Category) bool { return c.ID == category.ID })
		to := slices.IndexFunc(categories, func(c Category) bool { return float64(c.Order) == position })
		if !ok || to < 0 || categories[to].Default {
			return "!分类移动位置无效（测试）", true
		}
		categories = slices.Delete(categories, from, from+1)
		categories = slices.Insert(categories, to, category)
		var result []string
		for i, c := range categories {
			c.Order = i
			f.categoryState[c.ID] = c
			result = append(result, f.categoryInfoJSON(c))
		}
		return `{"updateCategoryOrder":{"categories":[` + strings.Join(result, ",") + `]}}`, true
	}
	return "", false
}

// CategoryList 是现在的分类，按顺序排；测试看搁置分类建没建、带没带标记。
func (f *Server) CategoryList() []Category {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.orderedCategories()
}

// MangaCategories 是作品现在所在的分类。
func (f *Server) MangaCategories(id int) []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.categories(id)
}

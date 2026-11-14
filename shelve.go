package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// 搁置（网页版 features/shelf）：不想读又不想移出书库的作品。Suwayomi 没有按作品关掉更新的设置，
// 只有分类能排除更新，所以每个账号用一个隐藏分类实现：第一次搁置时建出来（排除更新和下载），
// 再打上分类元数据 sukimi.shelf。只认元数据不认名称；两台设备同时建出多个时都算。
// 搁置分类不出书库标签、不进分类菜单和分类管理，作品的 categories 里也不带它，只记 shelved。

const shelfMetaKey = "sukimi.shelf"

var (
	iconArchive        = lucide(`<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>`)
	iconArchiveRestore = lucide(`<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h2"/><path d="M20 8v11a2 2 0 0 1-2 2h-2"/><path d="m9 15 3-3 3 3"/><path d="M12 12v9"/>`)
)

// isShelfCategory：分类元数据里有 sukimi.shelf 就是搁置分类。各个查询生成的元数据类型不同，按 GetKey 认。
func isShelfCategory[M any, P interface {
	*M
	GetKey() string
}](meta []M) bool {
	for i := range meta {
		if P(&meta[i]).GetKey() == shelfMetaKey {
			return true
		}
	}
	return false
}

// shelfSplit 把作品所在的分类分成用户的分类和是否搁置；shelf 说第 i 个是不是搁置分类。
func shelfSplit(n int, id func(int) int, shelf func(int) bool) (ids []int, shelved bool) {
	for i := range n {
		if shelf(i) {
			shelved = true
			continue
		}
		ids = append(ids, id(i))
	}
	return ids, shelved
}

// libraryCategories 是书库查询里用户看得到的分类，去掉搁置分类。
func libraryCategories(r *api.LibraryResponse) []category {
	var cats []category
	for _, c := range r.Categories.Nodes {
		if !isShelfCategory(c.Meta) {
			cats = append(cats, category{id: c.Id, name: c.Name, isDefault: c.Default})
		}
	}
	return cats
}

// shelveTargets 是 ids 里在书库的那些，不在书库的服务端本来就不检查更新，跳过。
func (a *app) shelveTargets(ids []int) []int {
	var out []int
	for _, id := range ids {
		if a.mangaByID(id) != nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func (a *app) isShelved(id int) bool {
	m := a.mangaByID(id)
	return m != nil && m.shelved
}

// allShelved：选中的书库作品都已搁置，按钮该变成取消。
func (a *app) allShelved(ids []int) bool {
	targets := a.shelveTargets(ids)
	for _, id := range targets {
		if !a.isShelved(id) {
			return false
		}
	}
	return len(targets) > 0
}

// shelveMenuItem 是作品的「搁置」开关（详情页「更多」、右键菜单）；只对书库里的作品显示。
func (a *app) shelveMenuItem(id int) []menuItem {
	if a.mangaByID(id) == nil {
		return nil
	}
	if a.isShelved(id) {
		return []menuItem{{label: "取消搁置", icon: iconArchiveRestore, do: func() { a.setShelved([]int{id}, false) }}}
	}
	return []menuItem{{label: "搁置", icon: iconArchive, do: func() { a.setShelved([]int{id}, true) }}}
}

// setShelved 搁置或取消一批书库作品；只动搁置分类，别的分类和标记照旧。写完重读书库。
func (a *app) setShelved(ids []int, on bool) {
	ids = a.shelveTargets(ids)
	if len(ids) == 0 || a.session == nil || !a.startLibraryWrite() {
		return
	}
	a.message = ""
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		err := shelve(ctx, s, ids, on)
		return func() {
			a.libraryWriting = false
			if err != nil {
				a.message = "没能修改搁置：" + err.Error()
			} else {
				a.toastNext = shelveDone(len(ids), on)
			}
			// 成功失败都重读：可能新建了分类，也可能只写成了一部分
			a.loadLibrary()
		}
	})
}

func shelveDone(n int, on bool) string {
	switch {
	case n == 1 && on:
		return "已搁置，自动更新会跳过它"
	case n == 1:
		return "已取消搁置"
	case on:
		return "已搁置 " + strconv.Itoa(n) + " 部，自动更新会跳过"
	}
	return "已取消 " + strconv.Itoa(n) + " 部的搁置"
}

// shelve 在后台跑：先取最新的分类（别的设备可能刚建过搁置分类，免得再建一个），没有就建。
func shelve(ctx context.Context, s *api.Session, ids []int, on bool) error {
	cats, err := api.CategoriesFull(ctx, s)
	if err == nil && (cats == nil || cats.Categories.Nodes == nil) {
		err = errors.New("服务端未返回分类列表")
	}
	if err != nil {
		return err
	}
	var shelf []int
	for _, c := range cats.Categories.Nodes {
		if isShelfCategory(c.Meta) {
			shelf = append(shelf, c.Id)
		}
	}
	slices.Sort(shelf)
	if !on {
		if len(shelf) == 0 {
			return nil
		}
		_, err := api.SetLibraryCategories(ctx, s, ids, nil, shelf)
		return err
	}
	if len(shelf) == 0 {
		id, err := createShelf(ctx, s)
		if err != nil {
			return err
		}
		shelf = []int{id}
	}
	_, err = api.SetLibraryCategories(ctx, s, ids, []int{shelf[0]}, nil)
	return err
}

// createShelf 建搁置分类并打上标记。没打上就成了普通分类，先补一次；两次都失败时，
// 确认这个新分类还是空的、也没被别处打上标记，才删掉，同网页版。
func createShelf(ctx context.Context, s *api.Session) (int, error) {
	r, err := api.CreateShelfCategory(ctx, s, "搁置")
	if err != nil {
		return 0, err
	}
	if r == nil || r.CreateCategory == nil {
		return 0, errors.New("创建搁置分类失败")
	}
	id := r.CreateCategory.Category.Id
	_, first := api.TagShelfCategory(ctx, s, id, shelfMetaKey)
	if first == nil {
		return id, nil
	}
	_, retry := api.TagShelfCategory(ctx, s, id, shelfMetaKey)
	if retry == nil {
		return id, nil
	}
	tagErr := fmt.Errorf("首次打标失败：%s；重试失败：%s", errText(first), errText(retry))
	if why := rollbackShelf(ctx, s, id); why != "" {
		return 0, fmt.Errorf("%w；新建分类（ID %d）清理未完成：%s。分类可能仍然保留，请检查", tagErr, id, why)
	}
	return 0, tagErr
}

// rollbackShelf 删掉刚建、没打上标记的分类；返回为什么没删，删掉了是空的。
func rollbackShelf(ctx context.Context, s *api.Session, id int) string {
	cats, err := api.CategoriesFull(ctx, s)
	if err != nil || cats == nil {
		return "无法确认新建分类的状态，已保留分类"
	}
	i := slices.IndexFunc(cats.Categories.Nodes, func(c api.CategoriesFullCategoriesCategoryNodeListNodesCategoryType) bool {
		return c.Id == id
	})
	switch {
	case i < 0:
		return "无法确认新建分类的状态，已保留分类"
	case cats.Categories.Nodes[i].Mangas.TotalCount != 0:
		return "新建分类已有作品，已保留分类"
	case isShelfCategory(cats.Categories.Nodes[i].Meta):
		return "新建分类已有搁置标记，已保留分类"
	}
	if d, err := api.DeleteCategory(ctx, s, id); err != nil || d == nil || d.DeleteCategory == nil || d.DeleteCategory.Category == nil {
		return "无法确认新建分类已删除"
	}
	return ""
}

func errText(err error) string { return strings.TrimSpace(err.Error()) }

// showQueuedToast 把后台写完时要说的一句话弹出来。
func (a *app) showQueuedToast(c *ui.Context) {
	if a.toastNext != "" {
		c.Toast(a.toastNext)
		a.toastNext = ""
	}
}

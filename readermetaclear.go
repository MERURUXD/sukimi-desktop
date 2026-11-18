package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// 设置页里统计、清除按作品记住的阅读设置（同网页版「按漫画记住」那一节）。

type layoutIndex struct {
	loading, clearing, confirm bool
	loaded                     bool
	ids                        []int // 单独记了阅读设置的作品
	err, done                  string
}

// openLayoutIndex 在设置页第一次显示时开始统计；阅读器里又记了新的作品就作废重数。
func (a *app) openLayoutIndex() *layoutIndex {
	if a.layoutIndex == nil && a.session != nil {
		a.layoutIndex = &layoutIndex{}
		a.loadLayoutIndex()
	}
	return a.layoutIndex
}

func (a *app) loadLayoutIndex() {
	x := a.layoutIndex
	if x == nil || x.loading || x.clearing {
		return
	}
	x.loading, x.err = true, ""
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		ids, err := rememberedMangas(ctx, s)
		return func() {
			if a.layoutIndex != x {
				return
			}
			x.loading = false
			if err != nil {
				x.err = "没数出来：" + err.Error()
				return
			}
			x.ids, x.loaded = ids, true
		}
	})
}

func rememberedMangas(ctx context.Context, s *api.Session) ([]int, error) {
	res, err := api.ReaderMetaIndex(ctx, s)
	if err != nil {
		return nil, err
	}
	var ids []int
	for _, m := range res.Mangas.Nodes {
		for _, kv := range m.Meta {
			if strings.HasPrefix(kv.Key, readerMetaPrefix) {
				ids = append(ids, m.Id)
				break
			}
		}
	}
	return ids, nil
}

// clearLayouts 删掉所有作品单独记的阅读设置。清除前重新取一遍名单，刚记上的也一起删。
func (a *app) clearLayouts() {
	x := a.layoutIndex
	if x == nil || x.clearing || a.metaWrites.busy() {
		return
	}
	x.confirm, x.clearing, x.err, x.done = false, true, "", ""
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		ids, err := rememberedMangas(ctx, s)
		if err == nil && len(ids) > 0 {
			_, err = api.ClearReaderMeta(ctx, s, ids, []string{readerMetaPrefix})
		}
		return func() {
			if a.layoutIndex != x {
				return
			}
			x.clearing = false
			if err != nil {
				x.err = "清除失败：" + err.Error()
				return
			}
			x.ids, x.done = nil, "已清除，所有作品改用上面的默认"
			if d := a.detail; d != nil {
				d.readerMeta = nil
			}
		}
	})
}

func (a *app) layoutIndexRow(c *ui.Context) {
	x := a.openLayoutIndex()
	if x == nil {
		return
	}
	n := len(x.ids)
	hint := "阅读器里改的阅读方式、方向和缩放按作品保存"
	switch {
	case x.loading:
		hint = "正在统计…"
	case x.clearing:
		hint = "正在清除…"
	case x.err != "":
		hint = x.err
	case x.confirm:
		hint = fmt.Sprintf("%d 部作品的阅读方式、方向和缩放会从服务端删除，所有设备（含网页版）都改用这里的默认", n)
	case x.done != "":
		hint = x.done
	case n > 0:
		hint = fmt.Sprintf("已记住 %d 部作品的单独设置", n)
	}
	settingRow(c, "单独记住的作品", hint, func() {
		ui.Row(c).Gap(8).Shrink(0).Children(func() {
			switch {
			case x.err != "" && !x.clearing:
				softButton(c, "重试").OnClick(func() {
					if x.loaded {
						a.clearLayouts()
					} else {
						a.loadLayoutIndex()
					}
				})
			case x.confirm:
				softButton(c, "取消").OnClick(func() { x.confirm = false })
				softButton(c, "全部清除").OnClick(a.clearLayouts)
			case n > 0 && !x.loading:
				busy := x.clearing || a.metaWrites.busy()
				b := softButton(c, "清除").Disabled(busy).OnClick(func() { x.confirm, x.done = true, "" })
				if a.metaWrites.busy() {
					b.Tooltip("还有阅读设置在保存，稍后再清")
				}
			}
		})
	})
}

package main

import (
	"context"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 设置页里统计、清除按作品记住的阅读设置（同网页版「按漫画记住」那一节）。

// 统计只是显示用的快照：每次进设置 › 阅读、阅读器里的写入结束都重数。清除本身的状态在
// metaWriter 上（clearing），和写入排在同一队里，不随统计作废。
type layoutIndex struct {
	loading, confirm bool
	loaded           bool
	ids              []int // 单独记了阅读设置的作品
	done             string
	// 统计失败和清除失败分开记：统计的「重试」只重数，绝不能走到删除
	countErr, clearErr string
}

// openLayoutIndex 在设置页第一次显示时开始统计。
func (a *app) openLayoutIndex() *layoutIndex {
	if a.layoutIndex == nil && a.session != nil {
		a.layoutIndex = &layoutIndex{}
		a.loadLayoutIndex()
	}
	return a.layoutIndex
}

func (a *app) loadLayoutIndex() {
	x := a.layoutIndex
	if x == nil || x.loading || a.metaWrites.clearing {
		return
	}
	x.loading, x.countErr, x.clearErr, x.confirm = true, "", "", false
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		ids, err := rememberedMangas(ctx, s)
		return func() {
			if a.layoutIndex != x {
				return
			}
			x.loading = false
			if err != nil {
				x.countErr = a.messages().ReaderMetaCountFailed(errorDetail(a.messages(), err))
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

// clearLayouts 删掉所有作品单独记的阅读设置。清除前重新取一遍名单，刚记上的也一起删；
// 清除期间阅读器里改的排在后面，清完才写。
func (a *app) clearLayouts() {
	w := &a.metaWrites
	if a.session == nil || w.busy() {
		return
	}
	if x := a.layoutIndex; x != nil {
		x.confirm, x.clearErr, x.done = false, "", ""
	}
	w.clearing = true
	s, ctx, gen, start := a.session, a.sessionCtx, a.gen, w.seq
	a.later(func() func() {
		ids, err := rememberedMangas(ctx, s)
		if err == nil && len(ids) > 0 {
			_, err = api.ClearReaderMeta(ctx, s, ids, []string{readerMetaPrefix})
		}
		return func() {
			if gen != a.gen {
				return
			}
			w.clearing = false
			if err == nil {
				// 旧的作品设置作废；清除期间又改的排在队里，清完就写上，缓存里留着它们
				w.clears, w.clearedAt = w.clears+1, start
				ds := []*detail{a.detail}
				if r := a.reader; r != nil {
					ds = append(ds, r.d)
				}
				for _, d := range ds {
					if d != nil {
						d.readerMeta = w.since(d.m.id, start)
					}
				}
			}
			if x := a.layoutIndex; x != nil {
				if err != nil {
					x.clearErr = a.messages().ReaderMetaClearFailed(errorDetail(a.messages(), err))
				} else {
					x.ids, x.done = nil, a.messages().ReaderMetaCleared()
				}
			}
			for id := range w.queued {
				a.sendLayout(id)
			}
			if a.quitting == quitFlushing {
				a.finishTrackingQuit()
			}
		}
	})
}

func (a *app) layoutIndexRow(c *ui.Context) {
	m := locales.In(c.Locale())
	if a.settingsFresh && a.layoutIndex != nil {
		a.loadLayoutIndex() // 进这一栏时重数：网页版、别的设备可能记过
	}
	x := a.openLayoutIndex()
	if x == nil {
		return
	}
	n := len(x.ids)
	hint := m.ReaderMetaHint()
	switch {
	case x.loading:
		hint = m.ReaderMetaCounting()
	case a.metaWrites.clearing:
		hint = m.ReaderMetaClearing()
	case x.countErr != "":
		hint = x.countErr
	case x.clearErr != "":
		hint = x.clearErr
	case x.confirm:
		hint = m.ReaderMetaConfirm(n)
	case x.done != "":
		hint = x.done
	case n > 0:
		hint = m.ReaderMetaRemembered(n)
	}
	settingRow(c, m.ReaderMetaRememberedManga(), hint, func() {
		ui.Row(c).Gap(8).Shrink(0).Children(func() {
			switch {
			case a.metaWrites.clearing || x.loading:
			case x.countErr != "":
				softButton(c, m.ReaderRetry()).OnClick(a.loadLayoutIndex)
			case x.clearErr != "":
				// 清除失败后再清也要重新确认一次
				softButton(c, m.ReaderClearAgain()).OnClick(func() { x.confirm, x.clearErr = true, "" })
			case x.confirm:
				softButton(c, m.ReaderCancel()).OnClick(func() { x.confirm = false })
				softButton(c, m.ReaderClearAll()).OnClick(a.clearLayouts)
			case n > 0:
				b := softButton(c, m.ReaderClear()).Disabled(a.metaWrites.busy()).OnClick(func() { x.confirm, x.done = true, "" })
				if a.metaWrites.busy() && !a.metaWrites.clearing {
					b.Tooltip(m.ReaderClearBusy())
				}
			}
		})
	})
}

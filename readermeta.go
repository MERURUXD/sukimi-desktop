package main

import (
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

// 按作品记住的阅读方式：模式、方向、缩放存在作品元数据里，键名和取值与网页版
// features/reader/remote.ts 逐字一致，两边改的互相认得。其余阅读偏好仍是本机全局设置。

const readerMetaPrefix = "sukimi.reader."

// 打开阅读器时页面列表到了之后最多再等作品设置这么久，过了就按记着的打开
var readerMetaWait = 2 * time.Second

// 网页版的取值；别的客户端或旧版本写的认不出来的值一律不用
var readerMetaValid = map[string][]string{
	"mode": {"single", "double", "vertical", "webtoon"},
	"dir":  {"ltr", "rtl"},
	"fit":  {"screen", "width", "height", "original"},
}

// 按这个顺序套用：模式要用到方向
var readerMetaFields = []string{"dir", "mode", "fit"}

// readerMetaKey 是元数据键；perDevice 时写带设备类型的键，桌面端一律算「电脑」
func readerMetaKey(field string, perDevice bool) string {
	if perDevice {
		return readerMetaPrefix + "desktop." + field
	}
	return readerMetaPrefix + field
}

// layout 是阅读器里按作品记住的那部分。
type layout struct {
	mode  string // rtl / ltr / strip
	dir   string // 分页方向；长条时记着切回分页用哪个方向
	twoUp bool   // 分页时双页
	gap   bool   // 长条页间留缝
	fit   string
}

func (c *config) layout() layout {
	return layout{mode: c.reading(), dir: c.pagedDir(), twoUp: c.ReaderDouble, gap: c.ReaderGap, fit: c.readerFit()}
}

func (c *config) setLayout(l layout) {
	c.PagedDir, c.Reading = l.dir, l.mode
	c.ReaderDouble, c.ReaderGap, c.ReaderFit = l.twoUp, l.gap, l.fit
}

// fields 换成网页版的说法：分页的单页 / 双页，长条的纵向连续（留缝）/ Webtoon（无缝）。
func (l layout) fields() map[string]string {
	mode := "single"
	switch {
	case l.mode == "strip" && l.gap:
		mode = "vertical"
	case l.mode == "strip":
		mode = "webtoon"
	case l.twoUp:
		mode = "double"
	}
	return map[string]string{"mode": mode, "dir": l.dir, "fit": l.fit}
}

func (l *layout) apply(field, value string) {
	switch field {
	case "dir":
		l.dir = value
		if l.mode != "strip" {
			l.mode = value
		}
	case "mode":
		switch value {
		case "single", "double":
			l.mode, l.twoUp = l.dir, value == "double"
		case "vertical", "webtoon":
			l.mode, l.gap = "strip", value == "vertical"
		}
	case "fit":
		l.fit = value
	}
}

// withMeta 把作品元数据盖在默认值上；perDevice 时电脑自己的键优先，没有再用通用键。
func (l layout) withMeta(meta map[string]string, perDevice bool) layout {
	for _, f := range readerMetaFields {
		for _, key := range []string{readerMetaKey(f, true), readerMetaKey(f, false)} {
			if key == readerMetaKey(f, true) && !perDevice {
				continue
			}
			if v := meta[key]; slices.Contains(readerMetaValid[f], v) {
				l.apply(f, v)
				break
			}
		}
	}
	return l
}

func (c *config) rememberLayout() bool { return c.ReaderRemember != "off" }

// 写入：每部作品同时只有一个请求在途，后改的值排在它后面，送达顺序就是修改顺序；
// 排着时又改同一个键只留最新的。状态都在界面线程上，换账号时整个丢掉。
type metaWriter struct {
	queued map[int]map[string]string
	flying map[int]map[string]string
	// 每次改动的序号和值：打开途中才写完的改动，查回来的旧值也盖不掉它
	seq     int
	changed map[int]map[string]metaChange
	// 正在清除所有作品的阅读设置：这期间改的排着，清完再发，免得先写上又被清掉
	clearing bool
	// 清除成功的次数和那次开始时的改动序号：序号之前的改动连同服务端存着的都已删掉，
	// 跨过一次清除查回来的元数据作废，只认之后的改动
	clears, clearedAt int
}

type metaChange struct {
	value string
	seq   int
}

// since 返回序号 seq 之后改过的键
func (w *metaWriter) since(id, seq int) map[string]string {
	out := map[string]string{}
	for k, c := range w.changed[id] {
		if c.seq > seq {
			out[k] = c.value
		}
	}
	return out
}

// pending 是还没确认写上的键，打开阅读器时盖在服务端查回来的值上
func (w *metaWriter) pending(id int) map[string]string {
	out := maps.Clone(w.flying[id])
	if out == nil {
		out = map[string]string{}
	}
	maps.Copy(out, w.queued[id])
	return out
}

func (w *metaWriter) busy() bool { return w.clearing || len(w.queued) > 0 || len(w.flying) > 0 }

// keepLayout 记下阅读器里改的阅读方式。按作品记住且连着服务端时只写这部作品改了的那几项，
// 不动全局默认（同网页版）；否则改全局默认。
func (a *app) keepLayout(before layout) {
	r := a.reader
	if !a.cfg.rememberLayout() || a.session == nil {
		a.cfg.setLayout(r.layout)
		a.saveConfig()
		return
	}
	old, now := before.fields(), r.layout.fields()
	set := map[string]string{}
	for _, f := range readerMetaFields {
		if old[f] != now[f] {
			set[readerMetaKey(f, a.cfg.ReaderPerDevice)] = now[f]
		}
	}
	if len(set) == 0 {
		return
	}
	id := r.d.m.id
	a.layoutIndex = nil // 设置页的统计作废，下次打开重数
	if r.d.readerMeta == nil {
		r.d.readerMeta = map[string]string{}
	}
	maps.Copy(r.d.readerMeta, set)
	w := &a.metaWrites
	if w.queued == nil {
		w.queued, w.flying, w.changed = map[int]map[string]string{}, map[int]map[string]string{}, map[int]map[string]metaChange{}
	}
	if w.queued[id] == nil {
		w.queued[id] = map[string]string{}
	}
	if w.changed[id] == nil {
		w.changed[id] = map[string]metaChange{}
	}
	w.seq++
	for k, v := range set {
		w.queued[id][k] = v
		w.changed[id][k] = metaChange{v, w.seq}
	}
	a.sendLayout(id)
}

func (a *app) sendLayout(id int) {
	w := &a.metaWrites
	if w.clearing || len(w.flying[id]) > 0 || len(w.queued[id]) == 0 {
		return
	}
	sent := w.queued[id]
	delete(w.queued, id)
	w.flying[id] = sent
	metas := make([]api.MetaInput, 0, len(sent))
	for _, k := range slices.Sorted(maps.Keys(sent)) {
		metas = append(metas, api.MetaInput{Key: k, Value: sent[k]})
	}
	s, ctx, gen := a.session, a.sessionCtx, a.gen
	a.later(func() func() {
		res, err := api.SetReaderMeta(ctx, s, id, metas)
		if err == nil {
			got := map[string]string{}
			if res.SetMangaMetas != nil {
				for _, m := range res.SetMangaMetas.Metas {
					if m.MangaId == id {
						got[m.Key] = m.Value
					}
				}
			}
			for k, v := range sent {
				if got[k] != v {
					err = errors.New(a.messages().ReaderServerUnconfirmed())
				}
			}
		}
		return func() {
			if gen != a.gen {
				return // 换了账号，旧账号的写入结果不再管
			}
			delete(w.flying, id)
			a.layoutIndex = nil // 设置页的统计可能在写上之前数的，写完再数一次
			if err != nil {
				// 不退回界面：阅读器里照新的看，下次打开按服务端存着的来
				if r := a.reader; r != nil && r.d.m.id == id {
					r.notice = a.messages().ReaderLayoutSaveFailed(errorDetail(a.messages(), err))
				}
			}
			a.sendLayout(id)
			if a.quitting == quitFlushing {
				a.finishTrackingQuit()
			}
		}
	})
}

// readerLayout 是打开一部作品时用的阅读方式：全局默认，按作品记住时再盖上元数据和还没写上的改动。
func (a *app) readerLayout(d *detail) layout {
	l := a.cfg.layout()
	if !a.cfg.rememberLayout() || a.session == nil {
		return l
	}
	meta := maps.Clone(d.readerMeta)
	if meta == nil {
		meta = map[string]string{}
	}
	maps.Copy(meta, a.metaWrites.pending(d.m.id))
	return l.withMeta(meta, a.cfg.ReaderPerDevice)
}

// metaLoader 在后台取这部作品的元数据；不记或没连服务端时返回 nil。取不到时不挡着打开，
// 沿用这次会话里记着的值。
func (a *app) metaLoader(d *detail) func() (map[string]string, error) {
	if !a.cfg.rememberLayout() || a.session == nil {
		return func() (map[string]string, error) { return nil, nil }
	}
	s, ctx, id := a.session, a.sessionCtx, d.m.id
	return func() (map[string]string, error) {
		res, err := api.ReaderMangaMeta(ctx, s, id)
		if err != nil {
			return nil, err
		}
		meta := map[string]string{}
		for _, m := range res.Manga.Meta {
			meta[m.Key] = m.Value
		}
		return meta, nil
	}
}

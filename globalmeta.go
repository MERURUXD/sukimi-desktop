package main

import (
	"errors"
	"log"
	"regexp"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// markState 维护与网页版共用的服务端全局元数据标记（键格式见 internal/marks）；
// rev 递增驱动派生缓存重算。
type markState struct {
	// 旧服务端没有账号查询时和网页版一样用 0（单用户）；
	// 别的原因查不到时标记功能禁用：回落成 0 会误写到其他账号的键下
	user    *int
	noUser  bool
	asking  bool
	waiting []func()

	values map[string]string
	loads  map[string]*markLoad
	cached map[string]bool // 值来自本机快照的功能（marksnap.go），只用来显示

	pending map[string]bool // 正在写入或删除的键，防止重复提交
	// 键 → 本机最近一次写成的序号。读取带着发出时的序号，回来时比它新写过的键以本机为准，
	// 不然写之前发出的读取会把刚写的盖回去
	wrote map[string]int
	seq   int
	rev   int

	times    map[string]map[int]int64
	timesRev int
	nsfw     marks.NSFWMarks
	nsfwRev  int
	// 键 → 排着队或正在发的标签写入数（tags.go 先改本机再发）。不为 0 时重读不盖它，写完再记 wrote
	inflight map[string]int
	tags     map[int]marks.TagEdit
	tagsRev  int
}

type markLoad struct {
	busy, ok bool
	again    bool // 并发请求读取时标记，本次完成后再重读
	err      string
}

var errNoMarkUser = errors.New("还没取得当前账号，无法保存标记")

func (a *app) loadMarks(feature string) {
	m := &a.marks
	if m.user == nil {
		a.askMarkUser(func() { a.loadMarks(feature) })
		return
	}
	if m.loads == nil {
		m.loads = map[string]*markLoad{}
	}
	l := m.loads[feature]
	if l == nil {
		l = &markLoad{}
		m.loads[feature] = l
	}
	if l.busy {
		l.again = true
		return
	}
	l.busy = true
	prefix, sent := marks.Prefix(feature, *m.user), m.seq
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.GlobalMetas(ctx, s, prefix)
		if err == nil && (r == nil || r.Metas.Nodes == nil) {
			err = catalogError(locales.Messages.LibraryErrorMissingMarks)
		}
		return func() {
			l.busy = false
			if l.again {
				l.again = false
				defer a.loadMarks(feature)
			}
			if err != nil {
				l.err = errorDetail(a.messages(), err)
				a.flushNotices()
				return
			}
			fresh := map[string]string{}
			for _, n := range r.Metas.Nodes {
				if strings.HasPrefix(n.Key, prefix) {
					fresh[n.Key] = n.Value
				}
			}
			if m.values == nil {
				m.values = map[string]string{}
			}
			for key := range m.values {
				if _, ok := fresh[key]; !ok && strings.HasPrefix(key, prefix) && m.wrote[key] <= sent && m.inflight[key] == 0 {
					delete(m.values, key)
				}
			}
			for key, value := range fresh {
				if m.wrote[key] <= sent && m.inflight[key] == 0 {
					m.values[key] = value
				}
			}
			l.ok, l.err = true, ""
			m.rev++
			a.marksChanged(feature, true)
			// 内容没变时 marksChanged 不触发 checkAway，这里补上
			if feature == marks.Favorite {
				a.checkAway()
			}
		}
	})
}

func (a *app) askMarkUser(then func()) {
	m := &a.marks
	m.waiting = append(m.waiting, then)
	if m.asking {
		return
	}
	m.asking = true
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.CurrentUser(ctx, s)
		return func() {
			m.asking = false
			waiting := m.waiting
			m.waiting = nil
			id := 0
			switch {
			case err != nil && legacyServer(err):
			case err != nil || r == nil || r.User.Id < 0:
				m.noUser = true
				a.flushNotices()
				return
			default:
				id = r.User.Id
			}
			m.user, m.noUser = &id, false
			for _, f := range waiting {
				f()
			}
		}
	})
}

// 对齐网页版 auth.ts 的 isMissingField，识别旧版无 user 查询的服务端。
func legacyServer(err error) bool {
	return missingField.MatchString(err.Error())
}

var missingField = regexp.MustCompile(`(?i)FieldUndefined|Cannot query field|is undefined`)

// 包括还在查当前账号的阶段：那时读取尚未真正发出。
func (a *app) marksLoading(feature string) bool {
	l := a.marks.loads[feature]
	return a.marks.asking || l != nil && l.busy
}

func (a *app) marksReady(feature string) bool {
	l := a.marks.loads[feature]
	return a.marks.user != nil && l != nil && l.ok
}

func (a *app) markTimes(feature string) map[int]int64 {
	m := &a.marks
	if m.times == nil || m.timesRev != m.rev {
		m.times, m.timesRev = map[string]map[int]int64{}, m.rev
	}
	if t, ok := m.times[feature]; ok {
		return t
	}
	t := map[int]int64{}
	if m.user != nil {
		t = marks.Times(feature, *m.user, m.values)
	}
	m.times[feature] = t
	return t
}

func (a *app) markPending(feature string, id int) bool {
	return a.marks.user != nil && a.marks.pending[marks.Key(feature, *a.marks.user, id)]
}

func (a *app) setMark(feature string, id int, value string, done func(error)) {
	a.writeMarks(feature, []int{id}, &value, done)
}

func (a *app) setMarks(feature string, ids []int, value string, done func(error)) {
	a.writeMarks(feature, ids, &value, done)
}

// 服务端对不存在的键也视为删除成功。
func (a *app) deleteMarks(feature string, ids []int, done func(error)) {
	a.writeMarks(feature, ids, nil, done)
}

// value 为 nil 表示删除；不抢先改本机状态，写入成功后再更新本地缓存。
func (a *app) writeMarks(feature string, ids []int, value *string, done func(error)) {
	m := &a.marks
	if m.user == nil {
		done(errNoMarkUser)
		return
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = marks.Key(feature, *m.user, id)
	}
	a.writeMarkKeys(feature, keys, value, done)
}

// 直接按键名批量写删（NSFW 等非标准键格式用）；若所有键均在 pending 中则直接返回且不调用 done。
func (a *app) writeMarkKeys(feature string, all []string, value *string, done func(error)) {
	m := &a.marks
	if m.user == nil {
		done(errNoMarkUser)
		return
	}
	var keys []string
	for _, key := range all {
		if !m.pending[key] && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return
	}
	if m.pending == nil {
		m.pending = map[string]bool{}
	}
	for _, key := range keys {
		m.pending[key] = true
	}
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		var err error
		switch {
		case value != nil && len(keys) == 1:
			_, err = api.SetGlobalMeta(ctx, s, keys[0], *value)
		case value != nil:
			metas := make([]api.MetaInput, len(keys))
			for i, key := range keys {
				metas[i] = api.MetaInput{Key: key, Value: *value}
			}
			_, err = api.SetGlobalMetas(ctx, s, metas)
		default:
			_, err = api.DeleteGlobalMetas(ctx, s, keys)
		}
		return func() {
			for _, key := range keys {
				delete(m.pending, key)
			}
			if err == nil {
				m.seq++
				if m.values == nil {
					m.values = map[string]string{}
				}
				if m.wrote == nil {
					m.wrote = map[string]int{}
				}
				for _, key := range keys {
					m.wrote[key] = m.seq
					if value != nil {
						m.values[key] = *value
					} else {
						delete(m.values, key)
					}
				}
				m.rev++
				a.marksChanged(feature, false)
			}
			done(err)
		}
	})
}

// rereadMarkKeys 只重读给定键（不整段重读）：写入部分失败时用它纠正失败的那一批，
// 已经落地的键不会因为重读被服务端的旧值盖回去。读成功就按它在本地覆盖。
func (a *app) rereadMarkKeys(feature string, keys []string) {
	m := &a.marks
	if m.user == nil || len(keys) == 0 {
		return
	}
	sent := m.seq
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.GlobalMetasByKeys(ctx, s, keys)
		if err == nil && (r == nil || r.Metas.Nodes == nil) {
			err = catalogError(locales.Messages.LibraryErrorMissingMarks)
		}
		return func() {
			if err != nil {
				log.Printf("标签重读失败，本机先留着当前值：%v", err)
				a.flushNotices()
				return
			}
			fresh := make(map[string]string, len(r.Metas.Nodes))
			for _, n := range r.Metas.Nodes {
				fresh[n.Key] = n.Value
			}
			if m.values == nil {
				m.values = map[string]string{}
			}
			changed := false
			for _, key := range keys {
				// 读发出之后又写过、或还有在途写入的键不下结论
				if m.wrote[key] > sent || m.inflight[key] > 0 {
					continue
				}
				if value, ok := fresh[key]; ok {
					if old, had := m.values[key]; had && old == value {
						continue
					}
					m.values[key] = value
				} else if _, had := m.values[key]; had {
					delete(m.values, key)
				} else {
					continue
				}
				changed = true
			}
			if !changed {
				return
			}
			m.rev++
			a.marksChanged(feature, true)
		}
	})
}

// fetched 表示来自远端重读而非本地写入。
func (a *app) marksChanged(feature string, fetched bool) {
	a.persistMarks()
	switch feature {
	case marks.Later:
		a.syncLater(fetched)
	case marks.Favorite:
		a.checkAway()
		a.flushNotices()
	case marks.Tags:
		a.indexTags()
	case marks.NSFW:
		a.flushNotices()
	}
}

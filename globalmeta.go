package main

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// markState 是当前账号的作品标记（稍后再看等），和网页版共用服务端的全局元数据，键名见 internal/marks。
// 按功能整批读（按键前缀查），写是一次一键、删是一批；有变化就加 rev，书库缓存和各页据此重算。
type markState struct {
	// 当前账号 id。旧服务端没有账号查询时和网页版一样用 0（单用户）；
	// 别的原因查不到时标记功能都不可用：回落成 0 会写到别的账号的键下
	user    *int
	noUser  bool
	asking  bool
	waiting []func() // 等账号查到后再做的读取

	values  map[string]string    // 读过的功能下的全部键
	loads   map[string]*markLoad // 功能 → 读取状态
	pending map[string]bool      // 正在写或删的键：按钮置灰，不重复发
	// 键 → 本机最近一次写成的序号。读取带着发出时的序号，回来时比它新写过的键以本机为准，
	// 不然写之前发出的读取会把刚写的盖回去
	wrote map[string]int
	seq   int
	rev   int

	times    map[string]map[int]int64 // markTimes 的结果，rev 变了重算
	timesRev int
	nsfw     marks.NSFWMarks // nsfwMarks 的结果，rev 变了重算
	nsfwRev  int
	// 键 → 排着队或正在发的标签写入数（tags.go 先改本机再发）。不为 0 时重读不盖它，写完再记 wrote
	inflight map[string]int
	tags     map[int]marks.TagEdit // tagEdits 的结果，rev 变了重算
	tagsRev  int
}

type markLoad struct {
	busy, ok bool
	again    bool // 读取途中又要读（如迁移刚搬了标记）：这次回来后再读一遍
	err      string
}

var errNoMarkUser = errors.New("还没取得当前账号，无法保存标记")

// loadMarks 重新读某功能的全部标记；头一次先查当前账号。读完调 marksChanged。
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
			err = errors.New("服务端未返回标记")
		}
		return func() {
			l.busy = false
			if l.again {
				l.again = false
				defer a.loadMarks(feature)
			}
			if err != nil {
				l.err = err.Error()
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
		}
	})
}

// askMarkUser 查当前账号，查到后做 then。查不到就记下，功能不显示；下次读取时再查。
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

// legacyServer：服务端没有 user 查询（旧版单用户服务端），判断照网页版 auth.ts 的 isMissingField。
func legacyServer(err error) bool {
	return missingField.MatchString(err.Error())
}

var missingField = regexp.MustCompile(`(?i)FieldUndefined|Cannot query field|is undefined`)

// marksReady：某功能的标记读到过，可以显示和改了。
func (a *app) marksReady(feature string) bool {
	l := a.marks.loads[feature]
	return a.marks.user != nil && l != nil && l.ok
}

// markTimes 是某功能的「作品 id → 时间（秒）」，没读到时是空的。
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

// markPending：这部作品的这个标记正在写。
func (a *app) markPending(feature string, id int) bool {
	return a.marks.user != nil && a.marks.pending[marks.Key(feature, *a.marks.user, id)]
}

// setMark 写一个标记；done 在界面线程上调，写成了 err 是 nil。
func (a *app) setMark(feature string, id int, value string, done func(error)) {
	a.writeMarks(feature, []int{id}, &value, done)
}

// setMarks 给一批作品写同一个值，一个请求写完（多选设特别关心）。
func (a *app) setMarks(feature string, ids []int, value string, done func(error)) {
	a.writeMarks(feature, ids, &value, done)
}

// deleteMarks 删一批标记，没有的键服务端照样当成功。
func (a *app) deleteMarks(feature string, ids []int, done func(error)) {
	a.writeMarks(feature, ids, nil, done)
}

// writeMarks：value 为 nil 是删。写成后才改本机的值（和网页版一样不抢先改），
// 失败时什么都不动，按钮回到原样。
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

// writeMarkKeys 同 writeMarks，直接给键（NSFW 的键不是「功能.账号.作品」那一种）。
// 正在写的键跳过；全都在写时什么都不发，也不调 done。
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

// marksChanged 在某功能的标记变了以后同步用到它的页面；fetched 表示是重新读的（不是本机写的）。
func (a *app) marksChanged(feature string, fetched bool) {
	switch feature {
	case marks.Later:
		a.syncLater(fetched)
	case marks.Favorite:
		a.checkAway()
	case marks.Tags:
		a.indexTags()
	}
}

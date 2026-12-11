package main

import (
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// 标记快照：上次读到的作品标记（稍后再看、特别关心、NSFW、自建标签）和当前账号 id。
// 带着已存的令牌连上服务端后先按它显示（NSFW 模糊与首页隐藏、特别关心列表、标签），不用等标记读回来；
// 写标记、按标记自动做事（稍后再看自动移出、离开提醒、系统通知）仍等最新的（marksReady）。
// 账号 id 可以直接用：快照在登录、退出登录、换服务端时删掉，恢复的会话一定是同一个账号。
const (
	marksSnapName   = "marks"
	marksSnapFormat = "2"
)

type marksSnap struct {
	User     int               `json:"user"`
	Features []string          `json:"features"` // 读到过的功能，只有这些的值可信
	Values   map[string]string `json:"values"`
}

// persistMarks 在标记变了以后存一份：只存读到过（或本来就从快照来）的功能。
func (a *app) persistMarks() {
	m := &a.marks
	if a.snaps == nil || m.user == nil || a.personalMarksActive() {
		return
	}
	s := marksSnap{User: *m.user, Values: map[string]string{}}
	for _, f := range []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags} {
		if !a.marksShown(f) {
			continue
		}
		s.Features = append(s.Features, f)
		prefix := marks.Prefix(f)
		for k, v := range m.values {
			if strings.HasPrefix(k, prefix) {
				s.Values[k] = v
			}
		}
	}
	if len(s.Features) > 0 {
		a.saveSnap(marksSnapName, marksSnapFormat, s)
	}
}

// marksShown：可以按标记显示了——最新的已读到，或有上次存下的。
func (a *app) marksShown(feature string) bool {
	return a.personalMarksKnown() && (a.marksReady(feature) || a.marks.user != nil && a.marks.cached[feature])
}

// showMarksSnap 在带着已存的令牌恢复会话后调用；已经读到最新的功能不用快照。
func (a *app) showMarksSnap() {
	if a.snaps == nil {
		return
	}
	snaps, server := a.snaps, a.account
	a.later(func() func() {
		var s marksSnap
		if !snaps.Load(marksSnapName, server, marksSnapFormat, &s) {
			return nil
		}
		return func() { a.applyMarksSnap(s) }
	})
}

func (a *app) applyMarksSnap(s marksSnap) {
	m := &a.marks
	if m.user == nil {
		user := s.User
		m.user, m.noUser = &user, false
	}
	if *m.user != s.User {
		return
	}
	if m.values == nil {
		m.values = map[string]string{}
	}
	if m.cached == nil {
		m.cached = map[string]bool{}
	}
	for _, f := range s.Features {
		if l := m.loads[f]; l != nil && l.ok {
			continue
		}
		prefix := marks.Prefix(f)
		for k, v := range s.Values {
			// 本次已经写过的键以本机为准
			if strings.HasPrefix(k, prefix) && m.wrote[k] == 0 && m.inflight[k] == 0 {
				m.values[k] = v
			}
		}
		m.cached[f] = true
	}
	m.rev++
	a.libraryRev++
	if slices.Contains(s.Features, marks.Tags) {
		a.indexTags()
	}
	// 等账号 id 的读取不必再等
	waiting := m.waiting
	m.waiting = nil
	for _, f := range waiting {
		f()
	}
}

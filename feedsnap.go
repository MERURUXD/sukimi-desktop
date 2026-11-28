package main

import "github.com/MERURUXD/sukimi-desktop/internal/api"

// 更新页、历史页快照：最近一次从头取到的列表各存一份。页面第一次建出来时先按它显示，
// 同时发出的查询取回后整份替换；取失败就留着快照，配上原有的出错提示和重试。
// 只用来显示：系统通知、翻页起点都以最新的为准（翻页要等最新的到了、且没出错才会发出）。
const (
	updatesSnapName = "updates"
	historySnapName = "history"
	feedSnapFormat  = "1"
)

func updatesSnapVersion() string {
	return queryVersion(api.UpdatesFeed_Operation) + "." + feedSnapFormat
}
func historySnapVersion() string { return queryVersion(api.History_Operation) + "." + feedSnapFormat }

type updatesSnap struct {
	Rows  []updateSnap `json:"rows"`
	Raw   int          `json:"raw"`
	Total int          `json:"total"`
	More  bool         `json:"more"`
}

type updateSnap struct {
	ID         int    `json:"id"`
	Manga      int    `json:"manga"`
	Name       string `json:"name"`
	Title      string `json:"title"`
	Source     string `json:"source"`
	Cover      string `json:"cover"`
	SourceID   string `json:"sourceId"`
	Fetched    int64  `json:"fetched"`
	Read       bool   `json:"read"`
	Downloaded bool   `json:"downloaded"`
}

type historySnap struct {
	User *int       `json:"user"` // nil：没查到账号，不按隐藏记录筛
	Rows []readSnap `json:"rows"`
	More bool       `json:"more"`
}

type readSnap struct {
	ID       int    `json:"id"`
	Manga    int    `json:"manga"`
	Title    string `json:"title"`
	Cover    string `json:"cover"`
	Source   string `json:"source"`
	Name     string `json:"name"`
	Pages    int    `json:"pages"`
	LastPage int    `json:"lastPage"`
	Done     bool   `json:"done"`
	At       int64  `json:"at"`
	Hidden   bool   `json:"hidden"`
}

// saveUpdatesSnap 在从头取到更新列表后调用。行是拷出来的：界面线程会就地改已读、已下载。
func (a *app) saveUpdatesSnap(u *updates) {
	s := updatesSnap{Rows: make([]updateSnap, len(u.rows)), Raw: u.raw, Total: u.total, More: u.more}
	for i, r := range u.rows {
		s.Rows[i] = updateSnap{r.id, r.manga, r.name, r.title, r.source, r.cover, r.sourceID, r.fetched, r.read, r.downloaded}
	}
	a.saveSnap(updatesSnapName, updatesSnapVersion(), s)
}

func (a *app) saveHistorySnap(h *history) {
	s := historySnap{Rows: make([]readSnap, len(h.rows)), More: h.more}
	if h.user != nil {
		id := *h.user
		s.User = &id
	}
	for i, r := range h.rows {
		s.Rows[i] = readSnap{r.id, r.manga, r.title, r.cover, r.source, r.name, r.pages, r.lastPage, r.done, r.at, r.hidden}
	}
	a.saveSnap(historySnapName, historySnapVersion(), s)
}

// showUpdatesSnap 在更新列表刚建出来、查询已经发出后调用；最新的先到（rev 已经动过）就不用快照。
func (a *app) showUpdatesSnap(u *updates) {
	if a.snaps == nil {
		return
	}
	snaps, server := a.snaps, a.server
	a.later(func() func() {
		var s updatesSnap
		if !snaps.Load(updatesSnapName, server, updatesSnapVersion(), &s) || s.Rows == nil {
			return nil
		}
		return func() {
			if a.updates == u {
				u.applySnap(s)
			}
		}
	})
}

// 最新的先到了（rev 动过）就不用快照。
func (u *updates) applySnap(s updatesSnap) {
	if u.rev != 0 {
		return
	}
	u.rows = make([]update, len(s.Rows))
	for i, r := range s.Rows {
		u.rows[i] = update{r.ID, r.Manga, r.Name, r.Title, r.Source, r.Cover, r.SourceID, r.Fetched, r.Read, r.Downloaded}
	}
	u.raw, u.total, u.more = s.Raw, s.Total, s.More
	u.rev++
}

func (a *app) showHistorySnap(h *history) {
	if a.snaps == nil {
		return
	}
	snaps, server := a.snaps, a.server
	a.later(func() func() {
		var s historySnap
		if !snaps.Load(historySnapName, server, historySnapVersion(), &s) || s.Rows == nil {
			return nil
		}
		return func() {
			if a.history == h {
				h.applySnap(s)
			}
		}
	})
}

func (h *history) applySnap(s historySnap) {
	if h.rev != 0 {
		return
	}
	if h.user == nil {
		h.user = s.User
	}
	h.rows = make([]read, len(s.Rows))
	for i, r := range s.Rows {
		h.rows[i] = read{r.ID, r.Manga, r.Title, r.Cover, r.Source, r.Name, r.Pages, r.LastPage, r.Done, r.At, r.Hidden}
	}
	h.more = s.More
	h.rev++
}

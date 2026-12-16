package shiki

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// maxFeedPage 是 Shiki 一页历史或更新最多给的条数，要多的分页取。
const maxFeedPage = 500

const jobLibraryUpdate = "library.update"

func feedLimit(n int) int {
	if n <= 0 || n > maxFeedPage {
		return maxFeedPage
	}
	return n
}

// HideHistory 用 Shiki 的删历史：忘掉这几话是什么时候读的（统计里也就没了），已读、读到的页与书签不变。
// 章节上因此没有移除时刻，HiddenAt 总是 0。
func (s *Session) HideHistory(ctx context.Context, chapters []int, at int64) error {
	if len(chapters) == 0 {
		return nil
	}
	return do(ctx, s, func(c *client.Client) error {
		_, err := c.DeleteHistory(ctx, api.HistoryDelete{ChapterIDs: ids64(chapters)})
		return err
	})
}

// History 按章节列阅读记录，Shiki 不给总数。Since 由这里截：记录按阅读时间从新到旧排，
// 见到更早的就到头了。
func (s *Session) History(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
	h, err := call(ctx, s, func(c *client.Client) (api.HistoryPage, error) {
		return c.ChapterHistory(ctx, q.Cursor, feedLimit(q.Limit))
	})
	if err != nil {
		return backend.Page[backend.Read]{}, err
	}
	return historyPageOf(h, q.Since), nil
}

func historyPageOf(h api.HistoryPage, since int64) backend.Page[backend.Read] {
	page := backend.Page[backend.Read]{Items: make([]backend.Read, 0, len(h.Entries)), Next: h.Next, Total: -1}
	for _, e := range h.Entries {
		r := readOf(e)
		if since > 0 && r.Chapter.LastReadAt < since {
			page.Next = ""
			break
		}
		page.Items = append(page.Items, r)
	}
	return page
}

func readOf(e api.HistoryEntry) backend.Read {
	ch, mg := e.Chapter, e.Manga
	return backend.Read{
		Chapter: backend.Chapter{ID: int(ch.ID), Name: ch.Name, Number: ch.Number, Pages: ch.PageCount,
			ChapterState: backend.ChapterState{Read: ch.State.Read, LastPage: ch.State.LastPage, LastReadAt: unix(ch.State.LastReadAt)}},
		Manga: backend.Manga{ID: int(mg.ID), Title: mg.Title, Cover: mg.Cover, SourceID: strconv.FormatInt(mg.SourceID, 10)},
	}
}

// RecentReads 带上作品摘要与最先没读的一话（Shiki 按源顺序倒着找、源上消失的不算，见 minAPILevel）。
func (s *Session) RecentReads(ctx context.Context) ([]backend.Read, error) {
	h, err := call(ctx, s, func(c *client.Client) (api.HistoryPage, error) {
		return c.ChapterHistory(ctx, "", backend.RecentReadsLimit)
	})
	if err != nil {
		return nil, err
	}
	var ids []int
	for _, e := range h.Entries {
		if !slices.Contains(ids, int(e.Manga.ID)) {
			ids = append(ids, int(e.Manga.ID))
		}
	}
	sums, err := s.summaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	names, err := s.sourceNames(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]backend.Read, len(h.Entries))
	for i, e := range h.Entries {
		out[i] = readOf(e)
		j := slices.IndexFunc(sums, func(m api.MangaSummary) bool { return m.Manga.ID == e.Manga.ID })
		if j < 0 {
			continue
		}
		out[i].Manga = mangaOf(sums[j], names)
		if u := sums[j].FirstUnreadChapter; u != nil {
			out[i].FirstUnread = &backend.Chapter{ID: int(u.ID), Name: u.Name, Number: u.Number, Pages: u.PageCount,
				ChapterState: backend.ChapterState{Bookmarked: u.State.Bookmarked, LastPage: u.State.LastPage, LastReadAt: unix(u.State.LastReadAt)}}
		}
	}
	return out, nil
}

// Updates 里的章节 Shiki 已经去掉了作品第一次抓到的那批，作品不带加入时间。
func (s *Session) Updates(ctx context.Context, q backend.UpdatesQuery) (backend.Page[backend.Update], error) {
	u, err := call(ctx, s, func(c *client.Client) (api.UpdatesPage, error) { return c.Updates(ctx, q.Cursor, feedLimit(q.Limit)) })
	if err != nil {
		return backend.Page[backend.Update]{}, err
	}
	names, err := s.sourceNames(ctx)
	if err != nil {
		return backend.Page[backend.Update]{}, err
	}
	page := backend.Page[backend.Update]{Items: make([]backend.Update, 0, len(u.Entries)), Next: u.Next, Total: -1}
	for _, e := range u.Entries {
		ch, mg := e.Chapter, e.Manga
		fetched := ch.FetchedAt.Unix()
		if q.Since > 0 && fetched < q.Since {
			page.Next = ""
			break
		}
		page.Items = append(page.Items, backend.Update{
			Chapter: backend.Chapter{ID: int(ch.ID), Name: ch.Name, FetchedAt: fetched,
				ChapterState: backend.ChapterState{Read: ch.State.Read, Downloaded: ch.Downloaded}},
			Manga: backend.Manga{ID: int(mg.ID), Title: mg.Title, Cover: mg.Cover,
				SourceID: strconv.FormatInt(mg.SourceID, 10), SourceName: names[mg.SourceID]},
		})
	}
	return page, nil
}

func (s *Session) MangaSummaries(ctx context.Context, ids []int) ([]backend.Manga, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	sums, err := s.summaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	names, err := s.sourceNames(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]backend.Manga, len(sums))
	for i, sum := range sums {
		out[i] = mangaOf(sum, names)
	}
	return out, nil
}

func (s *Session) summaries(ctx context.Context, ids []int) ([]api.MangaSummary, error) {
	var sums []api.MangaSummary
	for chunk := range slices.Chunk(ids, api.MaxBatch) {
		got, err := call(ctx, s, func(c *client.Client) ([]api.MangaSummary, error) { return c.MangaSummaries(ctx, ids64(chunk)...) })
		if err != nil {
			return nil, err
		}
		sums = append(sums, got...)
	}
	return sums, nil
}

func (s *Session) status(ctx context.Context) (api.LibraryUpdateStatus, error) {
	return call(ctx, s, func(c *client.Client) (api.LibraryUpdateStatus, error) { return c.LibraryUpdateStatus(ctx) })
}

// UpdateStatus 把看得到的书库更新（自己的与服务端定时的）并成一个进度。
func (s *Session) UpdateStatus(ctx context.Context) (backend.UpdateJob, error) {
	st, err := s.status(ctx)
	if err != nil {
		return backend.UpdateJob{}, err
	}
	jobs := map[string]api.Job{}
	for _, j := range st.Running {
		jobs[j.ID] = j
	}
	return jobOf(jobs), nil
}

func jobOf(running map[string]api.Job) backend.UpdateJob {
	var out backend.UpdateJob
	for _, j := range running {
		out.Running = true
		out.Done += j.Done
		out.Total += j.Total
	}
	return out
}

func (s *Session) UpdateLibrary(ctx context.Context) (backend.UpdateJob, error) {
	if _, err := call(ctx, s, func(c *client.Client) (api.Job, error) {
		return c.UpdateLibrary(ctx, api.LibraryUpdateRequest{})
	}); err != nil {
		return backend.UpdateJob{}, err
	}
	return s.UpdateStatus(ctx)
}

func (s *Session) LastUpdate(ctx context.Context) (int64, error) {
	st, err := s.status(ctx)
	if err != nil {
		return 0, err
	}
	return unix(st.LastUpdatedAt), nil
}

// 事件流断了隔一会儿再连，连不上就越隔越久。
const (
	retryFirst = time.Second
	retryMax   = 30 * time.Second
)

// Watch 订阅 Shiki 的事件流：书库更新任务与变更事件。每次连上先按状态接口补上正在跑的检查，
// 再跟着任务事件增减；重连时期间的变更可能漏了，报全部变了。登录失效就不再连。
func (s *Session) Watch(ctx context.Context, w backend.Watcher) {
	wait := retryFirst
	first := true
	for ctx.Err() == nil {
		c, epoch := s.conn()
		events, err := c.Events(ctx)
		if err == nil {
			// 连上就断（服务端关停中、反代掐流）不算恢复：撑过 retryMax 才从头退避，
			// 不然每秒重连一次、界面每秒重读一次书库
			since := time.Now()
			if !first {
				// 断开多半是服务端重启，可能已经换了版本：忘掉这次登录探到的接口级别，
				// 之后的调用按新版本重新探测，不再去调旧版本没有的接口、也不漏掉新版本的能力
				s.mu.Lock()
				s.capability = nil
				s.mu.Unlock()
			}
			w.Live(true)
			err = s.follow(ctx, events, w, !first)
			first = false
			w.Live(false)
			if time.Since(since) >= retryMax {
				wait = retryFirst
			}
		}
		if errors.Is(s.fail(epoch, err), backend.ErrNoToken) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, retryMax)
	}
}

// follow 跟着一次连接上的事件，连接断了返回。事件流在订阅好之后才返回，先查状态不会漏掉之后的事件。
func (s *Session) follow(ctx context.Context, events <-chan api.Event, w backend.Watcher, again bool) error {
	st, err := s.status(ctx)
	if err != nil {
		return err
	}
	running := map[string]api.Job{}
	for _, j := range st.Running {
		running[j.ID] = j
	}
	w.Job(jobOf(running))
	if again && w.Changed != nil {
		w.Changed(backend.ChangedAll)
	}
	for ev := range events {
		if ev.Type == api.EventJob {
			if ev.Job == nil || ev.Job.Kind != jobLibraryUpdate {
				continue
			}
			if ev.Job.State == api.JobRunning {
				running[ev.Job.ID] = *ev.Job
			} else {
				delete(running, ev.Job.ID)
			}
			w.Job(jobOf(running))
			continue
		}
		if ch, ok := changeOf(ev); ok && w.Changed != nil {
			w.Changed(ch)
		}
	}
	return nil
}

func changeOf(ev api.Event) (backend.Change, bool) {
	var ch backend.Change
	switch ev.Type {
	case api.EventLibrary:
		ch.Library = true
	case api.EventManga:
		if ev.Changed == nil || len(ev.Changed.MangaIDs) == 0 {
			ch.AllManga = true
		} else {
			ch.Manga = ints(ev.Changed.MangaIDs)
		}
	case api.EventMeta:
		ch.Meta = true
	case api.EventSettings:
		ch.Settings = true
	case api.EventTrackers:
		ch.Trackers = true
	case api.EventSources:
		ch.Sources = true
	default:
		return ch, false
	}
	return ch, true
}

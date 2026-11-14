package apitest

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// UserID 是假服务端上当前账号的 id。
const UserID = 1

// HiddenKey 是网页版记「从历史记录移除」的章节元数据键，带账号 id。
const HiddenKey = "suwayomi-web.historyHiddenAt.1"

// serveMore 回答历史、浏览、下载用到的查询；不认识的返回 false，以「!」开头的是报错信息。
func (f *Server) serveMore(op string, vars map[string]any) (string, bool) {
	for _, serve := range []func(string, map[string]any) (string, bool){f.serveTracking, f.serveCategoryManagement, f.serveSourceConfig, f.serveExtensionStores, f.serveExtensions, f.serveBookmarks, f.serveHistoryWrite, f.serveLibraryWrite, f.serveMigration, f.serveGlobalMeta, f.serveDownloadSettings} {
		if v, ok := serve(op, vars); ok {
			return v, true
		}
	}
	if v, ok := f.serveDownloads(op, vars); ok {
		return v, true
	}
	switch op {
	case "CurrentUser":
		if f.NoUser {
			return "", false
		}
		return fmt.Sprintf(`{"user":{"id":%d}}`, UserID), true
	case "History":
		first, offset := int(vars["first"].(float64)), int(vars["offset"].(float64))
		h := f.history()
		var out []string
		for i := offset; i < min(offset+first, len(h)); i++ {
			c, at := h[i].c, h[i].at
			m := f.manga(c.ID / 1000)
			meta := ""
			if v, ok := f.Hidden[c.ID]; ok {
				meta = fmt.Sprintf(`{"key":%q,"value":"%d"}`, HiddenKey, v)
			}
			out = append(out, fmt.Sprintf(`{"id":%d,"name":%q,"pageCount":%d,"user":{"isRead":%t,"lastPageRead":%d,"lastReadAt":"%d"},`+
				`"meta":[%s],"manga":{"id":%d,"title":%q,"thumbnailUrl":"/api/v1/manga/%d/thumbnail","sourceId":"%d"}}`,
				c.ID, c.Name, c.PageCount, c.Read, c.LastPage, at, meta, c.ID/1000, m.Title, c.ID/1000, m.Source))
		}
		return fmt.Sprintf(`{"chapters":{"totalCount":%d,"pageInfo":{"hasNextPage":%t},"nodes":[%s]}}`,
			len(h), offset+first < len(h), strings.Join(out, ",")), true
	case "RecentReads":
		return f.recentReads(), true
	case "ReadStats":
		return f.readStats(vars), true
	case "FetchSourceManga":
		return f.sourceManga(vars)
	case "Downloads":
		q := f.Queue
		if q == nil {
			q = FakeQueue(f.Mangas)
		}
		var out []string
		for i, d := range q {
			m := f.manga(d.Manga)
			out = append(out, fmt.Sprintf(`{"position":%d,"progress":%g,"state":%q,"tries":%d,"chapter":{"id":%d,"name":%q,"pageCount":%d},`+
				`"manga":{"id":%d,"title":%q,"thumbnailUrl":"/api/v1/manga/%d/thumbnail"}}`,
				i, d.Progress, d.State, d.Tries, d.Chapter, f.chapter(d.Chapter).Name, f.Pages, d.Manga, m.Title, d.Manga))
		}
		state := "STARTED"
		if f.DownloaderStopped {
			state = "STOPPED"
		}
		return fmt.Sprintf(`{"downloadStatus":{"state":%q,"queue":[%s]}}`, state, strings.Join(out, ",")), true
	}
	return "", false
}

func warning(nsfw bool) string {
	if nsfw {
		return "NSFW"
	}
	return "SAFE"
}

type read struct {
	c  Chapter
	at int64
}

// history 是读过的各话，最近读的在前。FakeChapters 里读过的那几话阅读时间是固定的旧日子，
// 这里换成从 now 往前排：第 i 部在 i×7 小时前，演示和测试里能看到今天、昨天和更早几组。
// 写过或 SetChapter 设过的用它自己的时间。
func (f *Server) history() []read {
	var out []read
	for i := 1; i <= f.Mangas; i++ {
		for _, c := range f.chapters(i) {
			if at := f.readAt(c); at != 0 {
				out = append(out, read{c, at})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b read) int { return cmp.Compare(b.at, a.at) })
	return out
}

// readAt 是历史里这一话的阅读时间（见 history），没读过是 0。
func (f *Server) readAt(c Chapter) int64 {
	if c.LastReadAt == 0 || f.historyTimes[c.ID] {
		return c.LastReadAt
	}
	return f.now().Add(-time.Duration(c.ID/1000)*7*time.Hour).Unix() + int64(c.Order)*60
}

// recentReads 是首页继续阅读的查询：和历史同一份记录，作品带上作者、状态、图源和第一话未读。
func (f *Server) recentReads() string {
	var out []string
	h := f.history()
	for _, r := range h[:min(150, len(h))] {
		c, id := r.c, r.c.ID/1000
		m := f.manga(id)
		meta := ""
		if v, ok := f.Hidden[c.ID]; ok {
			meta = fmt.Sprintf(`{"key":%q,"value":"%d"}`, HiddenKey, v)
		}
		unread := `null`
		if i := slices.IndexFunc(f.chapters(id), func(ch Chapter) bool { return !ch.Read }); i >= 0 {
			u := f.chapters(id)[i]
			unread = fmt.Sprintf(`{"id":%d,"name":%q,"pageCount":%d,"user":{"lastPageRead":%d,"lastReadAt":"%d"}}`,
				u.ID, u.Name, u.PageCount, u.LastPage, f.readAt(u))
		}
		out = append(out, fmt.Sprintf(`{"id":%d,"name":%q,"pageCount":%d,"user":{"isRead":%t,"lastPageRead":%d,"lastReadAt":"%d"},"meta":[%s],`+
			`"manga":{"id":%d,"title":%q,"thumbnailUrl":"/api/v1/manga/%d/thumbnail","author":%q,"status":%q,`+
			`"source":{"id":"%d","displayName":%q},"user":{"inLibrary":%t,"firstUnreadChapter":%s}}}`,
			c.ID, c.Name, c.PageCount, c.Read, c.LastPage, r.at, meta,
			id, m.Title, id, m.Author, cmp.Or(m.Status, "ONGOING"), m.Source, sourceName(m.Source), f.inLibrary(id), unread))
	}
	return `{"chapters":{"nodes":[` + strings.Join(out, ",") + `]}}`
}

// readStats 是首页阅读统计的查询：和历史同一份记录里 since 之后读的，按阅读时间倒序分页。
func (f *Server) readStats(vars map[string]any) string {
	first, offset := int(vars["first"].(float64)), int(vars["offset"].(float64))
	since, _ := strconv.ParseInt(vars["since"].(string), 10, 64)
	h := slices.DeleteFunc(f.history(), func(r read) bool { return r.at <= since })
	var out []string
	for _, r := range h[min(offset, len(h)):min(offset+first, len(h))] {
		meta := ""
		if v, ok := f.Hidden[r.c.ID]; ok {
			meta = fmt.Sprintf(`{"key":%q,"value":"%d"}`, HiddenKey, v)
		}
		out = append(out, fmt.Sprintf(`{"mangaId":%d,"user":{"isRead":%t,"lastReadAt":"%d"},"meta":[%s]}`, r.c.ID/1000, r.c.Read, r.at, meta))
	}
	return fmt.Sprintf(`{"chapters":{"pageInfo":{"hasNextPage":%t},"nodes":[%s]}}`, offset+first < len(h), strings.Join(out, ","))
}

// Source 是假服务端上的一个图源。ID 为 0 的是本地图源。
type Source struct {
	ID         int
	Name, Lang string
	Extension  string
	NSFW       bool
}

var FakeSources = []Source{
	{1, "青空漫画", "zh", "青空漫画", false},
	{2, "竹林书屋", "zh", "竹林书屋", false},
	{3, "MangaHarbor", "en", "MangaHarbor", false},
	{4, "Comic Atlas", "en", "Comic Atlas", true},
	{5, "月見書房", "ja", "月見書房", false},
	{0, "本地漫画", "localsourcelang", "", false},
}

// Extension 是扩展仓库里的一个扩展。
type Extension struct {
	Pkg, Name, Lang, Version string
	Installed, Update, NSFW  bool
}

var FakeExtensions = []Extension{
	{"fake.qingkong", "青空漫画", "zh", "1.4.12", true, true, false},
	{"fake.harbor", "MangaHarbor", "en", "2.0.3", true, true, false},
	{"fake.zhulin", "竹林书屋", "zh", "1.2.0", true, false, false},
	{"fake.atlas", "Comic Atlas", "en", "1.3.1", true, false, true},
	{"fake.tsukimi", "月見書房", "ja", "1.1.4", true, false, false},
	{"fake.xingsha", "星砂漫画", "zh", "1.0.1", false, false, false},
	{"fake.paperboat", "Paper Boat", "en", "1.5.0", false, false, false},
	{"fake.multi", "Multi Mirror", "all", "3.2.0", false, false, false},
	{"fake.bom", "봄툰 미러", "ko", "1.0.0", false, false, false},
	{"fake.lune", "Lune Scans", "fr", "1.0.2", false, false, false},
	{"fake.truyen", "Truyện Mới", "vi", "1.1.0", false, false, false},
}

// Download 是下载队列里的一话。State 是 QUEUED、DOWNLOADING、ERROR 或 FINISHED。
type Download struct {
	Manga, Chapter int
	State          string
	Progress       float64
	Tries          int
}

// FakeQueue 是默认的下载队列：一话在下、一话失败，其余排队，都是前几部的。
func FakeQueue(mangas int) []Download {
	var q []Download
	for i := 1; i <= min(mangas, 3); i++ {
		for k := 1; k <= 2; k++ {
			q = append(q, Download{Manga: i, Chapter: ChapterID(i, k), State: "QUEUED"})
		}
	}
	if len(q) > 0 {
		q[0].State, q[0].Progress = "DOWNLOADING", 0.4
	}
	if len(q) > 1 {
		q[1].State, q[1].Tries = "ERROR", 3
	}
	return q
}

// 每个图源有 SourcePages 页、每页 SourcePageSize 部。作品 id 是 第几个图源×100 + 序号 + 500，
// 前两部是书库里的第 1、2 部（在书库）。
const (
	SourcePages    = 3
	SourcePageSize = 20
)

// FailingSource 搜索时总是报错，NoResultSource 搜不到东西，测失败重试和「没有结果」。
const (
	FailingSource  = 5
	NoResultSource = 4
)

func (f *Server) sourceManga(vars map[string]any) (string, bool) {
	src, _ := strconv.Atoi(vars["source"].(string))
	kind := vars["kind"].(string)
	page := int(vars["page"].(float64))
	q, _ := vars["query"].(string)
	if kind == "SEARCH" && src == FailingSource {
		return "!图源返回 503（测试）", true
	}
	var ids []int
	if src != 0 {
		ids = append(ids, 1, 2)
	}
	for k := 1; len(ids) < SourcePages*SourcePageSize; k++ {
		ids = append(ids, 500+src*100+k)
	}
	if kind == "LATEST" {
		slices.Reverse(ids)
	}
	if kind == "SEARCH" {
		ids = slices.DeleteFunc(ids, func(id int) bool {
			return src == NoResultSource || !strings.Contains(f.manga(id).Title, q)
		})
		filters := f.filtersFor(vars["source"].(string))
		changes, _ := vars["filters"].([]any)
		for _, change := range changes {
			if err := changeSourceFilter(filters, change); err != nil {
				return "!" + err.Error(), true
			}
		}
		ids = slices.DeleteFunc(ids, func(id int) bool { return !f.sourceFilterPass(id, filters) })
		if ascending, sorted := sourceFilterSort(filters); sorted {
			slices.Sort(ids)
			if !ascending {
				slices.Reverse(ids)
			}
		}
	}
	from := (page - 1) * SourcePageSize
	var out []string
	for _, id := range ids[min(from, len(ids)):min(from+SourcePageSize, len(ids))] {
		out = append(out, fmt.Sprintf(`{"id":%d,"title":%q,"thumbnailUrl":"/api/v1/manga/%d/thumbnail","status":"ONGOING","user":{"inLibrary":%t}}`,
			id, f.manga(id).Title, id, f.inLibrary(id)))
	}
	return fmt.Sprintf(`{"fetchSourceManga":{"hasNextPage":%t,"mangas":[%s]}}`, from+SourcePageSize < len(ids), strings.Join(out, ",")), true
}

// SetQueue 换掉下载队列，模拟服务端那边下载有了进展。
func (f *Server) SetQueue(q []Download) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Queue = append([]Download{}, q...)
	for _, d := range q {
		if d.State == "FINISHED" {
			if f.downloadedChapters == nil {
				f.downloadedChapters = map[int]bool{}
			}
			f.downloadedChapters[d.Chapter] = true
		}
	}
}

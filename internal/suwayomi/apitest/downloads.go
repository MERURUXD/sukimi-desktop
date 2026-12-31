package apitest

import (
	"fmt"
	"slices"
	"strings"
)

type DownloadWrite struct {
	Op  string
	IDs []int
}

func isDownloadWrite(op string) bool {
	return slices.Contains([]string{"EnqueueDownloads", "DequeueDownloads", "StartDownloader", "StopDownloader", "ReorderDownload", "DeleteDownloads"}, op)
}

func (f *Server) FailDownload(op string, times int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.downloadFailures == nil {
		f.downloadFailures = map[string]int{}
	}
	f.downloadFailures[op] = times
}

func (f *Server) DownloadWrites() []DownloadWrite {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := slices.Clone(f.downloadWrites)
	for i := range out {
		out[i].IDs = slices.Clone(out[i].IDs)
	}
	return out
}

func (f *Server) DownloadQueue() []Download {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Queue == nil {
		return FakeQueue(f.Mangas)
	}
	return slices.Clone(f.Queue)
}

func (f *Server) SetDownloaded(id int, downloaded bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.downloadedChapters == nil {
		f.downloadedChapters = map[int]bool{}
	}
	f.downloadedChapters[id] = downloaded
}

// FinishDownload marks a simulated chapter downloaded. With stay, leave it in the queue as FINISHED; otherwise remove it.
func (f *Server) FinishDownload(id int, stay bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Queue == nil {
		f.Queue = append([]Download{}, FakeQueue(f.Mangas)...)
	}
	if stay {
		for i := range f.Queue {
			if f.Queue[i].Chapter == id {
				f.Queue[i].State, f.Queue[i].Progress = "FINISHED", 1
			}
		}
	} else {
		f.Queue = slices.DeleteFunc(f.Queue, func(d Download) bool { return d.Chapter == id })
	}
	if f.downloadedChapters == nil {
		f.downloadedChapters = map[int]bool{}
	}
	f.downloadedChapters[id] = true
}

func (f *Server) isDownloaded(id int) bool {
	if v, ok := f.downloadedChapters[id]; ok {
		return v
	}
	return id/1000%2 == 0 && id%1000 <= 2
}

func (f *Server) downloadCount(manga int) int {
	n := 0
	for _, c := range f.chapters(manga) {
		if f.isDownloaded(c.ID) {
			n++
		}
	}
	return n
}

func downloadIDs(vars map[string]any) []int {
	var ids []int
	for _, v := range vars["ids"].([]any) {
		ids = append(ids, int(v.(float64)))
	}
	return ids
}

func (f *Server) serveDownloads(op string, vars map[string]any) (string, bool) {
	if op == "SavedChapters" {
		if f.failOps[op] {
			return "!inventory unavailable", true
		}
		var ids []int
		for mid := 1; mid <= f.Mangas; mid++ {
			for j := 1; j <= f.count(mid); j++ {
				if id := ChapterID(mid, j); f.isDownloaded(id) {
					ids = append(ids, id)
				}
			}
		}
		for id, ok := range f.downloadedChapters {
			if ok && (id/1000 > f.Mangas || id%1000 > f.count(id/1000)) {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		slices.Reverse(ids)
		off := 0
		if v, ok := vars["after"].(string); ok {
			fmt.Sscanf(v, "saved-%d", &off)
		}
		end := min(len(ids), off+int(vars["first"].(float64)))
		var nodes []string
		for _, id := range ids[min(off, end):end] {
			c, m := f.chapter(id), f.manga(id/1000)
			nodes = append(nodes, fmt.Sprintf(`{"id":%d,"name":%q,"chapterNumber":%g,"sourceOrder":%d,"pageCount":%d,"fetchedAt":"0","manga":{"id":%d,"title":%q,"thumbnailUrl":"/api/v1/manga/%d/thumbnail","sourceId":"%d"}}`, id, c.Name, f.chapterNumber(c), c.Order, f.Pages, id/1000, m.Title, id/1000, m.Source))
		}
		return fmt.Sprintf(`{"chapters":{"nodes":[%s],"pageInfo":{"hasNextPage":%t,"endCursor":"saved-%d"}}}`, strings.Join(nodes, ","), end < len(ids), end), true
	}
	if op == "DownloadUnreadIds" {
		var nodes []string
		for _, id := range downloadIDs(vars) {
			for _, c := range f.chapters(id) {
				if !c.Read && !f.isDownloaded(c.ID) {
					nodes = append(nodes, fmt.Sprintf(`{"id":%d}`, c.ID))
				}
			}
		}
		return `{"chapters":{"nodes":[` + strings.Join(nodes, ",") + `]}}`, true
	}
	if !isDownloadWrite(op) {
		return "", false
	}
	if f.Queue == nil {
		f.Queue = append([]Download{}, FakeQueue(f.Mangas)...)
	}
	var ids []int
	if op == "EnqueueDownloads" || op == "DequeueDownloads" || op == "DeleteDownloads" {
		ids = downloadIDs(vars)
	}
	field := ""
	switch op {
	case "StartDownloader":
		f.DownloaderStopped, field = false, "startDownloader"
	case "StopDownloader":
		f.DownloaderStopped, field = true, "stopDownloader"
	case "EnqueueDownloads":
		field = "enqueueChapterDownloads"
		for _, id := range ids {
			if !f.isDownloaded(id) && !slices.ContainsFunc(f.Queue, func(d Download) bool { return d.Chapter == id }) {
				f.Queue = append(f.Queue, Download{Manga: id / 1000, Chapter: id, State: "QUEUED"})
			}
		}
	case "DequeueDownloads":
		field = "dequeueChapterDownloads"
		f.Queue = slices.DeleteFunc(f.Queue, func(d Download) bool { return slices.Contains(ids, d.Chapter) })
	case "ReorderDownload":
		field = "reorderChapterDownload"
		id, to := int(vars["id"].(float64)), int(vars["to"].(float64))
		ids = []int{id}
		if i := slices.IndexFunc(f.Queue, func(d Download) bool { return d.Chapter == id }); i >= 0 {
			d := f.Queue[i]
			f.Queue = slices.Delete(f.Queue, i, i+1)
			f.Queue = slices.Insert(f.Queue, min(max(to, 0), len(f.Queue)), d)
		}
	case "DeleteDownloads":
		if f.downloadedChapters == nil {
			f.downloadedChapters = map[int]bool{}
		}
		for _, id := range ids {
			f.downloadedChapters[id] = false
		}
		f.Queue = slices.DeleteFunc(f.Queue, func(d Download) bool { return slices.Contains(ids, d.Chapter) && d.State == "FINISHED" })
		var nodes []string
		for _, id := range ids {
			nodes = append(nodes, fmt.Sprintf(`{"id":%d,"user":{"isDownloaded":false},"manga":{"id":%d,"user":{"downloadCount":%d}}}`, id, id/1000, f.downloadCount(id/1000)))
		}
		f.downloadWrites = append(f.downloadWrites, DownloadWrite{Op: op, IDs: ids})
		return `{"deleteDownloadedChapters":{"chapters":[` + strings.Join(nodes, ",") + `]}}`, true
	}
	f.downloadWrites = append(f.downloadWrites, DownloadWrite{Op: op, IDs: ids})
	state := "STARTED"
	if f.DownloaderStopped {
		state = "STOPPED"
	}
	return fmt.Sprintf(`{%q:{"downloadStatus":{"state":%q}}}`, field, state), true
}

package offline

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const downloadFile = "downloads.json"
const downloadLifetime = 7 * 24 * time.Hour

// DownloadActivity belongs to the account and instance owning this Store.
// A batch is one explicit action on this device. Zero Completed means the
// server accepted the request but we have not confirmed the file yet.
type DownloadActivity struct {
	Batch         int64  `json:"batch"` // Unix nanoseconds
	Chapter       int    `json:"chapter"`
	TaskID        string `json:"taskId,omitempty"`        // Stable across server chapter merges.
	DeviceChapter int    `json:"deviceChapter,omitempty"` // Standalone device file, or the pre-merge copy of a server task.
	Manga         int    `json:"manga,omitempty"`
	Title         string `json:"title,omitempty"`
	Name          string `json:"name,omitempty"`
	Completed     int64  `json:"completed,omitempty"`     // Unix seconds
	PendingNotice bool   `json:"pendingNotice,omitempty"` // Confirmed while other chapters in this batch were outstanding.
}

func (d DownloadActivity) expired(now time.Time) bool {
	at := time.Unix(d.Completed, 0)
	if d.Completed == 0 {
		// A paused task can finish weeks after enqueue. A complete server
		// inventory retires its receipt on cancellation or replacement.
		// Only legacy requests lack that identity and need a time limit.
		if d.TaskID != "" {
			return false
		}
		at = time.Unix(0, d.Batch)
	}
	return !at.After(now.Add(-downloadLifetime))
}

// A history file that cannot be opened must neither block offline reading
// nor be overwritten with an incomplete replacement.
func (s *Store) loadDownloadHistory() {
	s.downloads, s.downloadErr = loadQueue[DownloadActivity](s, downloadFile)
	if err := s.saveDownloads(slices.Clone(s.downloads)); err != nil {
		log.Printf("Could not load download activity: %v", err)
	}
}

// DownloadHistoryUnavailable distinguishes a failed read from an empty list.
func (s *Store) DownloadHistoryUnavailable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.downloadErr != nil
}

// RetryDownloadHistory only reloads a file that failed to open. No write
// can have succeeded against that incomplete snapshot. Leave malformed
// files in place for the normal recovery path on next open.
func (s *Store) RetryDownloadHistory() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.downloadErr == nil {
		return nil
	}
	if err := s.CheckLocation(); err != nil {
		return err
	}
	var rows []DownloadActivity
	err := readJSON(filepath.Join(s.dir, downloadFile), &rows)
	if errors.Is(err, os.ErrNotExist) {
		// A missing volume is not an empty history.
		_, err = os.Stat(s.dir)
	}
	if err != nil {
		return err
	}
	s.downloads, s.downloadErr = rows, nil
	s.downloadRev++
	return nil
}

func (s *Store) saveDownloads(next []DownloadActivity) error {
	if s.downloadErr != nil {
		return s.downloadErr
	}
	now := time.Now()
	next = slices.DeleteFunc(next, func(d DownloadActivity) bool { return d.expired(now) })
	if slices.Equal(next, s.downloads) {
		return nil
	}
	path := filepath.Join(s.dir, downloadFile)
	var err error
	if len(next) == 0 {
		if err := s.CheckLocation(); err != nil {
			return err
		}
		err = removeFile(path)
	} else if err = s.own(); err == nil {
		err = writeJSON(path, next)
	}
	if err != nil {
		return err
	}
	s.downloads = next
	s.downloadRev++
	return nil
}

// A laptop may sleep through the retention window without reopening
// its store. Discard expired entries before they can own a new request
// or acquire a fresh completion time from a receipt-less inventory.
func (s *Store) currentDownloads(now time.Time) []DownloadActivity {
	return slices.DeleteFunc(slices.Clone(s.downloads), func(d DownloadActivity) bool { return d.expired(now) })
}

// DownloadHistory returns confirmed completions only, even between cleanup passes.
func (s *Store) DownloadHistory(now time.Time) []DownloadActivity {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(s.currentDownloads(now), func(d DownloadActivity) bool { return d.Completed == 0 })
}

// DownloadMangaIDs gives a limited inventory lookup hints from both pending
// requests and recent completions. Only the server can confirm current files.
func (s *Store) DownloadMangaIDs(now time.Time) map[int]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make(map[int]bool)
	for _, d := range s.downloads {
		if d.Manga > 0 && !d.expired(now) {
			ids[d.Manga] = true
		}
	}
	return ids
}

// HasPendingDownloads lets a restored session confirm server downloads
// even if the user never opens Downloads or its Home widget.
func (s *Store) HasPendingDownloads() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	return slices.ContainsFunc(s.downloads, func(d DownloadActivity) bool {
		return (d.Completed == 0 || d.PendingNotice) && !d.expired(now)
	})
}

// DownloadRevision covers recent activity and the manifest positions used
// to choose an edition, including turns recorded while the server is offline.
func (s *Store) DownloadRevision() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.downloadRev
}

func (s *Store) StartDownloads(batch int64, tasks []backend.DownloadTask) error {
	return s.startDownloads(batch, tasks, false)
}

// RestartDownloads is called only for accepted retries. Older servers
// can replace a failed job without issuing a new task identifier.
func (s *Store) RestartDownloads(batch int64, tasks []backend.DownloadTask) error {
	return s.startDownloads(batch, tasks, true)
}

func (s *Store) startDownloads(batch int64, tasks []backend.DownloadTask, retry bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.currentDownloads(time.Now())
	pending := make(map[int]int)
	for i, d := range next {
		if d.Completed == 0 {
			pending[d.Chapter] = i
		}
	}
	for _, task := range tasks {
		if task.Chapter <= 0 {
			continue
		}
		d := DownloadActivity{Batch: batch, Chapter: task.Chapter, TaskID: task.TaskID}
		if task.TaskID == "" {
			d.Manga = task.Manga
		}
		if i, ok := pending[d.Chapter]; ok {
			old := next[i]
			fresh := d.TaskID != "" && d.TaskID != old.TaskID
			legacyRetry := retry && d.TaskID == "" && old.TaskID == ""
			if (fresh || legacyRetry) && old.Batch <= batch {
				next[i] = d
			}
			continue
		}
		pending[d.Chapter] = len(next)
		next = append(next, d)
	}
	return s.saveDownloads(next)
}

// Cancellation leaves already completed files alone on Shiki. Keep receipts
// for reconciliation: a different request cannot satisfy them. Older servers
// cannot distinguish a later requeue, so retire those requests immediately.
func (s *Store) CancelDownloads(through int64, ids []int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cancelled := make(map[int]bool, len(ids))
	for _, id := range ids {
		cancelled[id] = true
	}
	return s.saveDownloads(slices.DeleteFunc(slices.Clone(s.downloads), func(d DownloadActivity) bool {
		return d.Completed == 0 && d.Batch <= through && d.TaskID == "" && cancelled[d.Chapter]
	}))
}

// DownloadCompletion contains files from a single action. It is emitted
// once, when the last outstanding chapter finishes or leaves the batch.
type DownloadCompletion struct {
	Batch int64
	Tasks []backend.DownloadTask
}

// DownloadSuccessors maps tracked receipts to a file ID or zero if absent.
// A paginated inventory can straddle a merge. Omit ambiguous receipts so
// they stay unresolved until a later inventory.
func DownloadSuccessors[T any](history []DownloadActivity, files map[int]T, taskID func(T) string) map[string]int {
	ids := make(map[string]int)
	for _, d := range history {
		if d.TaskID != "" {
			ids[d.TaskID] = 0
		}
	}
	if len(ids) == 0 {
		return nil
	}
	for id, file := range files {
		task := taskID(file)
		if prev, tracked := ids[task]; tracked {
			if prev == 0 {
				ids[task] = id
			} else {
				delete(ids, task)
			}
		}
	}
	return ids
}

func (d DownloadActivity) availableIn(files map[int]backend.CompletedDownload) bool {
	item, ok := files[d.Chapter]
	return ok && item.TaskID == d.TaskID
}

// SettleDownloads confirms only the requests made before the inventory read.
// On a partial read we have no evidence that a missing request was cancelled.
func (s *Store) SettleDownloads(through int64, files map[int]backend.CompletedDownload, queued map[int]string, complete bool) ([]DownloadCompletion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := time.Now()
	current := s.currentDownloads(at)
	receipts := DownloadSuccessors(current, files, func(f backend.CompletedDownload) string { return f.TaskID })
	for id, task := range queued {
		if matched, tracked := receipts[task]; tracked && matched == 0 {
			receipts[task] = id
		}
	}
	next := current[:0]
	now := at.Unix()
	waiting, finished := map[int64]bool{}, map[int64]bool{}
	for _, d := range current {
		id, unambiguous := receipts[d.TaskID]
		if d.Batch <= through && id > 0 && id != d.Chapter {
			if d.Completed == 0 {
				d.Chapter = id
			} else if item, ok := files[id]; ok && item.TaskID == d.TaskID {
				if _, saved := s.saved[d.Chapter]; saved {
					d.DeviceChapter = d.Chapter
				}
				d.Chapter, d.Manga, d.Title, d.Name = id, item.Manga, item.Title, item.Name
			}
		}
		if d.Completed == 0 && d.Batch <= through && (d.TaskID == "" || unambiguous) {
			if item, ok := files[d.Chapter]; ok && item.TaskID == d.TaskID {
				d.Manga, d.Title, d.Name = item.Manga, item.Title, item.Name
				d.Completed = now
				d.PendingNotice = true
				if at := item.CompletedAt; at > 0 && at <= now {
					d.Completed = at
				}
			} else if task, active := queued[d.Chapter]; complete && (!active || task != "" && task != d.TaskID) {
				continue
			}
		}
		if d.Completed == 0 {
			waiting[d.Batch] = true
		} else if d.PendingNotice && d.Batch <= through {
			if d.availableIn(files) || complete {
				finished[d.Batch] = true
			}
		}
		next = append(next, d)
	}
	clear(current[len(next):])
	// Cancellation or a retry can remove the last request between scans.
	// Keep the notice with its history so clearing history also clears it.
	for batch := range waiting {
		delete(finished, batch)
	}
	for i, d := range next {
		if finished[d.Batch] {
			next[i].PendingNotice = false
		}
	}
	if err := s.saveDownloads(next); err != nil || len(finished) == 0 {
		return nil, err
	}
	var out []DownloadCompletion
	index := map[int64]int{}
	for _, d := range s.downloads {
		if !finished[d.Batch] {
			continue
		}
		if !d.availableIn(files) {
			continue
		}
		i, ok := index[d.Batch]
		if !ok {
			i = len(out)
			index[d.Batch] = i
			out = append(out, DownloadCompletion{Batch: d.Batch})
		}
		out[i].Tasks = append(out[i].Tasks, backend.DownloadTask{Chapter: d.Chapter, TaskID: d.TaskID})
	}
	return out, nil
}

// FinishDeviceDownload runs only after every page and the manifest committed.
// Adding a device file from an existing batch must not duplicate its history.
func (s *Store) FinishDeviceDownload(d DownloadActivity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner, ok := s.saved[d.Chapter]
	if !ok {
		return ErrChapterNotSaved
	}
	if slices.ContainsFunc(s.downloads, func(v DownloadActivity) bool { return v.Batch == d.Batch && v.Chapter == d.Chapter }) {
		return nil
	}
	// A standalone copy proves only a device write. A copy added to an
	// existing server batch keeps that batch's original receipt above.
	_, file := s.chapterIn(owner, d.Chapter)
	if file == nil || file.SavedAt <= 0 {
		// A legacy file with no timestamp is not proof of a recent transfer.
		return nil
	}
	d.DeviceChapter = d.Chapter
	d.Completed = file.SavedAt
	return s.saveDownloads(append(slices.Clone(s.downloads), d))
}

func (s *Store) ClearDownloadHistory() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveDownloads(slices.DeleteFunc(slices.Clone(s.downloads), func(d DownloadActivity) bool { return d.Completed != 0 }))
}

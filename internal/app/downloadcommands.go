package app

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type downloadKind int

const (
	downloadEnqueue downloadKind = iota
	downloadUnread
	downloadStart
	downloadStop
	downloadRetry
	downloadRemove
	downloadTop
	downloadDelete
	downloadRecheck // Resume, after the server's downloaded files went missing.
	downloadForget  // Confirm that they are gone.
)

// ids holds chapter IDs except for downloadUnread, which resolves manga IDs to chapters before enqueueing.
type downloadCommand struct {
	kind downloadKind
	ids  []int
	// works holds one representative manga ID per multi-source work; workUnreadChapters picks the unified chapter versions.
	works        []int
	owners       map[int]int           // Chapter to manga for legacy inventory recovery.
	keep         []int                 // Promote existing automatic files without recording a new completion.
	confirmed    *backend.DownloadTask // Snapshot from the administrator's menu, including an empty legacy receipt.
	finishedBook int64                 // Suwayomi queue group. Recheck its membership before confirming or retrying.
}

// downloadConn includes chapter reads to select versions of multi-source works before enqueueing.
type downloadConn interface {
	backend.Downloads
	backend.Books
}

func (cmd downloadCommand) label(m locales.Messages) string {
	return [...]string{
		m.DownloadsCommandEnqueue(),
		m.DownloadsCommandUnread(),
		m.DownloadsCommandStart(),
		m.DownloadsCommandStop(),
		m.DownloadsCommandRetry(),
		m.DownloadsCommandRemove(),
		m.DownloadsCommandTop(),
		m.DownloadsCommandDelete(),
		m.DownloadsMissingRecheck(),
		m.DownloadsCommandForget(),
	}[cmd.kind]
}

func (cmd downloadCommand) progress(m locales.Messages) string {
	return [...]string{
		m.DownloadsCommandEnqueueProgress(),
		m.DownloadsCommandUnreadProgress(),
		m.DownloadsCommandStartProgress(),
		m.DownloadsCommandStopProgress(),
		m.DownloadsCommandRetryProgress(),
		m.DownloadsCommandRemoveProgress(),
		m.DownloadsCommandTopProgress(),
		m.DownloadsCommandDeleteProgress(),
		m.DownloadsMissingRecheckProgress(),
		m.DownloadsCommandForgetProgress(),
	}[cmd.kind]
}

func (cmd downloadCommand) success(m locales.Messages) string {
	if len(cmd.keep) > 0 && len(cmd.ids) == 0 {
		return m.DownloadsKept()
	}
	return [...]string{
		m.DownloadsCommandEnqueueSuccess(),
		m.DownloadsCommandUnreadSuccess(),
		m.DownloadsCommandStartSuccess(),
		m.DownloadsCommandStopSuccess(),
		m.DownloadsCommandRetrySuccess(),
		m.DownloadsCommandRemoveSuccess(),
		m.DownloadsCommandTopSuccess(),
		m.DownloadsCommandDeleteSuccess(),
		m.DownloadsMissingRecheckSuccess(),
		m.DownloadsCommandForgetSuccess(),
	}[cmd.kind]
}

func (a *app) downloadBusy() bool {
	return a.downloads != nil && a.downloads.command != nil
}

func (kind downloadKind) writesHistory() bool {
	switch kind {
	case downloadEnqueue, downloadUnread, downloadRetry, downloadRemove:
		return true
	}
	return false
}

func (a *app) downloadHistoryBusy() bool {
	return a.downloadBusy() && a.downloads.command.kind.writesHistory()
}

func (q *downloads) ids(state backend.DownloadState) []int {
	var ids []int
	for _, d := range q.queue {
		if d.state == state {
			ids = append(ids, d.chapter)
		}
	}
	return ids
}

func (a *app) downloadChapters(d *detail, idx []int) {
	locs := make([]chapterLoc, len(idx))
	for k, i := range idx {
		locs[k] = chapterLoc{d, i}
	}
	a.downloadLocs(locs)
}

// downloadLocs queues selected chapters not already downloaded, possibly across several sources in the unified view.
func (a *app) downloadLocs(locs []chapterLoc) {
	a.downloadSelection(locs, nil)
}

func (a *app) downloadSelection(locs []chapterLoc, keep []int) {
	var ids []int
	owners := make(map[int]int, len(locs))
	for _, l := range locs {
		ch := l.ch()
		if _, seen := owners[ch.id]; seen || ch.downloaded || a.embeddedDownloads() && a.offlineHas(ch.id) {
			continue
		}
		ids = append(ids, ch.id)
		owners[ch.id] = 0
		if m := l.d.m; m != nil {
			owners[ch.id] = m.id
		}
	}
	if len(ids) == 0 && len(keep) == 0 {
		a.downloadNotice(locales.Messages.DownloadsSelectedAlreadyDownloaded)
		return
	}
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	for _, l := range locs {
		if m := l.d.m; m != nil {
			a.downloads.collection.observe(downloadBook{m.id, m.title, m.path, m.source})
		}
	}
	a.runDownload(downloadCommand{kind: downloadEnqueue, ids: ids, keep: keep, owners: owners})
}

func (a *app) downloadNotice(msg actionMessage) {
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	a.downloads.notice = msg
}

func (a *app) runDownload(cmd downloadCommand) {
	if a.downloadBusy() || a.migrationActive() {
		return
	}
	switch cmd.kind {
	case downloadStart, downloadStop, downloadRecheck, downloadForget:
	default:
		if len(cmd.ids) == 0 && len(cmd.works) == 0 && len(cmd.keep) == 0 {
			return
		}
	}
	if cmd.kind.writesHistory() && a.downloadStoreMoving() {
		a.fail(a.messages().OfflineMoving())
		return
	}
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	q := a.downloads
	if cmd.finishedBook != 0 && !slices.Equal(a.finishedBookTasks(q)[cmd.finishedBook], cmd.ids) {
		a.fail(a.messages().DownloadsChanged())
		return
	}
	if cmd.kind == downloadRetry && cmd.owners == nil {
		cmd.owners = make(map[int]int, len(cmd.ids))
		for _, d := range q.queue {
			cmd.owners[d.chapter] = d.manga
		}
	}
	if cmd.kind == downloadUnread {
		cmd.owners = make(map[int]int)
		for _, id := range slices.Concat(cmd.ids, cmd.works) {
			a.observeDownloadBook(q, id)
			if card := a.shelfWorks[id]; card != nil && card.work != nil {
				for _, other := range card.work.MangaIDs {
					a.observeDownloadBook(q, other)
				}
			}
		}
	}
	cmd.ids, cmd.keep = slices.Clone(cmd.ids), slices.Clone(cmd.keep)
	q.command, q.failed, q.actionErr, q.notice = &cmd, nil, nil, nil
	if cmd.kind == downloadUnread || cmd.kind == downloadEnqueue && len(cmd.ids) != 0 {
		if open := a.checkLegacyDownloads(); open != nil {
			open.command = func() {
				if a.downloads != q || q.command != &cmd {
					return
				}
				if a.account != open.owner || a.activeOfflineRoot() != open.root || a.migrationActive() || !a.embeddedDownloads() {
					q.command = nil
					a.fail(a.messages().DownloadsChanged())
					return
				}
				a.submitDownload(q, cmd)
			}
			return
		}
	}
	a.submitDownload(q, cmd)
}

func (a *app) submitDownload(q *downloads, cmd downloadCommand) {
	if cmd.kind == downloadEnqueue && a.embeddedDownloads() {
		cmd.ids = slices.DeleteFunc(cmd.ids, a.offlineHas)
		if len(cmd.ids) == 0 && len(cmd.keep) == 0 {
			q.command = nil
			q.notice = locales.Messages.DownloadsSelectedAlreadyDownloaded
			// A queue timer or inventory response may have arrived during the check.
			if q.collection.again {
				a.refreshDownloadCollection(q)
			}
			if !q.polling {
				a.loadDownloads()
			}
			return
		}
	}
	revision := q.invalidateQueue()
	s, ctx := a.conn, a.sessionCtx
	st, embedded := a.offStore(), a.embeddedDownloads()
	batch := time.Now().UnixNano()
	a.later(func() func() {
		var skip map[int]bool
		if cmd.kind == downloadUnread && embedded && st != nil {
			skip = map[int]bool{}
			for _, id := range st.SavedChapterIDs() {
				skip[id] = true
			}
		}
		// Record each accepted chunk before starting any later request.
		// A quit or failed work lookup must not discard earlier submissions.
		historyFailed := false
		write := func(fn func() error) {
			if e := a.downloadJournal.write(ctx, st, fn); e != nil {
				historyFailed = true
				log.Printf("Could not update download requests: %v", e)
			}
		}
		result, err := executeDownload(ctx, s, cmd, skip, func(tasks []backend.DownloadTask) {
			if st == nil && len(tasks) > 0 {
				historyFailed = true
				return
			}
			cmd.assignDownloadBooks(tasks)
			write(func() error {
				if cmd.kind == downloadRetry {
					return st.RestartDownloads(batch, tasks)
				}
				return st.StartDownloads(batch, tasks)
			})
		})
		if err == nil && cmd.kind == downloadRemove {
			write(func() error { return st.CancelDownloads(batch, cmd.ids) })
		}
		if ctx.Err() != nil {
			return nil
		}
		// Refresh even after partial retry failure; keep the error and original command so it can be retried.
		r, refreshErr := s.DownloadQueue(ctx)
		return func() {
			q.command = nil
			q.collection.removeDeleted(result.deleted)
			a.savedDownloads(result.deleted)
			switch cmd.kind {
			case downloadEnqueue, downloadUnread, downloadDelete, downloadForget, downloadRecheck, downloadRetry, downloadRemove:
				q.collection.again = true
			}
			a.finishQueueRefresh(q, revision, r, refreshErr)
			if refreshErr != nil && q.collection.again {
				a.refreshDownloadCollection(q)
			}
			// A newly queued chapter may finish before the next poll, and deleted chapters need their flags cleared. Refetch Updates.
			if err == nil && (cmd.kind == downloadEnqueue || cmd.kind == downloadDelete) {
				a.updatesDownloadsChanged()
			}
			if cmd.kind == downloadForget {
				// The server names no chapters, and its change event reaches only followers with a live stream. A lost response
				// may still have cleared the records, so reload downloaded flags either way.
				a.changed(backend.Change{AllManga: true})
			}
			if cmd.kind == downloadRecheck && errors.Is(err, backend.ErrDownloadsMissing) {
				q.notice = locales.Messages.DownloadsMissingStill // The page keeps the problem and its button.
			} else if err != nil {
				q.actionErr, q.failed = detailOf(err), &cmd
			} else if cmd.kind == downloadUnread && result.count == 0 {
				q.notice = locales.Messages.DownloadsNoUnreadChapters
			} else if cmd.kind == downloadEnqueue && result.count > 0 {
				q.notice = locales.Messages.DownloadsCommandEnqueueSuccess
			} else if (cmd.kind == downloadEnqueue || cmd.kind == downloadRetry) && result.count == 0 && len(cmd.ids) > 0 {
				q.notice = locales.Messages.DownloadsNotQueued
			} else {
				q.notice = cmd.success
			}
			// A failed local write does not undo accepted server work.
			// Keep its result visible and never retry the command for this error.
			if historyFailed && st == a.offStore() {
				if q.notice != nil {
					notice := q.notice
					q.notice = func(m locales.Messages) string {
						return joinNonEmpty(" · ", notice.text(m), m.DownloadsHistoryProblem())
					}
				} else {
					a.fail(a.messages().DownloadsHistoryProblem())
				}
			}
		}
	})
}

func (cmd downloadCommand) assignDownloadBooks(tasks []backend.DownloadTask) {
	for i := range tasks {
		if tasks[i].TaskID == "" && tasks[i].Manga == 0 {
			tasks[i].Manga = cmd.owners[tasks[i].Chapter]
		}
	}
}

type downloadResult struct {
	deleted []backend.Downloaded
	count   int
}

// Only an actual new receipt can turn a "keep" request into a download.
// Older servers cannot say whether they merely promoted an existing file.
func submitDownloads(ctx context.Context, s downloadConn, ids, keep []int, retry bool, accepted backend.DownloadAccepted) (int, error) {
	all := slices.Concat(ids, keep)
	if c, ok := s.(backend.DownloadReceipts); ok {
		if len(keep) == 0 {
			return c.QueueDownloads(ctx, all, retry, accepted)
		}
		promoted := make(map[int]bool, len(keep))
		for _, id := range keep {
			promoted[id] = true
		}
		n := 0
		_, err := c.QueueDownloads(ctx, all, retry, func(tasks []backend.DownloadTask) {
			tasks = slices.DeleteFunc(tasks, func(t backend.DownloadTask) bool { return t.TaskID == "" && promoted[t.Chapter] })
			n += len(tasks)
			if accepted != nil && len(tasks) != 0 {
				accepted(tasks)
			}
		})
		return n, err
	}
	var err error
	if r, ok := s.(backend.DownloadRetrier); retry && ok {
		err = r.RetryDownloads(ctx, ids)
	} else {
		if retry {
			if err := s.DequeueDownloads(ctx, ids); err != nil {
				return 0, err
			}
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}
		err = s.EnqueueDownloads(ctx, all)
	}
	if err != nil {
		return 0, err
	}
	if accepted != nil && len(ids) > 0 {
		accepted(backend.ChapterTasks(ids))
	}
	return len(ids), nil
}

func executeDownload(ctx context.Context, s downloadConn, cmd downloadCommand, skip map[int]bool, accepted backend.DownloadAccepted) (downloadResult, error) {
	ids := cmd.ids
	var result downloadResult
	var err error
	switch cmd.kind {
	case downloadUnread:
		if len(ids) > 0 {
			if c, ok := s.(backend.UnreadDownloadTasks); ok {
				result.count, err = c.EnqueueUnreadTasks(ctx, ids, skip, accepted)
			} else {
				result.count, err = s.EnqueueUnread(ctx, ids)
			}
			if err != nil {
				return result, downloadResultError(err)
			}
		}
		if len(cmd.works) > 0 {
			chapters, err := workUnreadChapters(ctx, s, cmd.works, skip, cmd.owners)
			if err == nil && len(chapters) > 0 {
				var queued int
				queued, err = submitDownloads(ctx, s, chapters, nil, false, accepted)
				result.count += queued
			}
			if err != nil {
				return result, downloadResultError(err)
			}
		}
		return result, nil
	case downloadEnqueue, downloadRetry:
		result.count, err = submitDownloads(ctx, s, ids, cmd.keep, cmd.kind == downloadRetry, accepted)
		return result, downloadResultError(err)
	case downloadRemove:
		err = s.DequeueDownloads(ctx, ids)
	case downloadTop:
		// Move chapters to the front in reverse order to preserve their relative order. Replaying the whole group after a partial failure gives the same order.
		for i := len(ids) - 1; i >= 0 && err == nil; i-- {
			if err = ctx.Err(); err == nil {
				err = s.MoveDownload(ctx, ids[i], 0)
			}
		}
	case downloadForget:
		c, ok := s.(backend.MissingDownloads)
		if !ok {
			return result, catalogError(locales.Messages.DownloadsOperationUnsupported)
		}
		n, err := c.ForgetMissingDownloads(ctx)
		return downloadResult{count: n}, downloadResultError(err)
	case downloadStart, downloadRecheck:
		err = s.SetDownloading(ctx, true)
	case downloadStop:
		err = s.SetDownloading(ctx, false)
	case downloadDelete:
		if cmd.confirmed != nil {
			c, ok := s.(backend.CompletedDownloadRemover)
			if !ok {
				return result, catalogError(locales.Messages.DownloadsDeleteRequiresUpdate)
			}
			file, err := c.DeleteCompletedDownload(ctx, *cmd.confirmed)
			switch {
			case errors.Is(err, backend.ErrNotSupported):
				return result, catalogError(locales.Messages.DownloadsDeleteRequiresUpdate)
			case errors.Is(err, backend.ErrDownloadChanged):
				return result, catalogError(locales.Messages.DownloadsChanged)
			case err != nil:
				return result, downloadResultError(err)
			}
			return downloadResult{deleted: []backend.Downloaded{file}, count: 1}, nil
		}
		// Finished queue items can still come from Suwayomi. Never let an
		// action built for those items delete a Shiki chapter unconditionally.
		if _, ok := s.(backend.CompletedDownloadRemover); ok {
			return result, catalogError(locales.Messages.DownloadsChanged)
		}
		r, err := s.DeleteDownloads(ctx, ids)
		return downloadResult{deleted: r, count: len(ids)}, downloadResultError(err)
	default:
		err = catalogError(locales.Messages.DownloadsOperationUnsupported)
	}
	result.count = len(ids)
	return result, downloadResultError(err)
}

func downloadResultError(err error) error {
	if errors.Is(err, backend.ErrIncomplete) {
		return catalogError(locales.Messages.DownloadsMissingResult)
	}
	if errors.Is(err, backend.ErrDownloadsMissing) {
		return catalogErrorWithCause{locales.Messages.DownloadsMissingStill, err}
	}
	return err
}

func (a *app) downloadFeedback() {
	c := ui.Current()
	q := a.downloads
	if q == nil {
		return
	}
	m := locales.In(c.Locale())
	t := ui.Toast{ID: downloadToast}
	switch {
	case q.command != nil:
		t.Title, t.Timeout = q.command.progress(m), -1
	case q.actionErr != nil:
		action := ""
		if q.failed != nil {
			action = q.failed.label(m)
			failed, gen := *q.failed, a.gen
			// Reopen the current file list before confirming a deletion again.
			if failed.kind != downloadForget && failed.confirmed == nil {
				t.Action, t.OnAction = m.DownloadsRetryAction(), func() {
					if a.gen == gen && a.downloads == q {
						a.runDownload(failed)
					}
				}
			}
		}
		t.Title, t.Type, t.Timeout = m.DownloadsCommandFailed(action, q.actionErr(m)), toastError, failLife
		if t.OnAction != nil {
			t.Timeout = -1 // Keep the retry available until the user acts.
		}
	case q.notice != nil:
		t.Title = q.notice.text(m)
	}
	key := t.Type + "|" + t.Title
	if key == q.toastKey {
		return
	}
	q.toastKey = key
	if t.Title == "" {
		// Drop progress toasts queued while the window was hidden; otherwise a stale one can reappear and never dismiss.
		a.toasts = slices.DeleteFunc(a.toasts, func(t ui.Toast) bool { return t.ID == downloadToast })
		c.CloseToast(downloadToast)
		return
	}
	if q.command == nil {
		// Clear dismissed or expired feedback so it does not reappear after navigation.
		t.OnClose = func() { q.notice, q.actionErr, q.failed = nil, nil, nil }
	}
	a.toast(t)
}

const downloadToast = "download"

func (a *app) showDownloadedLibrary() {
	a.section, a.detail, a.menu, a.filterOpen, a.filterMotion = sectionLib, nil, nil, false, popMotion{}
	a.picking, a.picked = false, nil
	a.shelf.key, a.shelf.query, a.shelf.filter = allShelves, "", shelfFilter{dl: triOnly}
	a.shelfList.ScrollTo(0, style.Start)
	a.loadLibrary()
}

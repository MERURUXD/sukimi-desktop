package app

import (
	"context"
	"errors"
	"slices"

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
	works []int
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
	var ids []int
	for _, l := range locs {
		if ch := l.ch(); !ch.downloaded && !slices.Contains(ids, ch.id) {
			ids = append(ids, ch.id)
		}
	}
	if len(ids) == 0 {
		a.downloadNotice(locales.Messages.DownloadsSelectedAlreadyDownloaded)
		return
	}
	a.runDownload(downloadCommand{kind: downloadEnqueue, ids: ids})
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
		if len(cmd.ids) == 0 && len(cmd.works) == 0 {
			return
		}
	}
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	q := a.downloads
	cmd.ids = slices.Clone(cmd.ids)
	q.command, q.failed, q.actionErr, q.notice = &cmd, nil, nil, nil
	// Invalidate old queue snapshots at dispatch so an older poll cannot overwrite command state while the command runs.
	q.revision++
	q.pollID++
	q.polling = false
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		deleted, count, err := executeDownload(ctx, s, cmd)
		if ctx.Err() != nil {
			return nil
		}
		// Refresh even after partial retry failure; keep the error and original command so it can be retried.
		r, refreshErr := s.DownloadQueue(ctx)
		return func() {
			q.command = nil
			if refreshErr == nil {
				a.applyDownloads(q, r)
			}
			if refreshErr != nil {
				q.err = detailOf(refreshErr)
			}
			a.savedDownloads(deleted)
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
			} else if cmd.kind == downloadUnread && count == 0 {
				q.notice = locales.Messages.DownloadsNoUnreadChapters
			} else {
				q.notice = cmd.success
			}
			a.scheduleDownloads(q)
		}
	})
}

func executeDownload(ctx context.Context, s downloadConn, cmd downloadCommand) ([]backend.Downloaded, int, error) {
	ids := cmd.ids
	var err error
	switch cmd.kind {
	case downloadUnread:
		n := 0
		if len(ids) > 0 {
			if n, err = s.EnqueueUnread(ctx, ids); err != nil {
				return nil, n, downloadResultError(err)
			}
		}
		if len(cmd.works) > 0 {
			chapters, err := workUnreadChapters(ctx, s, cmd.works)
			if err == nil && len(chapters) > 0 {
				err = s.EnqueueDownloads(ctx, chapters)
			}
			if err != nil {
				return nil, n, downloadResultError(err)
			}
			n += len(chapters)
		}
		return nil, n, nil
	case downloadEnqueue:
		err = s.EnqueueDownloads(ctx, ids)
	case downloadRetry:
		if r, ok := s.(backend.DownloadRetrier); ok {
			err = r.RetryDownloads(ctx, ids)
		} else if err = s.DequeueDownloads(ctx, ids); err == nil {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			err = s.EnqueueDownloads(ctx, ids)
		}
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
			return nil, 0, catalogError(locales.Messages.DownloadsOperationUnsupported)
		}
		n, err := c.ForgetMissingDownloads(ctx)
		return nil, n, downloadResultError(err)
	case downloadStart, downloadRecheck:
		err = s.SetDownloading(ctx, true)
	case downloadStop:
		err = s.SetDownloading(ctx, false)
	case downloadDelete:
		r, err := s.DeleteDownloads(ctx, ids)
		return r, len(ids), downloadResultError(err)
	default:
		err = catalogError(locales.Messages.DownloadsOperationUnsupported)
	}
	return nil, len(ids), downloadResultError(err)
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
			// Forgetting records needs a new confirmation on the page each time.
			if failed.kind != downloadForget {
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

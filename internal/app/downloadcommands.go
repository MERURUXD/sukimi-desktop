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
)

// ids 对应章节；只有 downloadUnread 对应作品，在后台解析为章节后再入队。
type downloadCommand struct {
	kind downloadKind
	ids  []int
	// works 是 downloadUnread 里的多来源作品（各取一个成员），按统一章节挑版本（workUnreadChapters）
	works []int
}

// downloadConn 是执行下载命令要的服务端能力：多来源作品挑版本要读章节。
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

// downloadLocs 把几话里还没下载的排进下载队列；统一视图里这几话可能分属几个来源。
func (a *app) downloadLocs(locs []chapterLoc) {
	var ids []int
	for _, l := range locs {
		if ch := l.ch(); !ch.downloaded && !slices.Contains(ids, ch.id) {
			ids = append(ids, ch.id)
		}
	}
	if len(ids) == 0 {
		a.downloadNotice(a.messages().DownloadsSelectedAlreadyDownloaded())
		return
	}
	a.runDownload(downloadCommand{kind: downloadEnqueue, ids: ids})
}

func (a *app) downloadNotice(text string) {
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	a.downloads.notice = text
}

func (a *app) runDownload(cmd downloadCommand) {
	if a.downloadBusy() || a.migrationActive() {
		return
	}
	if cmd.kind != downloadStart && cmd.kind != downloadStop && len(cmd.ids) == 0 && len(cmd.works) == 0 {
		return
	}
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	q := a.downloads
	cmd.ids = slices.Clone(cmd.ids)
	q.command, q.failed, q.actionErr, q.notice = &cmd, nil, nil, ""
	// 发出命令即作废旧快照，不能等操作成功后才拦旧轮询。
	q.revision++
	q.pollID++
	q.polling = false
	s, ctx := a.conn, a.sessionCtx
	m := a.messages()
	a.later(func() func() {
		deleted, count, err := executeDownload(ctx, s, cmd, m)
		if ctx.Err() != nil {
			return nil
		}
		// 部分重试失败也重取，保留错误和原命令供再次执行。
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
			// 入队的话可能在下次看到队列前就下完了，删掉的也要去掉勾：都以更新列表重取为准
			if err == nil && (cmd.kind == downloadEnqueue || cmd.kind == downloadDelete) {
				a.updatesDownloadsChanged()
			}
			if err != nil {
				q.actionErr, q.failed = detailOf(err), &cmd
			} else if cmd.kind == downloadUnread && count == 0 {
				q.notice = a.messages().DownloadsNoUnreadChapters()
			} else {
				q.notice = cmd.success(a.messages())
			}
			a.scheduleDownloads(q)
		}
	})
}

func executeDownload(ctx context.Context, s downloadConn, cmd downloadCommand, m locales.Messages) ([]backend.Downloaded, int, error) {
	ids := cmd.ids
	var err error
	switch cmd.kind {
	case downloadUnread:
		n := 0
		if len(ids) > 0 {
			if n, err = s.EnqueueUnread(ctx, ids); err != nil {
				return nil, n, downloadResultError(err, m)
			}
		}
		if len(cmd.works) > 0 {
			chapters, err := workUnreadChapters(ctx, s, cmd.works)
			if err == nil && len(chapters) > 0 {
				err = s.EnqueueDownloads(ctx, chapters)
			}
			if err != nil {
				return nil, n, downloadResultError(err, m)
			}
			n += len(chapters)
		}
		return nil, n, nil
	case downloadEnqueue:
		err = s.EnqueueDownloads(ctx, ids)
	case downloadRetry:
		if err = s.DequeueDownloads(ctx, ids); err == nil {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			err = s.EnqueueDownloads(ctx, ids)
		}
	case downloadRemove:
		err = s.DequeueDownloads(ctx, ids)
	case downloadTop:
		// 一部作品整部置顶：倒着逐话挪到队首，挪完仍按原先后；中途失败重试时整组再挪一遍，结果相同
		for i := len(ids) - 1; i >= 0 && err == nil; i-- {
			if err = ctx.Err(); err == nil {
				err = s.MoveDownload(ctx, ids[i], 0)
			}
		}
	case downloadStart:
		err = s.SetDownloading(ctx, true)
	case downloadStop:
		err = s.SetDownloading(ctx, false)
	case downloadDelete:
		r, err := s.DeleteDownloads(ctx, ids)
		return r, len(ids), downloadResultError(err, m)
	default:
		err = catalogError(locales.Messages.DownloadsOperationUnsupported)
	}
	return nil, len(ids), downloadResultError(err, m)
}

func downloadResultError(err error, m locales.Messages) error {
	if errors.Is(err, backend.ErrIncomplete) {
		return catalogError(locales.Messages.DownloadsMissingResult)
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
			t.Action, t.OnAction = m.DownloadsRetryAction(), func() {
				if a.gen == gen && a.downloads == q {
					a.runDownload(failed)
				}
			}
		}
		t.Title, t.Type, t.Timeout = m.DownloadsCommandFailed(action, q.actionErr(m)), toastError, failLife
		if q.failed != nil {
			t.Timeout = -1 // 带重试的留到用户处理
		}
	case q.notice != "":
		t.Title = q.notice
	}
	key := t.Type + "|" + t.Title
	if key == q.toastKey {
		return
	}
	q.toastKey = key
	if t.Title == "" {
		// 窗口藏着时排着的进度也一并丢掉，不然回来会冒出一条关不掉的进度
		a.toasts = slices.DeleteFunc(a.toasts, func(t ui.Toast) bool { return t.ID == downloadToast })
		c.CloseToast(downloadToast)
		return
	}
	if q.command == nil {
		// 用户关掉或到时收起就清掉，免得下次换页又弹出来
		t.OnClose = func() { q.notice, q.actionErr, q.failed = "", nil, nil }
	}
	a.toast(t)
}

const downloadToast = "download"

func (a *app) showDownloadedLibrary() {
	a.section, a.detail, a.menu, a.filterOpen, a.filterMotion = sectionLib, nil, nil, false, popMotion{}
	a.picking, a.picked = false, nil
	a.shelf.category, a.shelf.query, a.shelf.filter = allCategories, "", shelfFilter{dl: triOnly}
	a.shelfList.ScrollTo(0, style.Start)
	a.loadLibrary()
}

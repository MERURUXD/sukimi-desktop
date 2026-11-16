package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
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
}

func (cmd downloadCommand) label() string {
	return [...]string{"加入下载队列", "下载未读章节", "继续下载", "暂停下载", "重试下载", "移出下载队列", "置顶下载", "删除已下载章节"}[cmd.kind]
}

func (a *app) downloadBusy() bool {
	return a.downloads != nil && a.downloads.command != nil
}

func (q *downloads) ids(state api.DownloadState) []int {
	var ids []int
	for _, d := range q.queue {
		if d.state == state {
			ids = append(ids, d.chapter)
		}
	}
	return ids
}

func (a *app) downloadChapters(d *detail, idx []int) {
	var ids []int
	for _, i := range idx {
		if !d.chapters[i].downloaded {
			ids = append(ids, d.chapters[i].id)
		}
	}
	if len(ids) == 0 {
		a.downloadNotice("所选章节都已下载")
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
	if cmd.kind != downloadStart && cmd.kind != downloadStop && len(cmd.ids) == 0 {
		return
	}
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	q := a.downloads
	cmd.ids = slices.Clone(cmd.ids)
	q.command, q.failed, q.actionErr, q.notice = &cmd, nil, "", ""
	// 发出命令即作废旧快照，不能等操作成功后才拦旧轮询。
	q.revision++
	q.pollID++
	q.polling = false
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		deleted, count, err := executeDownload(ctx, s, cmd)
		if ctx.Err() != nil {
			return nil
		}
		// 部分重试失败也重取，保留错误和原命令供再次执行。
		r, refreshErr := api.Downloads(ctx, s)
		return func() {
			q.command = nil
			if r != nil && refreshErr == nil {
				a.applyDownloads(q, r)
			}
			if refreshErr != nil {
				q.err = "下载队列载入失败：" + refreshErr.Error()
			}
			a.savedDownloads(deleted)
			// 入队的话可能在下次看到队列前就下完了，删掉的也要去掉勾：都以更新列表重取为准
			if err == nil && (cmd.kind == downloadEnqueue || cmd.kind == downloadDelete) {
				a.updatesDownloadsChanged()
			}
			if err != nil {
				q.actionErr, q.failed = cmd.label()+"失败："+err.Error(), &cmd
			} else if cmd.kind == downloadUnread && count == 0 {
				q.notice = "没有需要下载的未读章节"
			} else {
				q.notice = cmd.label() + "完成"
			}
			a.scheduleDownloads(q)
		}
	})
}

func executeDownload(ctx context.Context, s *api.Session, cmd downloadCommand) (*api.DeleteDownloadsResponse, int, error) {
	ids := cmd.ids
	var err error
	switch cmd.kind {
	case downloadUnread:
		r, e := api.DownloadUnreadIds(ctx, s, ids)
		if e != nil {
			return nil, 0, e
		}
		ids = nil
		for _, n := range r.Chapters.Nodes {
			ids = append(ids, n.Id)
		}
		if len(ids) == 0 {
			return nil, 0, nil
		}
		fallthrough
	case downloadEnqueue:
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		r, e := api.EnqueueDownloads(ctx, s, ids)
		err = downloadResultError(e, r != nil && r.EnqueueChapterDownloads != nil)
	case downloadRetry:
		r, e := api.DequeueDownloads(ctx, s, ids)
		if err = downloadResultError(e, r != nil && r.DequeueChapterDownloads != nil); err == nil {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			out, e := api.EnqueueDownloads(ctx, s, ids)
			err = downloadResultError(e, out != nil && out.EnqueueChapterDownloads != nil)
		}
	case downloadRemove:
		r, e := api.DequeueDownloads(ctx, s, ids)
		err = downloadResultError(e, r != nil && r.DequeueChapterDownloads != nil)
	case downloadTop:
		r, e := api.ReorderDownload(ctx, s, ids[0], 0)
		err = downloadResultError(e, r != nil && r.ReorderChapterDownload != nil)
	case downloadStart:
		r, e := api.StartDownloader(ctx, s)
		err = downloadResultError(e, r != nil && r.StartDownloader != nil)
	case downloadStop:
		r, e := api.StopDownloader(ctx, s)
		err = downloadResultError(e, r != nil && r.StopDownloader != nil)
	case downloadDelete:
		r, e := api.DeleteDownloads(ctx, s, ids)
		return r, len(ids), downloadResultError(e, r != nil && r.DeleteDownloadedChapters != nil)
	default:
		err = fmt.Errorf("不支持的下载操作")
	}
	return nil, len(ids), err
}

func downloadResultError(err error, present bool) error {
	if err != nil {
		return err
	}
	if !present {
		return fmt.Errorf("服务端没有返回操作结果")
	}
	return nil
}

func (a *app) downloadFeedback(c *ui.Context) {
	q := a.downloads
	if q == nil || q.actionErr == "" && q.notice == "" && q.command == nil && (q.err == "" || a.section != sectionDownload) {
		return
	}
	ui.Row(c.Key("download-feedback")).Padding(dragH, 40, 0, pageLeft).Gap(10).AlignItems(ui.Center).Children(func() {
		switch {
		case q.command != nil:
			ui.Text(c, "正在"+q.command.label()+"…").FontSize(fontBody)
		case q.actionErr != "":
			ui.Text(c, q.actionErr).FontSize(fontBody).TextColor(c.Theme().Danger).Wrap().Grow(1).MinWidth(0)
			if q.failed != nil {
				softButton(c, "重试下载操作").OnClick(func() { a.runDownload(*q.failed) })
			}
		case q.err != "" && a.section == sectionDownload:
			ui.Text(c, q.err).FontSize(fontBody).TextColor(c.Theme().Danger).Wrap().Grow(1).MinWidth(0)
			softButton(c, "重试载入").Disabled(q.loading).OnClick(a.loadDownloads)
		default:
			ui.Text(c, q.notice).FontSize(fontBody).Wrap()
		}
		if q.err == "" || a.section != sectionDownload {
			softButton(c, "关闭下载提示").Disabled(q.command != nil).OnClick(func() { q.notice, q.actionErr, q.failed = "", "", nil })
		}
	})
}

func (a *app) showDownloadedLibrary() {
	a.section, a.detail, a.menu, a.filterOpen, a.filterMotion = sectionLib, nil, nil, false, popMotion{}
	a.picking, a.picked = false, nil
	a.shelf.category, a.shelf.query, a.shelf.filter = allCategories, "", shelfFilter{dl: 1}
	a.shelfList.ScrollTo(0, ui.Start)
	a.loadLibrary()
}

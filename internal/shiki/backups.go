package shiki

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"strconv"
	"sync/atomic"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// maxBackup 与 Shiki 收备份的上限一致。client 要把整份备份读进内存再发，超了就不读。
const maxBackup = 256 << 20

var _ backend.Backups = (*Session)(nil)

// validated 只记文件的摘要，不留内容：确认框开着时不占内存，恢复时重读文件再比对。
type validated struct {
	s        *Session
	epoch    int
	name     string
	size     int64
	sum      [sha256.Size]byte
	sources  []backend.MissingBackupSource
	trackers []backend.MissingBackupTracker
	accounts []int
}

func (v *validated) Name() string                                    { return v.name }
func (v *validated) Size() int64                                     { return v.size }
func (v *validated) MissingSources() []backend.MissingBackupSource   { return v.sources }
func (v *validated) MissingTrackers() []backend.MissingBackupTracker { return v.trackers }
func (v *validated) MetaAccounts() []int                             { return v.accounts }

type confirmation struct {
	v    *validated
	opts backend.RestoreOptions
	used atomic.Bool
}

func (c *confirmation) Options() backend.RestoreOptions { return c.opts }

type restoreJob struct {
	s     *Session
	epoch int
	id    string
}

func (j *restoreJob) ID() string { return j.id }

// CreateBackup 导出当前账号的书库。图源没有 Mihon 编号的漫画写不进 .tachibk，left 是这样的漫画数。
func (s *Session) CreateBackup(ctx context.Context, dst io.Writer) (int, error) {
	return call(ctx, s, func(c *client.Client) (int, error) { return c.ExportBackup(ctx, dst) })
}

func (s *Session) ValidateBackup(ctx context.Context, file io.ReadSeeker, name string) (backend.ValidatedBackup, error) {
	data, err := readBackup(file)
	if err != nil {
		return nil, err
	}
	epoch := s.current()
	got, err := call(ctx, s, func(c *client.Client) (api.BackupValidation, error) { return c.ValidateBackup(ctx, data) })
	if err != nil {
		return nil, backupError(err)
	}
	v := &validated{s: s, epoch: epoch, name: name, size: int64(len(data)), sum: sha256.Sum256(data)}
	for _, m := range got.MissingSources {
		v.sources = append(v.sources, backend.MissingBackupSource{ID: strconv.FormatInt(m.MihonID, 10), Name: m.Name})
	}
	for _, m := range got.MissingTrackers {
		v.trackers = append(v.trackers, backend.MissingBackupTracker{Name: m.Name})
	}
	for _, a := range got.MetaAccounts {
		v.accounts = append(v.accounts, int(a))
	}
	return v, nil
}

// ConfirmRestore：Shiki 的恢复只认 SuwayomiAccount，options 原样留在确认上。
func (s *Session) ConfirmRestore(v backend.ValidatedBackup, options backend.RestoreOptions) backend.RestoreConfirmation {
	vb, _ := v.(*validated)
	return &confirmation{v: vb, opts: options}
}

func (s *Session) RestoreBackup(ctx context.Context, v backend.ValidatedBackup, file io.ReadSeeker, c backend.RestoreConfirmation) (backend.RestoreJob, error) {
	vb, _ := v.(*validated)
	if vb == nil || vb.s != s || vb.epoch != s.current() {
		return nil, backend.ErrBackupSessionChanged
	}
	cf, _ := c.(*confirmation)
	if cf == nil || cf.v != vb || !cf.used.CompareAndSwap(false, true) {
		return nil, backend.ErrBackupConfirmation
	}
	data, err := readBackup(file)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != vb.size || sha256.Sum256(data) != vb.sum {
		return nil, backend.ErrBackupChanged
	}
	job, err := call(ctx, s, func(c *client.Client) (api.Job, error) {
		if a := cf.opts.SuwayomiAccount; a != nil {
			return c.ImportBackupAs(ctx, data, int64(*a))
		}
		return c.ImportBackup(ctx, data)
	})
	if err != nil {
		return nil, backupError(err)
	}
	return &restoreJob{s: s, epoch: vb.epoch, id: job.ID}, nil
}

func (s *Session) RestoreStatus(ctx context.Context, j backend.RestoreJob) (backend.RestoreStatus, error) {
	job, _ := j.(*restoreJob)
	if job == nil || job.s != s || job.epoch != s.current() {
		return backend.RestoreStatus{}, backend.ErrBackupSessionChanged
	}
	got, err := call(ctx, s, func(c *client.Client) (api.Job, error) { return c.Job(ctx, job.id) })
	if err != nil {
		return backend.RestoreStatus{}, err
	}
	return restoreStatus(got)
}

// restoreStatus：导入任务还没数出有几部漫画时算准备中。
func restoreStatus(j api.Job) (backend.RestoreStatus, error) {
	switch j.State {
	case api.JobRunning:
		if j.Total == 0 {
			return backend.RestoreStatus{State: backend.RestoreIdle}, nil
		}
		return backend.RestoreStatus{State: backend.RestoreManga, MangaProgress: j.Done, TotalManga: j.Total}, nil
	case api.JobSucceeded:
		var r api.ImportResult
		if err := json.Unmarshal(j.Result, &r); err != nil {
			return backend.RestoreStatus{}, backend.ErrBackupRestoreResult
		}
		st := backend.RestoreStatus{State: backend.RestoreSuccess, Failed: len(r.Failed), MetaAccountMissing: r.MetaAccountWarning != ""}
		for _, a := range r.MetaAccounts {
			st.UnclaimedMetaAccounts = append(st.UnclaimedMetaAccounts, int(a))
		}
		return st, nil
	case api.JobFailed:
		return backend.RestoreStatus{State: backend.RestoreFailure}, nil
	}
	return backend.RestoreStatus{}, backend.ErrBackupRestoreState
}

// readBackup 先看文件多大，空的与超过上限的不读：误选大文件时不先把几百 MB 读进内存。
func readBackup(file io.ReadSeeker) ([]byte, error) {
	size, err := file.Seek(0, io.SeekEnd)
	switch {
	case err != nil:
		return nil, err
	case size == 0:
		return nil, backend.ErrBackupEmpty
	case size > maxBackup:
		return nil, backend.ErrBackupTooLarge
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBackup+1))
	switch {
	case err != nil:
		return nil, err
	case len(data) == 0:
		return nil, backend.ErrBackupEmpty
	case len(data) > maxBackup:
		return nil, backend.ErrBackupTooLarge
	}
	return data, nil
}

// backupError：文件读不成备份时服务端回 invalid，原话是英文的解析细节，换成本地化的说法。
func backupError(err error) error {
	switch {
	case client.IsCode(err, api.CodeTooLarge):
		return backend.ErrBackupTooLarge
	case client.IsCode(err, api.CodeInvalid):
		return backend.ErrBackupUnreadable
	}
	return err
}

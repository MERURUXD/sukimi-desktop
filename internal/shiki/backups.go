package shiki

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync/atomic"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// maxBackup matches Shiki's upload limit. The client sends the whole file from memory, so reject oversized files before reading them.
const maxBackup = 256 << 20

// Older servers always replace the account's values with the backup's.
const backupPreferenceAPILevel = 28

var _ backend.Backups = (*Session)(nil)

// validated keeps the file size and digest, not its contents. Restore rereads the file and checks both against the validation result.
type validated struct {
	s        *Session
	epoch    int
	name     string
	size     int64
	sum      [sha256.Size]byte
	sources  []backend.MissingBackupSource
	trackers []backend.MissingBackupTracker
	accounts []int
	prefer   bool
}

func (v *validated) Name() string                                    { return v.name }
func (v *validated) Size() int64                                     { return v.size }
func (v *validated) MissingSources() []backend.MissingBackupSource   { return v.sources }
func (v *validated) MissingTrackers() []backend.MissingBackupTracker { return v.trackers }
func (v *validated) MetaAccounts() []int                             { return v.accounts }
func (v *validated) CanPreferBackup() bool                           { return v.prefer }

type confirmation struct {
	v    *validated
	opts backend.RestoreOptions
	used atomic.Bool
}

func (c *confirmation) Options() backend.RestoreOptions { return c.opts }

type restoreJob struct {
	s     *Session
	epoch int

	id      string // Only the submission response can establish ownership.
	earlier map[string]string
	misses  atomic.Int32
}

func (j *restoreJob) ID() string { return j.id }

const jobBackupImport = "backup.import"

// The server may still be reading the file when the first polls arrive.
const restoreLookups = 4

var errRestoreNotListed = errors.New("server does not list the restore yet")

// A new import can belong to another client. Wait for activity to settle
// before refreshing the library, but never use it as proof of success.
func (j *restoreJob) observe(ctx context.Context, c *client.Client) (backend.RestoreStatus, error) {
	jobs, err := j.s.imports(ctx, c, j.epoch)
	if err != nil {
		return backend.RestoreStatus{}, err
	}
	found := false
	for id, state := range jobs {
		if _, old := j.earlier[id]; old {
			continue
		}
		if state == api.JobRunning {
			return backend.RestoreStatus{State: backend.RestoreIdle}, nil
		}
		found = true
	}
	if !found && j.misses.Add(1) < restoreLookups {
		return backend.RestoreStatus{}, errRestoreNotListed
	}
	return backend.RestoreStatus{}, backend.ErrBackupRestoreUnconfirmed
}

func (s *Session) imports(ctx context.Context, c *client.Client, epoch int) (map[string]string, error) {
	jobs, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Job, error) { return c.Jobs(ctx) })
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	for _, j := range jobs {
		if j.Kind == jobBackupImport && !j.Shared {
			out[j.ID] = j.State
		}
	}
	return out, nil
}

// unanswered reports whether a request may have been carried out although it failed: no reply arrived, or only a proxy's.
func unanswered(err error) bool {
	var ce *client.Error
	return !errors.As(err, &ce) || ce.Status == http.StatusBadGateway || ce.Status == http.StatusGatewayTimeout
}

// CreateBackup exports the current account's library. The returned count is the number of manga omitted from the .tachibk file because their sources lack a Mihon ID.
func (s *Session) CreateBackup(ctx context.Context, dst io.Writer) (int, error) {
	return call(ctx, s, func(c *client.Client) (int, error) { return c.ExportBackup(ctx, dst) })
}

func (s *Session) ValidateBackup(ctx context.Context, file io.ReadSeeker, name string) (backend.ValidatedBackup, error) {
	data, err := readBackup(file)
	if err != nil {
		return nil, err
	}
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return nil, backupError(err)
	}
	got, err := callOn(s, c, epoch, func(c *client.Client) (api.BackupValidation, error) { return c.ValidateBackup(ctx, data) })
	if err != nil {
		return nil, backupError(err)
	}
	v := &validated{s: s, epoch: epoch, name: name, size: int64(len(data)), sum: sha256.Sum256(data), prefer: level >= backupPreferenceAPILevel}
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

// ConfirmRestore keeps the full options; Shiki uses only SuwayomiAccount and PreferBackup when submitting the restore.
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
	conn, epoch := s.conn()
	if epoch != vb.epoch {
		return nil, backend.ErrBackupSessionChanged
	}
	earlier, err := s.imports(ctx, conn, epoch)
	if err != nil {
		return nil, err
	}
	job, err := callOn(s, conn, epoch, func(c *client.Client) (api.Job, error) {
		opts := client.ImportOptions{PreferBackup: cf.opts.PreferBackup}
		if a := cf.opts.SuwayomiAccount; a != nil {
			account := int64(*a)
			opts.MetaAccount = &account
		}
		return c.ImportBackupWith(ctx, data, opts)
	})
	if err != nil {
		if ctx.Err() == nil && vb.epoch == s.current() && unanswered(err) {
			return &restoreJob{s: s, epoch: vb.epoch, earlier: earlier}, nil // RestoreStatus finds out whether it started.
		}
		return nil, backupError(err)
	}
	if job.ID == "" || job.Kind != jobBackupImport || job.Shared {
		return nil, backend.ErrBackupRestoreResult
	}
	return &restoreJob{s: s, epoch: vb.epoch, id: job.ID}, nil
}

func (s *Session) RestoreStatus(ctx context.Context, j backend.RestoreJob) (backend.RestoreStatus, error) {
	job, _ := j.(*restoreJob)
	conn, epoch := s.conn()
	if job == nil || job.s != s || job.epoch != epoch {
		return backend.RestoreStatus{}, backend.ErrBackupSessionChanged
	}
	if job.id == "" {
		return job.observe(ctx, conn)
	}
	got, err := callOn(s, conn, epoch, func(c *client.Client) (api.Job, error) { return c.Job(ctx, job.id) })
	if err != nil {
		return backend.RestoreStatus{}, err
	}
	if got.ID != job.id || got.Kind != jobBackupImport || got.Shared {
		return backend.RestoreStatus{}, backend.ErrBackupRestoreUnconfirmed
	}
	return restoreStatus(got)
}

// restoreStatus reports preparation while a running job has no total. On success, Failed counts failed entries in the import result.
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

// readBackup rejects empty or oversized files before reading them and enforces the same bounds on the bytes actually read.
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

// backupError maps oversized and unreadable backups to localizable errors. Leave other errors unchanged.
func backupError(err error) error {
	switch {
	case client.IsCode(err, api.CodeTooLarge):
		return backend.ErrBackupTooLarge
	case client.IsCode(err, api.CodeInvalid):
		return backend.ErrBackupUnreadable
	}
	return err
}

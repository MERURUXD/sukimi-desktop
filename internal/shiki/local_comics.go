package shiki

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// localComicsAPILevel is the first Shiki API level that exposes local comic
// root management and scanning endpoints.
const localComicsAPILevel = 17

var _ backend.LocalComics = (*Session)(nil)

type localScanJob struct {
	s     *Session
	epoch int
	id    string
}

func (j *localScanJob) ID() string { return j.id }

func (s *Session) LocalComicsSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= localComicsAPILevel, err
}

func (s *Session) LocalComicsEmbedded() bool {
	return s.embedded
}

func (s *Session) LocalRoots(ctx context.Context) ([]backend.LocalRoot, error) {
	roots, err := callAtAPILevel(ctx, s, localComicsAPILevel, func(c *client.Client) ([]api.LocalRoot, error) {
		return c.LocalRoots(ctx)
	})
	if err != nil {
		return nil, err
	}
	out := make([]backend.LocalRoot, len(roots))
	for i, r := range roots {
		out[i] = localRootOf(r)
	}
	return out, nil
}

func (s *Session) AddLocalRoot(ctx context.Context, path string) (backend.LocalRoot, error) {
	if strings.TrimSpace(path) == "" {
		return backend.LocalRoot{}, backend.ErrRejected
	}
	root, err := callAtAPILevel(ctx, s, localComicsAPILevel, func(c *client.Client) (api.LocalRoot, error) {
		return c.AddLocalRoot(ctx, path)
	})
	if err != nil {
		return backend.LocalRoot{}, err
	}
	return localRootOf(root), nil
}

func (s *Session) RemoveLocalRoot(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return backend.ErrRejected
	}
	_, err := callAtAPILevel(ctx, s, localComicsAPILevel, func(c *client.Client) (struct{}, error) {
		return struct{}{}, c.RemoveLocalRoot(ctx, id)
	})
	return err
}

func (s *Session) ScanLocalRoot(ctx context.Context, id string) (backend.LocalScanJob, error) {
	if strings.TrimSpace(id) == "" {
		return nil, backend.ErrRejected
	}
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return nil, err
	}
	if level < localComicsAPILevel {
		return nil, backend.ErrNotSupported
	}
	job, err := callOn(s, c, epoch, func(c *client.Client) (api.Job, error) {
		return c.ScanLocalRoot(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	if job.ID == "" {
		return nil, backend.ErrIncomplete
	}
	return &localScanJob{s: s, epoch: epoch, id: job.ID}, nil
}

func (s *Session) LocalScanStatus(ctx context.Context, j backend.LocalScanJob) (backend.LocalScanStatus, error) {
	c, epoch := s.conn()
	job, _ := j.(*localScanJob)
	if job == nil || job.s != s || job.epoch != epoch {
		return backend.LocalScanStatus{}, backend.ErrLocalScanSessionChanged
	}
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return backend.LocalScanStatus{}, err
	}
	if level < localComicsAPILevel {
		return backend.LocalScanStatus{}, backend.ErrNotSupported
	}
	got, err := callOn(s, c, epoch, func(c *client.Client) (api.Job, error) {
		return c.Job(ctx, job.id)
	})
	if err != nil {
		return backend.LocalScanStatus{}, err
	}
	return localScanStatusOf(got)
}

func localRootOf(r api.LocalRoot) backend.LocalRoot {
	return backend.LocalRoot{ID: r.ID, Path: r.Path, Offline: r.Offline, Books: r.Books}
}

func localScanStatusOf(j api.Job) (backend.LocalScanStatus, error) {
	switch j.State {
	case api.JobRunning:
		return backend.LocalScanStatus{State: backend.LocalScanRunning, Done: j.Done}, nil
	case api.JobSucceeded:
		var r *api.LocalScanResult
		if err := json.Unmarshal(j.Result, &r); err != nil {
			return backend.LocalScanStatus{}, fmt.Errorf("%w: %w", backend.ErrLocalScanResult, err)
		}
		if r == nil {
			return backend.LocalScanStatus{}, backend.ErrLocalScanResult
		}
		return backend.LocalScanStatus{
			State:  backend.LocalScanSucceeded,
			Done:   r.Books + r.Failed,
			Books:  r.Books,
			Failed: r.Failed,
		}, nil
	case api.JobFailed:
		return backend.LocalScanStatus{
			State: backend.LocalScanFailed,
			Done:  j.Done,
			Error: j.Error,
		}, nil
	default:
		return backend.LocalScanStatus{}, backend.ErrLocalScanState
	}
}

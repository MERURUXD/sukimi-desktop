// Code below lists the backend.Conn methods the Shiki implementation does not have yet.
// Each returns ErrNotSupported, never an empty success: an empty read looks like "nothing there"
// to code that then writes or deletes. The file goes away once every method is implemented.

package shiki

import (
	"context"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Downloads

func (s *Session) DownloadQueue(ctx context.Context) (backend.DownloadQueue, error) {
	return backend.DownloadQueue{}, backend.ErrNotSupported
}

func (s *Session) EnqueueDownloads(ctx context.Context, chapters []int) error {
	return backend.ErrNotSupported
}

func (s *Session) EnqueueUnread(ctx context.Context, manga []int) (int, error) {
	return 0, backend.ErrNotSupported
}

func (s *Session) DequeueDownloads(ctx context.Context, chapters []int) error {
	return backend.ErrNotSupported
}

func (s *Session) MoveDownload(ctx context.Context, chapter, to int) error {
	return backend.ErrNotSupported
}

func (s *Session) SetDownloading(ctx context.Context, running bool) error {
	return backend.ErrNotSupported
}

func (s *Session) DeleteDownloads(ctx context.Context, chapters []int) ([]backend.Downloaded, error) {
	return nil, backend.ErrNotSupported
}

// Tracking

func (s *Session) Trackers(ctx context.Context) ([]backend.Tracker, error) {
	return nil, backend.ErrNotSupported
}

func (s *Session) Tracks(ctx context.Context, manga int) ([]backend.Track, error) {
	return nil, backend.ErrNotSupported
}

func (s *Session) TrackedMangas(ctx context.Context, manga []int) ([]int, error) {
	return nil, backend.ErrNotSupported
}

func (s *Session) SearchTracker(ctx context.Context, tracker int, query string) ([]backend.TrackSearchResult, error) {
	return nil, backend.ErrNotSupported
}

func (s *Session) BindTrack(ctx context.Context, manga, tracker int, remoteID string, private *bool) (backend.Track, error) {
	return backend.Track{}, backend.ErrNotSupported
}

func (s *Session) UpdateTrack(ctx context.Context, track int, p backend.TrackPatch) (backend.Track, error) {
	return backend.Track{}, backend.ErrNotSupported
}

func (s *Session) RefreshTrack(ctx context.Context, track int) (backend.Track, error) {
	return backend.Track{}, backend.ErrNotSupported
}

func (s *Session) UnbindTrack(ctx context.Context, track int, deleteRemote bool) error {
	return backend.ErrNotSupported
}

// Migration

func (s *Session) MigrationBook(ctx context.Context, id int, fromSource bool) (backend.MigrationBook, error) {
	return backend.MigrationBook{}, backend.ErrNotSupported
}

func (s *Session) Migrate(ctx context.Context, from, to int, opts backend.MigrateOptions, step func(backend.MigrateStep)) (backend.MigrateResult, error) {
	return backend.MigrateResult{}, backend.ErrNotSupported
}

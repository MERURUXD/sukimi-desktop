// Code below lists the backend.Conn methods the Shiki implementation does not have yet.
// Each returns ErrNotSupported, never an empty success: an empty read looks like "nothing there"
// to code that then writes or deletes. The file goes away once every method is implemented.

package shiki

import (
	"context"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Feeds

func (s *Session) HideHistory(ctx context.Context, chapters []int, at int64) error {
	return backend.ErrNotSupported
}

func (s *Session) History(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
	return backend.Page[backend.Read]{}, backend.ErrNotSupported
}

func (s *Session) RecentReads(ctx context.Context) ([]backend.Read, error) {
	return nil, backend.ErrNotSupported
}

func (s *Session) Updates(ctx context.Context, q backend.UpdatesQuery) (backend.Page[backend.Update], error) {
	return backend.Page[backend.Update]{}, backend.ErrNotSupported
}

func (s *Session) MangaSummaries(ctx context.Context, ids []int) ([]backend.Manga, error) {
	return nil, backend.ErrNotSupported
}

func (s *Session) UpdateStatus(ctx context.Context) (backend.UpdateJob, error) {
	return backend.UpdateJob{}, backend.ErrNotSupported
}

func (s *Session) UpdateLibrary(ctx context.Context) (backend.UpdateJob, error) {
	return backend.UpdateJob{}, backend.ErrNotSupported
}

func (s *Session) LastUpdate(ctx context.Context) (int64, error) {
	return 0, backend.ErrNotSupported
}

// WatchUpdates 还没接事件流：报没连上，界面照旧按需轮询。
func (s *Session) WatchUpdates(ctx context.Context, live func(up bool), job func(backend.UpdateJob)) {
	live(false)
}

// Catalog

func (s *Session) Browse(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
	return backend.Page[backend.Manga]{}, backend.ErrNotSupported
}

func (s *Session) SourceFilters(ctx context.Context, source string) ([]backend.Field, error) {
	return nil, backend.ErrNotSupported
}

// Extensions

func (s *Session) Sources(ctx context.Context) ([]backend.Source, error) {
	return nil, backend.ErrNotSupported
}

func (s *Session) Extensions(ctx context.Context) ([]backend.Extension, error) {
	return nil, backend.ErrNotSupported
}

func (s *Session) ChangeExtension(ctx context.Context, id string, action backend.ExtensionAction) error {
	return backend.ErrNotSupported
}

func (s *Session) UpdateExtensions(ctx context.Context, ids []string) error {
	return backend.ErrNotSupported
}

func (s *Session) ExtensionStores(ctx context.Context) ([]backend.Store, error) {
	return nil, backend.ErrNotSupported
}

func (s *Session) AddExtensionStore(ctx context.Context, url, publicKey string) (backend.Store, error) {
	return backend.Store{}, backend.ErrNotSupported
}

func (s *Session) RemoveExtensionStore(ctx context.Context, id string) error {
	return backend.ErrNotSupported
}

func (s *Session) SourceSettings(ctx context.Context, source string) (backend.SourceSettings, error) {
	return backend.SourceSettings{}, backend.ErrNotSupported
}

func (s *Session) SetSourceSetting(ctx context.Context, source, id, value string) ([]backend.Setting, error) {
	return nil, backend.ErrNotSupported
}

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

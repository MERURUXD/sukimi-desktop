package shiki

import (
	"context"
	"slices"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const worksAPILevel = 6

var (
	_ backend.Works             = (*Session)(nil)
	_ backend.WorkBackupPreview = (*Session)(nil)
)

// A caller can cancel waiting on its own. Cache a successful capability probe only for the current session generation.
type apiCapability struct {
	epoch       int
	done        chan struct{}
	level       int
	interrupted bool
	err         error
}

func (s *Session) WorksSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= worksAPILevel, err
}

func (s *Session) apiLevel(ctx context.Context, c *client.Client, epoch int) (int, error) {
	for ctx.Err() == nil {
		s.mu.Lock()
		if s.epoch != epoch {
			s.mu.Unlock()
			return 0, backend.ErrNoToken
		}
		probe := s.capability
		start := probe == nil || probe.epoch != epoch
		if start {
			probe = &apiCapability{epoch: epoch, done: make(chan struct{})}
			s.capability = probe
		}
		s.mu.Unlock()

		if start {
			info, err := c.Info(ctx)
			probe.level, probe.err = info.APILevel, serverError(err)
			probe.interrupted = err != nil && ctx.Err() != nil
			s.mu.Lock()
			if err != nil && s.capability == probe {
				s.capability = nil
			}
			close(probe.done)
			s.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-probe.done:
		}
		if s.current() != epoch {
			return 0, backend.ErrNoToken
		}
		if !probe.interrupted {
			return probe.level, probe.err
		}
	}
	return 0, ctx.Err()
}

func callAtAPILevel[T any](ctx context.Context, s *Session, minLevel int, fn func(*client.Client) (T, error)) (T, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	var zero T
	if err != nil {
		return zero, err
	}
	if level < minLevel {
		return zero, backend.ErrNotSupported
	}
	return callOn(s, c, epoch, fn)
}

func (s *Session) LibraryWorks(ctx context.Context) (backend.WorkLibrary, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return backend.WorkLibrary{}, err
	}
	if level < worksAPILevel {
		return backend.WorkLibrary{}, backend.ErrNotSupported
	}
	lib, meta, names, err := fetchWithLibraryContext(ctx, s, c, epoch, func(reqCtx context.Context, c *client.Client) (api.WorkLibrary, error) {
		return c.LibraryWorks(reqCtx)
	})
	if err != nil {
		return backend.WorkLibrary{}, err
	}
	return s.buildWorkLibrary(lib, level, meta, names), nil
}

// LibraryWithWorks loads the grouped work library alongside category metadata and source display names in one concurrent
// round. Only when grouped works exist does it fetch /api/v1/library, reusing the first round's metadata and source names.
func (s *Session) LibraryWithWorks(ctx context.Context) (backend.Library, backend.WorkLibrary, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return backend.Library{}, backend.WorkLibrary{}, err
	}
	if level < worksAPILevel {
		return backend.Library{}, backend.WorkLibrary{}, backend.ErrNotSupported
	}
	rawWorks, meta, names, err := fetchWithLibraryContext(ctx, s, c, epoch, func(reqCtx context.Context, c *client.Client) (api.WorkLibrary, error) {
		return c.LibraryWorks(reqCtx)
	})
	if err != nil {
		return backend.Library{}, backend.WorkLibrary{}, err
	}
	projection := s.buildWorkLibrary(rawWorks, level, meta, names)
	if slices.ContainsFunc(projection.Entries, func(entry backend.WorkLibraryEntry) bool { return entry.ID != 0 }) {
		if s.current() != epoch {
			return backend.Library{}, backend.WorkLibrary{}, backend.ErrNoToken
		}
		rawLib, err := callOn(s, c, epoch, func(c *client.Client) (api.Library, error) { return c.Library(ctx) })
		if err != nil {
			return backend.Library{}, backend.WorkLibrary{}, err
		}
		lib := buildLibrary(rawLib, meta, names)
		lib.Shelves = projection.Shelves
		return lib, projection, nil
	}
	lib := backend.Library{Categories: projection.Categories, Shelves: projection.Shelves, Manga: make([]backend.Manga, 0, len(projection.Entries))}
	for _, entry := range projection.Entries {
		lib.Manga = append(lib.Manga, entry.Manga)
	}
	return lib, backend.WorkLibrary{Editor: projection.Editor}, nil
}

func (s *Session) buildWorkLibrary(lib api.WorkLibrary, level int, meta map[int64]map[string]string, names map[int64]string) backend.WorkLibrary {
	out := backend.WorkLibrary{Entries: make([]backend.WorkLibraryEntry, len(lib.Entries))}
	if level >= workLibraryAPILevel {
		out.Editor = s
	}
	details := categoriesOf(lib.Categories, meta)
	for _, c := range details {
		out.Categories = append(out.Categories, c.Category)
	}
	if level >= shelfCategoriesAPILevel {
		out.Shelves = details
	}
	presets := presetsOf(lib.Categories)
	for i, e := range lib.Entries {
		out.Entries[i] = backend.WorkLibraryEntry{Work: workOf(e.Work), Manga: libraryMangaOf(e.LibraryEntry, names, meta, presets)}
	}
	return out
}

func (s *Session) Work(ctx context.Context, id int64) (backend.Work, error) {
	return callWork(ctx, s, func(c *client.Client) (api.Work, error) { return c.Work(ctx, id) })
}

func (s *Session) WorkForManga(ctx context.Context, mangaID int) (backend.Work, error) {
	return callWork(ctx, s, func(c *client.Client) (api.Work, error) { return c.WorkForManga(ctx, int64(mangaID)) })
}

func (s *Session) CreateWork(ctx context.Context, req backend.WorkEdit) (backend.Work, error) {
	return callWork(ctx, s, func(c *client.Client) (api.Work, error) { return c.CreateWork(ctx, saveWork(req)) })
}

func (s *Session) ReplaceWork(ctx context.Context, id int64, req backend.WorkEdit) (backend.Work, error) {
	return callWork(ctx, s, func(c *client.Client) (api.Work, error) { return c.ReplaceWork(ctx, id, saveWork(req)) })
}

func (s *Session) DeleteWork(ctx context.Context, id, revision int64) error {
	_, err := callAtAPILevel(ctx, s, worksAPILevel, func(c *client.Client) (struct{}, error) { return struct{}{}, c.DeleteWork(ctx, id, revision) })
	return err
}

func callWork(ctx context.Context, s *Session, fn func(*client.Client) (api.Work, error)) (backend.Work, error) {
	w, err := callAtAPILevel(ctx, s, worksAPILevel, fn)
	if err != nil {
		return backend.Work{}, err
	}
	return workOf(w), nil
}

func workOf(w api.Work) backend.Work {
	return backend.Work{ID: w.ID, Revision: w.Revision, PrimaryMangaID: int(w.PrimaryMangaID), MangaIDs: ints(w.MangaIDs)}
}

func saveWork(req backend.WorkEdit) api.SaveWork {
	return api.SaveWork{Revision: req.Revision, PrimaryMangaID: int64(req.PrimaryMangaID), MangaIDs: ids64(req.MangaIDs)}
}

func (s *Session) WorkBackupOmissions(ctx context.Context) (backend.WorkBackupOmissions, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil || level < worksAPILevel {
		return backend.WorkBackupOmissions{}, err
	}
	preview, err := callOn(s, c, epoch, func(c *client.Client) (api.BackupExportPreview, error) { return c.PreviewBackupExport(ctx) })
	return backend.WorkBackupOmissions{Groups: preview.WorksOmitted, MarkedWorks: preview.WorkMarksOmitted}, err
}

const workLibraryAPILevel = 11

func (s *Session) EditWorkLibrary(ctx context.Context, edit backend.WorkLibraryEdit) error {
	_, err := callAtAPILevel(ctx, s, workLibraryAPILevel, func(c *client.Client) (struct{}, error) {
		req := api.WorkLibraryEdit{Action: edit.Action, Categories: ids64(edit.Categories), Remove: ids64(edit.Remove)}
		for _, t := range edit.Targets {
			req.Targets = append(req.Targets, api.WorkLibraryTarget{MangaID: int64(t.MangaID), WorkID: t.WorkID, Revision: t.Revision})
		}
		return struct{}{}, c.EditWorkLibrary(ctx, req)
	})
	return err
}

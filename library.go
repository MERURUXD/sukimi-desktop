package main

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

type cover struct {
	id          int
	title, path string
	image       *ui.Bitmap // nil 表示还没载入
}

const (
	coverWorkers = 4
	libraryLimit = 500
)

func (a *app) loadLibrary() {
	s, ctx := a.session, a.sessionCtx
	a.busy = true
	a.later(func() func() {
		r, err := api.LibraryCovers(ctx, s, libraryLimit)
		if err != nil {
			return func() { a.busy, a.message = false, "书库载入失败："+err.Error() }
		}
		covers := make([]cover, len(r.Mangas.Nodes))
		for i, m := range r.Mangas.Nodes {
			covers[i] = cover{id: m.Id, title: m.Title}
			if m.ThumbnailUrl != nil {
				covers[i].path = *m.ThumbnailUrl
			}
		}
		return func() {
			a.busy, a.covers = false, covers
			a.loadCovers()
		}
	})
}

// loadCovers 带令牌下载封面并在后台解码，同时最多 coverWorkers 个。
func (a *app) loadCovers() {
	s, ctx := a.session, a.sessionCtx
	jobs := make(chan cover)
	for range coverWorkers {
		a.later(func() func() {
			for c := range jobs {
				data, err := s.Fetch(ctx, c.path)
				if err != nil {
					continue
				}
				bmp, err := ui.DecodeBitmap(data)
				if err != nil {
					continue
				}
				id := c.id
				a.post(func() {
					if i := slices.IndexFunc(a.covers, func(c cover) bool { return c.id == id }); i >= 0 {
						a.covers[i].image = bmp
					}
				})
			}
			return nil
		})
	}
	covers := slices.Clone(a.covers)
	go func() {
		defer close(jobs)
		for _, c := range covers {
			if c.path == "" {
				continue
			}
			select {
			case jobs <- c:
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (a *app) libraryView(c *ui.Context) {
	t := c.Theme()
	if a.busy && len(a.covers) == 0 {
		ui.Spinner(c)
		return
	}
	if len(a.covers) == 0 {
		ui.Text(c, "书库里还没有作品").TextColor(t.TextMuted)
		return
	}
	ui.GridView(c, &a.grid, len(a.covers), 140, 250, func(i int) {
		cv := a.covers[i]
		ui.Column(c).Gap(6).Grow(1).Children(func() {
			if cv.image != nil {
				ui.Image(c, cv.image).Fit(ui.Cover).AspectRatio(3.0 / 4).Radius(6).Label(cv.title)
			} else {
				ui.Box(c).AspectRatio(3.0 / 4).Radius(6).Background(t.Surface)
			}
			ui.Text(c, cv.title).SingleLine().FontSize(13)
		}).OnClick(func() { a.openManga(cv) })
	}).Grow(1)
}

package main

import (
	"context"
	"errors"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/markmove"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// marksImport 是设置 › 服务端里「从 Suwayomi 带来标记」的表单。连着 Shiki 时才有。
// 密码只在内存里，发出去就清空，不写盘不进日志。
type marksImport struct {
	addr, user, pass string
	running          bool
	done             *markmove.Plan
	err              catalogError
}

var errNotSuwayomi = errors.New("not a Suwayomi server")

// tooOldError 是那台 Suwayomi 比本客户端支持的旧，与连接时一样不连。
type tooOldError struct{ version, min string }

func (e *tooOldError) Error() string { return "Suwayomi " + e.version + " is older than " + e.min }

// importMarks 开一个临时的 Suwayomi 会话读那边的标记，写到当前的服务端。临时会话的令牌只在内存里，
// 不碰本机存的令牌、当前连接与本机数据；那边只读。
func (a *app) importMarks() {
	f := a.marksImport
	if f == nil || f.running || a.conn == nil {
		return
	}
	addr := normalizeServer(f.addr)
	if addr == "" {
		f.err = locales.Messages.AuthAddressRequired
		return
	}
	user, pass := f.user, f.pass
	f.pass, f.running, f.done, f.err = "", true, nil, nil
	ctx, to, dial := a.sessionCtx, a.conn, a.dial
	a.later(func() func() {
		plan, err := importMarksFrom(ctx, dial, addr, user, pass, to)
		return func() {
			if a.marksImport != f {
				return
			}
			f.running = false
			if err != nil {
				f.err = func(m locales.Messages) string {
					var old *tooOldError
					switch {
					case errors.Is(err, errNotSuwayomi):
						return m.SettingsMarksImportNotSuwayomi()
					case errors.As(err, &old):
						return m.AuthServerTooOld(old.version, old.min)
					}
					return errorDetail(m, err)
				}
			} else {
				f.done = &plan
			}
			a.loadLibrary()
			a.loadLibraryMarks(false)
		}
	})
}

func importMarksFrom(ctx context.Context, dial *connect.Dialer, addr, user, pass string, to backend.Conn) (markmove.Plan, error) {
	info, err := dial.Probe(ctx, addr)
	switch {
	case info.TooOld: // 太旧时 Probe 可能同时报错，先认这个
		return markmove.Plan{}, &tooOldError{info.Version, info.MinVersion}
	case err != nil:
		return markmove.Plan{}, err
	case info.Instance.Kind != backend.Suwayomi:
		return markmove.Plan{}, errNotSuwayomi
	}
	from := dial.Open(addr, info, &backend.MemoryTokens{}, func() {})
	defer from.SignOut()
	if info.Auth == backend.AuthLogin {
		err = from.Login(ctx, user, pass)
	} else {
		err = from.Restore(ctx)
	}
	if err != nil {
		return markmove.Plan{}, err
	}
	return moveMarks(ctx, from, to)
}

// moveMarks 读两边，算好再写到 to：先写标记，再标搁置。
func moveMarks(ctx context.Context, from, to backend.Conn) (markmove.Plan, error) {
	src, err := markSide(ctx, from)
	if err != nil {
		return markmove.Plan{}, err
	}
	dst, err := markSide(ctx, to)
	if err != nil {
		return markmove.Plan{}, err
	}
	found, err := placeOutside(ctx, from, to, src, dst)
	if err != nil {
		return markmove.Plan{}, err
	}
	if len(found) > 0 {
		// 找或建作品时目标可能新建了图源，按图源记的 NSFW 标记要对上它
		if dst.Origins, err = to.Origins(ctx); err != nil {
			return markmove.Plan{}, err
		}
	}
	p := markmove.Make(src, dst, found)
	if len(p.Set) > 0 {
		if err := to.SetGlobalMeta(ctx, p.Set); err != nil {
			return p, err
		}
	}
	for _, id := range p.Shelve {
		if err := to.SetCategoryMeta(ctx, id, marks.ShelfKey, "1"); err != nil {
			return p, err
		}
	}
	return p, nil
}

// placeOutside 给书库对不上的标记作品在 to 上找或建同一部（不加入书库）。
// 两边有一边做不到就不找，这些标记照旧算对不上。
func placeOutside(ctx context.Context, from, to backend.Conn, src, dst markmove.Side) (map[int]int, error) {
	ids := markmove.Unplaced(src, dst)
	lookup, canLook := from.(backend.OriginLookup)
	resolve, canResolve := to.(backend.OriginResolver)
	if len(ids) == 0 || !canLook || !canResolve {
		return nil, nil
	}
	refs, err := lookup.MangaOrigins(ctx, ids)
	if err != nil || len(refs) == 0 {
		return nil, err
	}
	got, err := resolve.ResolveOrigins(ctx, refs)
	if err != nil {
		return nil, err
	}
	found := make(map[int]int, len(refs))
	for i, r := range refs {
		found[r.ID] = got[i]
	}
	return found, nil
}

func markSide(ctx context.Context, c backend.Conn) (markmove.Side, error) {
	origins, err := c.Origins(ctx)
	if err != nil {
		return markmove.Side{}, err
	}
	cats, err := c.Categories(ctx)
	if err != nil {
		return markmove.Side{}, err
	}
	side := markmove.Side{Origins: origins, Marks: map[string]string{}}
	for _, cat := range cats {
		side.Categories = append(side.Categories, cat.Category)
	}
	for _, f := range markmove.Features {
		got, err := c.GlobalMeta(ctx, marks.Prefix(f))
		if err != nil {
			return markmove.Side{}, err
		}
		for k, v := range got {
			side.Marks[k] = v
		}
	}
	return side, nil
}

func (a *app) marksImportSettings(c *ui.Context) {
	if a.conn == nil || a.conn.Kind() != backend.Shiki {
		return
	}
	m := locales.In(c.Locale())
	f := a.marksImport
	if f == nil {
		f = &marksImport{}
		a.marksImport = f
	}
	sectionHead(c, m.SettingsMarksImport(), "", spinRight(c, f.running)).Margin(30, 0, 6, 0)
	settingHint(c, m.SettingsMarksImportIntro())
	ui.Column(c).Gap(8).Margin(10, 0, 4, 0).Children(func() {
		field := func(key, label, ph string, v *string, password bool) {
			in := ui.TextInput(c.Key(key), v).Label(label).Placeholder(ph).Height(34).Radius(17).FontSize(fontBody).
				Disabled(f.running).OnSubmit(a.importMarks)
			if password {
				in.Password()
			}
		}
		field("marks-addr", m.SettingsMarksImportAddress(), m.SettingsMarksImportAddressPlaceholder(), &f.addr, false)
		ui.Row(c).Gap(8).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				field("marks-user", m.AuthUsername(), m.SettingsMarksImportLoginPlaceholder(), &f.user, false)
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				field("marks-pass", m.AuthPassword(), m.SettingsMarksImportLoginPlaceholder(), &f.pass, true)
			})
			label := m.SettingsMarksImportStart()
			if f.running {
				label = m.SettingsMarksImportRunning()
			}
			settingsSolidButton(c, "settings-marks-import", label, f.running, a.importMarks)
		})
	})
	if p := f.done; p != nil {
		settingHint(c, m.SettingsMarksImportDone(p.Moved, p.Kept, p.Unmatched, p.Unknown))
	}
	if f.err != nil {
		problemLine(c, f.err(m), nil)
	}
}

package app

import (
	"bytes"
	"context"
	"errors"
	"net/url"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/markmove"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// suwayomiImport 是设置 › 备份里「从 Suwayomi 恢复」的表单，连着 Shiki 时才有。
// 密码只在内存里，发出去就清空，不写盘不进日志。
type suwayomiImport struct {
	addr, user, pass string
	err              catalogError
	// carrying 是恢复成功后正在搬标记；marks 是结果，markErr 非 nil 时 retry 再搬一次。
	carrying bool
	marks    *markmove.Plan
	markErr  catalogError
	retry    func()
}

// suwayomiMarks 是取备份时一并从 Suwayomi 读下的标记：被标记作品的身份也先查好，
// 之后只连 Shiki，不必让 Suwayomi 的会话等着用户确认和恢复。
type suwayomiMarks struct {
	side markmove.Side
	refs []backend.MangaRef
	// account 是取备份用的那个账号：Shiki 只把它按账号存的页书签当作当前用户的
	account int
}

var errNotSuwayomi = errors.New("not a Suwayomi server")

// tooOldError 是那台 Suwayomi 比本客户端支持的旧，与连接时一样不连。
type tooOldError struct{ version, min string }

func (e *tooOldError) Error() string { return "Suwayomi " + e.version + " is older than " + e.min }

// fetchSuwayomi 开一个临时的 Suwayomi 会话，让那边生成一份备份并读下标记，读完即退出登录。
// 临时会话的令牌只在内存里，不碰本机存的令牌、当前连接与本机数据；那边只读。
// 备份放在内存里：恢复时要整份上传，Shiki 也是整份读进内存校验。
func fetchSuwayomi(ctx context.Context, dial *connect.Dialer, addr, user, pass string) ([]byte, suwayomiMarks, error) {
	info, err := dial.Probe(ctx, addr)
	switch {
	case info.TooOld && info.Instance.Kind == backend.Suwayomi: // 太旧时 Probe 可能同时报错，先认这个
		return nil, suwayomiMarks{}, &tooOldError{info.Version, info.MinVersion}
	case err != nil:
		return nil, suwayomiMarks{}, err
	case info.Instance.Kind != backend.Suwayomi:
		return nil, suwayomiMarks{}, errNotSuwayomi
	}
	from := dial.Open(addr, info, &backend.MemoryTokens{}, func() {})
	defer from.SignOut()
	if info.Auth == backend.AuthLogin {
		err = from.Login(ctx, user, pass)
	} else {
		err = from.Restore(ctx)
	}
	if err != nil {
		return nil, suwayomiMarks{}, err
	}
	backups, ok := from.(backend.Backups)
	if !ok {
		return nil, suwayomiMarks{}, errNotSuwayomi
	}
	var buf bytes.Buffer
	if _, err := backups.CreateBackup(ctx, &buf); err != nil {
		return nil, suwayomiMarks{}, err
	}
	side, err := markSide(ctx, from)
	if err != nil {
		return nil, suwayomiMarks{}, err
	}
	// 读标记时已查过账号，这里取的是同一个；查不到就不往下，不让 Shiki 按备份猜
	account, err := from.CurrentUser(ctx)
	if err != nil {
		return nil, suwayomiMarks{}, err
	}
	got := suwayomiMarks{side: side, account: account}
	// 被标记的作品都先查好身份：书库外的不在备份里，书库里的也可能没恢复成功，都要在 Shiki 上另找
	if ids := markmove.Unplaced(side, markmove.Side{}); len(ids) > 0 {
		if lookup, ok := from.(backend.OriginLookup); ok {
			if got.refs, err = lookup.MangaOrigins(ctx, ids); err != nil {
				return nil, suwayomiMarks{}, err
			}
		}
	}
	return buf.Bytes(), got, nil
}

// moveMarks 把从 Suwayomi 读下的标记写到 to：先写标记，再标搁置。to 上已有的不覆盖。
func moveMarks(ctx context.Context, src suwayomiMarks, to backend.Conn) (markmove.Plan, error) {
	dst, err := markIdentity(ctx, to)
	if err != nil {
		return markmove.Plan{}, err
	}
	works, _ := to.(backend.WorkMarks)
	snapshot, err := restoreTargetMarks(ctx, to, works)
	if err != nil {
		return markmove.Plan{}, err
	}
	dst.Marks = snapshot.Values
	found, err := placeOutside(ctx, to, src, dst)
	if err != nil {
		return markmove.Plan{}, err
	}
	if len(found) > 0 {
		// 找或建作品时目标可能新建了图源，按图源记的 NSFW 标记要对上它
		if dst.Origins, err = to.Origins(ctx); err != nil {
			return markmove.Plan{}, err
		}
	}
	p := markmove.MakeWithGroups(src.side, dst, found, snapshot.Groups)
	if len(p.WorkEdits) > 0 {
		if err := works.SetWorkMarks(ctx, p.WorkEdits); err != nil {
			return p, err
		}
	}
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

// placeOutside 给书库对不上的标记作品在 to 上找或建同一部（不加入书库）。to 做不到就不找，
// 这些标记照旧算对不上。
func placeOutside(ctx context.Context, to backend.Conn, src suwayomiMarks, dst markmove.Side) (map[int]int, error) {
	resolve, ok := to.(backend.OriginResolver)
	if !ok {
		return nil, nil
	}
	want := map[int]bool{}
	for _, id := range markmove.Unplaced(src.side, dst) {
		want[id] = true
	}
	var refs []backend.MangaRef
	for _, r := range src.refs {
		if want[r.ID] {
			refs = append(refs, r)
		}
	}
	if len(refs) == 0 {
		return nil, nil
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

func restoreTargetMarks(ctx context.Context, c backend.Conn, works backend.WorkMarks) (backend.WorkMarkSnapshot, error) {
	if works != nil {
		snapshot, err := works.WorkMarks(ctx)
		if !errors.Is(err, backend.ErrNotSupported) {
			return snapshot, err
		}
	}
	values, err := legacyRestoreMarks(ctx, c)
	return backend.WorkMarkSnapshot{Values: values}, err
}

func markSide(ctx context.Context, c backend.Conn) (markmove.Side, error) {
	side, err := markIdentity(ctx, c)
	if err == nil {
		side.Marks, err = legacyRestoreMarks(ctx, c)
	}
	return side, err
}

func markIdentity(ctx context.Context, c backend.Conn) (markmove.Side, error) {
	origins, err := c.Origins(ctx)
	if err != nil {
		return markmove.Side{}, err
	}
	cats, err := c.Categories(ctx)
	if err != nil {
		return markmove.Side{}, err
	}
	side := markmove.Side{Origins: origins}
	for _, cat := range cats {
		side.Categories = append(side.Categories, cat.Category)
	}
	return side, nil
}

func legacyRestoreMarks(ctx context.Context, c backend.Conn) (map[string]string, error) {
	values := make(map[string]string)
	for _, f := range markmove.Features {
		got, err := c.GlobalMeta(ctx, marks.Prefix(f))
		if err != nil {
			return nil, err
		}
		for k, v := range got {
			values[k] = v
		}
	}
	return values, nil
}

// restoreFromSuwayomi 取来 Suwayomi 的备份，校验后弹出与从文件恢复同一个确认面板。
func (a *app) restoreFromSuwayomi() {
	s, f := a.backupView, a.suwayomiImport
	if s == nil || f == nil || s.busy() || f.carrying {
		return
	}
	addr := normalizeServer(f.addr)
	if addr == "" {
		f.err = locales.Messages.AuthAddressRequired
		return
	}
	user, pass := f.user, f.pass
	f.pass, f.err, f.marks, f.markErr, f.retry = "", nil, nil, nil, nil
	s.fetching, s.notice, s.bookmarkNote, s.problem = true, nil, nil, nil
	ctx, ctrl, dial := a.sessionCtx, s.ctrl, a.dial
	a.later(func() func() {
		data, carry, err := fetchSuwayomi(ctx, dial, addr, user, pass)
		var v backend.ValidatedBackup
		if err == nil {
			name := addr
			if u, perr := url.Parse(addr); perr == nil && u.Host != "" {
				name = u.Host
			}
			if v, err = ctrl.validate(ctx, bytes.NewReader(data), name); err != nil {
				err = &unreadableError{err}
			}
		}
		return func() {
			s.fetching = false
			if err != nil {
				f.err = suwayomiError(err)
				return
			}
			s.validated, s.data, s.carry, s.sheet = v, data, &carry, true
			s.opts = backend.RestoreOptions{SuwayomiAccount: &carry.account}
		}
	})
}

// unreadableError 是取来的备份没通过当前服务端的校验，与取备份时出的错分开说。
type unreadableError struct{ err error }

func (e *unreadableError) Error() string { return e.err.Error() }
func (e *unreadableError) Unwrap() error { return e.err }

func suwayomiError(err error) catalogError {
	return func(m locales.Messages) string {
		var old *tooOldError
		var bad *unreadableError
		switch {
		case errors.Is(err, errNotSuwayomi):
			return m.SettingsSuwayomiImportNotSuwayomi()
		case errors.As(err, &old):
			return m.AuthServerTooOld(old.version, old.min)
		case errors.As(err, &bad):
			return m.SettingsBackupUnreadable(backupErrorDetail(m, bad.err))
		}
		return m.SettingsSuwayomiImportFailed(backupErrorDetail(m, err))
	}
}

// carryMarks 在恢复成功后把取备份时读下的标记搬过来。
func (a *app) carryMarks(carry *suwayomiMarks) {
	f := a.suwayomiImport
	if f == nil || a.conn == nil || f.carrying {
		return
	}
	f.carrying, f.marks, f.markErr, f.retry = true, nil, nil, nil
	ctx, to := a.sessionCtx, a.conn
	a.later(func() func() {
		plan, err := moveMarks(ctx, *carry, to)
		return func() {
			if a.suwayomiImport != f {
				return
			}
			f.carrying = false
			if err != nil {
				f.markErr = func(m locales.Messages) string { return m.SettingsSuwayomiImportMarksFailed(errorDetail(m, err)) }
				f.retry = func() { a.carryMarks(carry) }
			} else {
				f.marks = &plan
			}
			// 离开备份这一栏后才搬完：之前的提示条只说了备份已恢复，搬得怎样也用提示条说
			if !a.backupTabShown() {
				m := a.messages()
				if f.markErr != nil {
					a.fail(f.markErr(m))
				} else {
					a.say(m.SettingsSuwayomiImportMarksDone(plan.Moved, plan.Kept, plan.Unmatched, plan.Unknown))
				}
			}
			a.loadLibraryMarks(false)
		}
	})
}

func (a *app) suwayomiImportSettings(s *backupView) {
	c := ui.Current()
	if a.conn == nil || a.conn.Kind() != backend.Shiki {
		return
	}
	m := locales.In(c.Locale())
	f := a.suwayomiImport
	if f == nil {
		f = &suwayomiImport{}
		a.suwayomiImport = f
	}
	off := live(func() bool { return s.busy() || f.carrying })
	settingsBusySection(m.SettingsSuwayomiImport(), m.SettingsSuwayomiImportIntro(), live(func() bool { return s.fetching || f.carrying }), func() {
		settingsTile().Style(style.Gap(8)).Children(func() {
			field := func(key, label, ph string, v *string, password bool) {
				row, in := kitTextInput(v, kitInputOpts{Size: sizeSM, Label: label, Placeholder: ph, Password: password, DisabledFn: off})
				row.Key(key)
				in.OnSubmit(act(a.restoreFromSuwayomi))
			}
			field("suwayomi-addr", m.SettingsSuwayomiImportAddress(), m.SettingsSuwayomiImportAddressPlaceholder(), &f.addr, false)
			ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
				ui.Column().Style(style.Grow(1), style.Basis(160), style.MinWidth(0)).Children(func() {
					field("suwayomi-user", m.AuthUsername(), m.SettingsSuwayomiImportUserPlaceholder(), &f.user, false)
				})
				ui.Column().Style(style.Grow(1), style.Basis(160), style.MinWidth(0)).Children(func() {
					field("suwayomi-pass", m.AuthPassword(), m.SettingsSuwayomiImportPassPlaceholder(), &f.pass, true)
				})
				settingsSolidButtonLive("settings-suwayomi-import", live(func() string {
					if s.fetching {
						return m.SettingsSuwayomiImportFetching()
					}
					return m.SettingsSuwayomiImportStart()
				}), off, a.restoreFromSuwayomi)
			})
		})
		type importMsg struct {
			kind int
			text string
		}
		ui.DynamicOn(live(func() importMsg {
			switch {
			case f.err != nil:
				return importMsg{1, f.err(m)}
			case f.markErr != nil:
				return importMsg{2, f.markErr(m)}
			case f.marks != nil:
				p := f.marks
				return importMsg{3, m.SettingsSuwayomiImportMarksDone(p.Moved, p.Kept, p.Unmatched, p.Unknown)}
			}
			return importMsg{}
		}), func(msg importMsg) {
			switch msg.kind {
			case 1:
				settingsProblem(msg.text, nil)
			case 2:
				settingsProblem(msg.text, f.retry)
			case 3:
				settingsNote(msg.text)
			}
		})
	})
}

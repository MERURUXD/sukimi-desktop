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

// suwayomiImport holds the Restore from Suwayomi form in Backup settings, available when connected to Shiki.
// Keep the password in memory and clear the form field on submit. Do not save or log it.
type suwayomiImport struct {
	addr, user, pass string
	err              catalogError
	// carrying tracks post-restore mark migration. marks holds its plan, and retry repeats the migration if markErr is set.
	carrying bool
	marks    *markmove.Plan
	markErr  catalogError
	retry    func()
}

// suwayomiMarks contains the source marks and manga identities collected alongside the backup.
// This lets the temporary Suwayomi session close before the user confirms the restore in Shiki.
type suwayomiMarks struct {
	side markmove.Side
	refs []backend.MangaRef
	// account is the account used to fetch the backup. Shiki uses it to adopt only that account's page bookmarks.
	account int
}

var errNotSuwayomi = errors.New("not a Suwayomi server")

// tooOldError reports a Suwayomi server below the minimum version supported by this client.
type tooOldError struct{ version, min string }

func (e *tooOldError) Error() string { return "Suwayomi " + e.version + " is older than " + e.min }

// fetchSuwayomi opens a temporary session to export a backup and read marks, then signs out.
// The session uses in-memory tokens and leaves the current connection and saved tokens untouched. It does not modify library entries on the source.
// Keep the backup in memory because Shiki validates and imports it as a whole file.
func fetchSuwayomi(ctx context.Context, dial *connect.Dialer, addr, user, pass string) ([]byte, suwayomiMarks, error) {
	info, err := dial.Probe(ctx, addr)
	switch {
	case info.TooOld && info.Instance.Kind == backend.Suwayomi: // Check this first because Probe may also return an error for an older server.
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
	// Get the account used for the marks. If it cannot be determined, stop rather than letting Shiki infer it from the backup.
	account, err := from.CurrentUser(ctx)
	if err != nil {
		return nil, suwayomiMarks{}, err
	}
	got := suwayomiMarks{side: side, account: account}
	// Preload identities for marked manga. Entries outside the library, or ones that fail to restore, need a separate lookup in Shiki.
	if ids := markmove.Unplaced(side, markmove.Side{}); len(ids) > 0 {
		if lookup, ok := from.(backend.OriginLookup); ok {
			if got.refs, err = lookup.MangaOrigins(ctx, ids); err != nil {
				return nil, suwayomiMarks{}, err
			}
		}
	}
	return buf.Bytes(), got, nil
}

// moveMarks applies the source marks without overwriting existing ones, then applies the shelved state.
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
		// Resolving manga can create sources on the destination. Refresh source identities before mapping per-source NSFW marks.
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

// placeOutside finds or creates destination manga for marked entries that did not match the library, without adding them to it.
// If the destination cannot resolve identities, leave those entries unmatched.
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

// restoreFromSuwayomi fetches and validates a backup, then opens the same confirmation sheet as a file restore.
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

// unreadableError distinguishes a fetched backup that failed destination validation from a failure to retrieve it.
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

// carryMarks transfers the marks gathered during export after a successful backup restore. A failed transfer can be retried separately.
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
			// If the backup tab is hidden, announce the mark migration separately from the earlier restore notification.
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
			field := func(key, label, ph string, v *string, password bool, autofill ui.AutofillKind) {
				fld, in := kitFormField(label, v, kitFieldOpts{
					Input: kitInputOpts{
						Size: sizeSM, Placeholder: ph, Password: password, Autofill: autofill,
						DisabledFn: off,
					},
				})
				fld.Key(key)
				in.OnSubmit(act(a.restoreFromSuwayomi))
			}
			field("suwayomi-addr", m.SettingsSuwayomiImportAddress(), m.SettingsSuwayomiImportAddressPlaceholder(), &f.addr, false, ui.AutofillNone)
			ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.End)).Children(func() {
				ui.Column().Style(style.Grow(1), style.Basis(160), style.MinWidth(0)).Children(func() {
					field("suwayomi-user", m.AuthUsername(), m.SettingsSuwayomiImportUserPlaceholder(), &f.user, false, ui.AutofillUsername)
				})
				ui.Column().Style(style.Grow(1), style.Basis(160), style.MinWidth(0)).Children(func() {
					field("suwayomi-pass", m.AuthPassword(), m.SettingsSuwayomiImportPassPlaceholder(), &f.pass, true, ui.AutofillPassword)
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

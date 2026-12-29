package app

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// serverBackupsPoll is how often an administrator's session asks whether the server still makes its backups: no event reports a failure, and
// the built-in server can make its first backup after the session starts. Tests shorten it.
var serverBackupsPoll = 10 * time.Minute

const serverBackupToast = "server-backup"

// serverBackups tracks failed full backups of the server. The server keeps reporting a failure until its next good backup,
// so repairs made since are remembered here.
type serverBackups struct {
	rev              int // Counts visible changes.
	loading, polling bool
	failure          *backend.BackupFailure
	noticed          string // The damage the user was already told about; other failures are "-".
	toastDamage      string // The damage currently shown by the persistent toast; "" when dismissed, suppressed, or cleared.
	toastKey         string // Last emitted toast key ("<damage>|<locale>|<title>|<action>") for deduplicating refreshes.
	// repairing is the plugin being repaired, or whose file is being chosen. repaired and problems describe this failure's plugins.
	repairing string
	repaired  map[string]bool
	problems  map[string]catalogError
}

func (b *serverBackups) take(f *backend.BackupFailure) {
	if f == nil || b.failure == nil || !f.At.Equal(b.failure.At) {
		b.repaired, b.problems = map[string]bool{}, map[string]catalogError{}
	}
	b.failure = f
	b.rev++
}

// damage identifies what is left to repair.
func (b *serverBackups) damage() string {
	if b.failure == nil {
		return ""
	}
	if len(b.failure.Damaged) == 0 {
		return "-"
	}
	var ids []string
	for _, e := range b.failure.Damaged {
		if !b.repaired[e.ID] {
			ids = append(ids, e.ID)
		}
	}
	slices.Sort(ids)
	return strings.Join(ids, "\n")
}

// checkServerBackups asks for the state of the server's backups and keeps asking at serverBackupsPoll. Failing to ask changes nothing:
// the connection's own notices cover that, and the next check follows.
func (a *app) checkServerBackups() {
	conn, ok := a.conn.(backend.ServerBackups)
	if !ok || !a.admin() {
		return
	}
	if a.serverBackups == nil {
		a.serverBackups = &serverBackups{}
	}
	b := a.serverBackups
	if b.loading {
		return
	}
	b.loading = true
	ctx := a.sessionCtx
	a.later(func() func() {
		f, err := conn.ServerBackupFailure(ctx)
		return func() {
			if a.serverBackups != b {
				return
			}
			b.loading = false
			if err == nil {
				b.take(f)
				a.noticeServerBackups(b)
			}
			if b.polling {
				return
			}
			b.polling = true
			time.AfterFunc(serverBackupsPoll, func() {
				a.post(func() {
					if a.serverBackups == b {
						b.polling = false
						a.checkServerBackups()
					}
				})
			})
		}
	})
}

// noticeServerBackups announces a failure once until the damage changes or a backup succeeds. It waits while reading, and says nothing where the
// failure already shows.
func (a *app) noticeServerBackups(b *serverBackups) {
	d := b.damage()
	if d == b.noticed || d != "" && a.screen == screenReader {
		return
	}
	b.noticed = d
	if d == "" {
		b.toastDamage = ""
		return
	}
	if a.section == sectionSettings && a.settingsTab == tabServer {
		return
	}
	b.toastDamage = d
}

// serverBackupFeedback keeps the persistent backup notice synchronized with the current UI locale,
// and takes it back once the server backs up or every damaged plugin is repaired.
func (a *app) serverBackupFeedback() {
	c := ui.Current()
	b := a.serverBackups
	if b == nil {
		return
	}
	if b.toastDamage == "" {
		if b.toastKey == "" {
			return
		}
		b.toastKey = ""
		a.toasts = slices.DeleteFunc(a.toasts, func(t ui.Toast) bool { return t.ID == serverBackupToast })
		c.CloseToast(serverBackupToast)
		return
	}
	d := b.toastDamage
	locale := c.Locale()
	m := locales.In(locale)
	title := m.ServerBackupFailedNotice()
	if d != "-" {
		n := strings.Count(d, "\n") + 1
		title = m.ServerBackupDamagedNotice(n)
	}
	action := m.ServerBackupShow()
	key := d + "|" + locale + "|" + title + "|" + action
	if key == b.toastKey {
		return
	}
	b.toastKey = key
	a.toasts = slices.DeleteFunc(a.toasts, func(t ui.Toast) bool { return t.ID == serverBackupToast })
	a.toast(ui.Toast{
		ID:      serverBackupToast,
		Title:   title,
		Type:    toastError,
		Timeout: -1,
		Action:  action,
		OnAction: func() {
			if a.serverBackups == b && a.screen != screenReader {
				a.section, a.settingsTab, a.settingsPage = sectionSettings, tabServer, ""
			}
		},
		OnClose: func() {
			if a.serverBackups == b && b.toastKey == key {
				b.toastDamage, b.toastKey = "", ""
			}
		},
	})
}

// repairExtension puts a damaged plugin's file back. Repeating it is safe, so a failed repair can be tried again.
func (a *app) repairExtension(e backend.DamagedExtension) {
	b, conn := a.serverBackups, a.conn
	repo, ok := conn.(backend.ServerBackups)
	if b == nil || !ok || b.repairing != "" {
		return
	}
	if e.FromFile {
		a.pickRepairFile(b, e)
		return
	}
	b.start(e.ID)
	ctx := a.sessionCtx
	a.later(func() func() {
		err := repo.RepairExtension(ctx, e.ID)
		return func() {
			mismatch := locales.Messages.ServerBackupRepairRepoMismatch
			a.finishRepair(b, e.ID, repairProblem(err, mismatch))
		}
	})
}

func (b *serverBackups) start(id string) {
	b.repairing = id
	delete(b.problems, id)
	b.rev++
}

func (a *app) pickRepairFile(b *serverBackups, e backend.DamagedExtension) {
	up, ok := a.conn.(backend.ExtensionUploads)
	if !ok {
		return
	}
	m, dialog, ctx := a.messages(), a.openDialog(), a.sessionCtx
	b.start(e.ID)
	a.later(func() func() {
		paths, err := dialog(mygo.OpenDialogOptions{
			Title: m.BrowseExtensionFileTitle(), ButtonLabel: m.ServerBackupRepair(),
			Filters: []mygo.FileFilter{{Name: m.BrowseExtensionFileFilter(), Extensions: []string{"wasm"}}},
		})
		var problem catalogError
		cancelled := false
		switch {
		case errors.Is(err, errFileDialogBusy):
			problem = locales.Messages.CommonFileDialogBusy
		case err != nil:
			problem = locales.Messages.SettingsRestoreOpenDialogFailed
		case len(paths) == 0:
			cancelled = true
		default:
			var id string
			module, err := readExtensionFile(paths[0])
			if err == nil {
				id, _, err = up.UploadExtension(ctx, module)
			}
			switch {
			case errors.Is(err, errExtensionFileTooLarge):
				problem = locales.Messages.BrowseExtensionFileTooLarge
			case err != nil:
				problem = repairProblem(err, locales.Messages.ServerBackupRepairFileMismatch)
			case id != e.ID:
				problem = func(m locales.Messages) string { return m.ServerBackupRepairOtherPlugin(id) }
			}
		}
		return func() {
			if cancelled {
				if a.serverBackups == b {
					b.repairing = ""
					b.rev++
				}
				return
			}
			a.finishRepair(b, e.ID, problem)
		}
	})
}

// repairProblem explains a failed repair. The server refuses any file but the installed one, and an unlisted plugin has none.
func repairProblem(err error, mismatch catalogError) catalogError {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, backend.ErrRejected), errors.Is(err, backend.ErrNotFound):
		return mismatch
	}
	return func(m locales.Messages) string { return m.ServerBackupRepairFailed(errorDetail(m, err)) }
}

func (a *app) finishRepair(b *serverBackups, id string, problem catalogError) {
	if a.serverBackups != b {
		return
	}
	b.repairing = ""
	if problem != nil {
		b.problems[id] = problem
	} else {
		b.repaired[id] = true
		b.noticed = b.damage() // The page already shows the rest.
		if b.toastDamage != "" {
			b.toastDamage = b.noticed
		}
	}
	b.rev++
}

// serverBackupRows shows the last failure in the automatic backup group. auto is whether the server will try again by itself.
func (a *app) serverBackupRows(m locales.Messages, auto bool) {
	b := a.serverBackups
	if b == nil || b.failure == nil {
		return
	}
	left := 0
	for _, e := range b.failure.Damaged {
		if !b.repaired[e.ID] {
			left++
		}
	}
	ago := homeAgo(m, b.failure.At.Unix(), time.Now().Unix())
	switch {
	case len(b.failure.Damaged) == 0:
		settingsProblem(m.ServerBackupFailed(ago), nil)
	case left > 0:
		settingsProblem(m.ServerBackupDamaged(ago, left), nil)
	case auto:
		settingsNote(m.ServerBackupRepairedAuto())
	default:
		settingsNote(m.ServerBackupRepaired())
	}
	settingsSub(func() {
		for _, e := range b.failure.Damaged {
			a.damagedExtensionRow(m, b, e)
		}
	})
}

func (a *app) damagedExtensionRow(m locales.Messages, b *serverBackups, e backend.DamagedExtension) {
	hint := m.ServerBackupExtensionDamaged()
	if e.FromFile {
		hint = m.ServerBackupExtensionDamagedFile()
	}
	if p := b.problems[e.ID]; p != nil {
		hint = p(m)
	}
	switch {
	case b.repaired[e.ID]:
		settingRow(e.Name, "", func() { kitStatusDot(m.ServerBackupExtensionRepaired(), toneSuccess) })
	case b.repairing == e.ID:
		settingRow(e.Name, m.ServerBackupRepairing(), func() { spinner() })
	default:
		label := m.ServerBackupRepair()
		if e.FromFile {
			label = m.ServerBackupRepairChoose()
		}
		settingRow(e.Name, hint, func() {
			settingsQuietButton(label).Key("repair-" + e.ID).Label(m.ServerBackupRepairAria(label, e.Name)).Disabled(b.repairing != "").
				OnClick(act(func() { a.repairExtension(e) }))
		})
	}
}

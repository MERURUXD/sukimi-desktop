package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// Model the server's full reads and merge-on-patch writes. all and merge assume s.mu is already held.
type fakeServerSettings struct {
	mu     sync.Mutex
	values map[string]any
	writes []map[string]any
}

func newFakeServerSettings() *fakeServerSettings {
	return &fakeServerSettings{values: map[string]any{
		"globalUpdateInterval": 12.0, "maxSourcesInParallel": 6, "localSourcePath": "", "kcefEnabled": false,
		"flareSolverrEnabled": false, "flareSolverrUrl": "http://127.0.0.1:8191", "flareSolverrTimeout": 60,
		"flareSolverrSessionName": "suwayomi", "flareSolverrSessionTtl": 15, "flareSolverrAsResponseFallback": false,
		"excludeUnreadChapters": false, "excludeNotStarted": true, "excludeCompleted": true, "updateMangas": false,
		"backupInterval": 1, "backupTime": "03:00", "backupTTL": 14, "backupPath": "",
		"autoBackupIncludeManga": true, "autoBackupIncludeCategories": true, "autoBackupIncludeChapters": true,
		"autoBackupIncludeHistory": true, "autoBackupIncludeTracking": true, "autoBackupIncludeClientData": true,
		"autoBackupIncludeServerSettings": true, "autoBackupIncludeUserSettings": true,
	}}
}

func (s *fakeServerSettings) all() string {
	b, _ := json.Marshal(s.values)
	return string(b)
}

func (s *fakeServerSettings) merge(patch any) {
	m, _ := patch.(map[string]any)
	s.writes = append(s.writes, m)
	for k, v := range m {
		s.values[k] = v
	}
}

func (s *fakeServerSettings) serve(op string, vars map[string]any) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch op {
	case "LibrarySourceSettingsAccount", "BackupSettingsAccount":
		return `{"user":{"id":1,"roles":["ADMIN"],"permissions":[]}}`, true
	case "GlobalLibrarySourceSettingsRead", "AutoBackupSettings", "AutoBackupUserSettings":
		return `{"settings":` + s.all() + `}`, true
	case "PersonalLibraryUpdateSettingsRead":
		return `{"userSettings":` + s.all() + `}`, true
	case "GlobalLibrarySourceSettingsWrite":
		s.merge(vars["patch"])
		return `{"setSettings":{"settings":` + s.all() + `}}`, true
	case "PersonalLibraryUpdateSettingsWrite":
		s.merge(vars["patch"])
		return `{"setUserSettings":{"userSettings":` + s.all() + `}}`, true
	case "SaveAutoBackupSettings":
		in, _ := vars["input"].(map[string]any)
		s.merge(in["settings"])
		return `{"setSettings":{"settings":` + s.all() + `}}`, true
	}
	return "", false
}

func (h *harness) lastWrite(s *fakeServerSettings) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.writes); n > 0 {
		return s.writes[n-1]
	}
	return nil
}

func serverSettingsHarness(t *testing.T) (*harness, *fakeServerSettings) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	s := newFakeServerSettings()
	h.fake.Extra = s.serve
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	return h, s
}

func scrollInto(h *harness, text string) {
	h.t.Helper()
	for range 20 {
		r, ok := h.tt.Find(text)
		if !ok {
			h.t.Fatalf("Did not find %q; visible text %q", text, h.tt.Texts())
		}
		if r.Y+r.H < 640 && r.Y > 60 {
			return
		}
		dy := float32(200)
		if r.Y <= 60 {
			dy = -200
		}
		h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, dy)
		h.tt.Frame()
	}
}

func clickControl(h *harness, name string) {
	h.t.Helper()
	scrollInto(h, name)
	h.clickSettingControl(name)
}

func pickMenu(h *harness, label, item string) {
	h.t.Helper()
	h.click(label)
	h.until("menu", func() bool { return len(h.a.menus) > 0 })
	// The menu is topmost and built last. If the page has identical text, such as Follow System, click the item in the menu.
	var hit *ui.AccessInfo
	for _, n := range h.tt.AccessAll() {
		if n.Name == item {
			hit = &n
		}
	}
	if hit == nil {
		h.t.Fatalf("Menu is missing %q; visible text: %q", item, h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: hit.Bounds.X + hit.Bounds.W/2, Y: hit.Bounds.Y + hit.Bounds.H/2})
	h.tt.Frame()
}

func TestLibraryUpdateSettingsPickAndSwitch(t *testing.T) {
	h, s := serverSettingsHarness(t)
	openSettingsTab(h, "library")
	h.until("automatic update check setting", func() bool {
		return h.tt.HasText(zh.SettingsCheckFrequency()) && h.tt.HasText(zh.SettingsUpdateEveryHours(12))
	})

	pickMenu(h, zh.SettingsPickerAria(zh.SettingsCheckFrequency(), zh.SettingsUpdateEveryHours(12)), zh.SettingsDaily())
	h.until("save frequency", func() bool { return h.a.libSrc.saving == "" && h.tt.HasText(zh.SettingsDaily()) })
	if w := h.lastWrite(s); w["globalUpdateInterval"] != 24.0 {
		t.Fatalf("Unexpected written value: %v", w)
	}

	clickControl(h, zh.SettingsSkipUnread())
	h.until("save toggle", func() bool { return h.a.libSrc.saving == "" && h.a.libSrc.settings.Personal.ExcludeUnreadChapters })
	if w := h.lastWrite(s); w["excludeUnreadChapters"] != true || len(w) != 1 {
		t.Fatalf("Toggle should write only this setting, wrote %v", w)
	}
}

func TestSourceSettingsFlareFieldsAndTextSave(t *testing.T) {
	h, s := serverSettingsHarness(t)
	openSettingsTab(h, "sources")
	h.until("source settings", func() bool {
		return h.tt.HasText(zh.SettingsMaxSources()) && h.tt.HasText(zh.SettingsUseFlareSolverr())
	})
	if h.tt.HasText(zh.SettingsSessionName()) {
		t.Fatal("FlareSolverr options should be hidden when it is disabled")
	}
	clickControl(h, zh.SettingsUseFlareSolverr())
	h.until("details appear", func() bool { return h.a.libSrc.saving == "" && h.tt.HasText(zh.SettingsSessionName()) })

	d := h.a.draftText("flare-timeout", "60")
	act(func() { d.text = "abc" })()
	h.tt.Frame()
	scrollInto(h, zh.SettingsActionSave())
	h.click(zh.SettingsActionSave())
	h.tt.Frame()
	if w := h.lastWrite(s); w["flareSolverrTimeout"] != nil {
		t.Fatalf("Invalid number should not have been written: %v", w)
	}
	act(func() { d.text = "45" })()
	h.tt.Frame()
	h.click(zh.SettingsActionSave())
	h.until("save timeout", func() bool { return h.a.libSrc.saving == "" && h.a.libSrc.settings.Global.FlareSolverr.Timeout == 45 })
	h.tt.Frame()
	if hasLabel(h, zh.SettingsActionUndo()) {
		t.Fatal("Input should not still look modified after saving")
	}

	less := zh.SettingsStepDown(zh.SettingsMaxSources())
	scrollInto(h, less)
	before := h.a.libSrc.settings.Global.MaxSourcesInParallel
	h.click(less)
	h.until("save number of sources", func() bool {
		return h.a.libSrc.saving == "" && h.a.libSrc.settings.Global.MaxSourcesInParallel == before-1
	})
	if w := h.lastWrite(s); len(w) != 1 || w["maxSourcesInParallel"] != float64(before-1) {
		t.Fatalf("Stepping should write only this setting, wrote %v", w)
	}
}

func TestDownloadSettingsCBZAndConversionRule(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	openSettingsTab(h, "downloads")
	h.until("download settings", func() bool {
		return h.tt.HasText(zh.SettingsSaveCBZ()) && h.tt.HasText(zh.SettingsConvertOnDownload())
	})

	clickControl(h, zh.SettingsSaveCBZ())
	h.until("save CBZ option", func() bool { s := h.a.downloadSettings; return !s.saving && s.global.CBZ })

	scrollInto(h, zh.SettingsActionAddSourceFormat())
	h.click(zh.SettingsActionAddSourceFormat())
	h.until("menu", func() bool { return len(h.a.menus) > 0 })
	h.click("PNG")
	h.until("add a rule", func() bool {
		s := h.a.downloadSettings
		return !s.saving && len(s.global.Conversions.Rules) == 1 && s.global.Conversions.Rules[0].MIMEType == "image/png"
	})
	h.until("rule row", func() bool { return hasLabel(h, zh.SettingsConversionDelete("PNG")) })
	scrollInto(h, "PNG")
	h.click(zh.SettingsConversionDelete("PNG"))
	h.until("delete the rule", func() bool { s := h.a.downloadSettings; return !s.saving && len(s.global.Conversions.Rules) == 0 })
}

func TestAutoBackupSettingsSave(t *testing.T) {
	h, s := serverSettingsHarness(t)
	openSettingsTab(h, "backup")
	h.until("backup settings", func() bool {
		return h.tt.HasText(zh.SettingsBackupInterval()) && h.tt.HasText(zh.SettingsUserSettings())
	})
	clickControl(h, zh.SettingsRestoreTracking())
	h.until("save tracking options", func() bool {
		b := h.a.backupView
		return b.saving == "" && !b.snap.Settings.IncludeTracking
	})
	if w := h.lastWrite(s); w["autoBackupIncludeTracking"] != false || len(w) != 1 {
		t.Fatalf("Only the tracking setting should be written, wrote %v", w)
	}
}

// Restore options are form answers for this restore. Checking a box only records it until Start Restore is clicked.
func TestRestoreSheetOptionsAreCheckboxes(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	openSettingsTab(h, "backup")
	h.until("backup settings", func() bool { return h.tt.HasText(zh.SettingsBackupInterval()) })
	b := h.a.backupView
	act(func() { b.validated, b.sheet = suwayomi.ValidatedBackup{}, true })()
	h.until("restore dialog", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
	for _, label := range []string{zh.SettingsRestoreServerSettings(), zh.SettingsRestorePersonalSettings()} {
		if _, ok := h.tt.AccessByRole(ui.RoleCheckBox, label); !ok {
			t.Fatalf("%s should be a checkbox", label)
		}
	}
	h.click(zh.SettingsRestorePersonalSettings())
	h.click(zh.SettingsRestoreServerSettings())
	if !b.opts.IncludeUserSettings || !b.opts.IncludeServerSettings || b.restoring {
		t.Fatalf("Selecting the checkbox should save the option without starting restore: %+v restoring=%v", b.opts, b.restoring)
	}
	saveShot(t, h, "restore-sheet.png")
	h.click(zh.SettingsRestoreServerSettings())
	if b.opts.IncludeServerSettings {
		t.Fatal("clicking again did not clear the selection")
	}
}

// accountsBackup is a validation result with page bookmarks for multiple Suwayomi accounts.
type accountsBackup struct {
	suwayomi.ValidatedBackup
	accounts []int
	missing  []backend.MissingBackupSource
}

func (b accountsBackup) MetaAccounts() []int { return b.accounts }

func (b accountsBackup) MissingSources() []backend.MissingBackupSource { return b.missing }

// preferBackup is a validation result from a server that keeps existing values unless asked otherwise.
type preferBackup struct {
	accountsBackup
	can bool
}

func (b preferBackup) CanPreferBackup() bool { return b.can }

// Offer to prefer the backup, unselected, only when the server honors it. Marks moved directly from Suwayomi never replace existing ones, so omit it there.
func TestRestoreSheetOffersToPreferBackup(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	openSettingsTab(h, "backup")
	h.until("backup settings", func() bool { return h.tt.HasText(zh.SettingsBackupInterval()) })
	b := h.a.backupView
	for _, tc := range []struct {
		name  string
		v     backend.ValidatedBackup
		carry *suwayomiMarks
		want  bool
	}{
		{"supported", preferBackup{can: true}, nil, true},
		{"older Shiki", preferBackup{}, nil, false},
		{"Suwayomi", suwayomi.ValidatedBackup{}, nil, false},
		{"moving from Suwayomi", preferBackup{can: true}, &suwayomiMarks{}, false},
	} {
		act(func() { b.validated, b.carry, b.sheet, b.opts = tc.v, tc.carry, true, backend.RestoreOptions{} })()
		h.until(tc.name+" restore dialog", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
		if _, ok := h.tt.AccessByRole(ui.RoleCheckBox, zh.SettingsRestorePreferBackup()); ok != tc.want {
			t.Fatalf("%s: option shown = %v, want %v", tc.name, ok, tc.want)
		}
		if tc.want {
			h.click(zh.SettingsRestorePreferBackup())
			if !b.opts.PreferBackup || b.restoring {
				t.Fatalf("Selecting the option: %+v restoring=%v", b.opts, b.restoring)
			}
			h.click(zh.SettingsRestorePreferBackup())
			if b.opts.PreferBackup {
				t.Fatal("clicking again did not clear the selection")
			}
		}
		act(func() { b.sheet = false; b.dropValidated() })()
		h.until("closed state", func() bool { return !h.tt.HasText(zh.SettingsRestoreStart()) })
	}
}

// When the backup has page bookmarks for multiple Suwayomi accounts, confirmation lets the user claim one, with none selected by default.
// Store the selection in this restore's options. Do not ask with only one account. Report unclaimed page bookmarks after restore.
func TestRestoreSheetAsksWhichAccountsBookmarks(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	openSettingsTab(h, "backup")
	h.until("backup settings", func() bool { return h.tt.HasText(zh.SettingsBackupInterval()) })
	b := h.a.backupView

	act(func() { b.validated, b.sheet = accountsBackup{accounts: []int{3}}, true })()
	h.until("restore dialog", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
	if h.tt.HasText(zh.SettingsRestoreBookmarkAccount()) {
		t.Fatal("Asked which account to assign page bookmarks to despite only one account")
	}
	act(func() { b.sheet = false; b.dropValidated() })()
	h.until("closed state", func() bool { return !h.tt.HasText(zh.SettingsRestoreStart()) })

	act(func() {
		b.validated, b.sheet, b.opts = accountsBackup{accounts: []int{0, 7}}, true, backend.RestoreOptions{}
	})()
	h.until("restore dialog", func() bool { return h.tt.HasText(zh.SettingsRestoreBookmarkAccount()) })
	if !h.tt.HasText(zh.SettingsRestoreBookmarkAccountNone()) {
		t.Fatalf("Default should leave all page bookmarks unclaimed: %q", h.tt.Texts())
	}
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsRestoreBookmarkAccount(), zh.SettingsRestoreBookmarkAccountNone()), zh.SettingsRestoreBookmarkAccountOption("7"))
	if a := b.opts.SuwayomiAccount; a == nil || *a != 7 || b.restoring {
		t.Fatalf("After choosing account 7: options %+v restoring=%v", b.opts, b.restoring)
	}
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsRestoreBookmarkAccount(), zh.SettingsRestoreBookmarkAccountOption("7")), zh.SettingsRestoreBookmarkAccountNone())
	if b.opts.SuwayomiAccount != nil {
		t.Fatalf("After switching back to not claiming any bookmarks: options %+v", b.opts)
	}
	act(func() { b.sheet = false; b.dropValidated() })()

	act(func() {
		b.notice = locales.Messages.SettingsRestoreComplete
		b.bookmarkNote = restoreBookmarkNote(backend.RestoreStatus{State: backend.RestoreSuccess, UnclaimedMetaAccounts: []int{0, 7}}, nil)
	})()
	h.until("restore completion notice", func() bool { return h.tt.HasText(zh.SettingsRestoreBookmarksUnclaimed(2)) })
}

// Even with many missing sources and minimum window height, the account selector and Start Restore stay inside the window and clickable.
func TestRestoreSheetAccountPickerFitsShortWindow(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	h.tt.Resize(float32(testerW), 480)
	openSettingsTab(h, "backup")
	h.until("backup settings", func() bool { return h.tt.HasText(zh.SettingsBackupInterval()) })
	b := h.a.backupView
	var miss []backend.MissingBackupSource
	for i := range 80 {
		miss = append(miss, backend.MissingBackupSource{ID: strconv.Itoa(i), Name: "虚构图源 " + strconv.Itoa(i)})
	}
	act(func() {
		b.validated, b.sheet, b.opts = accountsBackup{accounts: []int{0, 7}, missing: miss}, true, backend.RestoreOptions{}
	})()
	h.until("restore dialog", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
	h.settle()
	for _, name := range []string{
		zh.SettingsPickerAria(zh.SettingsRestoreBookmarkAccount(), zh.SettingsRestoreBookmarkAccountNone()),
		zh.SettingsRestoreStart(),
	} {
		var found bool
		for _, n := range h.tt.AccessAll() {
			if n.Name == name {
				found = true
				if n.Bounds.H <= 0 || n.Bounds.Y < 0 || n.Bounds.Y+n.Bounds.H > 480 {
					t.Fatalf("%s is outside the window: %+v", name, n.Bounds)
				}
			}
		}
		if !found {
			t.Fatalf("Restore dialog is missing %s", name)
		}
	}
}

// If restore finishes after leaving Backup, report unclaimed page bookmarks in a banner instead of only in the hidden pane.
func TestRestoreBookmarkNoteSaidOffPage(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	openSettingsTab(h, "backup")
	h.until("backup settings", func() bool { return h.tt.HasText(zh.SettingsBackupInterval()) })
	b := h.a.backupView
	b.ctrl.client = restoredBackups{b.ctrl.client, backend.RestoreStatus{State: backend.RestoreSuccess, UnclaimedMetaAccounts: []int{0, 7}}}
	note := zh.SettingsRestoreBookmarksUnclaimed(2)

	// The delivered banner is also UI text. With the pane open, only the in-pane line should appear.
	shown := func() int {
		n := 0
		for _, x := range h.tt.Texts() {
			if x == note {
				n++
			}
		}
		return n
	}
	finish := func(when string) {
		t.Helper()
		act(func() { b.bookmarkNote, b.notice = nil, nil })()
		b.restoring = true
		h.a.pollRestore(fakeRestoreJob{}, nil, 0)
		h.until(when+"restore completion", func() bool { return !b.restoring })
		h.settle()
	}

	finish("栏开着")
	if b.bookmarkNote == nil || shown() != 1 {
		t.Fatalf("Backup panel open: bookmark notice %v, shown %d times in the UI", b.bookmarkNote != nil, shown())
	}

	openSettingsTab(h, "library")
	h.until("switch to another tab", func() bool { return shown() == 0 })
	finish("离开后")
	if shown() != 1 {
		t.Fatal("Restore finished after leaving Backup, but no toast explained that page bookmarks were unclaimed")
	}
}

// If restore finishes after leaving Backup, report missing works and restore failures in banners as well as bookmark issues.
func TestRestoreResultSaidOffPage(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	openSettingsTab(h, "backup")
	h.until("backup settings", func() bool { return h.tt.HasText(zh.SettingsBackupInterval()) })
	b := h.a.backupView
	client := b.ctrl.client
	openSettingsTab(h, "library")
	h.settle()
	finish := func(st backend.RestoreStatus) {
		t.Helper()
		b.ctrl.client = restoredBackups{client, st}
		b.restoring = true
		h.a.pollRestore(fakeRestoreJob{}, nil, 0)
		h.until("restore completion", func() bool { return !b.restoring })
		h.settle()
	}

	finish(backend.RestoreStatus{State: backend.RestoreSuccess, Failed: 2, UnclaimedMetaAccounts: []int{0, 7}})
	for _, want := range []string{zh.SettingsRestoreCompletePartial(2), zh.SettingsRestoreBookmarksUnclaimed(2)} {
		if !h.tt.HasText(want) {
			t.Fatalf("Restore finished after leaving Backup without showing a toast for %s: %q", want, h.tt.Texts())
		}
	}
	finish(backend.RestoreStatus{State: backend.RestoreFailure})
	if !h.tt.HasText(zh.SettingsRestoreFailedKeep()) {
		t.Fatalf("Restore failed after leaving Backup without showing a toast: %q", h.tt.Texts())
	}
}

// When restore writes page bookmarks while the reader is open, the reader has pre-restore data. Block edits until a refresh,
// or a whole-list write would overwrite restored bookmarks. After refreshing, edit the server's list.
func TestRestoreDistrustsOpenReaderPageMarks(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("current details in view", func() bool { return h.a.reader != nil && h.a.reader.d.fresh && !h.a.reader.d.refreshing })
	r := h.a.reader
	id := r.here().id
	key := apitest.PageBookmarkKey(apitest.UserID)
	restored := h.fake.ChapterState(id)
	restored.PageBookmarks = map[string]string{key: "2"}
	h.fake.SetChapter(id, restored) // Written by the server during restore.

	h.a.backupView = &backupView{ctrl: &backupController{client: restoredBackups{st: backend.RestoreStatus{State: backend.RestoreSuccess}}}, restoring: true}
	h.a.pollRestore(fakeRestoreJob{}, nil, 0)
	h.until("restore completion", func() bool { return !h.a.backupView.restoring })
	h.a.togglePageBookmark(r.d, id, 0)
	if h.a.bookmarks.pages[id].pending || r.bookmarkError == nil || r.bookmarkError.text(zh) != zh.DetailBookmarkSyncing() {
		t.Fatalf("Did not refetch after restore and wrote back all pre-restore page bookmarks: %v", r.bookmarkError)
	}
	h.until("refetched post-restore bookmarks", func() bool { return r.d.pageMarksTrusted() && !r.d.refreshing })
	h.a.togglePageBookmark(r.d, id, 0)
	h.until("page bookmark written", func() bool { return h.fake.ChapterState(id).PageBookmarks[key] == "0,2" })
}

// The server may be restoring although its answer was lost. Say so, and do not write back page bookmarks read before it.
func TestUnconfirmedRestoreDistrustsPageMarks(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("current details in view", func() bool { return h.a.reader != nil && h.a.reader.d.fresh && !h.a.reader.d.refreshing })
	mark := h.a.restoreMark()
	client := &scriptedBackups{submitErr: backend.ErrBackupRestoreUnconfirmed}
	b := &backupView{ctrl: &backupController{client: client}, validated: fakeValidated{}, data: []byte("backup")}
	h.a.backupView = b
	act(h.a.startRestore)()
	h.until("submission result", func() bool { return !b.restoring })
	if got := b.problem(zh); got != zh.SettingsRestoreUnconfirmed() {
		t.Errorf("problem = %q, want %q", got, zh.SettingsRestoreUnconfirmed())
	}
	if !h.a.restoredSince(mark) {
		t.Error("page bookmarks read before the restore are still trusted")
	}
}

// A restore without a job to follow can still be importing after the lists were read again, so page bookmarks stay locked until a new session.
func TestUnconfirmedRestoreBlocksPageBookmarkEditsUntilReconnect(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	open := func() *reader {
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("current details in view", func() bool { return h.a.reader != nil && h.a.reader.d.pageMarksTrusted() && !h.a.reader.d.refreshing })
		return h.a.reader
	}
	r := open()
	id := r.here().id
	b := &backupView{ctrl: &backupController{client: &scriptedBackups{submitErr: backend.ErrBackupRestoreUnconfirmed}}, validated: fakeValidated{}, data: []byte("backup")}
	h.a.backupView = b
	act(h.a.startRestore)()
	h.until("submission result", func() bool { return !b.restoring })
	h.until("bookmarks read again", func() bool { return r.d.pageMarksTrusted() && !r.d.refreshing })

	// The server imports this chapter's bookmarks only after that read.
	key := apitest.PageBookmarkKey(apitest.UserID)
	restored := h.fake.ChapterState(id)
	restored.PageBookmarks = map[string]string{key: "2"}
	h.fake.SetChapter(id, restored)
	h.a.togglePageBookmark(r.d, id, 0)
	h.settle()
	if n := h.fake.Requests("SetPageBookmarks"); n != 0 || r.bookmarkError == nil || r.bookmarkError.text(zh) != zh.DetailBookmarkRestoreUnknown() {
		t.Errorf("page bookmark writes = %d, notice = %v; want the edit refused", n, r.bookmarkError)
	}
	if st := h.a.pageBookmarkState(zh, r, r.pages[r.index]); st.label != zh.DetailBookmarkRestoreUnknown() {
		t.Errorf("button label = %q", st.label)
	}
	var got bookmarkRemovalResult
	h.a.removeBookmarkPages([]bookmarkRemovalTarget{{MangaID: r.d.m.id, ChapterID: id, Pages: []int{2}}}, func(res bookmarkRemovalResult) { got = res })
	h.settle()
	if len(got.Busy) != 1 || h.fake.Requests("SetPageBookmarks") != 0 {
		t.Errorf("batch removal = %+v, want it refused", got)
	}

	h.a.connect()
	h.until("library after reconnecting", func() bool { return h.a.screen == screenMain && len(h.a.mangas) > 0 && !h.a.busy })
	r = open()
	h.a.togglePageBookmark(r.d, id, 0)
	h.until("page bookmark written", func() bool { return h.fake.ChapterState(id).PageBookmarks[key] == "0,2" })
}

// While restore is running, the server can write page bookmarks at any time. Editing the reader's pre-restore list would overwrite them.
// Wait until restore completes and fresh server bookmarks are loaded before editing.
func TestRestoreRunningBlocksPageBookmarkEdits(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("current details in view", func() bool { return h.a.reader != nil && h.a.reader.d.fresh && !h.a.reader.d.refreshing })
	r := h.a.reader
	id := r.here().id
	h.a.backupView = &backupView{ctrl: &backupController{client: restoredBackups{st: backend.RestoreStatus{State: backend.RestoreSuccess}}}, restoring: true}
	key := apitest.PageBookmarkKey(apitest.UserID)
	restored := h.fake.ChapterState(id)
	restored.PageBookmarks = map[string]string{key: "2"}
	h.fake.SetChapter(id, restored) // Restore has written bookmarks, but the desktop client has not yet polled completion.

	if st := h.a.pageBookmarkState(zh, r, r.pages[r.index]); st.label != zh.DetailBookmarkSyncing() {
		t.Fatalf("Page bookmark button still indicated edits were allowed during restore: %q", st.label)
	}
	h.a.togglePageBookmark(r.d, id, 0)
	h.settle()
	if h.fake.Requests("SetPageBookmarks") != 0 || r.bookmarkError == nil || r.bookmarkError.text(zh) != zh.DetailBookmarkSyncing() {
		t.Fatalf("All pre-restore page bookmarks were written back during restore: %v", r.bookmarkError)
	}

	h.a.pollRestore(fakeRestoreJob{}, nil, 0)
	h.until("restore completion", func() bool { return !h.a.backupView.restoring })
	h.until("refetched post-restore bookmarks", func() bool { return h.a.pageMarksWritable(r.d) && !r.d.refreshing })
	h.a.togglePageBookmark(r.d, id, 0)
	h.until("page bookmark written", func() bool { return h.fake.ChapterState(id).PageBookmarks[key] == "0,2" })
}

// Open a chapter from Updates. Restore completes after details arrive but while the page list is still loading. The pending details are not in the reader yet,
// but must still be treated as pre-restore once loaded. Block edits until a refresh.
func TestRestoreDuringReaderOpenDistrustsPageMarks(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	m := h.a.mangas[0]
	id := apitest.ChapterID(m.id, 1)
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.a.readChapterByID(m, id, entryUpdate, func() {})
	h.until("detail loaded, awaiting page list", func() bool { n, _ := h.fake.Held("ChapterPages"); return n == 1 })

	key := apitest.PageBookmarkKey(apitest.UserID)
	restored := h.fake.ChapterState(id)
	restored.PageBookmarks = map[string]string{key: "2"}
	h.fake.SetChapter(id, restored) // Written by the server during restore.
	h.a.backupView = &backupView{ctrl: &backupController{client: restoredBackups{st: backend.RestoreStatus{State: backend.RestoreSuccess}}}, restoring: true}
	h.a.pollRestore(fakeRestoreJob{}, nil, 0)
	h.until("restore completion", func() bool { return !h.a.backupView.restoring })
	if h.a.reader != nil {
		t.Fatal("Test precondition failed: when restore finished, the reader should have reserved its slot and the detail should count as open")
	}
	release()
	h.until("reader open", func() bool { return h.a.reader != nil && len(h.a.reader.path) > 0 })
	r := h.a.reader
	h.a.togglePageBookmark(r.d, id, 0)
	if h.a.bookmarks.pages[id].pending || r.bookmarkError == nil || r.bookmarkError.text(zh) != zh.DetailBookmarkSyncing() {
		t.Fatalf("Restore finished while opening the reader, which wrote back all pre-restore page bookmarks: %v", r.bookmarkError)
	}
	h.until("refetched post-restore bookmarks", func() bool { return h.a.pageMarksWritable(r.d) && !r.d.refreshing })
	h.a.togglePageBookmark(r.d, id, 0)
	h.until("page bookmark written", func() bool { return h.fake.ChapterState(id).PageBookmarks[key] == "0,2" })
}

type restoredBackups struct {
	backend.Backups
	st backend.RestoreStatus
}

func (b restoredBackups) RestoreStatus(context.Context, backend.RestoreJob) (backend.RestoreStatus, error) {
	return b.st, nil
}

type fakeRestoreJob struct{}

func (fakeRestoreJob) ID() string { return "fake" }

func TestRestoreBookmarkNote(t *testing.T) {
	seven := 7
	ok := backend.RestoreStatus{State: backend.RestoreSuccess}
	if restoreBookmarkNote(ok, nil) != nil || restoreBookmarkNote(ok, &seven) != nil {
		t.Fatal("Notice shown even though all page bookmarks were claimed")
	}
	missing := ok
	missing.MetaAccountMissing = true
	if n := restoreBookmarkNote(missing, &seven); n == nil || n(zh) != zh.SettingsRestoreBookmarksAccountMissing("7") {
		t.Fatal("No notice that the selected account has no page bookmarks in the backup")
	}
	unclaimed := ok
	unclaimed.UnclaimedMetaAccounts = []int{0, 7}
	if n := restoreBookmarkNote(unclaimed, nil); n == nil || n(zh) != zh.SettingsRestoreBookmarksUnclaimed(2) {
		t.Fatal("Unclaimed page bookmarks were not reported")
	}
}

func TestAboutCheckUpdateAndLicenses(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	h.a.shell.checkUpdate = func(context.Context) (clientUpdate, error) {
		return clientUpdate{State: clientUpdateAvailable, Current: appVersion, Latest: "v0.2.0", Page: "https://example.com/release"}, nil
	}
	openSettingsTab(h, "about")
	h.clickSettingControl(zh.SettingsAboutUpdateCheck())
	h.until("new version detected", func() bool {
		return h.tt.HasText(zh.SettingsAboutUpdateAvailable("0.2.0")) && hasLabel(h, zh.SettingsActionDownload())
	})

	if len(licenseParagraphs()) < 10 {
		t.Fatal("License text was not split into paragraphs")
	}
	h.click(zh.SettingsAboutLicensesTitle())
	h.until("open-source licenses", func() bool { return h.tt.HasText(licenseParagraphs()[0]) })
	h.click(zh.SettingsBackTo(zh.SettingsTabAbout()))
	h.until("the about tab again", func() bool { return h.a.settingsPage == "" && h.tt.HasText(zh.SettingsDataDirectory()) })
}

type fakeSyncBackend struct {
	mu       sync.Mutex
	settings backend.SyncSettings
	ko       backend.KoSyncStatus
	last     *backend.SyncStatus
	keys     []string
	connects []backend.KoSyncCredentials
	next     *backend.SyncStatus // Delay the new state for several reads to simulate persistence lag on the server.
	lag      int
	saveErr  error         // Fail saving when non-nil.
	gate     chan struct{} // When non-nil, saving waits for the channel to close before returning.
}

func (b *fakeSyncBackend) ReadDownloadSettingsAccess(context.Context) (backend.DownloadSettingsAccess, error) {
	return backend.DownloadSettingsAccess{UserID: 1, CanManageGlobal: true}, nil
}
func (b *fakeSyncBackend) ReadSyncSettings(context.Context, backend.DownloadSettingsAccess) (backend.SyncSettings, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.settings, nil
}
func (b *fakeSyncBackend) SaveSyncSettings(ctx context.Context, _ backend.DownloadSettingsAccess, p backend.SyncSettingsPatch, key *string) (backend.SyncSettings, error) {
	b.mu.Lock()
	gate := b.gate
	b.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return backend.SyncSettings{}, ctx.Err()
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.saveErr != nil {
		return backend.SyncSettings{}, b.saveErr
	}
	if p.SyncYomiEnabled != nil {
		b.settings.SyncYomi.Enabled = *p.SyncYomiEnabled
	}
	if p.SyncInterval != nil {
		b.settings.SyncYomi.Interval = *p.SyncInterval
	}
	if p.KoreaderSyncChecksumMethod != nil {
		b.settings.KOReader.ChecksumMethod = *p.KoreaderSyncChecksumMethod
	}
	if key != nil {
		b.keys = append(b.keys, *key)
	}
	return b.settings, nil
}
func (b *fakeSyncBackend) ReadKoSyncStatus(context.Context, backend.DownloadSettingsAccess) (backend.KoSyncStatus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ko, nil
}
func (b *fakeSyncBackend) ConnectKoSync(_ context.Context, _ backend.DownloadSettingsAccess, c backend.KoSyncCredentials) (backend.KoSyncConnectResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.connects = append(b.connects, c)
	user, addr := c.Username, c.ServerAddress
	b.ko = backend.KoSyncStatus{IsLoggedIn: true, Username: &user, ServerAddress: &addr}
	return backend.KoSyncConnectResult{Status: b.ko}, nil
}
func (b *fakeSyncBackend) DisconnectKoSync(context.Context, backend.DownloadSettingsAccess) (backend.KoSyncStatus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ko = backend.KoSyncStatus{}
	return b.ko, nil
}
func (b *fakeSyncBackend) StartSync(context.Context, backend.DownloadSettingsAccess) (backend.StartSyncResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	end := time.Date(2026, 11, 8, 9, 20, 0, 0, time.Local)
	b.next, b.lag = &backend.SyncStatus{State: backend.SyncStateSuccess, StartDate: end.Add(-time.Minute), EndDate: &end}, 2
	return backend.StartSyncSuccess, nil
}
func (b *fakeSyncBackend) ReadLastSyncStatus(context.Context, backend.DownloadSettingsAccess) (*backend.SyncStatus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.next != nil {
		if b.lag--; b.lag < 0 {
			b.last, b.next = b.next, nil
		}
	}
	return b.last, nil
}

func newFakeSyncBackend() *fakeSyncBackend {
	old := time.Date(2026, 11, 7, 8, 0, 0, 0, time.Local)
	return &fakeSyncBackend{last: &backend.SyncStatus{State: backend.SyncStateSuccess, StartDate: old, EndDate: &old}, settings: backend.SyncSettings{
		SyncYomi: backend.SyncYomiSettings{Enabled: true, Host: "https://sync.example.com", Interval: "PT1H",
			Data: backend.SyncDataSelection{Manga: true, Chapters: true, History: true, Categories: true}},
		KOReader: backend.KoreaderSettings{ChecksumMethod: backend.KoreaderChecksumBinary, PercentageTolerance: 0.015,
			StrategyForward: backend.KoreaderConflictPrompt, StrategyBackward: backend.KoreaderConflictDisabled},
	}}
}

func TestSyncSettingsKeyIntervalSyncAndKOReader(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	b := newFakeSyncBackend()
	act(func() { h.a.syncBackend = b })()
	openSettingsTab(h, "sync")
	h.until("sync settings", func() bool {
		return h.tt.HasText(zh.SettingsSyncEnable()) && h.tt.HasText(zh.SettingsKOReader())
	})
	if d := h.a.settingTexts["sy-interval"]; d == nil || d.base != "60" {
		t.Fatalf("PT1H should display as 60 minutes: %+v", d)
	}

	act(func() { h.a.settingTexts["sy-key"].text = "demo-key-123" })()
	h.tt.Frame()
	h.click(zh.SettingsActionSave())
	h.until("save key", func() bool { return h.a.syncView.saving == "" && h.a.settingTexts["sy-key"].text == "" })
	b.mu.Lock()
	keys := append([]string(nil), b.keys...)
	b.mu.Unlock()
	if len(keys) != 1 || keys[0] != "demo-key-123" {
		t.Fatalf("API key was not passed unchanged to the server: %d calls", len(b.keys))
	}

	act(func() { h.a.settingTexts["sy-interval"].text = "30" })()
	h.tt.Frame()
	h.click(zh.SettingsActionSave())
	h.until("save interval", func() bool {
		return h.a.syncView.saving == "" && h.a.syncView.snap.Settings.SyncYomi.Interval == "PT30M"
	})

	syncPollEvery = 20 * time.Millisecond
	t.Cleanup(func() { syncPollEvery = 2 * time.Second })
	libraryReads := h.fake.Requests("Library")
	clickControl(h, zh.SettingsSyncNow())
	h.until("previous sync record fetched", func() bool { return h.a.syncView.polls >= 1 })
	if !h.a.syncView.starting || h.tt.HasText(zh.SettingsSyncLastSuccess("11-08 09:20")) {
		t.Fatal("Previous sync record was fetched and should not be treated as completion of the current sync")
	}
	h.until("sync completed", func() bool {
		return !h.a.syncView.starting && h.tt.HasText(zh.SettingsSyncLastSuccess("11-08 09:20"))
	})
	h.until("library reload after successful sync", func() bool { return h.fake.Requests("Library") > libraryReads })

	docLabel := zh.SettingsPickerAria(zh.SettingsKODocumentMatch(), zh.SettingsKOFileContent())
	scrollInto(h, docLabel)
	pickMenu(h, docLabel, zh.SettingsKOFilename())
	h.until("save identification mode", func() bool {
		return h.a.syncView.saving == "" && h.a.syncView.snap.Settings.KOReader.ChecksumMethod == backend.KoreaderChecksumFilename
	})

	s := h.a.syncView
	act(func() { s.koAddr, s.koUser, s.koPass = "https://ko.example.com", "reader-demo", "demo-ko-pass" })()
	h.tt.Frame()
	h.click(zh.SettingsConnect())
	h.until("connected", func() bool { return h.tt.HasText(zh.SettingsConnected("reader-demo")) })
	if s.koPass != "" {
		t.Fatal("KOReader password remained in memory after connecting")
	}
	b.mu.Lock()
	connects := append([]backend.KoSyncCredentials(nil), b.connects...)
	b.mu.Unlock()
	if len(connects) != 1 || connects[0].Password != "demo-ko-pass" {
		t.Fatal("Connection did not send the account from the form to the server")
	}
	clickControl(h, zh.SettingsConnected("reader-demo"))
	h.until("disconnected", func() bool { return hasLabel(h, zh.SettingsKOPassword()) })
}

func TestIsoMinutes(t *testing.T) {
	for in, want := range map[string]int{"PT1H": 60, "PT30M": 30, "P1D": 1440, "PT0S": 0, "PT90S": -1, "PT1.5H": -1, "P1DT2H": 1560} {
		got, ok := isoMinutes(in)
		if !ok {
			got = -1
		}
		if got != want {
			t.Errorf("%s: got %d, want %d", in, got, want)
		}
	}
}

func TestSettingsRestVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	for _, dark := range []bool{true, false} {
		h, _ := serverSettingsHarness(t)
		h.a.syncBackend = newFakeSyncBackend()
		h.tt.SetDark(dark)
		mode := map[bool]string{true: "dark", false: "light"}[dark]
		for _, tab := range []struct{ id, wait string }{
			{"library", zh.SettingsCheckFrequency()}, {"downloads", zh.SettingsConvertOnDownload()}, {"sources", zh.SettingsUseFlareSolverr()},
			{"backup", zh.SettingsBackupInterval()}, {"sync", zh.SettingsKOReader()}, {"about", zh.SettingsAboutLicensesTitle()},
		} {
			openSettingsTab(h, tab.id)
			h.until(tab.id, func() bool { return h.tt.HasText(tab.wait) })
			saveShot(t, h, "settings-"+tab.id+"-"+mode+".png")
			if dark {
				h.tt.Scroll(ui.Point{X: 600, Y: 400}, 0, 560)
				h.tt.Frame()
				saveShot(t, h, "settings-"+tab.id+"-"+mode+"-2.png")
				h.tt.Scroll(ui.Point{X: 600, Y: 400}, 0, -3000)
				h.tt.Frame()
			}
		}
		h.click(zh.SettingsAboutLicensesTitle())
		h.until("license", func() bool { return h.a.settingsPage == pageLicenses })
		saveShot(t, h, "settings-licenses-"+mode+".png")
	}
}

// After a failed save rereads state without offering blind Retry, explicitly saving the preserved draft shows busy at once and removes the error row.
func TestSyncSettingsExplicitResaveShowsBusyAtOnce(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	b := newFakeSyncBackend()
	b.saveErr = errors.New("虚构的保存失败")
	act(func() { h.a.syncBackend = b })()
	openSettingsTab(h, "sync")
	h.until("sync settings", func() bool { return h.tt.HasText(zh.SettingsSyncEnable()) })

	act(func() { h.a.settingTexts["sy-interval"].text = "30" })()
	h.tt.Frame()
	h.click(zh.SettingsActionSave())
	h.until("save failure and reread", func() bool {
		return h.a.syncView.saving == "" && !h.a.syncView.loading && h.a.syncView.saveErr != nil
	})
	h.tt.Frame()
	if hasLabel(h, zh.CommonRetry()) {
		t.Fatal("Failed setting save should not offer a blind Retry button")
	}

	gate := make(chan struct{})
	b.mu.Lock()
	b.saveErr, b.gate = nil, gate
	b.mu.Unlock()
	h.click(zh.SettingsActionSave())
	h.tt.Frame()
	if h.a.syncView.saving == "" {
		t.Fatal("Clicking Save did not send another save")
	}
	if h.a.syncView.saveErr != nil || h.a.syncView.failed != "" {
		t.Fatal("Explicit Save was sent, but the error state stayed visible")
	}
	close(gate)
	h.until("save succeeded on explicit re-save", func() bool {
		return h.a.syncView.saving == "" && h.a.syncView.snap.Settings.SyncYomi.Interval == "PT30M"
	})
}

// scriptedBackups records when restore starts and reports progress using status.
type scriptedBackups struct {
	backend.Backups
	submitted chan struct{}
	submitErr error
	status    func() (backend.RestoreStatus, error)
}

type fakeValidated struct{ backend.ValidatedBackup }

type fakeConfirmation struct{}

func (fakeConfirmation) Options() backend.RestoreOptions { return backend.RestoreOptions{} }

func (b *scriptedBackups) ConfirmRestore(backend.ValidatedBackup, backend.RestoreOptions) backend.RestoreConfirmation {
	return fakeConfirmation{}
}

func (b *scriptedBackups) RestoreBackup(context.Context, backend.ValidatedBackup, io.ReadSeeker, backend.RestoreConfirmation) (backend.RestoreJob, error) {
	if b.submitErr != nil {
		return nil, b.submitErr
	}
	b.submitted <- struct{}{}
	return fakeRestoreJob{}, nil
}

func (b *scriptedBackups) RestoreStatus(context.Context, backend.RestoreJob) (backend.RestoreStatus, error) {
	return b.status()
}

func TestRestoreSubmissionFailedOffPage(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	openSettingsTab(h, "library")
	h.settle()
	client := &scriptedBackups{submitErr: backend.ErrBackupUploadFailed}
	b := &backupView{ctrl: &backupController{client: client}, validated: fakeValidated{}, data: []byte("backup")}
	h.a.backupView = b
	act(h.a.startRestore)()
	h.until("submission failure", func() bool { return !b.restoring && b.problem != nil })
	h.settle()
	if !h.tt.HasText(zh.SettingsRestoreNotStarted(zh.SettingsBackupErrorUploadFailed())) {
		t.Fatalf("Submission failure was not reported after leaving Backup: %q", h.tt.Texts())
	}
}

// A temporary status read failure does not mean restore stopped writing bookmarks. Keep edits blocked and retry status until it finishes.
// If the restore job becomes unavailable, stop polling and refetch any open reader's potentially pre-restore bookmarks.
func TestRestoreStatusErrorKeepsPageMarksLocked(t *testing.T) {
	heavyTest(t) // Wait one second before polling again.
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("current details in view", func() bool { return h.a.reader != nil && h.a.reader.d.fresh && !h.a.reader.d.refreshing })
	r := h.a.reader

	var mu sync.Mutex
	answers := []error{errors.New("connection reset")}
	asked := 0
	client := &scriptedBackups{status: func() (backend.RestoreStatus, error) {
		mu.Lock()
		defer mu.Unlock()
		asked++
		if len(answers) > 0 {
			err := answers[0]
			answers = answers[1:]
			return backend.RestoreStatus{}, err
		}
		return backend.RestoreStatus{State: backend.RestoreSuccess}, nil
	}}
	b := &backupView{ctrl: &backupController{client: client}, restoring: true}
	h.a.backupView = b
	h.a.pollRestore(fakeRestoreJob{}, nil, 0)
	h.until("read-progress error", func() bool { return b.problem != nil })
	if !b.restoring || h.a.pageMarksWritable(r.d) {
		t.Fatal("Transient progress read failure ended the restore early and allowed edits to the pre-restore page bookmarks")
	}
	h.until("next poll confirms restore completion", func() bool { return !b.restoring })
	if b.problem != nil || b.notice == nil {
		t.Fatal("Progress read error remained after a later poll confirmed restore completion")
	}

	mark := h.a.restoreMark()
	b.restoring, b.notice = true, nil
	mu.Lock()
	answers = []error{backend.ErrBackupSessionChanged}
	mu.Unlock()
	h.a.pollRestore(fakeRestoreJob{}, nil, 0)
	h.until("polling ends when restore job is not found", func() bool { return !b.restoring })
	if b.problem == nil || !h.a.restoredSince(mark) {
		t.Fatal("Missing restore job was not reported or page bookmarks open in the reader were not refetched")
	}
}

// Wait for page-bookmark writes already in flight before starting restore. If they reach the server afterward, they can overwrite restored bookmarks.
func TestRestoreWaitsForPendingPageBookmarkWrite(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("current details in view", func() bool { return h.a.reader != nil && h.a.reader.d.fresh && !h.a.reader.d.refreshing })
	r := h.a.reader
	id := r.here().id
	release := h.fake.Hold("SetPageBookmarks")
	defer release()
	h.a.togglePageBookmark(r.d, id, 0)
	h.until("page bookmark write in progress", func() bool { n, _ := h.fake.Held("SetPageBookmarks"); return n == 1 })

	client := &scriptedBackups{submitted: make(chan struct{}, 1), status: func() (backend.RestoreStatus, error) {
		return backend.RestoreStatus{State: backend.RestoreSuccess}, nil
	}}
	b := &backupView{ctrl: &backupController{client: client}, validated: fakeValidated{}, data: []byte("backup")}
	h.a.backupView = b
	submitted := false
	sent := func() bool {
		select {
		case <-client.submitted:
			submitted = true
		default:
		}
		return submitted
	}
	act(h.a.startRestore)()
	time.Sleep(300 * time.Millisecond)
	h.settle()
	if sent() {
		t.Fatal("Restore was sent while page bookmarks were still being written")
	}
	if !b.restoring || h.a.pageMarksWritable(r.d) {
		t.Fatal("New edits were not blocked while waiting for the pending page bookmark write")
	}
	release()
	h.until("restore submitted after the page bookmark write finishes", sent)
	h.until("restore completion", func() bool { return !b.restoring })
}

// originsFail causes source lookup to fail, which also makes mark migration fail.
type originsFail struct{ backend.Conn }

func (originsFail) Origins(context.Context) (backend.OriginIndex, error) {
	return backend.OriginIndex{}, errors.New("connection reset")
}

// If Suwayomi restore finishes after leaving Backup, report the mark migration result in a banner too, alongside restore completion,
// rather than leaving it only in the hidden pane.
func TestCarryMarksResultSaidOffPage(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	openSettingsTab(h, "library")
	h.settle()
	conn := h.a.conn
	carry := func() {
		t.Helper()
		f := &suwayomiImport{}
		h.a.suwayomiImport = f
		act(func() { h.a.carryMarks(&suwayomiMarks{}) })()
		h.until("move completed", func() bool { return !f.carrying })
		h.settle()
	}

	h.a.conn = originsFail{conn}
	carry()
	h.a.conn = conn
	failed := zh.SettingsSuwayomiImportMarksFailed(errorDetail(zh, errors.New("connection reset")))
	if !h.tt.HasText(failed) {
		t.Fatalf("Mark transfer failed after leaving Backup without showing a toast: %q", h.tt.Texts())
	}
	carry()
	if done := zh.SettingsSuwayomiImportMarksDone(0, 0, 0, 0); !h.tt.HasText(done) {
		t.Fatalf("Mark transfer finished after leaving Backup without showing a toast for %s: %q", done, h.tt.Texts())
	}
}

func TestUnconfirmedPolledRestoreDoesNotCarryMarks(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("connected library", func() bool { return h.a.screen == screenMain && h.a.conn != nil && !h.a.busy })
	client := &scriptedBackups{status: func() (backend.RestoreStatus, error) {
		return backend.RestoreStatus{}, backend.ErrBackupRestoreUnconfirmed
	}}
	b := &backupView{ctrl: &backupController{client: client}, restoring: true}
	h.a.backupView = b
	f := &suwayomiImport{}
	h.a.suwayomiImport = f
	h.a.pollRestore(fakeRestoreJob{}, &suwayomiMarks{}, 0)
	h.until("unconfirmed restore", func() bool { return !b.restoring })
	if b.problem == nil || b.problem(zh) != zh.SettingsRestoreUnconfirmed() || b.notice != nil || !h.a.restoreMayWrite() || f.carrying || f.marks != nil || f.markErr != nil {
		t.Fatal("unconfirmed job must keep edits blocked and skip mark migration")
	}
}

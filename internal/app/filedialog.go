package app

import (
	"errors"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
)

// errFileDialogBusy reports that another native open/save dialog is already in flight.
var errFileDialogBusy = errors.New("file dialog already open")

// saveDialogKind separates remembered save directories by purpose so saving images
// does not change the suggested directory for backup exports.
type saveDialogKind uint8

const (
	saveKindImage saveDialogKind = iota
	saveKindBackup
)

// fileDialogGate serializes native open/save dialogs across the app and remembers
// the last directory chosen per save purpose so macOS bare-filename defaults never land in "/".
type fileDialogGate struct {
	mu          sync.Mutex
	inFlight    bool
	lastSaveDir map[saveDialogKind]string
	// Platform hook for unit tests; nil uses os.UserHomeDir.
	homeDir func() (string, error)
}

func (g *fileDialogGate) tryAcquire() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.inFlight {
		return false
	}
	g.inFlight = true
	return true
}

func (g *fileDialogGate) release() {
	g.mu.Lock()
	g.inFlight = false
	g.mu.Unlock()
}

func (g *fileDialogGate) busy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inFlight
}

func (g *fileDialogGate) rememberSavePath(kind saveDialogKind, selected string) {
	dir := filepath.Dir(selected)
	if !usableDialogDir(dir) {
		return
	}
	g.mu.Lock()
	if g.lastSaveDir == nil {
		g.lastSaveDir = make(map[saveDialogKind]string)
	}
	g.lastSaveDir[kind] = dir
	g.mu.Unlock()
}

// resolveSaveDefaultPath ensures bare filenames on macOS get a writable starting directory.
// When launched from Finder/Dock, a bare filename makes NSSavePanel resolve "." to read-only "/".
func (g *fileDialogGate) resolveSaveDefaultPath(kind saveDialogKind, defaultPath string) string {
	if defaultPath == "" || defaultPath == "." || defaultPath == ".." {
		return defaultPath
	}
	if filepath.Dir(defaultPath) != "." {
		return defaultPath
	}
	g.mu.Lock()
	last := g.lastSaveDir[kind]
	homeFn := g.homeDir
	g.mu.Unlock()

	if dir := defaultSaveDir(last, homeFn); dir != "" {
		return filepath.Join(dir, defaultPath)
	}
	return defaultPath
}

func (a *app) openDialog() func(mygo.OpenDialogOptions) ([]string, error) {
	raw := a.shell.openFile
	if raw == nil {
		raw = mygo.Dialog.Open
	}
	parent := a.shell.dialogParent
	return func(opts mygo.OpenDialogOptions) ([]string, error) {
		if !a.fileDialogs.tryAcquire() {
			return nil, errFileDialogBusy
		}
		defer a.fileDialogs.release()
		if opts.Parent == nil && parent != nil {
			opts.Parent = parent()
		}
		// mygo passes CreateDirectories unconditionally to macOS setCanCreateDirectories:,
		// overriding NSSavePanel/NSOpenPanel defaults when left at the Go zero value.
		if opts.Directory {
			opts.CreateDirectories = true
		}
		return raw(opts)
	}
}

func (a *app) saveDialog(kind saveDialogKind) func(mygo.SaveDialogOptions) (string, error) {
	raw := a.shell.saveCover
	if raw == nil {
		raw = mygo.Dialog.Save
	}
	parent := a.shell.dialogParent
	return func(opts mygo.SaveDialogOptions) (string, error) {
		if !a.fileDialogs.tryAcquire() {
			return "", errFileDialogBusy
		}
		defer a.fileDialogs.release()
		if opts.Parent == nil && parent != nil {
			opts.Parent = parent()
		}
		opts.CreateDirectories = true
		opts.DefaultPath = a.fileDialogs.resolveSaveDefaultPath(kind, opts.DefaultPath)
		selected, err := raw(opts)
		if err == nil && selected != "" {
			a.fileDialogs.rememberSavePath(kind, selected)
		}
		return selected, err
	}
}

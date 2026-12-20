package app

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/egoist/mygo"
)

// fileDialogGate serializes native open/save dialogs across the app and remembers
// the last directory chosen for saving so macOS bare-filename defaults never land in "/".
type fileDialogGate struct {
	mu          sync.Mutex
	inFlight    bool
	lastSaveDir string
	// Platform hooks for unit tests; zero values use runtime.GOOS and os.UserHomeDir.
	goos    string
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

func (g *fileDialogGate) rememberSavePath(selected string) {
	dir := filepath.Dir(selected)
	if !usableDialogDir(dir) {
		return
	}
	g.mu.Lock()
	g.lastSaveDir = dir
	g.mu.Unlock()
}

// resolveSaveDefaultPath ensures bare filenames on macOS get a writable starting directory.
// When launched from Finder/Dock, a bare filename makes NSSavePanel resolve "." to read-only "/".
func (g *fileDialogGate) resolveSaveDefaultPath(defaultPath string) string {
	if defaultPath == "" || defaultPath == "." || defaultPath == ".." {
		return defaultPath
	}
	goos := g.goos
	if goos == "" {
		goos = runtime.GOOS
	}
	if goos != "darwin" || filepath.Dir(defaultPath) != "." {
		return defaultPath
	}
	if dir := g.defaultSaveDir(); dir != "" {
		return filepath.Join(dir, defaultPath)
	}
	return defaultPath
}

func (g *fileDialogGate) defaultSaveDir() string {
	g.mu.Lock()
	last := g.lastSaveDir
	homeFn := g.homeDir
	g.mu.Unlock()

	if usableDialogDir(last) && isExistingDir(last) {
		return last
	}
	if homeFn == nil {
		homeFn = os.UserHomeDir
	}
	home, err := homeFn()
	if err != nil || !usableDialogDir(home) {
		return ""
	}
	downloads := filepath.Join(home, "Downloads")
	if isExistingDir(downloads) {
		return downloads
	}
	if isExistingDir(home) {
		return home
	}
	return ""
}

func usableDialogDir(dir string) bool {
	return dir != "" && dir != "." && dir != ".." && dir != string(filepath.Separator)
}

func isExistingDir(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

func (a *app) openDialog() func(mygo.OpenDialogOptions) ([]string, error) {
	raw := a.shell.openFile
	if raw == nil {
		raw = mygo.Dialog.Open
	}
	parent := a.shell.dialogParent
	return func(opts mygo.OpenDialogOptions) ([]string, error) {
		if !a.fileDialogs.tryAcquire() {
			return nil, nil
		}
		defer a.fileDialogs.release()
		if opts.Parent == nil && parent != nil {
			opts.Parent = parent()
		}
		return raw(opts)
	}
}

func (a *app) saveDialog() func(mygo.SaveDialogOptions) (string, error) {
	return a.saveDialogWithGate(true)
}

// beginSaveDialogSession reserves the single-instance dialog gate across a multi-step
// save flow (such as savePages) so sequential dialogs do not block each other while
// external dialog triggers remain blocked.
func (a *app) beginSaveDialogSession() (dialog func(mygo.SaveDialogOptions) (string, error), release func(), ok bool) {
	if !a.fileDialogs.tryAcquire() {
		return nil, nil, false
	}
	var once sync.Once
	release = func() {
		once.Do(a.fileDialogs.release)
	}
	return a.saveDialogWithGate(false), release, true
}

func (a *app) saveDialogWithGate(acquire bool) func(mygo.SaveDialogOptions) (string, error) {
	raw := a.shell.saveCover
	if raw == nil {
		raw = mygo.Dialog.Save
	}
	parent := a.shell.dialogParent
	return func(opts mygo.SaveDialogOptions) (string, error) {
		if acquire {
			if !a.fileDialogs.tryAcquire() {
				return "", nil
			}
			defer a.fileDialogs.release()
		}
		if opts.Parent == nil && parent != nil {
			opts.Parent = parent()
		}
		opts.DefaultPath = a.fileDialogs.resolveSaveDefaultPath(opts.DefaultPath)
		selected, err := raw(opts)
		if err == nil && selected != "" {
			a.fileDialogs.rememberSavePath(selected)
		}
		return selected, err
	}
}

package app

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/MERURUXD/sukimi-desktop/internal/touchbar"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetcenter"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// macUI enables native macOS conventions: system window controls, menu bar instead of tray, and Command instead of Ctrl.
// Tests default to the alternate layout and can exercise either platform style (see platform_test.go).
var macUI = runtime.GOOS == "darwin"

// windowsUI enables Windows-specific workarounds such as main-window work-area clamping.
var windowsUI = runtime.GOOS == "windows"

// openWidgets opens desktop widget snapshot storage and the system widget center on macOS only.
func openWidgets(dataDir string) (*widgetsnap.Store, func(kind string)) {
	if !macUI || dataDir == "" {
		return nil, nil
	}
	store := widgetsnap.Open(dataDir)
	center, err := widgetcenter.NewCenter()
	if err != nil {
		log.Printf("Widget Center is unavailable; widgets will not refresh automatically: %v", err)
		return store, nil
	}
	reload := func(kind string) {
		if err := center.Reload(kind); err != nil {
			log.Printf("Could not request a widget reload: %v", err)
		}
	}
	go restartStaleWidgets(reload)
	return store, reload
}

// openTouchBar opens the app's Touch Bar controller. Off macOS or on unsupported Macs, return nil and omit its reader preference.
func openTouchBar(win *mygo.Window) touchBarHost {
	if !macUI {
		return nil
	}
	bar, err := touchbar.NewBar()
	if err != nil {
		log.Printf("Touch Bar controls are unavailable: %v", err)
		return nil
	}
	if !bar.Present() {
		return nil
	}
	return func(onIntent func(touchbar.Intent)) (func(touchbar.State), io.Closer) {
		sub := bar.Attach(win, func(in touchbar.Intent) {
			if in.Kind == touchbar.BrowsePreview {
				// While dragging, update only the preview signal so the full chapter list does not relayout with every move.
				win.Update(func() { onIntent(in) })
			} else {
				win.Update(act(func() { onIntent(in) }))
			}
		})
		return bar.Show, sub
	}
}

// trafficLights is the close button's top-left position, with its center aligned to the top bar's midline and equally inset from the left.
var trafficLights = mygo.Point{X: edge + barH/2 - 7, Y: edge + barH/2 - 7}

// chromeWindow hides the title bar. macOS keeps system controls; other platforms draw windowButtons.
func chromeWindow(o mygo.WindowOptions) mygo.WindowOptions {
	o.TitleBarStyle = mygo.TitleBarHidden
	if macUI {
		o.TrafficLightPosition = &trafficLights
	} else {
		o.HideWindowButtons = true
	}
	return o
}

// pastLights reserves room after the macOS controls or returns or when they are absent, including in fullscreen.
func pastLights(or float32) float32 {
	if right := ui.Current().TitleBar().Get().Left; right > 0 {
		return right + edge
	}
	return or
}

// forOS selects the platform-specific wording.
func forOS(mac, other string) string {
	if macUI {
		return mac
	}
	return other
}

func zoomKeyName() string { return forOS("⌘", "Ctrl") }

// zoomMods returns the modifier mask for wheel zoom.
func zoomMods() ui.Modifiers {
	if macUI {
		return ui.Super | ui.Ctrl
	}
	return ui.Ctrl
}

// isZoomMods reports whether mods matches a single platform wheel-zoom modifier with no extra modifiers held.
func isZoomMods(mods ui.Modifiers) bool {
	if macUI {
		return mods == ui.Super || mods == ui.Ctrl
	}
	return mods == ui.Ctrl
}

// moveMods selects the modifier for reordering Home cards with arrow keys; macOS reserves Ctrl+Left/Right for switching Spaces.
func moveMods() ui.Modifiers {
	if macUI {
		return ui.Super
	}
	return ui.Ctrl
}

// macMenu replaces MyGo's defaults with a Settings command and removes web-only reload, dev tools, and zoom.
func macMenu(tag string, settings func()) *mygo.Menu {
	m := locales.In(tag)
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			mygo.Separator(),
			{Label: m.AppMenuSettings(), Accelerator: "Cmd+,", Click: func(*mygo.MenuItem, *mygo.Window) { settings() }},
			mygo.Separator(),
			{Role: mygo.RoleServices},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleFileMenu},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleViewMenu, Submenu: []*mygo.MenuItem{{Role: mygo.RoleToggleFullScreen}}},
		{Role: mygo.RoleWindowMenu},
	})
}

// openSettingsCommand opens reader settings from the macOS Settings command when reading and does nothing while a modal is active or before the main UI is ready.
func (a *app) openSettingsCommand() {
	if a.quitting != quitRunning || a.hasActiveModal() {
		return
	}
	switch a.screen {
	case screenReader:
		// Keep the reader toolbar visible while the panel is open, and skip states where the toolbar is absent or blocked.
		if r := a.reader; r != nil && len(r.pages) > 0 && r.end == nil && r.ask == nil && a.motion == nil {
			r.pop = popSettings
		}
	case screenMain:
		a.goTo(sectionSettings)
	}
}

// defaultSaveDir returns a writable starting directory for bare-filename save dialogs on macOS.
// When launched from Finder/Dock, a bare filename makes NSSavePanel resolve "." to read-only "/".
// Other platforms return "" to keep native dialog defaults.
func defaultSaveDir(lastDir string, homeDir func() (string, error)) string {
	if !macUI {
		return ""
	}
	if usableDialogDir(lastDir) && isExistingDir(lastDir) {
		return lastDir
	}
	if homeDir == nil {
		homeDir = os.UserHomeDir
	}
	home, err := homeDir()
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

package app

import (
	"context"
	"errors"
	"io/fs"

	"github.com/MERURUXD/sukimi-desktop/internal/storage"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func storageError(m locales.Messages, err error) string {
	switch {
	case errors.Is(err, errFileDialogBusy):
		return m.CommonFileDialogBusy()
	case errors.Is(err, storage.ErrNoSpace):
		return m.SettingsStorageSpace()
	case errors.Is(err, storage.ErrInUse):
		return m.SettingsStorageLocked()
	case errors.Is(err, fs.ErrExist), errors.Is(err, storage.ErrUnsafe):
		return m.SettingsStorageConflict()
	case errors.Is(err, fs.ErrPermission), errors.Is(err, fs.ErrNotExist):
		return m.SettingsStorageAccess()
	}
	return m.SettingsStorageFailed()
}

type storageStartWindow interface {
	IsMinimized() bool
	Restore()
	Show()
	Focus()
	Update(fn func())
	Destroy()
	OnClose(fn func(e *mygo.CloseEvent)) func()
	Message(opts mygo.MessageOptions) (mygo.MessageResult, error)
}

type storageStartHost interface {
	Locale() string
	NewWindow(opts mygo.WindowOptions) storageStartWindow
	OnBeforeQuit(fn func(e *mygo.QuitEvent)) func()
	OnSecondInstance(fn func(args []string, workingDir string)) func()
	OnActivate(fn func(hasVisibleWindows bool)) func()
	OpenPath(path string) error
	Quit()
}

type mygoStorageStartWindow struct {
	w *mygo.Window
}

func (w mygoStorageStartWindow) IsMinimized() bool                        { return w.w.IsMinimized() }
func (w mygoStorageStartWindow) Restore()                                 { w.w.Restore() }
func (w mygoStorageStartWindow) Show()                                    { w.w.Show() }
func (w mygoStorageStartWindow) Focus()                                   { w.w.Focus() }
func (w mygoStorageStartWindow) Update(fn func())                         { w.w.Update(fn) }
func (w mygoStorageStartWindow) Destroy()                                 { w.w.Destroy() }
func (w mygoStorageStartWindow) OnClose(fn func(*mygo.CloseEvent)) func() { return w.w.OnClose(fn) }
func (w mygoStorageStartWindow) Message(opts mygo.MessageOptions) (mygo.MessageResult, error) {
	opts.Parent = w.w
	return mygo.Dialog.Message(opts)
}

type mygoStorageStartHost struct{}

func (mygoStorageStartHost) Locale() string { return mygo.App.Locale() }
func (mygoStorageStartHost) NewWindow(opts mygo.WindowOptions) storageStartWindow {
	return mygoStorageStartWindow{w: mygo.NewWindow(opts)}
}
func (mygoStorageStartHost) OnBeforeQuit(fn func(*mygo.QuitEvent)) func() {
	return mygo.App.OnBeforeQuit(fn)
}
func (mygoStorageStartHost) OnSecondInstance(fn func([]string, string)) func() {
	return mygo.App.OnSecondInstance(fn)
}
func (mygoStorageStartHost) OnActivate(fn func(bool)) func() {
	return mygo.App.OnActivate(fn)
}
func (mygoStorageStartHost) OpenPath(path string) error { return mygo.Shell.OpenPath(path) }
func (mygoStorageStartHost) Quit()                      { mygo.App.Quit() }

// Before the main window, tray, deep links, and Dialer can use configuration, only this startup task may change the data directory.
func prepareStorage(cfg *config, dir string, launch func()) {
	prepareStorageWithHost(cfg, dir, launch, mygoStorageStartHost{}, cfg.applyStorage)
}

func prepareStorageWithHost(cfg *config, dir string, launch func(), host storageStartHost, apply func(context.Context, string) error) {
	p := cfg.StoragePlan
	if p == nil {
		launch()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := locales.In(host.Locale())
	win := host.NewWindow(mygo.WindowOptions{Title: m.SettingsTabStorage(), Width: 520, Height: 200, Content: ui.View(func() {
		ui.Column().Style(s.Padding(24), s.Gap(16)).Children(func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				spinner().Style(s.Width(14), s.Height(14), s.NoShrink(true))
				ui.Text(m.SettingsStorageWorking()).Style(s.MinWidth(0), s.Shrink(1))
			})
			if p.Action == moveShiki {
				quietButton(m.CommonCancel(), sizeMD).Style(s.AlignSelf(s.End)).OnClick(cancel)
			}
		})
	})})
	present := func() {
		if win.IsMinimized() {
			win.Restore()
		}
		win.Show()
		win.Focus()
	}
	done := false
	quit := false
	offClose := win.OnClose(func(e *mygo.CloseEvent) {
		if !done {
			e.PreventDefault()
			cancel()
		}
		quit = true
	})
	offQuit := host.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if !done {
			e.PreventDefault()
			cancel()
		}
		quit = true
	})
	offSecond := host.OnSecondInstance(func([]string, string) { present() })
	offActivate := host.OnActivate(func(bool) { present() })
	cleaned := false
	cleanup := func() {
		if cleaned {
			return
		}
		cleaned = true
		offClose()
		offQuit()
		offSecond()
		offActivate()
	}
	go func() {
		err := apply(ctx, dir)
		cancel()
		if err != nil {
			if saveErr := cfg.setStoragePlan(nil); saveErr != nil {
				err = saveErr
			}
		}
		win.Update(func() {
			done = true
			if quit {
				cleanup()
				win.Destroy()
				host.Quit()
				return
			}
			if err != nil && !errors.Is(err, context.Canceled) {
				present()
				win.Message(mygo.MessageOptions{Title: m.SettingsTabStorage(), Message: storageError(m, err)})
			} else if err == nil && p.Action == moveShiki {
				present()
				result, _ := win.Message(mygo.MessageOptions{Title: m.SettingsTabStorage(), Message: m.SettingsStorageDone(), Detail: p.To, Buttons: []string{m.CommonDone(), m.SettingsStorageOpenOld()}})
				if result.Button == 1 && !quit {
					host.OpenPath(p.From)
				}
			}
			cleanup()
			if quit {
				win.Destroy()
				host.Quit()
				return
			}
			launch()
			win.Destroy()
		})
	}()
}

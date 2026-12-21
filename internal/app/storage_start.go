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

// Before the main window, tray, deep links, and Dialer can use configuration, only this startup task may change the data directory.
func prepareStorage(cfg *config, dir string, launch func()) {
	p := cfg.StoragePlan
	if p == nil {
		launch()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := locales.In(mygo.App.Locale())
	win := mygo.NewWindow(mygo.WindowOptions{Title: m.SettingsTabStorage(), Width: 520, Height: 200, Content: ui.View(func() {
		ui.Column().Style(s.Padding(24), s.Gap(16)).Children(func() {
			ui.Text(m.SettingsStorageWorking())
			if p.Action == moveShiki {
				softButton(m.CommonCancel()).OnClick(cancel)
			}
		})
	})})
	quit := false
	win.OnClose(func(e *mygo.CloseEvent) { e.PreventDefault(); quit = true; cancel() })
	off := mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) { e.PreventDefault(); quit = true; cancel() })
	go func() {
		err := cfg.applyStorage(ctx, dir)
		cancel()
		if err != nil {
			if saveErr := cfg.setStoragePlan(nil); saveErr != nil {
				err = saveErr
			}
		}
		win.Update(func() {
			off()
			if quit {
				win.Destroy()
				mygo.App.Quit()
				return
			}
			if err != nil && !errors.Is(err, context.Canceled) {
				mygo.Dialog.Message(mygo.MessageOptions{Parent: win, Title: m.SettingsTabStorage(), Message: storageError(m, err)})
			} else if err == nil && p.Action == moveShiki {
				result, _ := mygo.Dialog.Message(mygo.MessageOptions{Parent: win, Title: m.SettingsTabStorage(), Message: m.SettingsStorageDone(), Detail: p.To, Buttons: []string{m.CommonDone(), m.SettingsStorageOpenOld()}})
				if result.Button == 1 {
					mygo.Shell.OpenPath(p.From)
				}
			}
			launch()
			win.Destroy()
		})
	}()
}

package app

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/egoist/mygo"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// maxExtensionFile matches Shiki's upload limit. Do not read larger files into memory.
const maxExtensionFile = 64 << 20

// admin is whether this account may manage extensions and repositories, edit source settings, and delete downloads. Servers without roles permit these operations.
func (a *app) admin() bool {
	r, ok := a.conn.(backend.Roles)
	return !ok || r.Admin()
}

func (a *app) canUploadExtension() bool {
	_, ok := a.conn.(backend.ExtensionUploads)
	return ok
}

// pickExtensionFile opens a local plugin file picker for installation and locks extension controls while it is open.
func (a *app) pickExtensionFile() {
	b, s := a.browse, a.conn
	up, ok := s.(backend.ExtensionUploads)
	if b == nil || !ok || a.extensionLocked() {
		return
	}
	m, dialog := a.messages(), a.openDialog()
	b.extAction, b.actionStatus = extensionInstall, nil
	a.later(func() func() {
		paths, err := dialog(mygo.OpenDialogOptions{
			Title: m.BrowseExtensionFileTitle(), ButtonLabel: m.BrowseExtensionFileButton(),
			Filters: []mygo.FileFilter{{Name: m.BrowseExtensionFileFilter(), Extensions: []string{"wasm"}}},
		})
		return func() {
			if a.browse != b || a.conn != s {
				return
			}
			switch {
			case errors.Is(err, errFileDialogBusy):
				b.extAction, b.actionStatus = "", locales.Messages.CommonFileDialogBusy
			case err != nil:
				b.extAction, b.actionStatus = "", locales.Messages.SettingsRestoreOpenDialogFailed
			case len(paths) == 0:
				b.extAction = ""
			default:
				a.uploadExtension(b, up, paths[0])
			}
		}
	})
}

func (a *app) uploadExtension(b *browse, up backend.ExtensionUploads, path string) {
	s, ctx := a.conn, a.sessionCtx
	b.actionStatus = extensionBusyMessage(extensionInstall)
	a.later(func() func() {
		module, err := readExtensionFile(path)
		var id, version string
		if err == nil {
			id, version, err = up.UploadExtension(ctx, module)
		}
		exts, extErr := s.Extensions(ctx)
		sources, srcErr := browseSources(ctx, s)
		return func() {
			if a.browse != b {
				return
			}
			b.extAction = ""
			a.takeExtensions(b, exts, extErr)
			a.takeSources(b, sources, srcErr)
			name := id
			for _, e := range b.exts {
				if e.pkg == id && e.name != "" {
					name = e.name
				}
			}
			b.finishExtension(extensionInstall, err, false, func(m locales.Messages) string {
				return m.BrowseExtensionFileInstalled(name, version)
			})
		}
	})
}

var errExtensionFileTooLarge = fmt.Errorf("plugin file larger than %d bytes", maxExtensionFile)

func readExtensionFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if info.Size() > maxExtensionFile {
		return nil, errExtensionFileTooLarge
	}
	module, err := io.ReadAll(io.LimitReader(f, maxExtensionFile+1))
	if err != nil {
		return nil, err
	}
	if len(module) > maxExtensionFile {
		return nil, errExtensionFileTooLarge
	}
	return module, nil
}

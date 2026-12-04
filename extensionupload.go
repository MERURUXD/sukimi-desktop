package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/egoist/mygo"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// maxExtensionFile 与 Shiki 收上传插件的上限一致，大过它的文件不读进内存。
const maxExtensionFile = 64 << 20

var iconFilePlus = lucide(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M9 15h6"/><path d="M12 18v-6"/>`)

// admin：当前账号能管扩展与仓库、改图源设置、删下载。不分角色的服务端都能。
func (a *app) admin() bool {
	r, ok := a.conn.(backend.Roles)
	return !ok || r.Admin()
}

func (a *app) canUploadExtension() bool {
	_, ok := a.conn.(backend.ExtensionUploads)
	return ok
}

// pickExtensionFile 选一个本地的插件文件装上；选文件期间扩展的按钮都锁着。
func (a *app) pickExtensionFile() {
	b, s := a.browse, a.conn
	up, ok := s.(backend.ExtensionUploads)
	if b == nil || !ok || a.extensionLocked() {
		return
	}
	m, dialog := a.messages(), a.openDialog()
	b.extAction, b.actionText = extensionInstall, ""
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
			case err != nil:
				b.extAction, b.actionText = "", m.SettingsRestoreOpenDialogFailed()
			case len(paths) == 0:
				b.extAction = ""
			default:
				a.uploadExtension(b, up, paths[0])
			}
		}
	})
}

func (a *app) uploadExtension(b *browse, up backend.ExtensionUploads, path string) {
	s, ctx, m := a.conn, a.sessionCtx, a.messages()
	b.actionText = m.BrowseExtensionBusy(string(extensionInstall))
	a.later(func() func() {
		module, err := readExtensionFile(path)
		var id, version string
		if err == nil {
			id, version, err = up.UploadExtension(ctx, module)
		}
		exts, extErr := s.Extensions(ctx)
		sources, srcErr := s.Sources(ctx)
		return func() {
			if a.browse != b {
				return
			}
			m := a.messages()
			b.extAction = ""
			a.takeExtensions(b, exts, extErr)
			a.takeSources(b, sources, srcErr)
			var problems []string
			switch {
			case err == errExtensionFileTooLarge:
				problems = append(problems, m.BrowseExtensionFileTooLarge())
			case err != nil:
				problems = append(problems, m.BrowseExtensionFailed(string(extensionInstall), browseErrorText(m, err)))
			}
			if b.extState.err != nil {
				problems = append(problems, b.extState.err(m))
			}
			if b.srcState.err != nil {
				problems = append(problems, b.srcState.err(m))
			}
			if len(problems) > 0 {
				b.actionText = strings.Join(problems, m.BrowseListSeparator())
				return
			}
			name := id
			for _, e := range b.exts {
				if e.pkg == id && e.name != "" {
					name = e.name
				}
			}
			b.actionText = m.BrowseExtensionFileInstalled(name, version)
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
	module, err := io.ReadAll(io.LimitReader(f, maxExtensionFile+1))
	if err != nil {
		return nil, err
	}
	if len(module) > maxExtensionFile {
		return nil, errExtensionFileTooLarge
	}
	return module, nil
}

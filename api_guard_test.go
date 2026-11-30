package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// apiImporters 是还直接用 internal/api（Suwayomi 的实现）的非测试文件。界面应只认 internal/backend：
// 这张表只减不增，换完一个文件就删掉它；清空后连同本测试一起删掉。
var apiImporters = []string{
	"app.go",
	"auth.go",
	"backup.go",
	"backup_i18n.go",
	"bookmarks.go",
	"browse.go",
	"browsesnap.go",
	"categorymanager.go",
	"detail.go",
	"detailmore.go",
	"detailsnap.go",
	"download_settings.go",
	"downloadcommands.go",
	"downloads.go",
	"downloadstate.go",
	"error_messages.go",
	"extensionactions.go",
	"extensionstores.go",
	"feedsnap.go",
	"globalmeta.go",
	"hidehistory.go",
	"history.go",
	"home.go",
	"homedownloads.go",
	"homei18n.go",
	"homesnap.go",
	"homestats.go",
	"homeweek.go",
	"library.go",
	"library_source_settings.go",
	"libraryactions.go",
	"librarymembership.go",
	"librarysnap.go",
	"migration.go",
	"migration_execute.go",
	"migration_search.go",
	"notice.go",
	"offline.go",
	"reader.go",
	"readermeta.go",
	"readermetaclear.go",
	"readlater.go",
	"readprogress.go",
	"search.go",
	"settings.go",
	"settings_backup.go",
	"settings_downloads.go",
	"settings_i18n.go",
	"settings_libsrc.go",
	"settings_sync.go",
	"settingsmore.go",
	"shelfmore.go",
	"shelve.go",
	"source.go",
	"sourcefilterpanel.go",
	"sourcefilters.go",
	"sourcepreferences.go",
	"sync_settings.go",
	"tags.go",
	"tracking.go",
	"tracking_bangumi.go",
	"tracking_commands.go",
	"tracking_sync.go",
	"trackpanel.go",
	"tracksheets.go",
	"updates.go",
}

func TestOnlyListedFilesImportSuwayomiAPI(t *testing.T) {
	const api = "github.com/MERURUXD/sukimi-desktop/internal/api"
	var got []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		path = filepath.ToSlash(path)
		if d.IsDir() {
			if path != "." && strings.HasPrefix(d.Name(), ".") || path == "internal/api" || path == "build" || path == "docs" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == api {
				got = append(got, path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got {
		if !slices.Contains(apiImporters, f) {
			t.Errorf("%s 直接用了 internal/api：界面改走 internal/backend", f)
		}
	}
	for _, f := range apiImporters {
		if !slices.Contains(got, f) {
			t.Errorf("%s 已不再用 internal/api：从 apiImporters 里删掉", f)
		}
	}
}

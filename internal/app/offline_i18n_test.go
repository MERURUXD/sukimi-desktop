package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
)

func TestOfflineStorageSizes(t *testing.T) {
	en, zh := locales.In("en"), locales.In("zh-Hans")
	for _, tc := range []struct {
		bytes  int64
		en, zh string
	}{
		{0, "0 MB", "0 MB"},
		{1, "Less than 1 MB", "不到 1 MB"},
		{1<<20 - 1, "Less than 1 MB", "不到 1 MB"},
		{1 << 20, "1 MB", "1 MB"},
		{42 << 20, "42 MB", "42 MB"},
		{1 << 30, "1.0 GB", "1.0 GB"},
		{3 << 29, "1.5 GB", "1.5 GB"},
	} {
		if got := sizeText(en, tc.bytes); got != tc.en {
			t.Errorf("English, %d bytes: got %q, want %q", tc.bytes, got, tc.en)
		}
		if got := sizeText(zh, tc.bytes); got != tc.zh {
			t.Errorf("Chinese, %d bytes: got %q, want %q", tc.bytes, got, tc.zh)
		}
	}
}

func TestOfflineSettingsUsageFollowsLocale(t *testing.T) {
	root := t.TempDir()
	st, err := offline.Open(root, suwayomiAccount("https://offline.example"), "https://offline.example")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 1, Chapters: []offline.Chapter{{ID: 11}}}, 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(1, 11)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Abort()
	if err := w.Add([]byte("page")); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(2); err != nil {
		t.Fatal(err)
	}
	a := &app{cfg: &config{}, offlineRoot: root, off: &offlineState{store: st}}
	tt := newTester(a.offlineSettings)
	for _, tc := range []struct{ locale, text string }{
		{"en", "1 chapter on this device · Less than 1 MB"},
		{"zh-Hans", "本机已下载 1 话 · 不到 1 MB"},
		{"en", "1 chapter on this device · Less than 1 MB"},
	} {
		tt.SetLocale(tc.locale)
		if !tt.HasText(tc.text) {
			t.Errorf("%s usage did not show %q; got %q", tc.locale, tc.text, tt.Texts())
		}
	}
}

func TestOfflineStorageErrorsFollowLocale(t *testing.T) {
	system := &os.PathError{Op: "write", Path: "page", Err: errors.New("device disconnected")}
	en, zh := locales.In("en"), locales.In("zh-Hans")
	for _, tc := range []struct {
		err    error
		en, zh string
	}{
		{offlinePageError{page: 2, cause: offline.ErrEmptyPage}, "Page 2: The page is empty.", "第 2 页：页面是空的"},
		{offline.ErrChapterNotListed, "This chapter isn't in the offline catalog.", "清单中没有此话"},
		{offline.ErrNoPages, "This chapter has no pages.", "此话没有页面"},
		{offline.ErrMoveOwnerMismatch, "The downloads in the destination folder changed during the move.", "目标文件夹中的离线内容在移动过程中发生变化"},
		{offline.ErrMoveTargetBlocked, en.OfflineStoreMoveTargetBlocked(), zh.OfflineStoreMoveTargetBlocked()},
		{errOfflineMoveManaged, en.SettingsStorageConflict(), zh.SettingsStorageConflict()},
		{offlinePageError{page: 3, cause: system}, "Page 3: " + system.Error(), "第 3 页：" + system.Error()},
		{system, system.Error(), system.Error()},
	} {
		if got := offlineErrorText(en, tc.err); got != tc.en {
			t.Errorf("English %v = %q, want %q", tc.err, got, tc.en)
		}
		if got := offlineErrorText(zh, tc.err); got != tc.zh {
			t.Errorf("Chinese %v = %q, want %q", tc.err, got, tc.zh)
		}
	}

	st, err := offline.Open(t.TempDir(), suwayomiAccount("https://offline.example"), "https://offline.example")
	if err != nil {
		t.Fatal(err)
	}
	a := &app{off: &offlineState{store: st}}
	_, err = a.pageFetcher()(context.Background(), page{local: true}, 11)
	if !errors.Is(err, offline.ErrChapterNotSaved) {
		t.Fatalf("The local-copy read error lost its cause: %v", err)
	}
	if got := errorDetail(en, err); got != "Couldn’t read the downloaded file. This chapter hasn’t been downloaded to this device." {
		t.Errorf("English local-copy read error = %q", got)
	}
	if got := errorDetail(zh, err); got != "无法读取本机下载的文件。此话未下载到本机" {
		t.Errorf("Chinese local-copy read error = %q", got)
	}
	_, err = a.pageLoader()(context.Background(), 11)
	if got := errorDetail(en, err); got != "This chapter isn’t downloaded to this device. Connect to the server to read it." {
		t.Errorf("English error for opening an unsaved chapter offline = %q", got)
	}
}

func TestOfflineMoveErrorUsesLanguageAtCompletion(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	for _, root := range []string{from, to} {
		dir := filepath.Join(root, "offline")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "marker"), []byte(root), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	post := make(chan func(), 1)
	lang := "zh-Hans"
	a := &app{
		offlineRoot: from,
		cfg:         &config{OfflineDir: from},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			locale:   func() string { return lang },
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	lang = "en"
	runPosts(t, post, "离线目录迁移结果", func() bool { return !a.offlinePicking && !a.offlineMoving && len(a.toasts) > 0 })
	want := "Couldn’t move device downloads. The destination folder already contains downloads."
	if len(a.toasts) != 1 || a.toasts[0].Title != want || a.toasts[0].Type != toastError {
		t.Errorf("Move notice = %+v, want %q", a.toasts, want)
	}
	if a.offlineRoot != from || a.cfg.OfflineDir != from || a.offlineMoving {
		t.Errorf("Unexpected paths or state after the failed move: %q, %q, %v", a.offlineRoot, a.cfg.OfflineDir, a.offlineMoving)
	}
	for _, root := range []string{from, to} {
		if b, err := os.ReadFile(filepath.Join(root, "offline", "marker")); err != nil || string(b) != root {
			t.Errorf("After the failed move, original contents of %q became %q, %v", root, b, err)
		}
	}
}

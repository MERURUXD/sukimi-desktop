//go:build mygo1pending

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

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
			t.Errorf("英文 %d 字节 = %q，预期 %q", tc.bytes, got, tc.en)
		}
		if got := sizeText(zh, tc.bytes); got != tc.zh {
			t.Errorf("中文 %d 字节 = %q，预期 %q", tc.bytes, got, tc.zh)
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
		{"en", "1 chapter stored · Less than 1 MB"},
		{"zh-Hans", "本机已存 1 话 · 不到 1 MB"},
		{"en", "1 chapter stored · Less than 1 MB"},
	} {
		tt.SetLocale(tc.locale)
		if !tt.HasText(tc.text) {
			t.Errorf("%s 用量没有显示 %q，得到 %q", tc.locale, tc.text, tt.Texts())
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
		{offlinePageError{page: 3, cause: system}, "Page 3: " + system.Error(), "第 3 页：" + system.Error()},
		{system, system.Error(), system.Error()},
	} {
		if got := offlineErrorText(en, tc.err); got != tc.en {
			t.Errorf("英文 %v = %q，预期 %q", tc.err, got, tc.en)
		}
		if got := offlineErrorText(zh, tc.err); got != tc.zh {
			t.Errorf("中文 %v = %q，预期 %q", tc.err, got, tc.zh)
		}
	}

	st, err := offline.Open(t.TempDir(), suwayomiAccount("https://offline.example"), "https://offline.example")
	if err != nil {
		t.Fatal(err)
	}
	a := &app{off: &offlineState{store: st}}
	_, err = a.pageFetcher()(context.Background(), page{local: true}, 11)
	if !errors.Is(err, offline.ErrChapterNotSaved) {
		t.Fatalf("读本机副本未保留原因：%v", err)
	}
	if got := errorDetail(en, err); got != "Couldn't read this local copy: This chapter isn't stored on this computer." {
		t.Errorf("读取本机副本的英文错误 = %q", got)
	}
	if got := errorDetail(zh, err); got != "无法读取本机副本：此话未存到本机" {
		t.Errorf("读取本机副本的中文错误 = %q", got)
	}
	_, err = a.pageLoader()(context.Background(), 11)
	if got := errorDetail(en, err); got != "This chapter isn't stored on this computer. Connect to the server to read it." {
		t.Errorf("离线打开未保存章节的英文错误 = %q", got)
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
	select {
	case apply := <-post:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("等不到离线目录迁移结果")
	}
	want := "The local copies could not be moved: The destination folder already contains offline copies."
	if len(a.toasts) != 1 || a.toasts[0].Title != want || a.toasts[0].Type != toastError {
		t.Errorf("迁移提示 = %+v，预期 %q", a.toasts, want)
	}
	if a.offlineRoot != from || a.cfg.OfflineDir != from || a.offlineMoving {
		t.Errorf("迁移失败后位置或状态错误：%q、%q、%v", a.offlineRoot, a.cfg.OfflineDir, a.offlineMoving)
	}
	for _, root := range []string{from, to} {
		if b, err := os.ReadFile(filepath.Join(root, "offline", "marker")); err != nil || string(b) != root {
			t.Errorf("迁移失败后 %q 的原有内容变为 %q, %v", root, b, err)
		}
	}
}

package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

func TestDownloadRecentDeviceDoesNotClaimServerFile(t *testing.T) {
	root := t.TempDir()
	st := receiptStore(t, root)
	saveOfflineChapter(t, st, 1, "Fiction", 11)
	d := offline.DownloadActivity{Batch: time.Now().UnixNano(), Chapter: 11, Manga: 1, Title: "Fiction"}
	if err := st.FinishDeviceDownload(d); err != nil {
		t.Fatal(err)
	}
	st = receiptStore(t, root)
	history := st.DownloadHistory(time.Now())
	if len(history) != 1 {
		t.Fatalf("device history after restart: %+v", history)
	}
	q := &downloads{tab: downloadRecent}
	a := &app{conn: &fakeDownloadPolicyConn{}, downloads: q}
	m := a.messages()
	for _, task := range []string{"replacement", ""} {
		q.collection.byChapter = map[int]backend.CompletedDownload{11: {Chapter: 11, Manga: 1, TaskID: task}}
		files := downloadEditions(q.collection.byChapter, st.Mangas(), false)
		b := recentDownloadBooks(files, history)[0]
		items := a.savedChapterActions(q, b, b.chapters[0])
		has := func(label string) bool {
			return slices.ContainsFunc(items, func(it menuItem) bool { return it.label == label })
		}
		if !has(m.DetailRead()) || !has(m.DetailDeleteLocalCopy()) || has(m.DownloadsServerDelete()) || has(m.DownloadsKeep()) || has(m.DetailDownload()) {
			t.Errorf("device activity acquired server actions for task %q: %+v", task, items)
		}
	}
	if err := st.Delete(11); err != nil {
		t.Fatal(err)
	}
	for _, task := range []string{"replacement", ""} {
		files := downloadEditions(map[int]backend.CompletedDownload{11: {Chapter: 11, Manga: 1, TaskID: task}}, st.Mangas(), false)
		if b := recentDownloadBooks(files, history)[0]; b.removed != 1 || b.chapters[0].preferred().server || !files[11].server {
			t.Errorf("removed device activity claimed task %q: %+v", task, b)
		}
	}
}

func TestDownloadRecentLegacyCannotManageReplacement(t *testing.T) {
	q := &downloads{tab: downloadRecent}
	a := &app{conn: &fakeDownloadPolicyConn{}, downloads: q}
	m := a.messages()
	history := []offline.DownloadActivity{{Batch: 1, Completed: 100, Chapter: 11, Manga: 1}}
	for _, tc := range []struct {
		task, current string
		read, manage  bool
	}{
		{"", "new", false, false},
		{"", "", true, false},
		{"first", "", false, false},
		{"first", "new", false, false},
		{"first", "first", true, true},
	} {
		history[0].TaskID = tc.task
		q.collection.byChapter = map[int]backend.CompletedDownload{11: {Chapter: 11, Manga: 1, TaskID: tc.current}}
		b := recentDownloadBooks(downloadEditions(q.collection.byChapter, nil, false), history)[0]
		ch := b.chapters[0]
		if ch.preferred().server != tc.read || (b.removed == 0) != tc.read {
			t.Errorf("history %q, current %q: wrong availability %+v", tc.task, tc.current, b)
		}
		items := a.savedChapterActions(q, b, ch)
		if slices.ContainsFunc(items, func(it menuItem) bool { return it.label == m.DetailRead() }) != tc.read {
			t.Errorf("history %q, current %q: wrong read action", tc.task, tc.current)
		}
		for _, label := range []string{m.DownloadsKeep(), m.DownloadsServerDelete()} {
			if slices.ContainsFunc(items, func(it menuItem) bool { return it.label == label }) != tc.manage {
				t.Errorf("history %q, current %q: unexpected action state for %q", tc.task, tc.current, label)
			}
		}
	}
}

func TestDownloadRecentServerBatchKeepsOriginalLocations(t *testing.T) {
	for _, task := range []string{"original", ""} {
		st := receiptStore(t, t.TempDir())
		batch := time.Now().UnixNano()
		if err := st.StartDownloads(batch, []backend.DownloadTask{{Chapter: 11, TaskID: task}}); err != nil {
			t.Fatal(err)
		}
		files := map[int]backend.CompletedDownload{11: {Chapter: 11, Manga: 1, TaskID: task}}
		if _, err := st.SettleDownloads(batch, files, nil, true); err != nil {
			t.Fatal(err)
		}
		saveOfflineChapter(t, st, 1, "Fiction", 11)
		if err := st.FinishDeviceDownload(offline.DownloadActivity{Batch: batch, Chapter: 11, Manga: 1}); err != nil {
			t.Fatal(err)
		}
		h := st.DownloadHistory(time.Now())
		if len(h) != 1 || h[0].Batch != batch || h[0].TaskID != task {
			t.Fatalf("copy changed the original batch: %+v", h)
		}
		b := recentDownloadBooks(downloadEditions(files, st.Mangas(), false), h)[0]
		if e := b.chapters[0].preferred(); !e.device || !e.server {
			t.Errorf("batch %d lost a location: %+v", batch, e)
		}
	}
}

func TestDownloadKeepTargetsReadingEdition(t *testing.T) {
	q := &downloads{}
	a := &app{conn: &fakeDownloadPolicyConn{}, downloads: q}
	first := &detail{m: &manga{id: 1}, chapters: []chapter{{id: 11, downloaded: true}}}
	second := &detail{m: &manga{id: 2}, chapters: []chapter{{id: 21, downloaded: true, lastPage: 2, lastReadAt: 20}}}
	line := &chapterLine{versions: []chapterLoc{{first, 0}, {second, 0}}}
	v := &chapterView{primary: 1}
	q.collection.byChapter = map[int]backend.CompletedDownload{11: {Chapter: 11}, 21: {Chapter: 21}}
	check := func(row *chapterLine, want ...int) {
		t.Helper()
		s := a.scopeOf(v, []*chapterLine{row})
		if !slices.Equal(s.keep, want) || len(s.download) != 0 {
			t.Errorf("keep=%v download=%v, want keep=%v without a new download", s.keep, s.download, want)
		}
	}
	check(line, 21)
	first.chapters[0].lastPage, first.chapters[0].lastReadAt = 1, 10
	check(line, 21)
	check(&chapterLine{versions: line.versions[:1]}, 11)
	q.collection.byChapter[11] = backend.CompletedDownload{Chapter: 11, Retained: true}
	check(line)
	check(&chapterLine{versions: line.versions[1:]}, 21)
	q.collection.byChapter[11] = backend.CompletedDownload{Chapter: 11}
	q.collection.byChapter[21] = backend.CompletedDownload{Chapter: 21, Retained: true}
	check(line)
	check(&chapterLine{versions: line.versions[:1]}, 11)
	check(&chapterLine{versions: line.versions[1:]})
}

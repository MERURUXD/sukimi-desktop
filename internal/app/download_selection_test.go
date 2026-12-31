package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

func TestDownloadSelectionAvailability(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "第2话"), paper("第 1 话", "第 2 话"))
	a, d := u.a, u.a.detail
	first, other := d.member(u.ids[0]), d.member(u.ids[1])
	primary, local := first.chapters[1].id, other.chapters[1].id
	data, err := a.conn.MangaDetail(t.Context(), other.m.id, false)
	if err != nil {
		t.Fatal(err)
	}
	saveWorkFixtureChapter(t, u.harness, data, local, 1)
	u.download(0, "第2话")
	q := a.downloads
	line := u.line("2")
	view := a.chapterView(d)
	previous := workch.Ref{Manga: first.m.id, Chapter: first.chapters[0].id}
	begin := workch.Ref{Manga: first.m.id, Chapter: primary}
	for _, tc := range []struct {
		name    string
		missing bool
		bad     map[int]int
		want    int
	}{
		{"before disconnect", false, nil, primary},
		{"disk offline", true, nil, local},
		{"one file unavailable", false, map[int]int{primary: first.m.id}, local},
		{"disk restored", false, nil, primary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q.missing, q.collection.unavailable = tc.missing, tc.bad
			st := a.lineState(view, line)
			if !st.saved() || st.rep.ch().id != tc.want {
				t.Fatalf("saved=%v, row opens %d, want %d", st.saved(), st.rep.ch().id, tc.want)
			}
			for _, last := range []workch.Ref{{}, previous} {
				got := 0
				a.resumeWork(&resume{home: d, begin: begin, last: last, valid: func() bool { return true }, done: func() {},
					single: func(done func()) { got = primary; done() },
					unsure: func() { t.Fatal("both editions are known") },
					open:   func(to step, _ readerStart) { got = to.id },
				})
				if got != tc.want {
					t.Fatalf("resume after %+v opens %d, want %d", last, got, tc.want)
				}
			}
		})
	}
}

func TestDownloadSelectionWithdrawn(t *testing.T) {
	d := &detail{m: &manga{id: 1}, lastRead: 11, chapters: []chapter{
		{id: 11, name: "第1话", missing: true, downloaded: true, lastReadAt: 1, lastPage: 2},
		{id: 12, name: "第1话"},
	}}
	a := &app{downloads: &downloads{missing: true}}
	if i, _ := d.nextToRead(a.chapterFiles()); i != 1 {
		t.Fatal("resumed an unavailable withdrawn copy instead of its replacement")
	}
	if got := a.openable([]chapterLoc{{d, 0}, {d, 1}}); len(got) != 1 || got[0].ch().id != 12 {
		t.Fatal("unavailable upload still won the row")
	}
	if ok, err := readable(t.Context(), nil, d.chapters[0], "3", a.chapterFiles()); ok || err != nil {
		t.Fatalf("unavailable withdrawn upload: readable=%v err=%v", ok, err)
	}
	a.downloads.missing = false
	if i, _ := d.nextToRead(a.chapterFiles()); i != 0 {
		t.Fatal("lost progress after reconnect")
	}
}

func TestDownloadSelectionWithdrawnAcrossSources(t *testing.T) {
	original := &detail{m: &manga{id: 1}, chapters: []chapter{
		{id: 11, name: "第1话", missing: true, downloaded: true, lastReadAt: 9, lastPage: 2},
	}}
	alt := &detail{m: &manga{id: 2}, chapters: []chapter{
		{id: 21, name: "第1话", downloaded: true},
	}}
	a := &app{downloads: &downloads{}}
	a.downloads.collection.unavailable = map[int]int{11: 1}
	v := &chapterView{primary: 1}
	line := &chapterLine{versions: []chapterLoc{{original, 0}, {alt, 0}}}
	if got := a.lineState(v, line).rep.ch().id; got != 21 {
		t.Errorf("row opened unavailable edition %d", got)
	}
	if kept := preferredVersions(line.versions, a.chapterFiles().saved); len(kept) != 1 || kept[0].ch().id != 21 {
		t.Error("reader preferred a withdrawn file over the available download")
	}
	single := &chapterLine{versions: line.versions[:1]}
	if got := a.scopeOf(v, []*chapterLine{single}); len(got.save) != 0 || len(got.download) != 0 {
		t.Errorf("withdrawn file still offered as a new download: %+v", got)
	}
	a.downloads.collection.unavailable = nil
	if st := a.lineState(v, line); st.rep.ch().id != 11 || st.lastPage != 2 {
		t.Fatal("reconnecting must restore the original page without transferring it to another edition")
	}
	if got := a.scopeOf(v, []*chapterLine{single}); !slices.Equal(got.save, []int{11}) || len(got.download) != 0 {
		t.Errorf("available withdrawn file should be transferable only to this device: %+v", got)
	}
}

func TestDownloadSelectionManagedDetail(t *testing.T) {
	h, id := offlineHarness(t)
	a, d := h.a, h.a.detail
	data, err := a.conn.MangaDetail(t.Context(), d.m.id, false)
	if err != nil {
		t.Fatal(err)
	}
	data.Local = true
	act(func() { d.fill(data); a.barChapterID = id })()
	h.settle()
	var restored detail
	snapOfDetail(d).fill(&restored)
	if !restored.managed {
		t.Fatal("snapshot lost managed source")
	}
	has := func(items []menuItem, label string) bool {
		return slices.ContainsFunc(items, func(it menuItem) bool { return it.label == label })
	}
	checkBar := func() {
		t.Helper()
		b := &browseBar{}
		a.detailTouchBar(b, d)
		for _, c := range b.controls {
			if c.Label == zh.DetailDownload() {
				t.Fatal("Touch Bar offered a server download for a managed original")
			}
		}
	}
	checkBar()
	items := a.chapterMenuItems(d, id, zh)
	if has(items, zh.DetailDownload()) || !has(items, zh.DetailSaveLocally()) {
		t.Fatalf("incorrect version menu: %v", items)
	}
	row := zh.DetailChapterRowUnread("第 3 话")
	h.click(zh.DetailSelect())
	h.click(row)
	checkBar()
	// The sidebar uses the same label as the server action.
	bar, found := h.tt.Find(zh.DetailPickActions())
	if !found {
		t.Fatal("missing chapter selection bar")
	}
	for _, node := range h.tt.AccessAll() {
		if node.Name == zh.DetailDownload() && bar.Contains(node.Bounds.Center()) {
			t.Fatal("multi-select offered server download")
		}
	}
	h.click(zh.DetailSaveLocally())
	h.until("managed chapter saved on device", func() bool { return a.offlineHas(id) && !a.offlineQueued(id) })
	items = a.chapterMenuItems(d, id, zh)
	if has(items, zh.DetailDownload()) || !has(items, zh.DetailDeleteLocalCopy()) {
		t.Fatalf("incorrect saved version menu: %v", items)
	}
}

type selectionSourceConn struct {
	downloadSourceConn
	backend.Works
}

func (*selectionSourceConn) IsManagedSource(id string) bool { return id == "3" }
func (*selectionSourceConn) WorkForManga(context.Context, int) (backend.Work, error) {
	return backend.Work{ID: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, nil
}
func (*selectionSourceConn) MangaDetail(_ context.Context, id int, _ bool) (backend.MangaDetail, error) {
	return backend.MangaDetail{ID: id, Local: id == 1, Chapters: []backend.Chapter{
		{ID: id*10 + 1, Name: "第1话", ChapterState: backend.ChapterState{Read: id == 1}},
		{ID: id*10 + 2, Name: "第2话"},
	}}, nil
}

func TestDownloadSelectionManagedSources(t *testing.T) {
	conn := &selectionSourceConn{}
	conn.admin = true
	a := &app{conn: conn, cfg: &config{}, mangas: []*manga{{id: 1, source: "3"}, {id: 2, source: "4"}}}
	a.shell.locale = func() string { return "zh-Hans" }
	if a.canDownloadUnread(1) || !a.canDownloadUnread(2) || !a.downloadSourceAllowed("") {
		t.Fatal("only known managed sources should be excluded")
	}
	hasDownload := func(ids ...int) bool {
		return slices.ContainsFunc(a.shelfPickActions(zh, ids), func(act shelfPickAction) bool { return act.key == "download" })
	}
	if hasDownload(1) || !hasDownload(1, 2) {
		t.Fatal("library multi-selection lost eligibility")
	}
	if a.canDownloadUpdate(feedChapter{update: update{id: 12, sourceID: "3"}}) || !a.canDownloadUpdate(feedChapter{update: update{id: 22, sourceID: "4"}}) {
		t.Fatal("Updates did not use the cached source kind")
	}
	a.browse = &browse{sources: []source{{id: "5", managed: true}}}
	if a.downloadSourceAllowed("5") || !a.downloadSourceAllowed("4") {
		t.Fatal("incomplete Browse directory blocked an unrelated source or allowed a managed source")
	}
	var lines []*chapterLine
	for _, m := range a.mangas {
		d := &detail{m: m, chapters: []chapter{{id: m.id*10 + 2}}}
		lines = append(lines, &chapterLine{versions: []chapterLoc{{d, 0}}})
	}
	scope := a.scopeOf(&chapterView{}, lines)
	if !slices.Equal(scope.download, []int{22}) || !slices.Equal(scope.save, []int{12, 22}) {
		t.Fatalf("mixed selection: %+v", scope)
	}
	ids, err := workUnreadChapters(t.Context(), conn, []int{1}, nil, nil)
	if err != nil || !slices.Equal(ids, []int{22}) {
		t.Fatalf("managed primary must count for read state but not enqueue: %v %v", ids, err)
	}
	if conn.sourceCalls.Load() != 0 || conn.extensionCalls.Load() != 0 {
		t.Fatal("download selection requested a source directory or extension update")
	}
}

// One row can own several files. The per-version menu must keep its smaller scope.
func TestDownloadDetailRemovalNamesAllFiles(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "第2话"), paper("第 1 话", "第 2 话"))
	a, d := u.a, u.a.detail
	var ids []int
	for _, mid := range u.ids {
		data, err := a.conn.MangaDetail(t.Context(), mid, false)
		if err != nil {
			t.Fatal(err)
		}
		id := d.member(mid).chapters[1].id
		saveWorkFixtureChapter(t, u.harness, data, id, 1)
		ids = append(ids, id)
	}
	key := u.line("2").key
	items := a.lineMenuItems(d, key, zh)
	del := items[len(items)-1]
	if !del.danger || del.armed == nil || !strings.Contains(del.label, "2") || !strings.Contains(del.confirm, "2") {
		t.Errorf("removing two device files in one row needs a count and confirmation: %q / %q", del.label, del.confirm)
	} else {
		act(del.do)()
		if !del.armed() || !a.offlineHas(ids[0]) || !a.offlineHas(ids[1]) {
			t.Fatal("first click must leave both files in place")
		}
	}
	u.download(0, "第2话")
	single := func() menuItem {
		items := a.chapterMenuItems(d, ids[0], zh)
		return items[len(items)-1]
	}
	if item := single(); item.confirmHint != zh.DownloadsNoDeviceChanges() {
		t.Errorf("removing one device file must say the server file is unaffected: %q", item.confirmHint)
	}
	a.server = connect.LocalAddr
	items = a.lineMenuItems(d, key, zh)
	del = items[len(items)-1]
	if !strings.Contains(del.label, "2") || !strings.Contains(del.confirm, "2") || del.confirmHint != zh.DownloadsKeepEmbedded() {
		t.Errorf("embedded action must specify both legacy files and what remains: %q / %q / %q", del.label, del.confirm, del.confirmHint)
	}
	item := single()
	if item.label != zh.DownloadsDeleteLegacy() || item.confirmHint != zh.DownloadsKeepEmbedded() || item.armed == nil {
		t.Fatalf("removing one legacy file must explain what remains: %q / %q", item.label, item.confirmHint)
	}
	act(item.do)()
	if !item.armed() || !a.offlineHas(ids[0]) || !a.offlineHas(ids[1]) {
		t.Fatal("first click removed a version")
	}
	u.tt.Advance(time.Second)
	u.tt.Frame()
	act(item.do)()
	u.until("only the selected version was removed", func() bool { return !a.offlineHas(ids[0]) })
	if !a.offlineHas(ids[1]) {
		t.Fatal("per-version removal also removed the other copy")
	}
}

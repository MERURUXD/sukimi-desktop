package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

func workMarkUIGroup(id int64, primary int, members ...int) backend.WorkMarkGroup {
	return backend.WorkMarkGroup{Work: backend.Work{ID: id, Revision: 1, PrimaryMangaID: primary, MangaIDs: members}}
}

func setWorkMarkUIFixture(a *app, group backend.WorkMarkGroup, feature string, other map[string]string) {
	user := 1
	a.marks.user = &user
	a.marks.loads = map[string]*markLoad{feature: {ok: true}}
	a.marks.personal.ready = true
	a.marks.personal.groups = make(map[int]*backend.WorkMarkGroup)
	a.marks.values = other
	if a.marks.values == nil {
		a.marks.values = make(map[string]string)
	}
	for _, id := range group.MangaIDs {
		a.marks.personal.groups[id] = &group
		a.marks.values[marks.Key(feature, id)] = group.Values[feature]
	}
	a.marks.rev++
}

func TestFavoriteWorkUIUsesShelfMembershipAndAnyUpdatedMember(t *testing.T) {
	group := workMarkUIGroup(20, 10, 10, 11, 12)
	group.Values = map[string]string{marks.Favorite: "1"}
	callbacks := make(chan func(), 4)
	a := newApp(&config{}, &backend.MemoryTokens{}, func(f func()) { callbacks <- f })
	t.Cleanup(a.stop)
	setWorkMarkUIFixture(a, group, marks.Favorite, map[string]string{
		marks.Key(marks.Favorite, 20): "1",
		marks.Key(marks.Favorite, 30): "1",
	})
	a.mangas = []*manga{{id: 11, fetched: 95, unread: 2}, {id: 12, fetched: 103}, {id: 20}}
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{
		{Work: group.Work, Manga: backend.Manga{ID: 10, Title: "潮汐"}},
	}})
	if items := a.favoriteItems(); len(items) != 2 || items[0].id != 10 || items[1].id != 20 {
		t.Fatalf("Favorites should list the preferred source of the work and the standalone manga once each; got %v", items)
	}
	a.acceptShelfDefs(nil)
	fav, _ := a.bookshelf(onFavorite)
	if !a.offersShelf(fav, shelfTargets{ids: []int{10}}) || a.offersShelf(fav, shelfTargets{ids: []int{30}}) || !a.allOnShelf(fav, shelfTargets{ids: []int{10, 11}}) {
		t.Fatal("Favorites entry did not check library membership at work level")
	}
	if n := a.awayUpdateCount(100, nil); n != 0 {
		t.Fatalf("fetch time and unread state from different members were combined: %d titles", n)
	}
	a.mangas[1].unread = 1
	outside := map[int]backend.Manga{10: {ID: 10, Unread: 2, LatestFetchedAt: 104}}
	if n := a.awayUpdateCount(100, outside); n != 1 {
		t.Fatalf("updates from multiple sources should produce one reminder; got %d titles", n)
	}
	a.mangas[1].unread = 0
	if n := a.awayUpdateCount(100, outside); n != 1 {
		t.Fatalf("new chapters were missed when the preferred source was outside the library: %d titles", n)
	}
	b := &workMarkUIBackend{summaries: []backend.Manga{outside[10]}, requested: make(chan []int, 1)}
	a.conn = b
	a.cfg.LeftAt, a.cfg.LeftUser, a.awayState.since = 100, *a.marks.user, 100
	a.checkAway()
	applyWorkMarkUICallback(t, callbacks)
	if got := <-b.requested; !slices.Equal(got, []int{10}) || a.awayState.shown != 1 {
		t.Fatalf("the reminder shown on leaving requested members %v and notified about %d titles", got, a.awayState.shown)
	}
}

func applyWorkMarkUICallback(t *testing.T, callbacks <-chan func()) {
	t.Helper()
	select {
	case apply := <-callbacks:
		apply()
	case <-time.After(3 * time.Second):
		t.Fatal("server did not return a result")
	}
}

type workMarkUIBackend struct {
	backend.Conn
	summaries   []backend.Manga
	snapshot    backend.WorkMarkSnapshot
	snapshotErr error
	requested   chan []int
	removed     chan []backend.WorkMarkEdit
	removeErr   error
	writeAck    chan error
}

func (b *workMarkUIBackend) MangaSummaries(_ context.Context, ids []int) ([]backend.Manga, error) {
	b.requested <- slices.Clone(ids)
	return b.summaries, nil
}

func (b *workMarkUIBackend) WorkMarks(context.Context) (backend.WorkMarkSnapshot, error) {
	return b.snapshot, b.snapshotErr
}

func (b *workMarkUIBackend) SetWorkMarks(ctx context.Context, edits []backend.WorkMarkEdit) error {
	b.removed <- edits
	if b.writeAck != nil {
		select {
		case err := <-b.writeAck:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return b.removeErr
}

func (*workMarkUIBackend) MergeWorks(context.Context, backend.Work, backend.Work) (backend.Work, error) {
	return backend.Work{}, backend.ErrNotSupported
}

func (*workMarkUIBackend) UndoWorkLink(context.Context, backend.Work) error {
	return backend.ErrNotSupported
}

func TestShikiTagEditsQueueAcrossMembers(t *testing.T) {
	for _, tc := range []struct {
		name        string
		workID      int64
		secondManga int
	}{
		{name: "单独漫画", secondManga: 10},
		{name: "同一作品的不同来源", workID: 20, secondManga: 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callbacks := make(chan func(), 4)
			a := newApp(&config{}, &backend.MemoryTokens{}, func(f func()) { callbacks <- f })
			t.Cleanup(a.stop)
			b := &workMarkUIBackend{removed: make(chan []backend.WorkMarkEdit, 2), writeAck: make(chan error, 2)}
			a.conn = b
			group := backend.WorkMarkGroup{}
			if tc.workID != 0 {
				group = workMarkUIGroup(tc.workID, 10, 10, 11)
			}
			setWorkMarkUIFixture(a, group, marks.Tags, nil)
			first := marks.SerializeTags(marks.TagEdit{Add: []string{"科幻"}})
			second := marks.SerializeTags(marks.TagEdit{Add: []string{"科幻", "冒险"}})
			checkWrite := func(want backend.WorkMarkEdit) {
				t.Helper()
				select {
				case got := <-b.removed:
					if !slices.Equal(got, []backend.WorkMarkEdit{want}) {
						t.Fatalf("write was %+v; want %+v", got, want)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("tag write was not received")
				}
			}
			a.editTags(10, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "科幻") })
			checkWrite(backend.WorkMarkEdit{MangaID: 10, WorkID: tc.workID, Feature: marks.Tags, Value: first})
			a.editTags(tc.secondManga, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "冒险") })
			if got := marks.SerializeTags(a.tagEdit(10)); got != second {
				t.Fatalf("UI should show both tags while the previous write is pending; got %s", got)
			}
			b.writeAck <- nil
			applyWorkMarkUICallback(t, callbacks)
			checkWrite(backend.WorkMarkEdit{MangaID: tc.secondManga, WorkID: tc.workID, Feature: marks.Tags, Previous: first, Value: second})
			if tc.workID == 0 {
				b.snapshot.Values = map[string]string{marks.Key(marks.Tags, 10): second}
			} else {
				group.Values = map[string]string{marks.Tags: second}
				b.snapshot.Groups = []backend.WorkMarkGroup{group}
			}
			b.writeAck <- nil
			applyWorkMarkUICallback(t, callbacks)
			if got := marks.SerializeTags(a.tagEdit(10)); got != second {
				t.Fatalf("tags were lost while waiting for the post-write refresh; got %s", got)
			}
			applyWorkMarkUICallback(t, callbacks)
			if got := marks.SerializeTags(a.tagEdit(tc.secondManga)); got != second {
				t.Fatalf("tags were lost after refresh; got %s", got)
			}
		})
	}
}

func TestShikiTagConflictReloadsOtherClientsValue(t *testing.T) {
	callbacks := make(chan func(), 4)
	a := newApp(&config{}, &backend.MemoryTokens{}, func(f func()) { callbacks <- f })
	t.Cleanup(a.stop)
	const id = 10
	local := marks.SerializeTags(marks.TagEdit{Add: []string{"科幻"}})
	remote := marks.SerializeTags(marks.TagEdit{Add: []string{"悬疑"}})
	b := &workMarkUIBackend{
		snapshot: backend.WorkMarkSnapshot{Values: map[string]string{marks.Key(marks.Tags, id): remote}},
		removed:  make(chan []backend.WorkMarkEdit, 1), removeErr: backend.ErrRejected,
	}
	a.conn = b
	setWorkMarkUIFixture(a, backend.WorkMarkGroup{}, marks.Tags, nil)
	a.editTags(id, func(e marks.TagEdit) marks.TagEdit { return marks.AddTag(e, "科幻") })
	if got := marks.SerializeTags(a.tagEdit(id)); got != local {
		t.Fatalf("local edit should appear immediately; got %s", got)
	}
	applyWorkMarkUICallback(t, callbacks)
	if got := <-b.removed; !slices.Equal(got, []backend.WorkMarkEdit{{MangaID: id, Feature: marks.Tags, Value: local}}) {
		t.Fatalf("write should require an empty old value; got %+v", got)
	}
	applyWorkMarkUICallback(t, callbacks)
	if got := marks.SerializeTags(a.tagEdit(id)); got != remote {
		t.Fatalf("after a conflict, use the value saved by the other client; got %s", got)
	}
}

func TestShikiLaterSweepDoesNotRetryUnchangedManga(t *testing.T) {
	callbacks := make(chan func(), 4)
	a := newApp(&config{}, &backend.MemoryTokens{}, func(f func()) { callbacks <- f })
	t.Cleanup(a.stop)
	const id = 11
	values := map[string]string{marks.Key(marks.Later, id): "100"}
	b := &workMarkUIBackend{
		summaries: []backend.Manga{{ID: id, Chapters: 2, LastRead: &backend.ReadChapter{ReadAt: 120}}},
		snapshot:  backend.WorkMarkSnapshot{Values: values},
		requested: make(chan []int, 1), removed: make(chan []backend.WorkMarkEdit, 1), removeErr: backend.ErrIncomplete,
	}
	a.conn = b
	setWorkMarkUIFixture(a, backend.WorkMarkGroup{}, marks.Later, values)
	a.syncLater(true)
	applyWorkMarkUICallback(t, callbacks)
	<-b.requested
	if !a.markPending(marks.Later, id) {
		t.Fatal("finishing a title should trigger automatic removal")
	}
	applyWorkMarkUICallback(t, callbacks) // Removal fails.
	if got := <-b.removed; !slices.Equal(got, []backend.WorkMarkEdit{{MangaID: id, Feature: marks.Later, Previous: "100"}}) {
		t.Fatalf("removal should be by manga; got %+v", got)
	}
	applyWorkMarkUICallback(t, callbacks) // Fetch the original mark again.
	applyWorkMarkUICallback(t, callbacks) // Fetch the same summary again.
	<-b.requested
	if !a.isLater(id) || a.markPending(marks.Later, id) {
		t.Fatal("failed automatic removal should keep the manga and wait for a data change before retrying")
	}
	a.progressChanges.revision++
	a.sweepLater()
	if !a.markPending(marks.Later, id) {
		t.Fatal("progress change should retry automatic removal")
	}
	applyWorkMarkUICallback(t, callbacks)
}

func TestLaterWorkUIPrefersOutsidePrimaryAndRequiresFreshCompletion(t *testing.T) {
	read := &backend.ReadChapter{Name: "完结篇", ReadAt: 120}
	member := backend.Manga{ID: 11, Chapters: 2, InLibrary: true, LastRead: read}
	primary := backend.Manga{ID: 10, Title: "潮汐", Chapters: 2}
	for _, tc := range []struct {
		name          string
		summaries     []backend.Manga
		tally         shelfCount
		wantCardID    int
		remove        bool
		progressWrite bool
		removeErr     error
	}{
		{name: "成员都读完", summaries: []backend.Manga{member, primary}, wantCardID: 10, remove: true},
		{name: "首选还有未读", summaries: []backend.Manga{member, {ID: 10, Chapters: 2, Unread: 1}}, wantCardID: 10},
		{name: "首选摘要缺失", summaries: []backend.Manga{member}, wantCardID: 11},
		{name: "首选尚未载入章节", summaries: []backend.Manga{member, {ID: 10}}, wantCardID: 10},
		{name: "可信的统一计数", summaries: []backend.Manga{member, {ID: 10, Chapters: 2, Unread: 1}},
			tally: shelfCount{total: 2, read: 120}, wantCardID: 10, remove: true},
		{name: "请求途中改了进度", summaries: []backend.Manga{member, primary},
			tally: shelfCount{total: 2, read: 120}, wantCardID: 10, progressWrite: true},
		{name: "删除失败后同一份状态不再发请求", summaries: []backend.Manga{member, primary},
			wantCardID: 10, remove: true, removeErr: backend.ErrIncomplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callbacks := make(chan func(), 4)
			a := newApp(&config{}, &backend.MemoryTokens{}, func(f func()) { callbacks <- f })
			t.Cleanup(a.stop)
			group := workMarkUIGroup(20, 10, 10, 11)
			group.Values = map[string]string{marks.Later: "100"}
			b := &workMarkUIBackend{
				summaries: tc.summaries, snapshot: backend.WorkMarkSnapshot{Groups: []backend.WorkMarkGroup{group}},
				requested: make(chan []int, 1), removed: make(chan []backend.WorkMarkEdit, 1), removeErr: tc.removeErr,
			}
			a.conn = b
			setWorkMarkUIFixture(a, group, marks.Later, nil)
			a.mangas = []*manga{libraryManga(member)}
			if tc.tally.total > 0 {
				a.noteTally(group.Work, tc.tally)
			}
			a.syncLater(true)
			if tc.progressWrite {
				a.progressChanges = progressChanges{revision: 1, mangas: map[int]progressManga{10: {unread: 1, revision: 1}}}
			}
			applyWorkMarkUICallback(t, callbacks)
			if got := <-b.requested; !slices.Equal(got, []int{10, 11}) {
				t.Fatalf("requested members %v; want [10 11]", got)
			}
			if got := a.laterItems(); len(got) != 1 || got[0].id != tc.wantCardID {
				t.Fatalf("Read Later should show one card with ID %d; got %v", tc.wantCardID, got)
			}
			if pending := a.markPending(marks.Later, 11); pending != tc.remove {
				t.Fatalf("automatic removal request was %v; want %v", pending, tc.remove)
			}
			if tc.remove {
				select {
				case got := <-b.removed:
					if len(got) != 1 || got[0].WorkID != 20 || got[0].Value != "" {
						t.Fatalf("mark should be deleted once by work ID; got %+v", got)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("work mark deletion request was not received")
				}
			}
			if tc.removeErr != nil {
				applyWorkMarkUICallback(t, callbacks) // Deletion fails and automatically refetches work marks.
				applyWorkMarkUICallback(t, callbacks) // Once work marks reload, fetch member summaries again.
				applyWorkMarkUICallback(t, callbacks)
				if !a.isLater(11) || a.markPending(marks.Later, 11) {
					t.Fatal("failed deletion should keep the work and wait for a data change before retrying")
				}
			}
		})
	}
}

func TestChapterNoticeWorkUIWaitsForMembershipAndKeepsActualChapter(t *testing.T) {
	a := newApp(&config{}, &backend.MemoryTokens{}, func(func()) {})
	t.Cleanup(a.stop)
	a.conn = &workMarkUIBackend{}
	a.busy = true
	var sent []sentNotice
	a.shell.notify = func(id, title, body string, _ []byte) {
		sent = append(sent, sentNotice{id, title, body})
	}
	rows := []update{
		{id: 22, manga: 11, title: "潮汐 重制", name: "尾声", fetched: 125},
		{id: 13, manga: 10, title: "潮汐", name: "终章", fetched: 120},
		{id: 23, manga: 11, title: "潮汐 重制", name: "已读章节", fetched: 110, read: true},
		{id: 15, manga: 20, title: "另一部漫画", name: "第一话", fetched: 105},
	}
	a.feedNotices(rows, 100)
	if len(sent) != 0 {
		t.Fatalf("notification was sent before membership was ready: %+v", sent)
	}
	group := workMarkUIGroup(20, 10, 10, 11)
	group.Values = map[string]string{marks.Favorite: "1"}
	setWorkMarkUIFixture(a, group, marks.Favorite, nil)
	a.busy = false
	a.flushNotices()
	msg := a.messages()
	want := []sentNotice{
		{noticeChapters + "-work-20", "潮汐 重制", msg.NoticeChapters("尾声", 2)},
		{noticeChapters + "-20", "另一部漫画", msg.NoticeChapter("第一话")},
	}
	if !slices.Equal(sent, want) {
		t.Fatalf("system notification %+v; want %+v", sent, want)
	}
}

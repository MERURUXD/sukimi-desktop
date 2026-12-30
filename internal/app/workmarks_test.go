package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

func TestShikiWorkMarksFollowWorkAcrossMembers(t *testing.T) {
	ctx := t.Context()
	server := shikitest.Start(t)
	admin := server.Admin()
	seed := shikiBook()
	seed.Manga = append(seed.Manga,
		shikitest.Manga{Source: 4242, URL: "/m/alternate", Title: "星海别版", Favorite: true},
		shikitest.Manga{Source: 4242, URL: "/m/third", Title: "星海三版", Favorite: true})
	server.Import(admin, seed)
	lib, err := admin.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]int64)
	for _, book := range lib.Entries {
		ids[book.Manga.Title] = book.Manga.ID
	}
	a, b, c := ids["星海"], ids["星海别版"], ids["星海三版"]
	for _, id := range []int64{a, c} {
		key := "sukimi.favorite." + strconv.FormatInt(id, 10)
		if err := admin.SetMeta(ctx, api.MetaEntry{MetaKey: api.MetaKey{Scope: "global", Key: key}, Value: "100"}); err != nil {
			t.Fatal(err)
		}
	}
	work, err := admin.CreateWork(ctx, api.SaveWork{PrimaryMangaID: a, MangaIDs: []int64{a, b}})
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.RemoveFromLibrary(ctx, b); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(server)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("both members inherit the shared favorite state", func() bool {
		if !h.a.marksReady(marks.Favorite) || !h.a.isFavorite(int(a)) || !h.a.isFavorite(int(b)) {
			return false
		}
		fav, ok := h.a.bookshelf(onFavorite)
		return ok && h.a.offersShelf(fav, shelfTargets{ids: []int{int(b)}})
	})
	book := h.a.mangaByID(int(a))
	h.a.setNSFWSource(book.source, true)
	h.until("work inherits the source-wide mark", func() bool { return h.a.nsfwBlurred(book) && h.a.nsfwReason(book) == marks.NSFWSource })
	h.a.nsfwMenuItem(book)[0].do()
	h.until("work explicitly allowed", func() bool { return h.a.personalMarkValue(marks.NSFW, int(b)) == "0" && !h.a.nsfwBlurred(book) })
	h.setShelf(onFavorite, false, int(b))
	h.until("both members cleared after clearing the other member", func() bool {
		return !h.a.isFavorite(int(a)) && !h.a.isFavorite(int(b))
	})
	cleared, err := admin.WorkMarks(ctx)
	if err != nil || len(cleared.Works) != 1 || cleared.Works[0].ID != work.ID {
		t.Fatalf("Reading cleared work marks: %+v, %v", cleared, err)
	}
	if value, exists := cleared.Works[0].Values[marks.Favorite]; !exists || value != "" {
		t.Fatalf("Server did not store the explicitly cleared state: %+v", cleared)
	}
	// Since API 20, the incoming member's preset membership applies to the whole work.
	next, err := admin.ReplaceWork(ctx, work.ID, api.SaveWork{Revision: work.Revision, PrimaryMangaID: b, MangaIDs: []int64{a, b, c}})
	if err != nil {
		t.Fatal(err)
	}
	h.a.reloadPersonalMembership()
	h.until("shared favorite inherited from the newly linked member", func() bool {
		member := h.a.personalWork(int(c))
		return h.a.marksReady(marks.Favorite) && member != nil && member.Revision == next.Revision &&
			h.a.isFavorite(int(a)) && h.a.isFavorite(int(b)) && h.a.isFavorite(int(c))
	})
	fresh, err := admin.WorkMarks(ctx)
	if err != nil || len(fresh.Works) != 1 || fresh.Works[0].ID != work.ID {
		t.Fatalf("Work marks after reading back: %+v, %v", fresh, err)
	}
	if fresh.Works[0].Values[marks.NSFW] != "0" || h.a.nsfwBlurred(h.a.mangaByID(int(c))) || h.a.homeHidden(book) {
		t.Fatal("Changing the preferred source did not preserve the explicit allow for the whole work")
	}
	h.a.setNSFW([]*manga{book}, true)
	h.until("protection restored after applying the mark again", func() bool { return h.a.nsfwBlurred(book) && h.a.homeHidden(h.a.mangaByID(int(c))) })
	if value := fresh.Works[0].Values[marks.Favorite]; value != "100" {
		t.Fatalf("Expected the incoming favorite timestamp: %+v", fresh)
	}
}

func TestShikiUndoWorkLinkPreservesMarksAcrossDesktopBoundary(t *testing.T) {
	ctx := t.Context()
	server := shikitest.Start(t)
	admin := server.Admin()
	seed := shikiBook()
	seed.Manga = append(seed.Manga,
		shikitest.Manga{Source: 4242, URL: "/m/alternate", Title: "星海别版", Favorite: true},
		shikitest.Manga{Source: 4242, URL: "/m/third", Title: "星海三版", Favorite: true})
	server.Import(admin, seed)
	lib, err := admin.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]int)
	for _, book := range lib.Entries {
		ids[book.Manga.Title] = int(book.Manga.ID)
	}
	a, b, c := ids["星海"], ids["星海别版"], ids["星海三版"]
	setLegacy := func(feature string, id int, value string) {
		t.Helper()
		key := api.MetaKey{Scope: "global", Key: marks.Key(feature, id)}
		if err := admin.SetMeta(ctx, api.MetaEntry{MetaKey: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	setLegacy(marks.Favorite, a, "10")
	setLegacy(marks.Later, c, "20")

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(server)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	works := h.a.conn.(backend.Works)

	link := func(candidate int) workLinkUndo {
		t.Helper()
		change, err := linkWork(ctx, works, a, candidate, a)
		if err != nil || change.linked.ID == 0 {
			t.Fatalf("Link result: %+v, %v", change, err)
		}
		return workLinkUndo{current: a, candidate: candidate, workLinkChange: change}
	}
	snapshot := func() api.WorkMarks {
		t.Helper()
		s, err := admin.WorkMarks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := link(b)
	if err := unlinkWorkMember(ctx, works, first); err != nil {
		t.Fatal(err)
	}
	if s := snapshot(); len(s.Works) != 0 || s.Values[marks.Key(marks.Favorite, a)] != "10" ||
		s.Values[marks.Key(marks.Favorite, b)] != "" {
		t.Fatalf("Undoing the initial link did not restore the source marks: %+v", s)
	}

	base := link(b)
	if err := admin.SetWorkMarks(ctx, []api.WorkMarkEdit{{MangaID: int64(a), WorkID: base.linked.ID, Feature: marks.NSFW, Value: "0"}}); err != nil {
		t.Fatal(err)
	}
	nsfw := api.MetaKey{Scope: "global", Key: marks.NSFWMangaKey(c)}
	if err := admin.SetMeta(ctx, api.MetaEntry{MetaKey: nsfw, Value: "1"}); err != nil {
		t.Fatal(err)
	}
	appendLink := link(c)
	if s := snapshot(); s.Works[0].Values[marks.Later] != "20" || s.Works[0].Values[marks.NSFW] != "1" {
		t.Fatalf("Adding a hidden source did not hide the work and adopt unset marks: %+v", s)
	}
	h.a.loadLibraryMarks(false)
	h.until("a hidden member hides the linked work", func() bool {
		work := h.a.personalWork(c)
		m := h.a.mangaByID(c)
		return work != nil && work.Revision == appendLink.linked.Revision && m != nil &&
			h.a.nsfwKnown() && h.a.isNSFW(m) && h.a.nsfwBlurred(m)
	})
	if err := unlinkWorkMember(ctx, works, appendLink); err != nil {
		t.Fatal(err)
	}
	if s := snapshot(); len(s.Works) != 1 || s.Works[0].ID != base.linked.ID ||
		s.Works[0].Values[marks.Later] != "" || s.Works[0].Values[marks.NSFW] != "0" || s.Values[marks.Key(marks.Later, c)] != "20" {
		t.Fatalf("Undoing the source addition did not restore work and source marks: %+v", s)
	}

	appendLink = link(c)
	workID := appendLink.linked.ID
	if err := admin.SetWorkMarks(ctx, []api.WorkMarkEdit{{MangaID: int64(c), WorkID: workID, Feature: marks.NSFW, Previous: "1", Value: "0"}}); err != nil {
		t.Fatal(err)
	}
	if err := unlinkWorkMember(ctx, works, appendLink); !errors.Is(err, backend.ErrRejected) {
		t.Fatalf("Undo was allowed after another session changed the marks: %v", err)
	}
	if s := snapshot(); len(s.Works) != 1 || len(s.Works[0].MangaIDs) != 3 || s.Works[0].Values[marks.NSFW] != "0" {
		t.Fatalf("Conflicting undo changed effective marks or membership: %+v", s)
	}
	openSettingsTab(h, "backup")
	h.until("backup omissions hidden behind tip trigger", func() bool {
		_, hasTip := h.tt.AccessNamed(zh.SettingsTipAria(zh.SettingsBackupNow()))
		return h.tt.HasText(zh.SettingsBackupNow()) && hasTip
	})
	if h.tt.HasText(zh.SettingsBackupWorksOmitted(1)) || h.tt.HasText(zh.SettingsBackupWorkMarksOmitted(1)) {
		t.Fatal("backup omission notes should be collapsed inside the info tip by default")
	}
	h.click(zh.SettingsTipAria(zh.SettingsBackupNow()))
	h.until("separate backup notices for omitted work groups and marks inside tip", func() bool {
		return h.tt.HasText(zh.SettingsBackupWorksOmitted(1)) && h.tt.HasText(zh.SettingsBackupWorkMarksOmitted(1))
	})
}

type gatedTagWorkMarksBackend struct {
	backend.Conn
	mu          sync.Mutex
	setCalls    [][]backend.WorkMarkEdit
	workCalls   int
	setGate     chan struct{}
	setEntered  chan []backend.WorkMarkEdit
	setErr      func(call int, edits []backend.WorkMarkEdit) error
	workGate    chan struct{}
	workEntered chan int
	workResp    func(call int) (backend.WorkMarkSnapshot, error)
}

func (*gatedTagWorkMarksBackend) MergeWorks(context.Context, backend.Work, backend.Work) (backend.Work, error) {
	return backend.Work{}, backend.ErrNotSupported
}

func (*gatedTagWorkMarksBackend) UndoWorkLink(context.Context, backend.Work) error {
	return backend.ErrNotSupported
}

func (*gatedTagWorkMarksBackend) GlobalMeta(context.Context, string) (map[string]string, error) {
	return nil, nil
}

func (b *gatedTagWorkMarksBackend) SetWorkMarks(ctx context.Context, edits []backend.WorkMarkEdit) error {
	cp := slices.Clone(edits)
	b.mu.Lock()
	b.setCalls = append(b.setCalls, cp)
	call := len(b.setCalls)
	gate := b.setGate
	entered := b.setEntered
	errFn := b.setErr
	b.mu.Unlock()
	if entered != nil {
		entered <- cp
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if errFn != nil {
		return errFn(call, cp)
	}
	return nil
}

func (b *gatedTagWorkMarksBackend) WorkMarks(ctx context.Context) (backend.WorkMarkSnapshot, error) {
	b.mu.Lock()
	b.workCalls++
	call := b.workCalls
	gate := b.workGate
	entered := b.workEntered
	respFn := b.workResp
	b.mu.Unlock()
	if entered != nil {
		entered <- call
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return backend.WorkMarkSnapshot{}, ctx.Err()
		}
	}
	if respFn != nil {
		return respFn(call)
	}
	return backend.WorkMarkSnapshot{}, nil
}

func (b *gatedTagWorkMarksBackend) setCallCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.setCalls)
}

func (b *gatedTagWorkMarksBackend) workCallCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.workCalls
}

func (b *gatedTagWorkMarksBackend) recordedSetCalls() [][]backend.WorkMarkEdit {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([][]backend.WorkMarkEdit, len(b.setCalls))
	for i, call := range b.setCalls {
		out[i] = slices.Clone(call)
	}
	return out
}

func newPersonalTagTestApp(t *testing.T, conn backend.Conn, initial map[string]string, groups ...backend.WorkMarkGroup) (*app, chan func()) {
	t.Helper()
	callbacks := make(chan func(), 32)
	a := newApp(&config{}, &backend.MemoryTokens{}, func(f func()) { callbacks <- f })
	t.Cleanup(a.stop)
	a.conn = conn
	user := 1
	a.marks.user = &user
	a.marks.loads = make(map[string]*markLoad, len(personalFeatures))
	for _, f := range personalFeatures {
		a.marks.loads[f] = &markLoad{ok: true}
	}
	a.marks.personal.ready = true
	a.marks.personal.groups = make(map[int]*backend.WorkMarkGroup)
	a.marks.values = make(map[string]string)
	for k, v := range initial {
		a.marks.values[k] = v
	}
	for i := range groups {
		g := groups[i]
		for _, id := range g.MangaIDs {
			a.marks.personal.groups[id] = &g
			if v := g.Values[marks.Tags]; v != "" {
				a.marks.values[marks.PersonalKey(marks.Tags, id)] = v
			}
		}
	}
	a.marks.rev++
	return a, callbacks
}

func drainCallback(t *testing.T, callbacks <-chan func()) {
	t.Helper()
	select {
	case fn := <-callbacks:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for UI callback")
	}
}

// Verify that after a personal tag SetWorkMarks failure:
// 1. No second SetWorkMarks is dispatched before WorkMarks reconciliation finishes.
// 2. Dirty-base queued edits for the failed work/manga are dropped so no edit ever sends the failed Value as Previous.
// 3. In-flight WorkMarks is not restarted by a dirty write bumping m.seq.
// 4. Unrelated queued edits and edits queued while reconciling resume after reconciliation with their original Previous intact.
func TestShikiPersonalTagsReconcilePausesDropsDirtyAndPreservesPrevious(t *testing.T) {
	v0 := marks.SerializeTags(marks.TagEdit{Add: []string{"初始"}})
	v1 := marks.SerializeTags(marks.TagEdit{Add: []string{"初始", "甲"}})
	v2 := marks.SerializeTags(marks.TagEdit{Add: []string{"初始", "甲", "乙"}})
	vRemote := marks.SerializeTags(marks.TagEdit{Add: []string{"远端"}})
	vDuringReconcile := marks.SerializeTags(marks.TagEdit{Add: []string{"对账中"}})
	m2Remote := marks.SerializeTags(marks.TagEdit{Add: []string{"作品二远端"}})
	m2Next := marks.SerializeTags(marks.TagEdit{Add: []string{"作品二新"}})

	setGate := make(chan struct{})
	workGate := make(chan struct{})
	b := &gatedTagWorkMarksBackend{
		setGate:     setGate,
		setEntered:  make(chan []backend.WorkMarkEdit, 8),
		workGate:    workGate,
		workEntered: make(chan int, 8),
		setErr: func(call int, _ []backend.WorkMarkEdit) error {
			if call == 1 {
				return errors.New("409 conflict: work mark changed")
			}
			return nil
		},
		workResp: func(_ int) (backend.WorkMarkSnapshot, error) {
			return backend.WorkMarkSnapshot{
				Values: map[string]string{
					marks.PersonalKey(marks.Tags, 1): vRemote,
					marks.PersonalKey(marks.Tags, 2): m2Remote,
				},
			}, nil
		},
	}
	a, callbacks := newPersonalTagTestApp(t, b, map[string]string{
		marks.PersonalKey(marks.Tags, 1): v0,
	})

	// Queue Edit 1 (in-flight), Edit 2 (same manga, dirty base v1), and Edit 3 (unrelated manga 2).
	a.saveTags(map[int]string{1: v1})
	select {
	case got := <-b.setEntered:
		if len(got) != 1 || got[0].Previous != v0 || got[0].Value != v1 {
			t.Fatalf("unexpected Edit 1 payload: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Edit 1 did not enter SetWorkMarks")
	}

	a.saveTags(map[int]string{1: v2})
	a.saveTags(map[int]string{2: m2Next})

	// Fail Edit 1.
	close(setGate)
	drainCallback(t, callbacks)

	// Reconciliation WorkMarks must be started now, and NO second SetWorkMarks may have started yet.
	if a.tagBusy {
		t.Fatal("tag queue remained busy after Edit 1 failed; dirty Edit 2 was dispatched before WorkMarks reconciliation finished")
	}
	select {
	case call := <-b.workEntered:
		if call != 1 {
			t.Fatalf("expected first WorkMarks call, got %d", call)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("WorkMarks reconciliation was not started after SetWorkMarks failure")
	}
	if n := b.setCallCount(); n != 1 {
		t.Fatalf("SetWorkMarks was dispatched before WorkMarks reconciliation finished: calls=%d, payloads=%+v", n, b.recordedSetCalls())
	}

	// Queue a fresh edit on manga 1 while reconciliation is still in flight; it must wait until reconciliation finishes.
	a.saveTags(map[int]string{1: vDuringReconcile})
	if n := b.setCallCount(); n != 1 {
		t.Fatalf("edit queued during reconciliation was dispatched prematurely: calls=%d", n)
	}

	// Allow WorkMarks reconciliation to finish.
	close(workGate)
	drainCallback(t, callbacks)

	// After reconciliation:
	// - WorkMarks must not have been restarted by a dirty write bumping m.seq.
	if n := b.workCallCount(); n != 1 {
		t.Fatalf("WorkMarks was unexpectedly restarted: calls=%d", n)
	}

	// Remaining queued writes (manga 2 and the new manga 1 edit) must now flush with their original Previous values intact.
	b.mu.Lock()
	b.setGate = nil
	b.workGate = nil
	b.mu.Unlock()

	for i := 0; i < 2; i++ {
		select {
		case <-b.setEntered:
		case <-time.After(3 * time.Second):
			t.Fatalf("queued write %d did not dispatch after reconciliation", i+1)
		}
		drainCallback(t, callbacks)
	}

	// Drain the trailing WorkMarks triggered after the queue empties.
	select {
	case <-b.workEntered:
		drainCallback(t, callbacks)
	case <-time.After(3 * time.Second):
		t.Fatal("trailing WorkMarks did not run after queue drained")
	}

	calls := b.recordedSetCalls()
	if len(calls) != 3 {
		t.Fatalf("expected 3 SetWorkMarks calls (failed Edit 1 + manga 2 + manga 1), got %d: %+v", len(calls), calls)
	}
	for i, batch := range calls {
		for _, edit := range batch {
			if edit.Previous == v1 {
				t.Fatalf("SetWorkMarks call %d carried dirty Previous %q from failed Edit 1: %+v", i+1, v1, edit)
			}
		}
	}
	if calls[1][0].MangaID != 2 || calls[1][0].Previous != "" || calls[1][0].Value != m2Next {
		t.Fatalf("unrelated manga 2 edit did not preserve original Previous: %+v", calls[1])
	}
	if calls[2][0].MangaID != 1 || calls[2][0].Previous != v0 || calls[2][0].Value != vDuringReconcile {
		t.Fatalf("manga 1 edit queued during reconciliation did not preserve original Previous: %+v", calls[2])
	}
}

// Verify that if WorkMarks reconciliation itself fails terminally,
// the queue clears its paused state, resumes dispatching remaining valid queued writes
// instead of silently discarding them, finishes quit once drained, and allows subsequent manual edits.
func TestShikiPersonalTagsReconcileFailureRecoversAndAllowsRetry(t *testing.T) {
	v0 := marks.SerializeTags(marks.TagEdit{Add: []string{"初始"}})
	v1 := marks.SerializeTags(marks.TagEdit{Add: []string{"初始", "甲"}})
	v2 := marks.SerializeTags(marks.TagEdit{Add: []string{"初始", "甲", "乙"}})
	vRetry := marks.SerializeTags(marks.TagEdit{Add: []string{"初始", "重试"}})
	m2Next := marks.SerializeTags(marks.TagEdit{Add: []string{"作品二"}})

	setGate := make(chan struct{})
	workGate := make(chan struct{})
	b := &gatedTagWorkMarksBackend{
		setGate:     setGate,
		setEntered:  make(chan []backend.WorkMarkEdit, 8),
		workGate:    workGate,
		workEntered: make(chan int, 8),
		setErr: func(call int, _ []backend.WorkMarkEdit) error {
			if call == 1 {
				return errors.New("temporary write error")
			}
			return nil
		},
		workResp: func(call int) (backend.WorkMarkSnapshot, error) {
			if call == 1 {
				return backend.WorkMarkSnapshot{}, errors.New("temporary network outage")
			}
			if call == 2 {
				return backend.WorkMarkSnapshot{
					Values: map[string]string{
						marks.PersonalKey(marks.Tags, 1): v0,
						marks.PersonalKey(marks.Tags, 2): m2Next,
					},
				}, nil
			}
			return backend.WorkMarkSnapshot{
				Values: map[string]string{
					marks.PersonalKey(marks.Tags, 1): vRetry,
					marks.PersonalKey(marks.Tags, 2): m2Next,
				},
			}, nil
		},
	}
	a, callbacks := newPersonalTagTestApp(t, b, map[string]string{
		marks.PersonalKey(marks.Tags, 1): v0,
	})

	a.saveTags(map[int]string{1: v1})
	<-b.setEntered
	a.saveTags(map[int]string{1: v2})
	a.saveTags(map[int]string{2: m2Next})

	// Request quit while writes are queued; it must wait.
	quits := 0
	a.shell.quit = func() { quits++ }
	if a.readyToQuit() {
		t.Fatal("app quit while tag writes were still pending")
	}
	drainCallback(t, callbacks) // settleQuit, which only starts the deadline here.
	if quits != 0 {
		t.Fatal("app quit while tag writes were still pending")
	}

	// Fail Edit 1 -> starts WorkMarks reconciliation while paused.
	close(setGate)
	drainCallback(t, callbacks)
	<-b.workEntered
	if b.setCallCount() != 1 {
		t.Fatalf("unexpected second SetWorkMarks before reconciliation finished: %d", b.setCallCount())
	}

	// Fail WorkMarks reconciliation terminally -> pause must clear and resume dispatching valid queued writes (manga 2).
	b.mu.Lock()
	b.setGate = nil
	b.workGate = nil
	b.mu.Unlock()
	close(workGate)
	drainCallback(t, callbacks)
	if a.tagReconciling {
		t.Fatal("tagReconciling was not cleared after reconciliation failure")
	}
	select {
	case got := <-b.setEntered:
		if len(got) != 1 || got[0].MangaID != 2 || got[0].Previous != "" || got[0].Value != m2Next {
			t.Fatalf("unexpected resumed manga 2 write after reconciliation failure: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("unrelated manga 2 write did not resume after reconciliation failure")
	}
	drainCallback(t, callbacks)
	// Drain trailing WorkMarks triggered after manga 2 write succeeded.
	<-b.workEntered
	drainCallback(t, callbacks)
	if len(a.tagQueue) != 0 || a.tagBusy {
		t.Fatalf("expected queue drained and idle after resumed write completed; busy=%v len=%d", a.tagBusy, len(a.tagQueue))
	}
	if quits != 1 {
		t.Fatalf("expected quit to finish after resumed queue drained; quits=%d", quits)
	}

	// Subsequent manual edit must not stay stuck behind the old failed reconciliation.
	a.quitting = quitRunning
	a.saveTags(map[int]string{1: vRetry})
	select {
	case got := <-b.setEntered:
		if len(got) != 1 || got[0].Previous != v0 || got[0].Value != vRetry {
			t.Fatalf("unexpected manual retry payload: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("manual retry edit was stuck after failed reconciliation")
	}
	drainCallback(t, callbacks)
	<-b.workEntered
	drainCallback(t, callbacks)
}

// Verify that resetSession clears the reconciling pause state so a fresh session is never stuck.
func TestShikiPersonalTagsReconcileClearedOnResetSession(t *testing.T) {
	v0 := marks.SerializeTags(marks.TagEdit{Add: []string{"初始"}})
	v1 := marks.SerializeTags(marks.TagEdit{Add: []string{"初始", "甲"}})
	vFresh := marks.SerializeTags(marks.TagEdit{Add: []string{"新账号"}})

	setGate := make(chan struct{})
	workGate := make(chan struct{})
	b := &gatedTagWorkMarksBackend{
		setGate:     setGate,
		setEntered:  make(chan []backend.WorkMarkEdit, 8),
		workGate:    workGate,
		workEntered: make(chan int, 8),
		setErr: func(call int, _ []backend.WorkMarkEdit) error {
			if call == 1 {
				return errors.New("409 conflict")
			}
			return nil
		},
	}
	a, callbacks := newPersonalTagTestApp(t, b, map[string]string{
		marks.PersonalKey(marks.Tags, 1): v0,
	})

	a.saveTags(map[int]string{1: v1})
	<-b.setEntered
	close(setGate)
	drainCallback(t, callbacks)
	<-b.workEntered

	// Simulate account switch / reconnect while reconciliation is still in flight.
	a.resetSession()
	close(workGate)
	// Drain the stale WorkMarks callback (ignored because a.gen incremented).
	drainCallback(t, callbacks)

	// Re-establish a new session and verify tag writes dispatch immediately.
	b.mu.Lock()
	b.setGate = nil
	b.workGate = nil
	b.mu.Unlock()
	a.conn = b
	user := 2
	a.marks.user = &user
	a.marks.loads = map[string]*markLoad{marks.Tags: {ok: true}}
	a.marks.personal.ready = true
	a.marks.values = make(map[string]string)

	a.saveTags(map[int]string{1: vFresh})
	select {
	case got := <-b.setEntered:
		if len(got) != 1 || got[0].Value != vFresh {
			t.Fatalf("unexpected edit in fresh session: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fresh session tag write was blocked by stale reconciliation state")
	}
	drainCallback(t, callbacks)
	<-b.workEntered
	drainCallback(t, callbacks)
}

// End-to-end verification against in-process Shiki server:
// 1. Remote conflict: Edit 1 fails with 409, Edit 2 does NOT trigger cascading 409, state reconciles to remote value.
// 2. Transient network error: Edit 1 fails transiently, Edit 2 does NOT trigger cascading 409, manual retry succeeds.
// 3. Unrelated work queued behind failing Edit 1 still commits after reconciliation with fresh snapshot.
func TestShikiPersonalTagsReconcileInProcessShiki(t *testing.T) {
	ctx := t.Context()
	server := shikitest.Start(t)
	admin := server.Admin()
	seed := shikiBook()
	seed.Manga = append(seed.Manga,
		shikitest.Manga{Source: 4242, URL: "/m/second", Title: "云海", Favorite: true})
	server.Import(admin, seed)
	lib, err := admin.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]int)
	for _, book := range lib.Entries {
		ids[book.Manga.Title] = int(book.Manga.ID)
	}
	id1, id2 := ids["星海"], ids["云海"]

	// 1. Remote conflict + unrelated manga 2 queued behind failing Edit 1.
	t.Run("remote_conflict_and_unrelated_recovery", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		var mu sync.Mutex
		var putStatuses []int
		front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut && r.URL.Path == "/api/v1/work-marks" {
				rec := httptest.NewRecorder()
				server.Shiki.Handler().ServeHTTP(rec, r)
				mu.Lock()
				putStatuses = append(putStatuses, rec.Code)
				mu.Unlock()
				for k, vs := range rec.Header() {
					w.Header()[k] = vs
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write(rec.Body.Bytes())
				return
			}
			server.Shiki.Handler().ServeHTTP(w, r)
		})))
		t.Cleanup(func() {
			server.Shiki.CloseStreams()
			front.Close()
		})
		h.url = front.URL
		h.connect()
		h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
		h.until("personal tags ready", func() bool { return h.a.personalMarksActive() && h.a.marksReady(marks.Tags) })

		remoteVal := marks.SerializeTags(marks.TagEdit{Add: []string{"远端"}})
		if err := admin.SetWorkMarks(ctx, []api.WorkMarkEdit{{MangaID: int64(id1), Feature: marks.Tags, Value: remoteVal}}); err != nil {
			t.Fatal(err)
		}

		// Local client still thinks id1 has empty tags; queue Edit 1, Edit 2 (same id1), and Edit 3 (unrelated id2).
		h.a.saveTags(map[int]string{id1: marks.SerializeTags(marks.TagEdit{Add: []string{"本地一"}})})
		h.a.saveTags(map[int]string{id1: marks.SerializeTags(marks.TagEdit{Add: []string{"本地一", "本地二"}})})
		m2Val := marks.SerializeTags(marks.TagEdit{Add: []string{"云海标签"}})
		h.a.saveTags(map[int]string{id2: m2Val})

		h.until("reconciled and unrelated write committed", func() bool {
			return !h.a.tagBusy && len(h.a.tagQueue) == 0 && !h.a.marks.personal.busy &&
				slices.Equal(h.a.tagEdit(id1).Add, []string{"远端"}) &&
				slices.Equal(h.a.tagEdit(id2).Add, []string{"云海标签"})
		})
		mu.Lock()
		gotStatuses := slices.Clone(putStatuses)
		mu.Unlock()
		if !slices.Equal(gotStatuses, []int{http.StatusConflict, http.StatusNoContent}) {
			t.Fatalf("expected PUT /api/v1/work-marks statuses [409 204] (no cascading 409 from Edit 2), got %v", gotStatuses)
		}
		snap, err := admin.WorkMarks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := snap.Values[marks.PersonalKey(marks.Tags, id2)]; got != m2Val {
			t.Fatalf("unrelated manga 2 tag not persisted on server: got %q, want %q", got, m2Val)
		}
	})

	// 2. Transient network failure without remote conflict: no cascading 409, manual retry succeeds.
	t.Run("transient_network_failure_no_cascade", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		var failSet atomic.Bool
		var mu sync.Mutex
		var putStatuses []int
		front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut && r.URL.Path == "/api/v1/work-marks" {
				if failSet.CompareAndSwap(true, false) {
					mu.Lock()
					putStatuses = append(putStatuses, http.StatusServiceUnavailable)
					mu.Unlock()
					http.Error(w, "temporary outage", http.StatusServiceUnavailable)
					return
				}
				rec := httptest.NewRecorder()
				server.Shiki.Handler().ServeHTTP(rec, r)
				mu.Lock()
				putStatuses = append(putStatuses, rec.Code)
				mu.Unlock()
				for k, vs := range rec.Header() {
					w.Header()[k] = vs
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write(rec.Body.Bytes())
				return
			}
			server.Shiki.Handler().ServeHTTP(w, r)
		})))
		t.Cleanup(func() {
			server.Shiki.CloseStreams()
			front.Close()
		})
		h.url = front.URL
		h.connect()
		h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
		h.until("personal tags ready", func() bool { return h.a.personalMarksActive() && h.a.marksReady(marks.Tags) })

		failSet.Store(true)
		h.a.saveTags(map[int]string{id1: marks.SerializeTags(marks.TagEdit{Add: []string{"瞬断一"}})})
		h.a.saveTags(map[int]string{id1: marks.SerializeTags(marks.TagEdit{Add: []string{"瞬断一", "瞬断二"}})})

		h.until("reconciled after transient failure", func() bool {
			return !h.a.tagBusy && len(h.a.tagQueue) == 0 && !h.a.marks.personal.busy && h.failures() >= 1
		})
		mu.Lock()
		gotBeforeRetry := slices.Clone(putStatuses)
		mu.Unlock()
		if !slices.Equal(gotBeforeRetry, []int{http.StatusServiceUnavailable}) {
			t.Fatalf("expected only single 503 PUT /api/v1/work-marks (no cascading 409 from Edit 2), got %v", gotBeforeRetry)
		}

		// Manual retry after reconciliation must succeed cleanly.
		retryVal := marks.SerializeTags(marks.TagEdit{Add: []string{"远端", "重试成功"}})
		h.a.saveTags(map[int]string{id1: retryVal})
		h.until("manual retry committed", func() bool {
			return !h.a.tagBusy && len(h.a.tagQueue) == 0 && !h.a.marks.personal.busy &&
				slices.Equal(h.a.tagEdit(id1).Add, []string{"远端", "重试成功"})
		})
		mu.Lock()
		gotAfterRetry := slices.Clone(putStatuses)
		mu.Unlock()
		if !slices.Equal(gotAfterRetry, []int{http.StatusServiceUnavailable, http.StatusNoContent}) {
			t.Fatalf("expected manual retry PUT /api/v1/work-marks to succeed with 204, got %v", gotAfterRetry)
		}
	})

	// 3. Another device updates unrelated work ("云海") while client fails on "星海" with 503:
	// queued edit on "云海" must keep its original Previous and receive 409 rather than overwriting the remote edit.
	t.Run("remote_conflict_on_unrelated_work_not_overwritten", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		var failFirst atomic.Bool
		var mu sync.Mutex
		var putStatuses []int
		front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut && r.URL.Path == "/api/v1/work-marks" {
				if failFirst.CompareAndSwap(true, false) {
					mu.Lock()
					putStatuses = append(putStatuses, http.StatusServiceUnavailable)
					mu.Unlock()
					http.Error(w, "temporary outage", http.StatusServiceUnavailable)
					return
				}
				rec := httptest.NewRecorder()
				server.Shiki.Handler().ServeHTTP(rec, r)
				mu.Lock()
				putStatuses = append(putStatuses, rec.Code)
				mu.Unlock()
				for k, vs := range rec.Header() {
					w.Header()[k] = vs
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write(rec.Body.Bytes())
				return
			}
			server.Shiki.Handler().ServeHTTP(w, r)
		})))
		t.Cleanup(func() {
			server.Shiki.CloseStreams()
			front.Close()
		})
		h.url = front.URL
		h.connect()
		h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
		h.until("personal tags ready", func() bool { return h.a.personalMarksActive() && h.a.marksReady(marks.Tags) })

		snapBefore, err := admin.WorkMarks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		remoteOtherVal := marks.SerializeTags(marks.TagEdit{Add: []string{"别处改的"}})
		if err := admin.SetWorkMarks(ctx, []api.WorkMarkEdit{{
			MangaID:  int64(id2),
			Feature:  marks.Tags,
			Previous: snapBefore.Values[marks.PersonalKey(marks.Tags, id2)],
			Value:    remoteOtherVal,
		}}); err != nil {
			t.Fatal(err)
		}

		failFirst.Store(true)
		h.a.saveTags(map[int]string{id1: marks.SerializeTags(marks.TagEdit{Add: []string{"星海瞬断"}})})
		h.a.saveTags(map[int]string{id2: marks.SerializeTags(marks.TagEdit{Add: []string{"本地"}})})

		h.until("reconciled with remote edit preserved", func() bool {
			return !h.a.tagBusy && !h.a.tagReconciling && len(h.a.tagQueue) == 0 && !h.a.marks.personal.busy &&
				slices.Equal(h.a.tagEdit(id2).Add, []string{"别处改的"})
		})
		mu.Lock()
		gotStatuses := slices.Clone(putStatuses)
		mu.Unlock()
		if !slices.Equal(gotStatuses, []int{http.StatusServiceUnavailable, http.StatusConflict}) {
			t.Fatalf("expected PUT /api/v1/work-marks statuses [503 409] (must not overwrite remote edit), got %v", gotStatuses)
		}
		snapAfter, err := admin.WorkMarks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := snapAfter.Values[marks.PersonalKey(marks.Tags, id2)]; got != remoteOtherVal {
			t.Fatalf("server tag on manga 2 was overwritten: got %q, want %q", got, remoteOtherVal)
		}
	})
}

// Verify high-risk edge cases:
//  1. Multi-manga work group: failure on member 1 drops dirty queued edit on member 2 of the same work,
//     while standalone manga regrouped into another work before dispatch are dropped with errShelfWorkChanged.
//  2. Coalescing with an already in-flight WorkMarks: tagReconciling stays paused across the stale first
//     response and only resumes after the follow-up WorkMarks completes.
//  3. Downgrade via ErrNotSupported during reconciliation clears tagReconciling and resumes queued writes.
func TestShikiPersonalTagsReconcileEdgeCases(t *testing.T) {
	t.Run("work_group_prune_and_regrouped_work_fails", func(t *testing.T) {
		w10Init := marks.SerializeTags(marks.TagEdit{Add: []string{"组初始"}})
		w10Edit1 := marks.SerializeTags(marks.TagEdit{Add: []string{"组初始", "一"}})
		w10Edit2 := marks.SerializeTags(marks.TagEdit{Add: []string{"组初始", "一", "二"}})
		w20Remote := marks.SerializeTags(marks.TagEdit{Add: []string{"合集远端"}})
		m3Edit1 := marks.SerializeTags(marks.TagEdit{Add: []string{"独立一"}})
		m3Edit2 := marks.SerializeTags(marks.TagEdit{Add: []string{"独立二"}})

		setGate := make(chan struct{})
		workGate := make(chan struct{})
		b := &gatedTagWorkMarksBackend{
			setGate:     setGate,
			setEntered:  make(chan []backend.WorkMarkEdit, 8),
			workGate:    workGate,
			workEntered: make(chan int, 8),
			setErr: func(call int, _ []backend.WorkMarkEdit) error {
				if call == 1 {
					return errors.New("409 conflict")
				}
				return nil
			},
			workResp: func(_ int) (backend.WorkMarkSnapshot, error) {
				return backend.WorkMarkSnapshot{
					Groups: []backend.WorkMarkGroup{
						{Work: backend.Work{ID: 10, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}, Values: map[string]string{marks.Tags: w10Init}},
						{Work: backend.Work{ID: 20, PrimaryMangaID: 3, MangaIDs: []int{3, 4}}, Values: map[string]string{marks.Tags: w20Remote}},
					},
				}, nil
			},
		}
		g10 := backend.WorkMarkGroup{
			Work:   backend.Work{ID: 10, PrimaryMangaID: 1, MangaIDs: []int{1, 2}},
			Values: map[string]string{marks.Tags: w10Init},
		}
		a, callbacks := newPersonalTagTestApp(t, b, nil, g10)

		// Edit 1 on member 1 of Work 10, Edit 2 on member 2 of the SAME Work 10 (must be dropped on Edit 1 failure),
		// and two queued edits on manga 3 & 4 (initially standalone, newly merged into Work 20 on server).
		a.saveTags(map[int]string{1: w10Edit1})
		<-b.setEntered
		a.saveTags(map[int]string{2: w10Edit2})
		a.saveTags(map[int]string{3: m3Edit1})
		a.saveTags(map[int]string{4: m3Edit2})

		close(setGate)
		drainCallback(t, callbacks)
		<-b.workEntered
		if !a.tagReconciling || a.tagBusy {
			t.Fatalf("expected paused reconciling state; busy=%v reconciling=%v", a.tagBusy, a.tagReconciling)
		}

		// Complete WorkMarks reconciliation; manga 3 and 4 moved into Work 20 so their queued edits must fail and not be sent.
		b.mu.Lock()
		b.setGate = nil
		b.workGate = nil
		b.mu.Unlock()
		close(workGate)
		drainCallback(t, callbacks)

		if a.tagReconciling || a.tagBusy || len(a.tagQueue) != 0 {
			t.Fatalf("expected queue empty and idle after regrouped edits failed; reconciling=%v busy=%v len=%d", a.tagReconciling, a.tagBusy, len(a.tagQueue))
		}
		calls := b.recordedSetCalls()
		if len(calls) != 1 {
			t.Fatalf("expected only the initial failed SetWorkMarks call (regrouped edits must not be sent), got %d: %+v", len(calls), calls)
		}
		wantErr := a.messages().LibrarySaveTagsFailed(errorDetail(a.messages(), errShelfWorkChanged))
		if !slices.ContainsFunc(a.toasts, func(toast ui.Toast) bool {
			return toast.Type == toastError && toast.Title == wantErr
		}) {
			t.Fatalf("expected work-changed tag save error toast %q, got %+v", wantErr, a.toasts)
		}
		if !slices.Equal(a.tagEdit(3).Add, []string{"合集远端"}) || !slices.Equal(a.tagEdit(4).Add, []string{"合集远端"}) {
			t.Fatalf("expected local tags for regrouped manga 3 & 4 to show remote Work 20 tags, got m3=%v m4=%v", a.tagEdit(3).Add, a.tagEdit(4).Add)
		}
	})

	t.Run("coalesces_with_inflight_workmarks_without_early_resume", func(t *testing.T) {
		v0 := marks.SerializeTags(marks.TagEdit{Add: []string{"初始"}})
		v1 := marks.SerializeTags(marks.TagEdit{Add: []string{"甲"}})
		m2Remote := marks.SerializeTags(marks.TagEdit{Add: []string{"远端二"}})
		m2Next := marks.SerializeTags(marks.TagEdit{Add: []string{"本地二"}})

		setGate := make(chan struct{})
		workGate1 := make(chan struct{})
		workGate2 := make(chan struct{})
		b := &gatedTagWorkMarksBackend{
			setGate:     setGate,
			setEntered:  make(chan []backend.WorkMarkEdit, 8),
			workGate:    workGate1,
			workEntered: make(chan int, 8),
			setErr: func(call int, _ []backend.WorkMarkEdit) error {
				if call == 1 {
					return errors.New("409 conflict")
				}
				return nil
			},
			workResp: func(_ int) (backend.WorkMarkSnapshot, error) {
				return backend.WorkMarkSnapshot{
					Values: map[string]string{
						marks.PersonalKey(marks.Tags, 1): v0,
						marks.PersonalKey(marks.Tags, 2): m2Remote,
					},
				}, nil
			},
		}
		a, callbacks := newPersonalTagTestApp(t, b, map[string]string{
			marks.PersonalKey(marks.Tags, 1): v0,
		})

		// Start an unrelated WorkMarks refresh before Edit 1 fails.
		a.loadPersonalMarks()
		if call := <-b.workEntered; call != 1 {
			t.Fatalf("expected initial WorkMarks call 1, got %d", call)
		}

		a.saveTags(map[int]string{1: v1})
		<-b.setEntered
		a.saveTags(map[int]string{2: m2Next})

		// Fail Edit 1 while WorkMarks #1 is still in flight -> sets p.again=true and tagReconciling=true.
		close(setGate)
		drainCallback(t, callbacks)
		if !a.tagReconciling || !a.marks.personal.again {
			t.Fatalf("expected tagReconciling=true and personal.again=true; got reconciling=%v again=%v", a.tagReconciling, a.marks.personal.again)
		}

		// Finish stale WorkMarks #1 -> must immediately start WorkMarks #2 and NOT resume tagQueue yet.
		b.mu.Lock()
		b.workGate = workGate2
		b.mu.Unlock()
		close(workGate1)
		drainCallback(t, callbacks)
		if call := <-b.workEntered; call != 2 {
			t.Fatalf("expected coalesced WorkMarks call 2, got %d", call)
		}
		if !a.tagReconciling || a.tagBusy || b.setCallCount() != 1 {
			t.Fatalf("tagQueue resumed prematurely after stale WorkMarks #1: reconciling=%v busy=%v setCalls=%d", a.tagReconciling, a.tagBusy, b.setCallCount())
		}

		// Finish fresh WorkMarks #2 -> now tagReconciling clears and manga 2 flushes with original Previous.
		b.mu.Lock()
		b.setGate = nil
		b.workGate = nil
		b.mu.Unlock()
		close(workGate2)
		drainCallback(t, callbacks)
		if a.tagReconciling {
			t.Fatal("tagReconciling was not cleared after final WorkMarks completed")
		}
		<-b.setEntered
		drainCallback(t, callbacks)
		<-b.workEntered
		drainCallback(t, callbacks)

		calls := b.recordedSetCalls()
		if len(calls) != 2 || calls[1][0].MangaID != 2 || calls[1][0].Previous != "" || calls[1][0].Value != m2Next {
			t.Fatalf("expected manga 2 write with original Previous after coalesced reconciliation, got %+v", calls)
		}
	})

	t.Run("err_not_supported_downgrade_resumes_queue", func(t *testing.T) {
		v0 := marks.SerializeTags(marks.TagEdit{Add: []string{"初始"}})
		v1 := marks.SerializeTags(marks.TagEdit{Add: []string{"甲"}})
		m2Next := marks.SerializeTags(marks.TagEdit{Add: []string{"作品二"}})

		setGate := make(chan struct{})
		workGate := make(chan struct{})
		b := &gatedTagWorkMarksBackend{
			setGate:     setGate,
			setEntered:  make(chan []backend.WorkMarkEdit, 8),
			workGate:    workGate,
			workEntered: make(chan int, 8),
			setErr: func(call int, _ []backend.WorkMarkEdit) error {
				if call == 1 {
					return errors.New("409 conflict")
				}
				return backend.ErrNotSupported
			},
			workResp: func(int) (backend.WorkMarkSnapshot, error) {
				return backend.WorkMarkSnapshot{}, backend.ErrNotSupported
			},
		}
		a, callbacks := newPersonalTagTestApp(t, b, map[string]string{
			marks.PersonalKey(marks.Tags, 1): v0,
		})

		a.saveTags(map[int]string{1: v1})
		<-b.setEntered
		a.saveTags(map[int]string{2: m2Next})

		quits := 0
		a.shell.quit = func() { quits++ }
		if a.readyToQuit() {
			t.Fatal("app quit while tag writes were pending")
		}
		drainCallback(t, callbacks) // settleQuit, which only starts the deadline here.

		close(setGate)
		drainCallback(t, callbacks)
		<-b.workEntered

		b.mu.Lock()
		b.setGate = nil
		b.workGate = nil
		b.mu.Unlock()
		close(workGate)
		drainCallback(t, callbacks)

		// Queued manga 2 edit must resume instead of being silently dropped; when SetWorkMarks returns ErrNotSupported,
		// it fails visibly, drains the queue, and unblocks quit.
		select {
		case got := <-b.setEntered:
			if len(got) != 1 || got[0].MangaID != 2 || got[0].Previous != "" || got[0].Value != m2Next {
				t.Fatalf("unexpected resumed manga 2 write on downgrade: %+v", got)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("manga 2 write did not resume after ErrNotSupported downgrade")
		}
		// Drain callbacks from both loadLibraryMarks(false) and the resumed SetWorkMarks.
		for a.tagBusy || len(a.tagQueue) > 0 {
			drainCallback(t, callbacks)
		}

		if a.tagReconciling || a.tagBusy || len(a.tagQueue) != 0 || !a.marks.personal.legacy {
			t.Fatalf("expected downgrade to finish draining queue and mark legacy; reconciling=%v busy=%v len=%d legacy=%v",
				a.tagReconciling, a.tagBusy, len(a.tagQueue), a.marks.personal.legacy)
		}
		if quits != 1 {
			t.Fatalf("expected quit to finish after resumed queue drained; quits=%d", quits)
		}
	})
}

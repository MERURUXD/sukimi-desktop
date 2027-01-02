package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

// Shelf writes are optimistic. shelfWrites owns what the user last asked for,
// per shelf and work, and the stores (library, marks, smart shelves) own what
// the server confirmed. An entry goes through these phases:
//
//	queued  -> sending   its lane is free and the store accepts writes
//	sending -> settled   the server accepted it; the store has yet to reload
//	sending -> queued    the user changed their mind meanwhile
//	sending -> (gone)    it failed, or the store is already up to date
//	settled -> (gone)    the store reloaded
//	settled -> queued    the user changed their mind
//
// These rules hold throughout:
//   - An entry is what onShelf shows, so a reload never flips it back early.
//   - Each entry has at most one request outstanding; the last request sent
//     carries the last thing the user asked for.
//   - A failure undoes only its own batch, and is reported only if the user
//     still wants what failed.
//   - Reads sent before a write finished never settle that write.
//   - A queued entry is for the work the user saw. If that manga moves to another
//     work first, the entry fails instead of changing the other work.
//   - Entries of a manga being migrated wait for the outcome, and follow it to the
//     new entry once the old one has left the library.
//   - A session reset drops every entry, and later discards its callbacks.

var (
	errShelfNotReady     = errors.New("shelf state is not loaded yet")
	errShelfNeedsLibrary = errors.New("manga must be in the library to join this shelf")
	errShelfWorkChanged  = errors.New("manga was grouped differently before its shelf change was sent")
)

type shelfWriteKey struct {
	shelf shelfKey
	ref   workMarkRef
}

type shelfWritePhase uint8

const (
	shelfQueued shelfWritePhase = iota
	shelfSending
	shelfSettled
)

// shelfBatch groups the entries of one user action, which share a request.
type shelfBatch struct {
	seq    uint64
	done   func(error) // Runs with nil once all of it is saved, or with the error of each request that failed.
	open   int         // Entries without a result yet.
	broken bool        // Part of it failed, or was replaced by a later action.
}

type shelfWrite struct {
	id    int // The manga the user acted on.
	want  bool
	add   bool   // Add the manga to the library in the same request.
	prior string // The mark removed by this entry, so putting it back keeps its time.
	phase shelfWritePhase
	batch *shelfBatch

	// wrote records a finished write its stores do not all show yet, and sent and
	// sentAdd what the last request asked for. unsure means a failed write may
	// still have reached the server. unseen is the stores yet to reload.
	wrote, sent, sentAdd, unsure bool
	unseen                       shelfStores
}

// shelfLane separates writes by store: requests to one store run in order, and
// a slow one does not hold up the others.
type shelfLane uint8

const (
	shelfLaneMarks shelfLane = iota
	shelfLaneLibrary
	shelfLaneSmart
	shelfLanes
)

// shelfStores is a set of the stores that show memberships.
type shelfStores uint8

const (
	shelfStoreMarks shelfStores = 1 << iota
	shelfStoreLibrary
	shelfStoreSmart
)

// shelfStoresOf returns the stores that show an entry. A favorite added to the
// library on the way needs both: its shelf lists only library titles.
func shelfStoresOf(kind shelfKind, add bool) shelfStores {
	var out shelfStores
	switch {
	case kind == shelfSmart:
		out = shelfStoreSmart
	case kind.markFeature() != "":
		out = shelfStoreMarks
	default:
		out = shelfStoreLibrary
	}
	if add {
		out |= shelfStoreLibrary
	}
	return out
}

type shelfWrites struct {
	entries map[shelfWriteKey]*shelfWrite
	rev     uint64 // Moves with every change to what the entries show.
	seq     uint64
	busy    [shelfLanes]bool
	saved   []*shelfBatch // Complete batches whose callbacks are due.
	chores  []shelfChore
	moves   []shelfMove // Migrations that replaced an entry, in order.
}

// shelfMove records that a migration replaced one manga with another.
type shelfMove struct{ from, to int }

// shelfChore is library work that follows the entries of some manga, such as
// creating a shelf or taking back an addition. It runs in the library lane.
type shelfChore struct {
	ids []int
	run func()
}

// unsent reports whether quitting now would lose a change.
func (q *shelfWrites) unsent() bool {
	if len(q.chores) > 0 || slices.Contains(q.busy[:], true) {
		return true
	}
	for _, w := range q.entries {
		if w.phase != shelfSettled {
			return true
		}
	}
	return false
}

// awaitingLibrary reports whether a finished write still needs a library load.
func (q *shelfWrites) awaitingLibrary() bool {
	for _, w := range q.entries {
		if w.phase == shelfSettled && w.unseen&shelfStoreLibrary != 0 {
			return true
		}
	}
	return false
}

func (w *shelfWrite) lane(kind shelfKind) shelfLane {
	switch {
	case kind == shelfSmart:
		return shelfLaneSmart
	case kind.markFeature() != "" && !w.add:
		return shelfLaneMarks
	}
	return shelfLaneLibrary
}

// putOnShelf adds ids to a shelf or takes them off it. The change shows at once
// and is sent when possible. done, which may be nil, runs with nil once the
// server has all of it, and with the error for every part that is undone. It does
// not run for what a later action replaced.
//
// Shelves that need library members return errShelfNeedsLibrary for others,
// changing nothing, unless addToLibrary allows adding them on the way. Servers
// without work-level edits cannot do both in one request and always refuse.
func (a *app) putOnShelf(key shelfKey, ids []int, on, addToLibrary bool, done func(error)) error {
	return a.putBackOnShelf(key, ids, nil, on, addToLibrary, done)
}

// putBackOnShelf is putOnShelf for undoing a removal that already reached the
// server. priors holds the marks it removed, by the manga the user acted on.
func (a *app) putBackOnShelf(key shelfKey, ids []int, priors map[int]string, on, addToLibrary bool, done func(error)) error {
	b, ok := a.bookshelf(key)
	switch {
	case a.conn == nil:
		return backend.ErrNotSupported
	case !a.shelfDefs.loaded:
		return errShelfNotReady
	case !ok:
		return backend.ErrNotFound
	case key.kind.markFeature() != "" && !a.shelfMarksLoaded(key.kind.markFeature()),
		key.kind.markFeature() == "" && a.libraryStale:
		return errShelfNotReady
	}
	canAdd := addToLibrary && key.kind != shelfSmart && len(b.categories) > 0 && a.workEditor != nil
	if on && b.needsLibrary() && !canAdd &&
		slices.ContainsFunc(ids, func(id int) bool { return !a.inLibraryFor(b, id) }) {
		return errShelfNeedsLibrary
	}
	q := &a.shelfWrites
	if q.entries == nil {
		q.entries = make(map[shelfWriteKey]*shelfWrite)
	}
	q.seq++
	q.rev++
	batch := &shelfBatch{seq: q.seq, done: done, open: 1} // Held open until every entry is in.
	for _, id := range ids {
		inLibrary := a.inLibraryFor(b, id)
		k := shelfWriteKey{key, a.shelfRef(b, id)}
		w := q.entries[k]
		if w == nil {
			if !on && b.needsLibrary() && !inLibrary {
				continue
			}
			w = &shelfWrite{}
			if feature := key.kind.markFeature(); feature != "" {
				w.prior = cmp.Or(a.personalMarkValue(feature, id), priors[id])
			}
			q.entries[k] = w
		}
		if w.batch != batch {
			if w.batch != nil {
				w.batch.broken = true
			}
			batch.open++
		}
		w.id, w.want, w.batch = id, on, batch
		w.add = on && b.needsLibrary() && !inLibrary
		if w.phase == shelfSending {
			continue
		}
		w.phase = shelfQueued
		a.settleShelfWrite(b, k)
	}
	q.close(batch)
	a.runShelfWrites()
	return nil
}

// close counts one entry of b as saved.
func (q *shelfWrites) close(b *shelfBatch) {
	if b.open--; b.open == 0 && !b.broken && b.done != nil {
		q.saved = append(q.saved, b)
	}
}

// reportSavedShelves runs the callbacks of complete batches, which may start
// new writes, so it must not run while entries are being changed.
func (a *app) reportSavedShelves() {
	saved := a.shelfWrites.saved
	a.shelfWrites.saved = nil
	for _, b := range saved {
		b.done(nil)
	}
}

// failShelves reports an error to each batch it broke, in the order the user acted.
func failShelves(broken []*shelfBatch, err error) {
	slices.SortFunc(broken, func(x, y *shelfBatch) int { return cmp.Compare(x.seq, y.seq) })
	for _, b := range broken {
		b.broken = true
	}
	for _, b := range broken {
		if b.done != nil {
			b.done(err)
		}
	}
}

// shelfMarksLoaded is looser than marksReady: grouped edits make marks unready
// until they reload, during which changes can already be queued.
func (a *app) shelfMarksLoaded(feature string) bool {
	l := a.marks.loads[feature]
	return a.marks.user != nil && l != nil && l.ok
}

// settleShelfWrite retires a queued entry whose goal the server already
// matches, such as two taps that cancel out.
func (a *app) settleShelfWrite(b bookshelf, k shelfWriteKey) bool {
	w := a.shelfWrites.entries[k]
	switch {
	case w.unsure, a.migrationOwns(w.id): // A migration is changing what the server has.
		return false
	case w.wrote:
		if w.sent == w.want && (w.sentAdd || !w.add) {
			w.phase = shelfSettled
			a.shelfWrites.close(w.batch)
			return true
		}
		return false
	case a.shelfConfirmed(b, w.id) == triOf(w.want):
		delete(a.shelfWrites.entries, k)
		a.shelfWrites.close(w.batch)
		return true
	}
	return false
}

// kickShelfWrites retries blocked writes once the current callback is done. A
// caller that just released a lock may be about to take it again.
func (a *app) kickShelfWrites() {
	if len(a.shelfWrites.entries)+len(a.shelfWrites.chores) > 0 {
		a.later(func() func() { return a.runShelfWrites })
	}
}

func (a *app) runShelfWrites() {
	a.recheckShelfTargets()
	for lane := range shelfLanes {
		for a.conn != nil && !a.shelfWrites.busy[lane] && a.sendShelfWrite(lane) {
		}
	}
	a.runShelfChore()
	a.reportSavedShelves()
}

// addShelfChore runs a chore once the entries of ids have been sent and the
// library lane is free.
func (a *app) addShelfChore(ids []int, run func()) {
	a.shelfWrites.chores = append(a.shelfWrites.chores, shelfChore{ids, run})
	a.runShelfWrites()
}

func (a *app) runShelfChore() {
	q := &a.shelfWrites
	if len(q.chores) == 0 || a.conn == nil || q.busy[shelfLaneLibrary] || a.libraryWriting || a.libraryStale {
		return
	}
	next := q.chores[0]
	for _, w := range q.entries {
		if w.phase != shelfSettled && slices.Contains(next.ids, w.id) {
			return
		}
	}
	q.chores = slices.Delete(q.chores, 0, 1)
	next.run()
}

// recheckShelfTargets compares queued entries with the library and works as
// they are now, which a reload may have changed since the user acted.
func (a *app) recheckShelfTargets() {
	q := &a.shelfWrites
	var moved []*shelfBatch
	for k, w := range q.entries {
		if w.phase != shelfQueued {
			continue
		}
		b, ok := a.bookshelf(k.shelf)
		switch {
		case !ok: // Reported when it is sent.
		case a.shelfRef(b, w.id) != k.ref:
			delete(q.entries, k)
			if !slices.Contains(moved, w.batch) {
				moved = append(moved, w.batch)
			}
		case a.inLibraryFor(b, w.id):
			w.add = false
		}
	}
	if len(moved) == 0 {
		return
	}
	q.rev++
	failShelves(moved, errShelfWorkChanged)
	a.settleQuit()
}

// moveShelfWrites hands the queued entries of a migrated manga to the entry that
// replaced it. The stores must already show what the migration copied.
func (a *app) moveShelfWrites(from, to int) {
	q := &a.shelfWrites
	q.moves = append(q.moves, shelfMove{from, to})
	var moved []shelfWriteKey
	for k, w := range q.entries {
		if w.id == from && w.phase == shelfQueued {
			moved = append(moved, k)
		}
	}
	for _, k := range moved {
		b, ok := a.bookshelf(k.shelf)
		if !ok {
			continue // Reported when it is sent.
		}
		w := q.entries[k]
		delete(q.entries, k)
		k.ref = a.shelfRef(b, to)
		if d := q.entries[k]; d != nil { // The user changed the new entry too. The last action wins.
			if d.batch == w.batch { // One action on both entries, which d now covers.
				q.close(w.batch)
				continue
			}
			if d.batch.seq > w.batch.seq {
				w.batch.broken = true
				continue
			}
			d.batch.broken = true
			d.want, d.batch = w.want, w.batch
			w = d
		} else {
			w = &shelfWrite{want: w.want, prior: w.prior, batch: w.batch}
			q.entries[k] = w
			if feature := k.shelf.kind.markFeature(); feature != "" {
				w.prior = cmp.Or(a.personalMarkValue(feature, to), w.prior)
			}
		}
		w.id = to
		if w.phase != shelfSending {
			w.phase = shelfQueued
		}
		w.add = w.want && b.needsLibrary() && !a.inLibraryFor(b, to)
	}
	// Shiki copies work marks and smart shelf overrides itself, so what is known of the new entry is out of date.
	for k, w := range q.entries {
		switch {
		case w.id != to || w.phase != shelfQueued:
		case k.shelf.kind == shelfSmart:
			w.unsure = true
			if a.smartShelves != nil {
				a.smartShelves.stale = true
			}
		case k.shelf.kind.markFeature() != "" && a.personalMarksActive():
			w.unsure, w.unseen = true, shelfStoreMarks
		}
	}
	q.rev++
}

// shelfWriteBlocked reports whether the store behind an entry cannot take a
// write now. Whatever clears the condition calls kickShelfWrites.
func (a *app) shelfWriteBlocked(kind shelfKind, w *shelfWrite) bool {
	if a.migrationOwns(w.id) {
		return true
	}
	switch w.lane(kind) {
	case shelfLaneMarks:
		feature := kind.markFeature()
		// Work marks are compared with their previous value, which only a reload can tell after an unclear result.
		return !a.marksReady(feature) || a.markPending(feature, w.id) || a.personalMarksActive() && (w.wrote || w.unsure)
	case shelfLaneSmart:
		return a.smartShelves == nil || a.smartShelves.saving
	}
	return a.libraryWriting || a.libraryStale
}

// sendShelfWrite starts the oldest batch that can go out on lane. It reports
// whether it made progress, which can also mean retiring entries.
func (a *app) sendShelfWrite(lane shelfLane) bool {
	q := &a.shelfWrites
	var keys []shelfWriteKey
	for k, w := range q.entries {
		if w.phase == shelfQueued && w.lane(k.shelf.kind) == lane && !a.shelfWriteBlocked(k.shelf.kind, w) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return false
	}
	slices.SortFunc(keys, func(x, y shelfWriteKey) int {
		v, w := q.entries[x], q.entries[y]
		return cmp.Or(cmp.Compare(v.batch.seq, w.batch.seq), cmp.Compare(v.id, w.id))
	})
	head := q.entries[keys[0]]
	key, on, add := keys[0].shelf, head.want, head.add
	keys = slices.DeleteFunc(keys, func(k shelfWriteKey) bool {
		w := q.entries[k]
		return w.batch != head.batch || w.want != on || w.add != add
	})
	b, ok := a.bookshelf(key)
	if !ok {
		for _, k := range keys {
			q.entries[k].phase = shelfSending
		}
		a.finishShelfWrite(lane, keys, on, false, backend.ErrNotFound)
		return true
	}
	keys = slices.DeleteFunc(keys, func(k shelfWriteKey) bool { return a.settleShelfWrite(b, k) })
	if len(keys) == 0 {
		return true
	}
	ids := make([]int, len(keys))
	for i, k := range keys {
		w := q.entries[k]
		w.phase, w.sentAdd = shelfSending, add
		ids[i] = w.id
	}
	q.busy[lane] = true
	switch lane {
	case shelfLaneMarks:
		a.sendShelfMarks(b, keys, ids, on)
	case shelfLaneSmart:
		a.sendShelfOverrides(b, keys, ids, on)
	default:
		a.sendShelfCategories(b, keys, ids, on, add)
	}
	return true
}

// finishShelfWrite applies a result to the entries it was sent for. current
// means the store already shows the change.
func (a *app) finishShelfWrite(lane shelfLane, keys []shelfWriteKey, on, current bool, err error) {
	q := &a.shelfWrites
	q.busy[lane] = false
	q.rev++
	var broken []*shelfBatch
	for _, k := range keys {
		w := q.entries[k]
		if err == nil {
			w.wrote, w.sent, w.unsure = !current, on, false
		}
		w.unseen = shelfStoresOf(k.shelf.kind, w.sentAdd)
		switch {
		case w.want != on:
			w.phase = shelfQueued
			w.unsure = w.unsure || err != nil
		case err != nil:
			if !slices.Contains(broken, w.batch) {
				broken = append(broken, w.batch)
			}
			delete(q.entries, k)
		case current:
			delete(q.entries, k)
			q.close(w.batch)
		default:
			w.phase = shelfSettled
			q.close(w.batch)
		}
	}
	failShelves(broken, err)
	a.runShelfWrites()
	a.settleQuit()
}

// shelfStoreReloaded drops the entries that fresh reads of their stores now
// cover. feature limits a marks reload to one feature. Callers must have
// discarded reads older than the last write.
func (a *app) shelfStoreReloaded(store shelfStores, feature string) {
	a.shelfWrites.rev++
	for k, w := range a.shelfWrites.entries {
		if w.phase == shelfSending || w.unseen&store == 0 || feature != "" && k.shelf.kind.markFeature() != feature {
			continue
		}
		if w.unseen &^= store; w.unseen != 0 {
			continue
		}
		if w.phase == shelfSettled {
			delete(a.shelfWrites.entries, k)
		} else {
			w.wrote, w.unsure = false, false
		}
	}
	a.kickShelfWrites()
}

func (a *app) sendShelfMarks(b bookshelf, keys []shelfWriteKey, ids []int, on bool) {
	feature := b.key.kind.markFeature()
	var values []string
	if on {
		now := a.now
		if now.IsZero() {
			now = time.Now()
		}
		added := strconv.FormatInt(now.Unix(), 10)
		for _, k := range keys {
			values = append(values, cmp.Or(a.shelfWrites.entries[k].prior, added))
		}
	}
	personal := a.personalMarksActive()
	a.writeMarks(feature, ids, values, func(err error) {
		if err == nil && personal {
			// The next write is compared with this value, so do not wait for the reload.
			for i, id := range ids {
				value := ""
				if on {
					value = values[i]
				}
				a.projectPersonalMark(feature, id, value)
			}
			a.marks.rev++
		}
		a.finishShelfWrite(shelfLaneMarks, keys, on, true, err)
	})
}

func (a *app) projectPersonalMark(feature string, id int, v string) {
	ids := []int{id}
	if g := a.marks.personal.groups[id]; g != nil {
		if g.Values == nil {
			g.Values = make(map[string]string)
		}
		g.Values[feature], ids = v, g.MangaIDs
	}
	for _, id := range ids {
		if key := marks.PersonalKey(feature, id); v == "" {
			delete(a.marks.values, key)
		} else {
			a.marks.values[key] = v
		}
	}
}

func (a *app) sendShelfCategories(b bookshelf, keys []shelfWriteKey, ids []int, on, add bool) {
	// The reload below supersedes every library read sent before it, so none
	// that predates this write can settle it.
	if m := a.categoryManager; m != nil && m.action == categoryIdle && m.state.loading {
		// Replay the page's load too instead of letting that reload fail it.
		m.query++
		m.waiting = true
	}
	s, ctx := a.conn, a.sessionCtx
	selection := a.shelfSelection(ids)
	a.later(func() func() {
		err := selection.setShelf(ctx, s, b, on, add)
		return func() {
			if b.key.kind.markFeature() != "" {
				a.marks.seq++ // Discard mark reads that predate the write.
				a.loadLibraryMarks(false)
			}
			a.finishShelfWrite(shelfLaneLibrary, keys, on, false, err)
			a.refreshLibraryEdit(selection.targets)
			if m := a.categoryManager; m != nil && m.waiting && !a.shelfWrites.busy[shelfLaneLibrary] {
				a.loadCategoryManager()
			}
		}
	})
}

// shelfSelection also resolves the works of manga outside the library, which
// have no library card.
func (a *app) shelfSelection(ids []int) librarySelection {
	sel := a.librarySelection(ids)
	for i := range sel.targets {
		if t := &sel.targets[i]; t.WorkID == 0 {
			if w := a.personalWork(t.MangaID); w != nil {
				t.WorkID, t.Revision = w.ID, w.Revision
			}
		}
	}
	return sel
}

func (sel librarySelection) setShelf(ctx context.Context, s backend.Conn, b bookshelf, on, add bool) error {
	if len(b.categories) == 0 { // Only the discarded shelf of older servers, created on first use.
		return sel.shelve(ctx, s, on)
	}
	edit := backend.WorkLibraryEdit{Action: "change", Targets: sel.targets}
	switch {
	case !on:
		edit.Remove = b.categories
	case add:
		edit.Action = "add"
		fallthrough
	default:
		edit.Categories = b.categories[:1]
	}
	if sel.editor == nil {
		_, err := s.ChangeCategories(ctx, sel.ids, edit.Categories, edit.Remove)
		return err
	}
	return sel.edit(ctx, s, edit)
}

func (sel librarySelection) edit(ctx context.Context, s backend.Conn, edit backend.WorkLibraryEdit) error {
	err := sel.editor.EditWorkLibrary(ctx, edit)
	if !errors.Is(err, backend.ErrRejected) {
		return err
	}
	// Every edit moves a work's revision, including the previous one in this
	// queue. Retry once if the works are still the ones the user acted on.
	fresh, moved := refreshTargets(ctx, s, sel.targets)
	if !moved {
		return err
	}
	edit.Targets = fresh
	return sel.editor.EditWorkLibrary(ctx, edit)
}

// refreshTargets rereads the revisions of grouped targets. moved is false if
// nothing changed or a target now belongs to a different work.
func refreshTargets(ctx context.Context, s backend.Conn, targets []backend.WorkLibraryTarget) (fresh []backend.WorkLibraryTarget, moved bool) {
	works, ok := s.(backend.Works)
	if !ok {
		return nil, false
	}
	fresh = slices.Clone(targets)
	for i := range fresh {
		t := &fresh[i]
		if t.WorkID == 0 {
			continue
		}
		w, err := works.WorkForManga(ctx, t.MangaID)
		if err != nil || w.ID != t.WorkID {
			return nil, false
		}
		moved = moved || w.Revision != t.Revision
		t.Revision = w.Revision
	}
	return fresh, moved
}

func (a *app) sendShelfOverrides(b bookshelf, keys []shelfWriteKey, ids []int, on bool) {
	s := a.smartShelves
	server, ok := a.conn.(backend.SmartShelves)
	if !ok {
		a.finishShelfWrite(shelfLaneSmart, keys, on, false, backend.ErrNotSupported)
		return
	}
	// Another write may have finished without a reload since. Its outcome decides
	// what this one has to send, so read the shelf again first.
	var known []backend.SmartShelfResult
	if !s.stale && !s.outdated[b.key.id] {
		known = s.raw
	}
	for i, id := range ids {
		ids[i] = a.smartShelfPrimaryID(id)
	}
	s.saving = true
	s.readSeq++ // Supersede any read in flight.
	s.cancelLoad()
	ctx := a.sessionCtx
	device := a.shelfDevice()
	a.later(func() func() {
		err := overrideShelf(ctx, server, device, b.key.id, known, ids, on)
		return func() {
			if a.smartShelves != s {
				return
			}
			s.saving, s.again, s.stale = false, false, true
			if b.system { // The NSFW shelf stores its overrides as marks.
				a.marks.seq++
				a.loadLibraryMarks(false)
			}
			a.finishShelfWrite(shelfLaneSmart, keys, on, false, err)
			a.loadSmartShelves()
		}
	})
}

// overrideShelf puts works on a smart shelf or takes them off it, skipping those
// already there. For works overridden the other way it first returns them to the
// rules and overrides them only if the rules disagree: undoing a tap must not
// pin the work for good. known is the current evaluation, or nil to read it.
func overrideShelf(ctx context.Context, server backend.SmartShelves, device shelfDevice, id int64, known []backend.SmartShelfResult, ids []int, on bool) error {
	if known == nil {
		var err error
		if known, err = device.read(ctx, server, id); err != nil {
			return err
		}
	}
	shelf, ids, err := shelfDisagrees(known, id, ids, on)
	if err != nil {
		return err
	}
	mode, opposite := backend.ShelfOverrideExclude, shelf.Included
	if on {
		mode, opposite = backend.ShelfOverrideInclude, shelf.Excluded
	}
	var undo, set []int
	for _, m := range ids {
		if slices.Contains(opposite, m) {
			undo = append(undo, m)
		} else {
			set = append(set, m)
		}
	}
	if len(undo) > 0 {
		if err := server.SetSmartShelfOverrides(ctx, id, undo, backend.ShelfOverrideClear); err != nil {
			return err
		}
		list, err := device.read(ctx, server, id)
		if err != nil {
			return err
		}
		if _, undo, err = shelfDisagrees(list, id, undo, on); err != nil {
			return err
		}
		set = append(set, undo...)
	}
	if len(set) == 0 {
		return nil
	}
	return server.SetSmartShelfOverrides(ctx, id, set, mode)
}

// shelfDisagrees finds a shelf and the works whose membership is not on. Works
// that client-evaluated rules leave unknown count, so they get an override.
func shelfDisagrees(list []backend.SmartShelfResult, id int64, ids []int, on bool) (backend.SmartShelfResult, []int, error) {
	i := slices.IndexFunc(list, func(r backend.SmartShelfResult) bool { return r.ID == id })
	if i < 0 {
		return backend.SmartShelfResult{}, nil, backend.ErrNotFound
	}
	view := shelves.EvaluateResult(list[i], nil)
	var out []int
	for _, m := range ids {
		if view.Membership.Status(m) != triOf(on) {
			out = append(out, m)
		}
	}
	return list[i], out, nil
}

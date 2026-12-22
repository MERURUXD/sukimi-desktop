package app

import (
	"errors"
	"maps"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

var personalFeatures = []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags}

// A work ID and a manga ID with the same numeric value are distinct.
type workMarkRef struct {
	mangaID int
	workID  int64
}

type personalMarkState struct {
	legacy  bool
	ready   bool
	kept    bool // Loading again, but for the same works, so the last values still tell what to show.
	busy    bool
	again   bool
	groups  map[int]*backend.WorkMarkGroup
	writing int
}

func (a *app) personalMarksKnown() bool {
	_, supports := a.conn.(backend.WorkMarks)
	p := &a.marks.personal
	return !supports || p.legacy || p.ready
}

func (a *app) personalMarksActive() bool { return a.marks.personal.ready && !a.marks.personal.legacy }

func (a *app) personalWork(id int) *backend.Work {
	if group := a.marks.personal.groups[id]; group != nil {
		return &group.Work
	}
	return nil
}

func (a *app) personalRef(id int) workMarkRef {
	if group := a.personalWork(id); group != nil {
		return workMarkRef{workID: group.ID}
	}
	return workMarkRef{mangaID: id}
}

func (a *app) personalRepresentative(id int) int {
	if group := a.personalWork(id); group != nil {
		return group.PrimaryMangaID
	}
	return id
}

func (a *app) personalSource(id int) string {
	if group := a.marks.personal.groups[id]; group != nil {
		return group.Sources[id]
	}
	return ""
}

func (a *app) personalMarkValue(feature string, id int) string {
	if group := a.marks.personal.groups[id]; group != nil {
		return group.Values[feature]
	}
	return a.marks.values[marks.PersonalKey(feature, id)]
}

// reloadPersonalMembership reads the marks again after works were regrouped.
func (a *app) reloadPersonalMembership() { a.reloadPersonalWorks(false) }

func (a *app) reloadPersonalWorks(sameMembers bool) {
	p := &a.marks.personal
	if p.ready || !sameMembers {
		p.kept = sameMembers
	}
	if p.ready {
		p.ready = false
		a.marks.rev++
		a.libraryRev++
	}
	a.loadPersonalMarks()
}

// Legacy servers and test backends keep the original per-feature loading path.
func (a *app) loadPersonalMarks() bool {
	m := &a.marks
	api, ok := a.conn.(backend.WorkMarks)
	if !ok || m.personal.legacy {
		return false
	}
	if m.user == nil {
		if !m.asking {
			a.askMarkUser(func() { a.loadLibraryMarks(false) })
		}
		return true
	}
	p := &m.personal
	if p.busy {
		p.again = true
		return true
	}
	p.busy = true
	if m.loads == nil {
		m.loads = make(map[string]*markLoad)
	}
	for _, feature := range personalFeatures {
		l := m.loads[feature]
		if l == nil {
			l = &markLoad{}
			m.loads[feature] = l
		}
		l.busy = true
	}
	sent, ctx := m.seq, a.sessionCtx
	a.later(func() func() {
		snapshot, err := api.WorkMarks(ctx)
		return func() {
			p.busy = false
			for _, feature := range personalFeatures {
				m.loads[feature].busy = false
			}
			if errors.Is(err, backend.ErrNotSupported) {
				if a.tagReconciling {
					a.tagReconciling = false
					a.clearPersonalTagQueue()
					a.marks.rev++
					a.indexTags()
					a.finishTrackingQuit()
				}
				p.legacy = true
				a.loadLibraryMarks(false)
				return
			}
			if p.again || sent != m.seq {
				p.again = false
				a.loadPersonalMarks()
				return
			}
			if err != nil {
				for _, feature := range personalFeatures {
					m.loads[feature].err = detailOf(marksError(err))
				}
				if a.tagReconciling {
					a.tagReconciling = false
					a.clearPersonalTagQueue()
					a.marks.rev++
					a.indexTags()
					a.finishTrackingQuit()
				}
				a.flushNotices()
				return
			}
			a.acceptPersonalMarks(snapshot)
		}
	})
	return true
}

func (a *app) acceptPersonalMarks(snapshot backend.WorkMarkSnapshot) {
	m := &a.marks
	byManga := make(map[int]*backend.WorkMarkGroup)
	for i := range snapshot.Groups {
		group := &snapshot.Groups[i]
		for _, id := range group.MangaIDs {
			byManga[id] = group
		}
	}
	values := maps.Clone(snapshot.Values)
	if values == nil {
		values = make(map[string]string)
	}
	for key := range values {
		if id, ok := marks.PersonalKeyID(key); ok && byManga[id] != nil {
			delete(values, key)
		}
	}
	for id, group := range byManga {
		for feature, value := range group.Values {
			if value != "" && slices.Contains(personalFeatures, feature) {
				values[marks.PersonalKey(feature, id)] = value
			}
		}
	}
	m.personal.groups, m.personal.ready, m.personal.kept = byManga, true, false
	if snapshot.AdultSources != nil {
		m.adult = snapshot.AdultSources
	}
	m.values = values
	m.rev++
	a.libraryRev++
	for _, feature := range personalFeatures {
		l := m.loads[feature]
		l.ok, l.err = true, nil
	}
	reconciled := a.tagReconciling
	if reconciled {
		a.rebasePersonalTagQueue()
		a.tagReconciling = false
	}
	a.indexTags()
	a.syncLater(true)
	a.checkAway()
	a.flushNotices()
	a.shelfStoreReloaded(shelfStoreMarks, "")
	if reconciled {
		if len(a.tagQueue) > 0 {
			a.flushTags()
		}
		a.finishTrackingQuit()
	}
}

func (a *app) personalPendingKey(feature string, id int) string {
	if w := a.personalWork(id); w != nil {
		return "sukimi.work." + strconv.FormatInt(w.ID, 10) + "." + feature
	}
	return marks.PersonalKey(feature, id)
}

func (a *app) writePersonalMarks(feature string, changes map[int]string, done func(error)) {
	m := &a.marks
	if !a.marksReady(feature) {
		done(errNoMarkUser)
		return
	}
	if m.pending == nil {
		m.pending = make(map[string]bool)
	}
	var keys []string
	var edits []backend.WorkMarkEdit
	for _, id := range slices.Sorted(maps.Keys(changes)) {
		key := a.personalPendingKey(feature, id)
		if m.pending[key] {
			continue
		}
		m.pending[key] = true
		keys = append(keys, key)
		edit := backend.WorkMarkEdit{MangaID: id, WorkID: a.personalRef(id).workID,
			Feature: feature, Previous: a.personalMarkValue(feature, id), Value: changes[id]}
		edits = append(edits, edit)
	}
	if len(edits) == 0 {
		done(nil)
		return
	}
	api, ctx := a.conn.(backend.WorkMarks), a.sessionCtx
	m.personal.writing++
	a.later(func() func() {
		err := api.SetWorkMarks(ctx, edits)
		return func() {
			for _, key := range keys {
				delete(m.pending, key)
			}
			m.personal.writing--
			m.seq++
			a.loadPersonalMarks()
			done(err)
			a.kickShelfWrites()
			a.finishTrackingQuit()
		}
	})
}

func (a *app) writePersonalNSFW(ms []*manga, want bool, done func(error)) {
	changes := make(map[int]string)
	for _, m := range ms {
		if value := a.personalNSFWWriteValue(m, want); value != a.personalMarkValue(marks.NSFW, m.id) {
			changes[m.id] = value
		}
	}
	a.writePersonalMarks(marks.NSFW, changes, done)
}

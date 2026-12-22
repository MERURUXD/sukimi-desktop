package app

import (
	"errors"
	"log"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// markState tracks server metadata marks shared with the web client; internal/marks defines the keys.
// Increasing rev invalidates derived caches.
type markState struct {
	personal personalMarkState

	// The legacy adapter falls back to account 0 only when the server has no account query; preserve the actual account returned otherwise.
	// Other lookup errors disable marks rather than falling back to a key that might belong to another account.
	user    *int
	noUser  bool
	asking  bool
	waiting []func()

	values map[string]string
	loads  map[string]*markLoad
	cached map[string]bool // Features populated from a local snapshot (marksnap.go) for display only.

	pending map[string]bool // Keys with a write or delete in progress, to prevent duplicate submissions.
	// wrote records the latest local write sequence for each key. A read keeps the sequence from when it was sent;
	// keys written after that sequence keep the local value so an older response cannot overwrite them.
	wrote map[string]int
	seq   int
	rev   int

	times    map[string]map[int]int64
	timesRev int
	nsfw     marks.NSFWMarks
	nsfwRev  int
	adult    map[string]bool
	// inflight counts queued or active tag writes per key. Rereads leave the optimistic tag value alone until tags.go records the completed attempt in wrote.
	inflight map[string]int
	tags     map[int]marks.TagEdit
	tagsRev  int
}

type markLoad struct {
	busy, ok bool
	again    bool // Another load was requested in flight; reread when this one finishes.
	err      catalogError
}

var errNoMarkUser = errors.New("cannot save marks without the current account")

func (a *app) loadMarks(feature string) {
	if a.loadPersonalMarks() {
		return
	}
	m := &a.marks
	if m.user == nil {
		a.askMarkUser(func() { a.loadMarks(feature) })
		return
	}
	if m.loads == nil {
		m.loads = map[string]*markLoad{}
	}
	l := m.loads[feature]
	if l == nil {
		l = &markLoad{}
		m.loads[feature] = l
	}
	if l.busy {
		l.again = true
		return
	}
	l.busy = true
	prefix, sent := marks.Prefix(feature), m.seq
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		fresh, err := s.GlobalMeta(ctx, prefix)
		err = marksError(err)
		return func() {
			l.busy = false
			again := l.again
			if again {
				l.again = false
				defer a.loadMarks(feature)
			}
			if err != nil {
				l.err = detailOf(err)
				a.flushNotices()
				return
			}
			if m.values == nil {
				m.values = map[string]string{}
			}
			for key := range m.values {
				if _, ok := fresh[key]; !ok && strings.HasPrefix(key, prefix) && m.wrote[key] <= sent && m.inflight[key] == 0 {
					delete(m.values, key)
				}
			}
			for key, value := range fresh {
				if m.wrote[key] <= sent && m.inflight[key] == 0 {
					m.values[key] = value
				}
			}
			l.ok, l.err = true, nil
			m.rev++
			a.marksChanged(feature, true)
			if feature == marks.Favorite || feature == marks.Later {
				a.remindersChanged()
			}
			if !again { // Another read is due otherwise, as this one may predate a write.
				a.shelfStoreReloaded(shelfStoreMarks, feature)
			}
		}
	})
}

func (a *app) askMarkUser(then func()) {
	m := &a.marks
	m.waiting = append(m.waiting, then)
	if m.asking {
		return
	}
	m.asking = true
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		id, err := s.CurrentUser(ctx)
		return func() {
			m.asking = false
			waiting := m.waiting
			m.waiting = nil
			if err != nil {
				m.noUser = true
				a.flushNotices()
				return
			}
			m.user, m.noUser = &id, false
			for _, f := range waiting {
				f()
			}
		}
	})
}

// marksError reports an incomplete server response as missing marks instead of accepting partial data.
func marksError(err error) error {
	if errors.Is(err, backend.ErrIncomplete) {
		return catalogError(locales.Messages.LibraryErrorMissingMarks)
	}
	return err
}

// marksLoading is also true during account lookup, before a mark read has been issued.
func (a *app) marksLoading(feature string) bool {
	l := a.marks.loads[feature]
	return a.marks.asking || l != nil && l.busy
}

func (a *app) marksReady(feature string) bool {
	l := a.marks.loads[feature]
	return a.personalMarksKnown() && a.marks.user != nil && l != nil && l.ok
}

func (a *app) markTimes(feature string) map[int]int64 {
	m := &a.marks
	if m.times == nil || m.timesRev != m.rev {
		m.times, m.timesRev = map[string]map[int]int64{}, m.rev
	}
	if t, ok := m.times[feature]; ok {
		return t
	}
	t := map[int]int64{}
	if m.user != nil {
		t = marks.Times(feature, m.values)
	}
	m.times[feature] = t
	return t
}

func (a *app) markPending(feature string, id int) bool {
	return a.marks.user != nil && a.marks.pending[a.personalPendingKey(feature, id)]
}

func (a *app) setMark(feature string, id int, value string, done func(error)) {
	a.writeMarks(feature, []int{id}, &value, done)
}

func (a *app) setMarks(feature string, ids []int, value string, done func(error)) {
	a.writeMarks(feature, ids, &value, done)
}

// Deleting an already absent key is a success.
func (a *app) deleteMarks(feature string, ids []int, done func(error)) {
	a.writeMarks(feature, ids, nil, done)
}

// A nil value deletes the mark. Do not update the local cache optimistically.
func (a *app) writeMarks(feature string, ids []int, value *string, done func(error)) {
	m := &a.marks
	if m.user == nil {
		done(errNoMarkUser)
		return
	}
	if a.personalMarksActive() {
		changes := make(map[int]string, len(ids))
		for _, id := range ids {
			changes[id] = ""
			if value != nil {
				changes[id] = *value
			}
		}
		a.writePersonalMarks(feature, changes, done)
		return
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = marks.Key(feature, id)
	}
	a.writeMarkKeys(feature, keys, value, done)
}

// writeMarkKeys applies a bulk write or delete to explicit keys, such as source NSFW overrides. If no key remains after skipping pending entries, return without calling done.
func (a *app) writeMarkKeys(feature string, all []string, value *string, done func(error)) {
	m := &a.marks
	if m.user == nil {
		done(errNoMarkUser)
		return
	}
	var keys []string
	for _, key := range all {
		if !m.pending[key] && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return
	}
	if m.pending == nil {
		m.pending = map[string]bool{}
	}
	for _, key := range keys {
		m.pending[key] = true
	}
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		var err error
		if value != nil {
			metas := make([]backend.MetaEntry, len(keys))
			for i, key := range keys {
				metas[i] = backend.MetaEntry{Key: key, Value: *value}
			}
			err = s.SetGlobalMeta(ctx, metas)
		} else {
			err = s.DeleteGlobalMeta(ctx, keys)
		}
		return func() {
			for _, key := range keys {
				delete(m.pending, key)
			}
			if err == nil {
				m.seq++
				if m.values == nil {
					m.values = map[string]string{}
				}
				if m.wrote == nil {
					m.wrote = map[string]int{}
				}
				for _, key := range keys {
					m.wrote[key] = m.seq
					if value != nil {
						m.values[key] = *value
					} else {
						delete(m.values, key)
					}
				}
				m.rev++
				a.marksChanged(feature, false)
			}
			done(err)
			a.kickShelfWrites()
		}
	})
}

// rereadMarkKeys reconciles only the keys from an unconfirmed part of a write, rather than reloading the entire prefix.
// Apply the remote result on success, except for keys superseded by a newer or outstanding local write.
func (a *app) rereadMarkKeys(feature string, keys []string) {
	m := &a.marks
	if m.user == nil || len(keys) == 0 {
		return
	}
	sent := m.seq
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		fresh, err := s.GlobalMetaKeys(ctx, keys)
		err = marksError(err)
		return func() {
			if err != nil {
				log.Printf("Could not reload tags; keeping the current local values: %v", err)
				a.flushNotices()
				return
			}
			if m.values == nil {
				m.values = map[string]string{}
			}
			changed := false
			for _, key := range keys {
				// Skip keys written after this read was sent or still involved in a queued or active tag write.
				if m.wrote[key] > sent || m.inflight[key] > 0 {
					continue
				}
				if value, ok := fresh[key]; ok {
					if old, had := m.values[key]; had && old == value {
						continue
					}
					m.values[key] = value
				} else if _, had := m.values[key]; had {
					delete(m.values, key)
				} else {
					continue
				}
				changed = true
			}
			if !changed {
				return
			}
			m.rev++
			a.marksChanged(feature, true)
		}
	})
}

// fetched distinguishes a server reread from a local write.
func (a *app) marksChanged(feature string, fetched bool) {
	a.persistMarks()
	switch feature {
	case marks.Later:
		a.syncLater(fetched)
	case marks.Favorite:
		a.checkAway()
		a.flushNotices()
	case marks.Tags:
		a.indexTags()
	case marks.NSFW:
		a.flushNotices()
	}
}

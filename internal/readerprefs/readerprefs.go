// Package readerprefs stores per-work reader overrides on this device.
//
// One JSON file next to the config holds every account's records, keyed by a
// hash of the account's storage key. A record keeps only the fields that
// differ from the global defaults, plus the values last agreed with the
// server for the three fields the web client shares (dir, mode, fit), so
// edits made elsewhere can be told apart from local ones.
package readerprefs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

// FileName is the store's file name inside the config directory.
const FileName = "reader-prefs.json"

const version = 1

// Store is not safe for concurrent use; the app touches it on the UI thread only.
type Store struct {
	path string
	// Problem is the path kept after a failed load: the renamed backup, or the
	// untouched original when it could not be read or renamed.
	Problem string
	f       file
}

type file struct {
	Version  int                 `json:"version"`
	Accounts map[string]*Account `json:"accounts,omitempty"`
}

// Account holds one account's records.
type Account struct {
	Works map[string]*Record `json:"works,omitempty"`
	// Links remembers which work a manga belonged to, so a reader opened
	// before membership loads still finds the work's record.
	Links map[int]int64 `json:"links,omitempty"`
	// ClearPending records that every override was cleared here but the
	// shared values on the server are not deleted yet (offline, or the
	// deletion failed). Until a bulk deletion succeeds, server values are
	// neither taken over nor written.
	ClearPending bool `json:"clearPending,omitempty"`
}

// Record is one work's overrides.
type Record struct {
	Set map[string]string `json:"set,omitempty"`
	// Synced maps a manga ID to the web-shared field values last read from or
	// written to that manga's server metadata. An empty value means absent.
	Synced map[int]map[string]string `json:"synced,omitempty"`
	// Dirty maps each source (manga) to the fields changed here whose new
	// value that source's server metadata has not confirmed yet, so a failed
	// write is retried even after the field went back to following the global
	// default, and a write confirmed for one source leaves the others owed.
	Dirty map[int][]string `json:"unsent,omitempty"`
}

// Touch marks fields as changed here and not yet confirmed by the server,
// for every source in manga.
func (r *Record) Touch(manga []int, names ...string) bool {
	changed := false
	for _, m := range manga {
		for _, n := range names {
			if !slices.Contains(r.Dirty[m], n) {
				if r.Dirty == nil {
					r.Dirty = map[int][]string{}
				}
				r.Dirty[m] = append(r.Dirty[m], n)
				changed = true
			}
		}
	}
	return changed
}

// DirtyFor lists the fields still owed to manga's server metadata.
func (r *Record) DirtyFor(manga int) []string { return r.Dirty[manga] }

// Settle drops fields owed to manga once its server holds their value.
func (r *Record) Settle(manga int, names ...string) bool {
	n := len(r.Dirty[manga])
	left := slices.DeleteFunc(r.Dirty[manga], func(f string) bool { return slices.Contains(names, f) })
	if len(left) == 0 {
		delete(r.Dirty, manga)
	} else {
		r.Dirty[manga] = left
	}
	if len(r.Dirty) == 0 {
		r.Dirty = nil
	}
	return len(left) != n
}

// Open loads the store at dir/FileName. An empty dir keeps everything in
// memory. A file that cannot be decoded is renamed aside; one that cannot be
// read is left in place and the store stays in memory so it is never
// overwritten.
func Open(dir string) *Store {
	s := &Store{}
	if dir == "" {
		return s
	}
	s.path = filepath.Join(dir, FileName)
	b, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s
	case err != nil:
		s.Problem, s.path = s.path, ""
		return s
	}
	if json.Unmarshal(b, &s.f) != nil || s.f.Version > version {
		keep := fmt.Sprintf("%s.bad-%s", s.path, time.Now().Format("20060102-150405"))
		if os.Rename(s.path, keep) != nil {
			s.Problem, s.path = s.path, ""
		} else {
			s.Problem = keep
		}
		s.f = file{}
	}
	return s
}

// Account returns the records for an account key, or nil when the key is
// empty. With create, a missing account is added.
func (s *Store) Account(key string, create bool) *Account {
	if key == "" {
		return nil
	}
	name := backend.DirName(key)
	a := s.f.Accounts[name]
	if a == nil && create {
		if s.f.Accounts == nil {
			s.f.Accounts = map[string]*Account{}
		}
		a = &Account{}
		s.f.Accounts[name] = a
	}
	return a
}

// Save writes the whole store atomically. A store opened in memory only does nothing.
func (s *Store) Save() error {
	if s.path == "" {
		return nil
	}
	s.f.Version = version
	b, err := json.MarshalIndent(&s.f, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, FileName+".tmp-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = storage.SyncFile(f)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), s.path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// SweepTemps removes temporary files left by an interrupted save.
func SweepTemps(dir string) {
	left, _ := filepath.Glob(filepath.Join(dir, FileName+".tmp-*"))
	for _, p := range left {
		os.Remove(p)
	}
}

// WorkKey and MangaKey name a record. A work's record is shared by all its sources.
func WorkKey(id int64) string { return "w" + strconv.FormatInt(id, 10) }
func MangaKey(id int) string  { return "m" + strconv.Itoa(id) }

// Key picks the record key for a manga: its work when known (directly or
// through a remembered link), else the manga itself.
func (a *Account) Key(manga int, work int64) string {
	if work <= 0 && a != nil {
		work = a.Links[manga]
	}
	if work > 0 {
		return WorkKey(work)
	}
	return MangaKey(manga)
}

// Record returns the record under key, or nil. With create, a missing record is added.
func (a *Account) Record(key string, create bool) *Record {
	r := a.Works[key]
	if r == nil && create {
		if a.Works == nil {
			a.Works = map[string]*Record{}
		}
		r = &Record{}
		a.Works[key] = r
	}
	return r
}

// Link records that manga belongs to work and moves a record kept under the
// manga's own key to the work. If the work already has a record, its
// overrides win, but the manga's sync state (baselines and pending writes,
// facts about that source) is merged in. It reports whether anything changed.
func (a *Account) Link(manga int, work int64) bool {
	if work <= 0 {
		return false
	}
	changed := false
	if a.Links[manga] != work {
		if a.Links == nil {
			a.Links = map[int]int64{}
		}
		a.Links[manga] = work
		changed = true
	}
	mk, wk := MangaKey(manga), WorkKey(work)
	if r, ok := a.Works[mk]; ok {
		if w, taken := a.Works[wk]; !taken {
			a.Works[wk] = r
		} else {
			w.mergeSync(r)
		}
		delete(a.Works, mk)
		changed = true
	}
	return changed
}

// Count reports the records with at least one override.
func (a *Account) Count() int {
	n := 0
	if a != nil {
		for _, r := range a.Works {
			if len(r.Set) > 0 {
				n++
			}
		}
	}
	return n
}

// ClearAll drops every override and pending write, and marks the server's
// shared values as still to be deleted (see ClearPending).
func (a *Account) ClearAll() {
	if a == nil {
		return
	}
	for _, r := range a.Works {
		r.Set, r.Dirty = nil, nil
	}
	a.ClearPending = true
}

// ServerCleared records that every shared value of this account was deleted
// on the server: each manga's baseline becomes empty.
func (a *Account) ServerCleared() {
	if a == nil {
		return
	}
	for _, r := range a.Works {
		for m := range r.Synced {
			r.Synced[m] = map[string]string{}
		}
	}
	a.ClearPending = false
}

// Put sets or, for an empty value, removes an override.
func (r *Record) Put(field, value string) {
	if value == "" {
		delete(r.Set, field)
		return
	}
	if r.Set == nil {
		r.Set = map[string]string{}
	}
	r.Set[field] = value
}

// Remote compares the server's shared values for manga with the last agreed
// ones and returns the fields that changed elsewhere, mapped to their new
// value (empty when cleared). The first sight of a manga only records a
// baseline and reports nothing, unless adopt asks to take every present value
// (used when the record itself is new, to carry over settings remembered
// before this store existed). The baseline is updated either way.
func (r *Record) Remote(manga int, server map[string]string, fields []string, adopt bool) map[string]string {
	out := map[string]string{}
	seen, ok := r.Synced[manga]
	for _, f := range fields {
		v := server[f]
		switch {
		case !ok && adopt && v != "":
			out[f] = v
		case ok && seen[f] != v:
			out[f] = v
		}
	}
	if r.Synced == nil {
		r.Synced = map[int]map[string]string{}
	}
	base := map[string]string{}
	for _, f := range fields {
		if v := server[f]; v != "" {
			base[f] = v
		}
	}
	r.Synced[manga] = base
	return out
}

// Pending returns the shared fields whose local value differs from what the
// server last agreed for manga, mapped to the value to write. Fields missing
// from local are left alone on the server.
// A manga never seen has no baseline and gets nothing until Remote runs.
func (r *Record) Pending(manga int, local map[string]string, fields []string) map[string]string {
	seen, ok := r.Synced[manga]
	if !ok {
		return nil
	}
	out := map[string]string{}
	for _, f := range fields {
		v, ok := local[f]
		if !ok {
			continue
		}
		if v != seen[f] {
			out[f] = v
		}
	}
	return out
}

// Agreed records values the server confirmed for manga.
func (r *Record) Agreed(manga int, values map[string]string) {
	seen, ok := r.Synced[manga]
	if !ok {
		return // Cleared or never seen: the next open sets a fresh baseline.
	}
	seen = maps.Clone(seen)
	for f, v := range values {
		if v == "" {
			delete(seen, f)
		} else {
			seen[f] = v
		}
	}
	r.Synced[manga] = seen
}

// mergeSync adds the per-source sync state of from that r lacks.
func (r *Record) mergeSync(from *Record) {
	for m, base := range from.Synced {
		if _, ok := r.Synced[m]; !ok {
			if r.Synced == nil {
				r.Synced = map[int]map[string]string{}
			}
			r.Synced[m] = base
		}
	}
	for m, names := range from.Dirty {
		r.Touch([]int{m}, names...)
	}
}

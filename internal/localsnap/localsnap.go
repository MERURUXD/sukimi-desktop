// Package localsnap stores the last server data locally so the UI can show it
// while a refresh is in progress.
//
// A snapshot must match both the account's ownership key and the format
// version. Account and server transitions call Drop on the entire directory
// so no snapshot type can carry data into the next session.
//
// Go serializes background disk work. A Ticket taken on the UI thread
// also protects against writes that arrive out of order. Drop invalidates
// all older tickets, and an older operation cannot replace a newer result
// for the same snapshot, even if that result was saved outside the queue.
package localsnap

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const (
	ext       = ".json.gz"
	tmpPrefix = ".tmp-"
	// Temporary files older than this are treated as abandoned.
	tmpStale = time.Hour
)

// Store manages a snapshot directory. Its methods accept a nil receiver,
// which disables disk persistence in tests and demo mode.
type Store struct {
	root string

	ticketMu sync.Mutex
	epoch    int
	seq      uint64

	mu      sync.Mutex        // guards written and disk I/O; acquire before ticketMu
	written map[string]uint64 // last applied ticket sequence for each snapshot

	qmu     sync.Mutex
	queue   []func()
	running bool
}

// Go queues a disk operation. The worker runs jobs in enqueue order so a
// read-modify-write operation sees the results of earlier queued writes.
func (s *Store) Go(fn func()) {
	if s == nil {
		return
	}
	s.qmu.Lock()
	s.queue = append(s.queue, fn)
	if s.running {
		s.qmu.Unlock()
		return
	}
	s.running = true
	s.qmu.Unlock()
	go func() {
		for {
			s.qmu.Lock()
			if len(s.queue) == 0 {
				s.running = false
				s.qmu.Unlock()
				return
			}
			fn := s.queue[0]
			s.queue = s.queue[1:]
			s.qmu.Unlock()
			fn()
		}
	}()
}

// Ticket records UI-thread order for a later Save or Remove.
type Ticket struct {
	epoch int
	seq   uint64
}

type file struct {
	Server  string          `json:"server"`
	Version string          `json:"version"`
	Data    json.RawMessage `json:"data"`
}

// Open returns nil for an empty root. The directory is created on first write.
func Open(root string) *Store {
	if root == "" {
		return nil
	}
	return &Store{root: root, written: map[string]uint64{}}
}

// Ticket issues the next sequencing token, or the zero value for a nil Store.
func (s *Store) Ticket() Ticket {
	if s == nil {
		return Ticket{}
	}
	s.ticketMu.Lock()
	defer s.ticketMu.Unlock()
	s.seq++
	return Ticket{epoch: s.epoch, seq: s.seq}
}

// name is a relative path such as detail/12, without an extension.
func (s *Store) path(name string) string { return filepath.Join(s.root, filepath.FromSlash(name)+ext) }

// Load waits for earlier queued writes. Do not call it on the UI thread or
// from a Go job, which would wait on its own queue. Both ownership and version
// must match. A successful read updates the timestamp used by Trim.
func (s *Store) Load(name string, owner backend.Account, version string, v any) bool {
	if s == nil {
		return false
	}
	done := make(chan bool, 1)
	s.Go(func() { done <- s.load(name, owner, version, v) })
	return <-done
}

// Update loads a snapshot in the queue and calls change only on a successful
// load. If change returns true, it saves the result using t.
func (s *Store) Update(t Ticket, name string, owner backend.Account, version string, v any, change func() bool) {
	if s == nil {
		return
	}
	s.Go(func() {
		if s.load(name, owner, version, v) && change() {
			s.Save(t, name, owner, version, v)
		}
	})
}

func (s *Store) load(name string, owner backend.Account, version string, v any) bool {
	server := owner.Key()
	if server == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.path(name)
	f, err := readFile(p)
	if err != nil || f.Server != server || f.Version != version || len(f.Data) == 0 {
		return false
	}
	if json.Unmarshal(f.Data, v) != nil {
		return false
	}
	now := time.Now()
	os.Chtimes(p, now, now)
	return true
}

func readFile(p string) (file, error) {
	var f file
	raw, err := os.Open(p)
	if err != nil {
		return f, err
	}
	defer raw.Close()
	z, err := gzip.NewReader(raw)
	if err != nil {
		return f, err
	}
	b, err := io.ReadAll(z)
	if err != nil {
		return f, err
	}
	return f, json.Unmarshal(b, &f)
}

// Save writes a snapshot using the ticket taken when the work was scheduled.
// An unresolved account (an empty owner key) is never written to disk.
func (s *Store) Save(t Ticket, name string, owner backend.Account, version string, v any) error {
	server := owner.Key()
	if s == nil || server == "" {
		return nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b, err := json.Marshal(file{Server: server, Version: version, Data: data})
	if err != nil {
		return err
	}
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write(b)
	if err := w.Close(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.current(t, name) {
		return nil
	}
	if err := writeAtomic(s.path(name), z.Bytes()); err != nil {
		return err
	}
	s.written[name] = t.seq
	return nil
}

// Remove discards one snapshot under the same ticket rules as Save.
func (s *Store) Remove(t Ticket, name string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.current(t, name) {
		return
	}
	os.Remove(s.path(name))
	s.written[name] = t.seq
}

func (s *Store) current(t Ticket, name string) bool {
	s.ticketMu.Lock()
	epoch := s.epoch
	s.ticketMu.Unlock()
	return t.epoch == epoch && t.seq > s.written[name]
}

// Drop invalidates all previously issued tickets and removes the snapshot directory.
func (s *Store) Drop() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ticketMu.Lock()
	s.epoch++
	s.ticketMu.Unlock()
	clear(s.written)
	if err := os.RemoveAll(s.root); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Trim removes snapshots rejected by keep and expired temporary files.
// If the remainder exceeds limit, it evicts least recently accessed snapshots
// to reduce usage to three quarters of limit. Run this off the UI thread.
func (s *Store) Trim(dir string, limit int64, keep func(name string) bool) {
	if s == nil {
		return
	}
	type entry struct {
		path string
		size int64
		mod  time.Time
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(s.root, dir))
	if err != nil {
		return
	}
	var files []entry
	var total int64
	now := time.Now()
	for _, d := range entries {
		if d.IsDir() {
			continue
		}
		p := filepath.Join(s.root, dir, d.Name())
		info, err := d.Info()
		if err != nil {
			continue
		}
		if strings.HasPrefix(d.Name(), tmpPrefix) {
			if now.Sub(info.ModTime()) > tmpStale {
				os.Remove(p)
			}
			continue
		}
		base, ok := strings.CutSuffix(d.Name(), ext)
		if !ok || !keep(base) {
			os.Remove(p)
			continue
		}
		files = append(files, entry{p, info.Size(), info.ModTime()})
		total += info.Size()
	}
	if total <= limit {
		return
	}
	slices.SortFunc(files, func(x, y entry) int { return cmp.Compare(x.mod.UnixNano(), y.mod.UnixNano()) })
	for _, f := range files {
		if total <= limit*3/4 {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

// writeAtomic renames a complete temporary file so readers never decode a partial write.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, tmpPrefix+"*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

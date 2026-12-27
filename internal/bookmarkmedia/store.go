// Package bookmarkmedia manages locally saved original images for bookmarked
// pages, isolated per account under <root>/bookmark-media/<ownerDigest>/.
//
// This directory is intentionally separate from internal/diskcache and
// internal/offline so normal cache eviction and offline chapter cleanup never
// remove saved bookmark originals.
//
// Layout:
//
//	manifest.json                 versioned index of saved originals
//	manifest.json.corrupt-<ts>    quarantined undecodable manifest backup
//	.staging/                     private temp files for atomic writes
//	files/m<M>-c<C>-p<P>-<h><ext> content-stamped original image files
//
// Neither filenames nor manifest records store server URLs, tokens, cookies,
// auth headers, or raw server paths.
package bookmarkmedia

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

const (
	rootDirName     = "bookmark-media"
	manifestFile    = "manifest.json"
	filesDirName    = "files"
	stagingDirName  = ".staging"
	manifestVersion = 1

	defaultExportStemMaxBytes = 200
	defaultExportStemMaxRunes = 80
	nameMaxBytes              = 255
	maxExportCollisions       = 10000
	maxSourceIDLen            = 64
	fileHashPrefixLen         = 12
)

var (
	ErrNoLocation      = errors.New("bookmark media: no storage location or owner configured")
	ErrInvalidKey      = errors.New("bookmark media: invalid key")
	ErrEmptyImage      = errors.New("bookmark media: image data is empty")
	ErrNotFound        = errors.New("bookmark media: saved image not found")
	ErrCorrupt         = errors.New("bookmark media: saved image is corrupt")
	ErrManifestCorrupt = errors.New("bookmark media: manifest is corrupt")
	ErrInvalidExport   = errors.New("bookmark media: invalid export destination")
)

// ManifestError reports a corrupt or unsupported manifest discovered by Open.
// It unwraps to ErrManifestCorrupt (and Cause, when non-nil).
type ManifestError struct {
	Path           string
	Quarantined    bool
	UnsupportedVer bool
	Version        int
	Cause          error
}

func (e *ManifestError) Error() string {
	switch {
	case e.UnsupportedVer:
		return fmt.Sprintf("bookmark media: unsupported manifest version %d at %s", e.Version, e.Path)
	case e.Quarantined:
		return fmt.Sprintf("bookmark media: corrupt manifest quarantined to %s: %v", e.Path, e.Cause)
	default:
		return fmt.Sprintf("bookmark media: corrupt manifest at %s: %v", e.Path, e.Cause)
	}
}

func (e *ManifestError) Unwrap() []error {
	if e.Cause != nil {
		return []error{ErrManifestCorrupt, e.Cause}
	}
	return []error{ErrManifestCorrupt}
}

// Key uniquely identifies a saved original image by manga, chapter, and
// 0-based page index.
type Key struct {
	MangaID   int `json:"mangaId"`
	ChapterID int `json:"chapterId"`
	Page      int `json:"page"`
}

// Valid reports whether k has positive MangaID and ChapterID and non-negative Page.
func (k Key) Valid() bool {
	return k.MangaID > 0 && k.ChapterID > 0 && k.Page >= 0
}

// Meta carries optional non-sensitive display metadata stored with a saved image.
// URLs, tokens, cookies, paths, and disallowed extensions are sanitized away.
type Meta struct {
	WorkID   int64
	SourceID string
	SavedAt  time.Time
	Ext      string
}

// Entry describes a saved original image without exposing local filesystem paths.
type Entry struct {
	Key      Key       `json:"key"`
	WorkID   int64     `json:"workId,omitempty"`
	SourceID string    `json:"sourceId,omitempty"`
	SavedAt  time.Time `json:"savedAt"`
	Bytes    int64     `json:"bytes"`
	Ext      string    `json:"ext"`
	SHA256   string    `json:"sha256"`
}

// Filter narrows List results. Zero fields omit that filter.
type Filter struct {
	WorkID  int64
	MangaID int
}

// WorkStats aggregates saved bookmark originals for one non-zero WorkID.
type WorkStats struct {
	Count        int
	TotalBytes   int64
	MissingFiles int
}

// MangaStats aggregates saved bookmark originals for one MangaID.
type MangaStats struct {
	Count        int
	TotalBytes   int64
	MissingFiles int
}

// Stats summarizes the store's manifest entries and on-disk integrity.
// TotalBytes counts verified-size files present on disk; MissingFiles counts
// manifest entries whose backing file is missing, is not a regular file, or
// has an unexpected size. ByWork contains only entries with WorkID != 0.
type Stats struct {
	Count        int
	TotalBytes   int64
	ByWork       map[int64]WorkStats
	ByManga      map[int]MangaStats
	MissingFiles int
}

type record struct {
	Entry
	File string `json:"file"`
}

type manifest struct {
	Version int      `json:"version"`
	Entries []record `json:"entries"`
}

// Store manages one account's saved original bookmark images. All methods are
// safe for concurrent use.
//
// Lock order: persistMu before mu. persistMu serializes mutating disk
// operations (SaveContext, Delete, Rebuild); mu protects only the in-memory
// index (entries and manifestErr) and must never be held across disk I/O,
// hashing, JSON encoding, or sorting. entries is immutable once published:
// writers clone it and swap the map pointer under mu.Lock().
type Store struct {
	persistMu   sync.Mutex
	mu          sync.RWMutex
	dir         string
	entries     map[Key]record
	manifestErr *ManifestError

	// Test hooks; zero values use standard behavior.
	now           func() time.Time
	writeStageFn  func(path string, data []byte) error
	renameFileFn  func(oldPath, newPath string) error
	writeManifest func(path string, data []byte) error
	linkExportFn  func(oldPath, newPath string) error
	publishExport func(oldPath, newPath string) error
}

// Root returns the directory under root that holds the images of every account.
func Root(root string) string { return filepath.Join(root, rootDirName) }

// Dir returns the isolated storage directory for ownerKey under root, or "" if
// either argument is empty or whitespace.
func Dir(root, ownerKey string) string {
	root = strings.TrimSpace(root)
	ownerKey = strings.TrimSpace(ownerKey)
	if root == "" || ownerKey == "" {
		return ""
	}
	return filepath.Join(root, rootDirName, backend.DirName(ownerKey))
}

// Open opens the saved bookmark media store for ownerKey under root. The
// directory is created lazily on the first write.
//
// If manifest.json is corrupt JSON or fails invariant validation, Open does NOT
// silently erase it: it moves the file aside to manifest.json.corrupt-<ts> while
// leaving files/ untouched, and returns both the Store and a *ManifestError
// wrapping ErrManifestCorrupt. Call Rebuild to reconstruct the manifest from
// verified files on disk.
//
// A quarantine stays pending across restarts: while manifest.json is missing
// and a quarantined backup exists, Open reports the same recoverable
// *ManifestError so writes stay blocked until Rebuild runs.
//
// If manifest.json declares a newer unsupported version, or cannot be
// quarantined, Open leaves it untouched and returns a read-only Store alongside
// a *ManifestError.
func Open(root, ownerKey string) (*Store, error) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(ownerKey) == "" {
		return nil, ErrNoLocation
	}
	s := &Store{
		dir:     Dir(root, ownerKey),
		entries: map[Key]record{},
		now:     time.Now,
	}
	err := s.load()
	if err != nil {
		var me *ManifestError
		if errors.As(err, &me) {
			s.manifestErr = me
			if me.Quarantined {
				s.sweepStaging()
			}
			return s, me
		}
		return nil, err
	}
	s.sweepStaging()
	return s, nil
}

// Dir returns the account-scoped directory managed by this store.
func (s *Store) Dir() string {
	return s.dir
}

// ManifestError returns the unresolved manifest error observed during Open, or nil.
func (s *Store) ManifestError() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.manifestErr == nil {
		return nil
	}
	return s.manifestErr
}

func (s *Store) manifestPath() string { return filepath.Join(s.dir, manifestFile) }
func (s *Store) filesDir() string     { return filepath.Join(s.dir, filesDirName) }
func (s *Store) stagingDir() string   { return filepath.Join(s.dir, stagingDirName) }

func (s *Store) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Store) load() error {
	path := s.manifestPath()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s.pendingRecovery(path)
	}
	if err != nil {
		return err
	}
	// Decode only the version first so a newer format whose entries no longer
	// match the v1 schema is left untouched instead of being quarantined.
	var head struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(b, &head); err != nil {
		return s.quarantineManifest(path, err)
	}
	if head.Version > manifestVersion {
		return &ManifestError{
			Path:           path,
			UnsupportedVer: true,
			Version:        head.Version,
		}
	}
	if head.Version != manifestVersion {
		return s.quarantineManifest(path, fmt.Errorf("invalid manifest version %d", head.Version))
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return s.quarantineManifest(path, err)
	}
	entries := make(map[Key]record, len(m.Entries))
	seenFiles := make(map[string]struct{}, len(m.Entries))
	for i, rec := range m.Entries {
		if err := validateRecord(rec); err != nil {
			return s.quarantineManifest(path, fmt.Errorf("entry %d invalid: %w", i, err))
		}
		if _, dup := entries[rec.Key]; dup {
			return s.quarantineManifest(path, fmt.Errorf("duplicate key %+v", rec.Key))
		}
		if _, dup := seenFiles[rec.File]; dup {
			return s.quarantineManifest(path, fmt.Errorf("duplicate file %q", rec.File))
		}
		seenFiles[rec.File] = struct{}{}
		rec.SourceID = sanitizeSourceID(rec.SourceID)
		rec.SavedAt = rec.SavedAt.UTC()
		entries[rec.Key] = rec
	}
	s.entries = entries
	return nil
}

// pendingRecovery reports whether a missing manifest.json follows an earlier
// quarantine that was never rebuilt. Rebuild always writes manifest.json, so a
// quarantined backup without a live manifest means saved originals on disk are
// still unindexed; treating the store as fresh would let Save write a manifest
// that hides them.
func (s *Store) pendingRecovery(path string) error {
	des, err := os.ReadDir(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	prefix := filepath.Base(path) + ".corrupt-"
	var backups []string
	for _, de := range des {
		if de.Type().IsRegular() && strings.HasPrefix(de.Name(), prefix) {
			backups = append(backups, de.Name())
		}
	}
	if len(backups) > 0 {
		slices.Sort(backups)
		return &ManifestError{
			Path:        filepath.Join(filepath.Dir(path), backups[len(backups)-1]),
			Quarantined: true,
			Cause:       errors.New("manifest missing after quarantine; rebuild required"),
		}
	}
	return nil
}

func (s *Store) quarantineManifest(path string, cause error) *ManifestError {
	stamp := s.clock().UTC().Format("20060102-150405")
	base := fmt.Sprintf("%s.corrupt-%s", path, stamp)
	target := base
	for i := 1; ; i++ {
		_, err := os.Lstat(target)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return &ManifestError{
				Path:        path,
				Quarantined: false,
				Cause:       fmt.Errorf("%w (quarantine failed: %v)", cause, err),
			}
		}
		target = fmt.Sprintf("%s-%d", base, i)
	}
	if err := os.Rename(path, target); err != nil {
		return &ManifestError{
			Path:        path,
			Quarantined: false,
			Cause:       fmt.Errorf("%w (quarantine failed: %v)", cause, err),
		}
	}
	return &ManifestError{
		Path:        target,
		Quarantined: true,
		Cause:       cause,
	}
}

func validateRecord(rec record) error {
	if !rec.Key.Valid() {
		return ErrInvalidKey
	}
	if !isSafeStoredName(rec.File) {
		return errors.New("unsafe stored filename")
	}
	if rec.Bytes <= 0 {
		return errors.New("non-positive byte size")
	}
	if !isAllowedExt(rec.Ext) {
		return errors.New("disallowed extension")
	}
	if !isLowerSHA256(rec.SHA256) {
		return errors.New("invalid sha256")
	}
	if rec.File != entryFileName(rec.Key, rec.SHA256, rec.Ext) {
		return errors.New("stored filename does not match canonical entry name")
	}
	return nil
}

// Save atomically persists data for key. It is idempotent: when key already
// exists with the same SHA-256 and its backing file on disk passes size and
// hash verification, Save returns the existing entry with created=false.
//
// When replacing an existing key with new bytes, the new file is written under
// a distinct content-stamped name and committed via atomic manifest replacement
// before removing the previous file.
func (s *Store) Save(key Key, meta Meta, data []byte) (Entry, bool, error) {
	return s.SaveContext(context.Background(), key, meta, data)
}

// SaveContext is Save, but abandons the write when ctx is done. ctx is checked
// again after acquiring the store lock, so a caller that cancels ctx and then
// calls Delete for the same key cannot have that delete undone by a save that
// was already hashing its data.
func (s *Store) SaveContext(ctx context.Context, key Key, meta Meta, data []byte) (Entry, bool, error) {
	if !key.Valid() {
		return Entry{}, false, ErrInvalidKey
	}
	if len(data) == 0 {
		return Entry{}, false, ErrEmptyImage
	}
	if err := ctx.Err(); err != nil {
		return Entry{}, false, err
	}

	sum := sha256Hex(data)
	ext := sanitizeExt(meta.Ext, data)
	sourceID := sanitizeSourceID(meta.SourceID)
	savedAt := meta.SavedAt.UTC()
	if meta.SavedAt.IsZero() {
		savedAt = s.clock().UTC()
	}

	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	s.mu.RLock()
	manifestErr := s.manifestErr
	curEntries := s.entries
	oldRec, hadOld := curEntries[key]
	s.mu.RUnlock()

	if manifestErr != nil {
		return Entry{}, false, manifestErr
	}
	if err := ctx.Err(); err != nil {
		return Entry{}, false, err
	}

	if hadOld && oldRec.SHA256 == sum && s.verifyRecordFile(oldRec) == nil {
		return oldRec.Entry, false, nil
	}

	rec := record{
		Entry: Entry{
			Key:      key,
			WorkID:   meta.WorkID,
			SourceID: sourceID,
			SavedAt:  savedAt,
			Bytes:    int64(len(data)),
			Ext:      ext,
			SHA256:   sum,
		},
		File: entryFileName(key, sum, ext),
	}

	if err := os.MkdirAll(s.filesDir(), 0o700); err != nil {
		return Entry{}, false, err
	}
	if err := os.MkdirAll(s.stagingDir(), 0o700); err != nil {
		return Entry{}, false, err
	}

	finalPath := filepath.Join(s.filesDir(), rec.File)
	if err := s.writeAtomicViaStaging(finalPath, data); err != nil {
		return Entry{}, false, err
	}

	// Recheck ctx before committing the manifest so a save canceled during disk
	// sync never overwrites a subsequent Delete waiting on persistMu.
	if err := ctx.Err(); err != nil {
		if !hadOld || oldRec.File != rec.File {
			_ = os.Remove(finalPath)
		}
		return Entry{}, false, err
	}

	next := cloneEntries(curEntries)
	next[key] = rec
	if err := s.persistManifest(next); err != nil {
		if !hadOld || oldRec.File != rec.File {
			_ = os.Remove(finalPath)
		}
		return Entry{}, false, err
	}

	s.mu.Lock()
	s.entries = next
	s.mu.Unlock()

	if hadOld && oldRec.File != rec.File {
		if oldPath, err := s.recordPath(oldRec); err == nil {
			_ = os.Remove(oldPath)
		}
	}
	return rec.Entry, true, nil
}

// Has reports whether key is recorded in the manifest and its backing file
// currently exists as a regular file with the expected byte size.
func (s *Store) Has(key Key) bool {
	if !key.Valid() {
		return false
	}
	s.mu.RLock()
	rec, ok := s.entries[key]
	s.mu.RUnlock()
	if !ok {
		return false
	}
	path, err := s.recordPath(rec)
	if err != nil {
		return false
	}
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() == rec.Bytes
}

// Lookup returns the manifest metadata for key, if listed. Use OpenImage or
// Has to verify the backing file on disk.
func (s *Store) Lookup(key Key) (Entry, bool) {
	if !key.Valid() {
		return Entry{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.entries[key]
	if !ok {
		return Entry{}, false
	}
	return rec.Entry, true
}

// OpenImage reads and verifies the saved original image for key. It returns
// ErrNotFound when the key is unknown or its file is missing, and ErrCorrupt
// when the stored file fails size, path, or SHA-256 verification.
func (s *Store) OpenImage(key Key) ([]byte, Entry, error) {
	if !key.Valid() {
		return nil, Entry{}, ErrInvalidKey
	}
	s.mu.RLock()
	rec, ok := s.entries[key]
	s.mu.RUnlock()
	if !ok {
		return nil, Entry{}, ErrNotFound
	}
	data, err := s.readVerifiedRecord(rec)
	if err != nil {
		return nil, rec.Entry, err
	}
	return data, rec.Entry, nil
}

// ImageConfig decodes only the image header metadata (dimensions and color
// model) for key without reading the full file or computing its SHA-256 hash.
// It enforces the same key, path, regular-file, and byte-size checks as
// OpenImage, returning ErrInvalidKey, ErrNotFound, or ErrCorrupt accordingly.
func (s *Store) ImageConfig(key Key) (image.Config, error) {
	if !key.Valid() {
		return image.Config{}, ErrInvalidKey
	}
	s.mu.RLock()
	rec, ok := s.entries[key]
	s.mu.RUnlock()
	if !ok {
		return image.Config{}, ErrNotFound
	}
	path, err := s.recordPath(rec)
	if err != nil {
		return image.Config{}, ErrCorrupt
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return image.Config{}, ErrNotFound
	}
	if err != nil {
		return image.Config{}, err
	}
	if !fi.Mode().IsRegular() || fi.Size() != rec.Bytes {
		return image.Config{}, ErrCorrupt
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return image.Config{}, ErrNotFound
	}
	if err != nil {
		return image.Config{}, err
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return image.Config{}, err
	}
	return cfg, nil
}

// List returns matching entries sorted newest SavedAt first, then by MangaID,
// ChapterID, and Page ascending.
func (s *Store) List(filter Filter) []Entry {
	s.mu.RLock()
	curEntries := s.entries
	s.mu.RUnlock()
	out := make([]Entry, 0, len(curEntries))
	for _, rec := range curEntries {
		if filter.WorkID != 0 && rec.WorkID != filter.WorkID {
			continue
		}
		if filter.MangaID != 0 && rec.Key.MangaID != filter.MangaID {
			continue
		}
		out = append(out, rec.Entry)
	}
	slices.SortFunc(out, compareEntries)
	return out
}

// Delete removes the given keys from the manifest and deletes their backing
// files. Missing or invalid keys are ignored. The manifest is updated
// atomically before removing files on disk so a failed manifest write never
// orphans or destroys existing entries.
func (s *Store) Delete(keys ...Key) (int, error) {
	return s.DeleteContext(context.Background(), keys...)
}

// DeleteContext behaves like Delete, aborting without modifying the manifest or
// disk files if ctx is canceled before the store acquires its persistence lock.
func (s *Store) DeleteContext(ctx context.Context, keys ...Key) (int, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	s.mu.RLock()
	manifestErr := s.manifestErr
	curEntries := s.entries
	s.mu.RUnlock()

	if manifestErr != nil {
		return 0, manifestErr
	}

	var toRemove []record
	next := cloneEntries(curEntries)
	seen := make(map[Key]struct{}, len(keys))
	for _, k := range keys {
		if !k.Valid() {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		if rec, ok := next[k]; ok {
			toRemove = append(toRemove, rec)
			delete(next, k)
		}
	}
	if len(toRemove) == 0 {
		return 0, nil
	}

	if err := s.persistManifest(next); err != nil {
		return 0, err
	}

	s.mu.Lock()
	s.entries = next
	s.mu.Unlock()

	var firstErr error
	for _, rec := range toRemove {
		path, err := s.recordPath(rec)
		if err != nil {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	return len(toRemove), firstErr
}

// Stats returns entry counts, disk byte totals, per-work and per-manga
// breakdowns, and the count of manifest entries whose backing file is missing,
// non-regular, or size-mismatched.
func (s *Store) Stats() Stats {
	s.mu.RLock()
	curEntries := s.entries
	s.mu.RUnlock()

	st := Stats{
		ByWork:  map[int64]WorkStats{},
		ByManga: map[int]MangaStats{},
	}
	for _, rec := range curEntries {
		st.Count++
		ms := st.ByManga[rec.Key.MangaID]
		ms.Count++
		var ws WorkStats
		if rec.WorkID != 0 {
			ws = st.ByWork[rec.WorkID]
			ws.Count++
		}

		path, err := s.recordPath(rec)
		var fi os.FileInfo
		var statErr error
		if err == nil {
			fi, statErr = os.Lstat(path)
		}
		if err != nil || statErr != nil || !fi.Mode().IsRegular() || fi.Size() != rec.Bytes {
			st.MissingFiles++
			ms.MissingFiles++
			if rec.WorkID != 0 {
				ws.MissingFiles++
			}
		} else {
			st.TotalBytes += rec.Bytes
			ms.TotalBytes += rec.Bytes
			if rec.WorkID != 0 {
				ws.TotalBytes += rec.Bytes
			}
		}

		st.ByManga[rec.Key.MangaID] = ms
		if rec.WorkID != 0 {
			st.ByWork[rec.WorkID] = ws
		}
	}
	return st
}

// Rebuild scans files/ for saved original files matching the canonical naming
// format, verifies each file is non-empty and matches its recorded hash prefix,
// deduplicates by Key (preferring newest modification time), and writes a fresh
// manifest.json atomically. Quarantined manifest backups are preserved.
//
// Rebuild refuses to overwrite an unsupported newer manifest version or a
// manifest that failed to quarantine.
func (s *Store) Rebuild() (int, error) {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	s.mu.RLock()
	manifestErr := s.manifestErr
	s.mu.RUnlock()

	if manifestErr != nil && !manifestErr.Quarantined {
		return 0, manifestErr
	}
	s.sweepStaging()

	dirEntries, err := os.ReadDir(s.filesDir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}

	type candidate struct {
		rec     record
		modTime time.Time
	}
	found := map[Key]candidate{}
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		key, hashPrefix, ext, ok := parseEntryFileName(name)
		if !ok {
			continue
		}
		path := filepath.Join(s.filesDir(), name)
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 {
			continue
		}
		sum := sha256Hex(data)
		if !strings.HasPrefix(sum, hashPrefix) {
			continue
		}
		mod := fi.ModTime().UTC()
		cand := candidate{
			rec: record{
				Entry: Entry{
					Key:     key,
					SavedAt: mod,
					Bytes:   int64(len(data)),
					Ext:     ext,
					SHA256:  sum,
				},
				File: name,
			},
			modTime: mod,
		}
		if prev, exists := found[key]; !exists ||
			cand.modTime.After(prev.modTime) ||
			(cand.modTime.Equal(prev.modTime) && cand.rec.File > prev.rec.File) {
			found[key] = cand
		}
	}

	next := make(map[Key]record, len(found))
	for k, c := range found {
		next[k] = c.rec
	}
	if err := s.persistManifest(next); err != nil {
		return 0, err
	}
	s.mu.Lock()
	s.entries = next
	s.manifestErr = nil
	s.mu.Unlock()
	return len(next), nil
}

// Export copies the verified saved original for key into destDir using a
// strictly sanitized filename derived from suggestedName and the entry's
// allowlisted extension. It never traverses outside destDir and never
// overwrites existing unrelated files.
func (s *Store) Export(key Key, destDir, suggestedName string) (string, error) {
	if !key.Valid() {
		return "", ErrInvalidKey
	}
	destDir = strings.TrimSpace(destDir)
	if destDir == "" || strings.ContainsRune(destDir, 0) {
		return "", ErrInvalidExport
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidExport, err)
	}

	data, entry, err := s.OpenImage(key)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absDest, 0o755); err != nil {
		return "", err
	}

	stem := sanitizeExportStem(suggestedName, key, entry.Ext)
	return s.writeUniqueFileAtomic(absDest, stem, entry.Ext, data)
}

// WriteExport writes data into the existing folder destDir as stem plus ext, or with a number appended if that name is
// taken. The file only ever appears with complete content.
func WriteExport(destDir, stem, ext string, data []byte) (string, error) {
	return new(Store).writeUniqueFileAtomic(destDir, stem, ext, data)
}

func (s *Store) recordPath(rec record) (string, error) {
	if !isSafeStoredName(rec.File) {
		return "", ErrCorrupt
	}
	return filepath.Join(s.filesDir(), rec.File), nil
}

func (s *Store) verifyRecordFile(rec record) error {
	_, err := s.readVerifiedRecord(rec)
	return err
}

func (s *Store) readVerifiedRecord(rec record) ([]byte, error) {
	path, err := s.recordPath(rec)
	if err != nil {
		return nil, ErrCorrupt
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() != rec.Bytes {
		return nil, ErrCorrupt
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != rec.Bytes || sha256Hex(data) != rec.SHA256 {
		return nil, ErrCorrupt
	}
	return data, nil
}

func (s *Store) persistManifest(entries map[Key]record) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(s.stagingDir(), 0o700); err != nil {
		return err
	}
	recs := make([]record, 0, len(entries))
	for _, rec := range entries {
		recs = append(recs, rec)
	}
	slices.SortFunc(recs, func(a, b record) int {
		return compareEntries(a.Entry, b.Entry)
	})
	b, err := json.Marshal(manifest{Version: manifestVersion, Entries: recs})
	if err != nil {
		return err
	}
	if s.writeManifest != nil {
		return s.writeManifest(s.manifestPath(), b)
	}
	return s.writeAtomicViaStaging(s.manifestPath(), b)
}

func (s *Store) writeAtomicViaStaging(finalPath string, data []byte) error {
	if s.writeStageFn != nil {
		return s.writeStageFn(finalPath, data)
	}
	f, tmp, err := createLiveTmp(s.stagingDir(), filepath.Base(finalPath))
	if err != nil {
		return err
	}
	defer markTmp(tmp, false)

	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := storage.SyncFile(f); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}

	rename := os.Rename
	if s.renameFileFn != nil {
		rename = s.renameFileFn
	}
	if err := rename(tmp, finalPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Track active staging files across Store instances in this process.
var (
	activeTmpMu sync.Mutex
	activeTmp   = map[string]bool{}
	tmpSeq      atomic.Uint64
)

func markTmp(path string, live bool) {
	path = filepath.Clean(path)
	activeTmpMu.Lock()
	defer activeTmpMu.Unlock()
	if live {
		activeTmp[path] = true
	} else {
		delete(activeTmp, path)
	}
}

func liveTmp(path string) bool {
	path = filepath.Clean(path)
	activeTmpMu.Lock()
	defer activeTmpMu.Unlock()
	return activeTmp[path]
}

func (s *Store) sweepStaging() {
	entries, err := os.ReadDir(s.stagingDir())
	if err != nil {
		return
	}
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if !strings.Contains(name, ".tmp-") {
			continue
		}
		path := filepath.Join(s.stagingDir(), name)
		if liveTmp(path) {
			continue
		}
		_ = os.Remove(path)
	}
}

func createLiveTmp(dir, prefix string) (*os.File, string, error) {
	for {
		name := fmt.Sprintf("%s.tmp-%d", prefix, tmpSeq.Add(1)+uint64(time.Now().UnixNano()))
		tmp := filepath.Join(dir, name)
		markTmp(tmp, true)
		f, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return f, tmp, nil
		}
		markTmp(tmp, false)
		if !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
	}
}

func (s *Store) writeUniqueFileAtomic(destDir, stem, ext string, data []byte) (string, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	f, tmp, err := createLiveTmp(destDir, ".bookmark-export")
	if err != nil {
		return "", err
	}
	defer markTmp(tmp, false)
	defer os.Remove(tmp)

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := storage.SyncFile(f); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}

	link := os.Link
	if s.linkExportFn != nil {
		link = s.linkExportFn
	}
	publish := storage.RenameNoReplace
	if s.publishExport != nil {
		publish = s.publishExport
	}
	linkFallback := false
	for i := 0; i <= maxExportCollisions; i++ {
		name := collisionName(stem, ext, i)
		candidate := filepath.Join(destDir, name)
		if err := ensureInsideDir(destDir, candidate, name); err != nil {
			return "", err
		}
		if !linkFallback {
			err = link(tmp, candidate)
			if err == nil {
				return candidate, nil
			}
			if errors.Is(err, os.ErrExist) {
				continue
			}
			// Some filesystems (e.g. exFAT/FAT32) do not support hard links.
			// Move the synced temp file into place instead: the final name must
			// only ever appear with complete content, or an interrupted export
			// would leave a truncated image that later exports then skip.
			linkFallback = true
		}
		err = publish(tmp, candidate)
		if err == nil {
			return candidate, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("%w: too many filename collisions", ErrInvalidExport)
}

func collisionName(stem, ext string, index int) string {
	suffix := ""
	if index > 0 {
		suffix = fmt.Sprintf(" (%d)", index)
	}
	budget := nameMaxBytes - len(suffix) - len(ext)
	trimmed := trimToBytes(stem, budget)
	if trimmed == "" {
		trimmed = "bookmark"
	}
	return avoidDeviceName(trimmed + suffix + ext)
}

func ensureInsideDir(dir, candidate, name string) error {
	if filepath.Base(candidate) != name || name == "." || name == ".." {
		return ErrInvalidExport
	}
	rel, err := filepath.Rel(dir, candidate)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.Base(rel) != rel {
		return ErrInvalidExport
	}
	return nil
}

func compareEntries(a, b Entry) int {
	if c := b.SavedAt.Compare(a.SavedAt); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Key.MangaID, b.Key.MangaID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Key.ChapterID, b.Key.ChapterID); c != 0 {
		return c
	}
	return cmp.Compare(a.Key.Page, b.Key.Page)
}

func cloneEntries(src map[Key]record) map[Key]record {
	dst := make(map[Key]record, len(src)+1)
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func entryFileName(key Key, sha string, ext string) string {
	return fmt.Sprintf("m%d-c%d-p%d-%s%s", key.MangaID, key.ChapterID, key.Page, sha[:fileHashPrefixLen], ext)
}

func parseEntryFileName(name string) (Key, string, string, bool) {
	if !isSafeStoredName(name) {
		return Key{}, "", "", false
	}
	ext := strings.ToLower(filepath.Ext(name))
	if !isAllowedExt(ext) {
		return Key{}, "", "", false
	}
	stem := strings.TrimSuffix(name, ext)
	parts := strings.Split(stem, "-")
	if len(parts) != 4 {
		return Key{}, "", "", false
	}
	if !strings.HasPrefix(parts[0], "m") || !strings.HasPrefix(parts[1], "c") || !strings.HasPrefix(parts[2], "p") {
		return Key{}, "", "", false
	}
	mangaID, err1 := strconv.Atoi(parts[0][1:])
	chapterID, err2 := strconv.Atoi(parts[1][1:])
	page, err3 := strconv.Atoi(parts[2][1:])
	hashPrefix := parts[3]
	if err1 != nil || err2 != nil || err3 != nil || len(hashPrefix) != fileHashPrefixLen || !isLowerHex(hashPrefix) {
		return Key{}, "", "", false
	}
	key := Key{MangaID: mangaID, ChapterID: chapterID, Page: page}
	if !key.Valid() || entryFileName(key, hashPrefix, ext) != name {
		return Key{}, "", "", false
	}
	return key, hashPrefix, ext, true
}

func isSafeStoredName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return false
	}
	if filepath.Base(name) != name {
		return false
	}
	return isAllowedExt(filepath.Ext(name))
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func isLowerSHA256(s string) bool {
	return len(s) == 64 && isLowerHex(s)
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return len(s) > 0
}

func isAllowedExt(ext string) bool {
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif", ".bin":
		return true
	}
	return false
}

func sanitizeExt(raw string, data []byte) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return sniffExt(data)
	}
	if !strings.HasPrefix(s, ".") {
		s = "." + s
	}
	if isAllowedExt(s) {
		return s
	}
	return ".bin"
}

func sniffExt(data []byte) string {
	switch {
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return ".jpg"
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return ".png"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return ".gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return ".webp"
	case len(data) >= 12 && string(data[4:8]) == "ftyp" &&
		(string(data[8:12]) == "avif" || string(data[8:12]) == "avis"):
		return ".avif"
	default:
		return ".bin"
	}
}

func sanitizeSourceID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxSourceIDLen {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= '0' && c <= '9') ||
			(c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			c == '.' || c == '_' || c == '-'
		if !ok {
			return ""
		}
	}
	return s
}

func sanitizeExportStem(suggested string, key Key, ext string) string {
	fallback := fmt.Sprintf("bookmark-m%d-c%d-p%d", key.MangaID, key.ChapterID, key.Page)
	s := strings.TrimSpace(suggested)
	if s == "" {
		return fallback
	}
	// Take only the final segment across both POSIX and Windows separators so
	// traversal inputs like "../../etc/passwd" cannot leak parent components.
	if idx := strings.LastIndexAny(s, `/\`); idx >= 0 {
		s = s[idx+1:]
	}
	// Replace invalid cross-platform filename characters and control runes.
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	s = strings.Trim(s, " .\t\r\n")
	if s == "" || s == "." || s == ".." {
		return fallback
	}
	// Strip a trailing allowlisted image extension so changing extensions never
	// creates ".jpg.png", while preserving meaningful dots such as "vol.1".
	if rawExt := strings.ToLower(filepath.Ext(s)); isAllowedExt(rawExt) {
		s = strings.TrimRight(s[:len(s)-len(rawExt)], " .\t\r\n")
	}
	if s == "" {
		return fallback
	}
	s = trimToRunes(s, defaultExportStemMaxRunes)
	budget := min(defaultExportStemMaxBytes, nameMaxBytes-len(ext)-len(" (10000)"))
	s = trimToBytes(s, budget)
	s = strings.Trim(s, " .\t\r\n")
	if s == "" {
		return fallback
	}
	return s
}

func trimToRunes(s string, maxRunes int) string {
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i]
		}
		n++
	}
	return s
}

func trimToBytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	for len(s) > maxBytes {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

func avoidDeviceName(name string) string {
	if windowsReservedStem(name) {
		return "_" + name
	}
	return name
}

// windowsReservedStem matches Windows device names including extensions,
// trailing spaces, and superscript COM/LPT digits (matching internal/app).
func windowsReservedStem(name string) bool {
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if r := []rune(stem); len(r) == 4 && (string(r[:3]) == "COM" || string(r[:3]) == "LPT") {
		return (r[3] >= '0' && r[3] <= '9') || r[3] == '¹' || r[3] == '²' || r[3] == '³'
	}
	return false
}

// Package offline manages saved chapter pages, per-title manifests, and
// reading progress that still needs to be sent to the server.
//
// Each account has its own directory at <root>/offline/<account key digest>/:
//
//	owner.json                     account and server address
//	pending.json                   progress awaiting sync
//	reading.json                   reading sessions awaiting upload
//	downloads.json                 manual downloads from this device, kept for a week
//	m<title id>/manga.json         title manifest, including chapter progress
//	m<title id>/cover              original cover image
//	m<title id>/c<chapter id>/0000  saved page images, numbered in order
//
// Keep manifests per title so turning an offline page never rewrites the
// whole library. Open splits the legacy single index.json.
//
// Use IDs and page numbers for filenames, never server-supplied paths. Stage
// chapter pages in a private temporary directory and publish it before
// marking the chapter saved in the manifest. An interrupted download can
// start over without exposing an incomplete chapter.
package offline

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var (
	ErrNoLocation         = errors.New("no offline storage location is configured")
	ErrMangaNotListed     = errors.New("manga is not in the offline index")
	ErrChapterNotListed   = errors.New("chapter is not in the offline index")
	ErrChapterNotSaved    = errors.New("chapter is not saved offline")
	ErrEmptyPage          = errors.New("page is empty")
	ErrNoPages            = errors.New("chapter has no pages")
	ErrMoveTargetOccupied = errors.New("destination already contains offline data")
	ErrMoveTargetBlocked  = errors.New("destination already contains a non-directory entry named offline")
	ErrMoveStageBlocked   = errors.New("destination already contains a file or directory named .offline-moving")
	ErrMoveIntoSelf       = errors.New("cannot move offline data into its own directory")
	ErrMoveOwnerMismatch  = errors.New("destination offline directory does not match this migration")
)

type IndexDecodeError struct{ cause error }

func (e *IndexDecodeError) Error() string {
	return "could not read the offline index: " + e.cause.Error()
}
func (e *IndexDecodeError) Unwrap() error { return e.cause }

// Keep the complete chapter list, including chapters not stored offline, for offline navigation and end-of-title detection.
type Chapter struct {
	ID         int    `json:"id"`
	Order      int    `json:"order"`
	Name       string `json:"name"`
	Scanlator  string `json:"scanlator,omitempty"`
	Uploaded   int64  `json:"uploaded,omitempty"`
	LastPage   int    `json:"lastPage,omitempty"`
	Read       bool   `json:"read,omitempty"`
	LastReadAt int64  `json:"lastReadAt,omitempty"`

	Pages   int   `json:"pages,omitempty"` // A positive value means the complete chapter is stored locally.
	Bytes   int64 `json:"bytes,omitempty"`
	SavedAt int64 `json:"savedAt,omitempty"`
	DoneAt  int64 `json:"doneAt,omitempty"` // Local completion time. Trim removes the earliest completed chapters first.
}

func (c Chapter) Saved() bool { return c.Pages > 0 }

// Chapters follows the source order, oldest to newest.
type Manga struct {
	ID       int       `json:"id"`
	Seq      int       `json:"seq"` // Insertion order in the manifest, used to sort the offline shelf.
	Title    string    `json:"title"`
	Author   string    `json:"author,omitempty"`
	SourceID string    `json:"source,omitempty"`
	LastRead int       `json:"lastRead,omitempty"`
	Cover    bool      `json:"cover,omitempty"`
	Chapters []Chapter `json:"chapters"`
}

type Progress struct {
	Chapter int   `json:"chapter"`
	Page    int   `json:"page"`
	Read    bool  `json:"read,omitempty"`
	At      int64 `json:"at"` // Local timestamp in seconds.
	// A merged chapter can still be stored under its former manga on disk.
	ServerManga int `json:"serverManga,omitempty"`
}

type index struct {
	Mangas  []*Manga   `json:"mangas"`
	Pending []Progress `json:"pending,omitempty"` // Progress pending upload, one entry per chapter.
}

// Store manages one account's offline data. Its methods are safe for concurrent use.
type Store struct {
	mu             sync.Mutex
	owner          backend.Account
	addr           string
	dir            string
	location       Location
	owned          bool // owner.json has been recorded in the directory.
	idx            index
	saved          map[int]int   // Maps chapter ID to manga ID for stored chapters only.
	chapterToManga map[int]int   // A listing may include chapters without any pages here.
	otherListings  map[int][]int // Only IDs shared by multiple manifests after a merge.
	// missing counts chapters listed on disk as saved when Open found no directory for them.
	missing int
	// unsettled marks chapters left without a copy in place by a failed overwrite. The manifest keeps
	// them so the next Open can retry, but they are unavailable until then.
	unsettled map[int]bool
	// changes counts moves of each chapter's directory so Commit can fingerprint the old copy without mu.
	changes map[int]int
	// writing counts active Writers per title. A first download may not have a
	// saved chapter yet, but cleanup must still keep its manifest and directory.
	writing map[int]int
	// open tracks chapters currently in the reader; Trim and Expire must not delete their files.
	open map[int]bool
	// seq orders listings against local progress. progressed and listed hold the seq of each chapter's
	// last recorded progress or mark and of each title's last listing (see Stamp).
	seq        uint64
	progressed map[int]uint64
	listed     map[int]uint64
	// reading holds unreported reading sessions (see reading.go).
	reading     []backend.ReadingSession
	downloads   []DownloadActivity
	downloadErr error
	downloadRev uint64
	// broken and setAside record damaged files found by Open (see damage.go).
	broken   []BrokenManga
	setAside []string
}

// Track temporary files and directories that are still being written across
// Store instances in this process. Cleanup must leave registered paths alone.
var (
	activeTmpMu sync.Mutex
	activeTmp   = map[string]int{}
)

// recovering is held while an Open settles interrupted overwrites. Commit registers
// its chapter first and then waits here, so no Store moves that chapter during it.
var recovering sync.Mutex

func liveTmp(path string) bool {
	activeTmpMu.Lock()
	defer activeTmpMu.Unlock()
	return activeTmp[path] > 0
}

func markTmp(path string, live bool) {
	activeTmpMu.Lock()
	defer activeTmpMu.Unlock()
	if live {
		activeTmp[path]++
	} else if activeTmp[path] <= 1 {
		delete(activeTmp, path)
	} else {
		activeTmp[path]--
	}
}

// tryClaimPaths atomically checks that none of paths are currently active in
// activeTmp, and if all are free, marks them active. Callers must call
// releasePaths with the same paths when done.
func tryClaimPaths(paths ...string) bool {
	activeTmpMu.Lock()
	defer activeTmpMu.Unlock()
	for _, p := range paths {
		if activeTmp[p] > 0 {
			return false
		}
	}
	for _, p := range paths {
		activeTmp[p]++
	}
	return true
}

func releasePaths(paths ...string) {
	for _, p := range paths {
		markTmp(p, false)
	}
}

func Dir(root string, owner backend.Account) string {
	return filepath.Join(root, "offline", backend.DirName(owner.Key()))
}

const (
	legacyIndex = "index.json"
	ownerFile   = "owner.json"
	pendingFile = "pending.json"
	mangaFile   = "manga.json"
	coverFile   = "cover"
)

// Open opens the offline store for owner at addr, creating its directory
// only on the first write. An unresolved owner has no key and must not use
// another account's directory.
//
// The first resolved Suwayomi account can claim the old address-scoped data.
// Subsequent accounts get their own stores. The caller must not keep another
// Store open on the legacy directory during a claim.
func Open(root string, owner backend.Account, addr string) (*Store, error) {
	return Location{Root: root}.Open(owner, addr)
}

func (loc Location) open(owner backend.Account, addr string) (*Store, error) {
	root := loc.Root
	if root == "" || owner.Key() == "" {
		return nil, ErrNoLocation
	}
	s := &Store{owner: owner, addr: strings.TrimRight(addr, "/"), dir: Dir(root, owner), location: loc}
	if err := claim(root, owner); err != nil {
		return nil, err
	}
	if err := func() error {
		recovering.Lock()
		defer recovering.Unlock()
		if err := s.load(); err != nil {
			return err
		}
		// Recover first: a previous copy moved aside by an unfinished overwrite is still needed until then.
		s.recoverOverwriteTxns()
		return nil
	}(); err != nil {
		return nil, err
	}
	sweepTrash(s.dir)
	s.dropMissingChapters()
	s.reindex()
	s.sweepOrphanChapters()
	s.loadDownloadHistory()
	if _, err := os.Stat(s.dir); err == nil {
		s.own() // Record ownership for claimed or old directories; retry on the next write if it fails.
	}
	return s, nil
}

// claim renames the legacy address-scoped directory to the owner's directory.
// It leaves the legacy data in place if the owner already has a directory.
func claim(root string, owner backend.Account) error {
	legacy := owner.Instance.Unclaimed()
	if owner.Kind != backend.Suwayomi || owner == legacy {
		return nil
	}
	from, to := Dir(root, legacy), Dir(root, owner)
	if fi, err := os.Stat(from); err != nil || !fi.IsDir() {
		return nil
	}
	if _, err := os.Lstat(to); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(from, to)
}

// WouldClaim reports whether owner is eligible to claim the legacy directory
// currently open as cur. Defer opening that owner until cur is closed.
func WouldClaim(cur *Store, owner backend.Account) bool {
	legacy := owner.Instance.Unclaimed()
	return cur != nil && owner.Kind == backend.Suwayomi && owner != legacy && cur.owner == legacy
}

// Owner returns the account to which pending progress may be sent.
func (s *Store) Owner() backend.Account { return s.owner }

type ownerRecord struct {
	backend.Account
	Addr string `json:"addr"`
}

// own writes the owner record used by Orphans to identify data for another
// server. Call it with Store.mu held or during Open.
func (s *Store) own() error {
	if err := s.CheckLocation(); err != nil {
		return err
	}
	if s.owned {
		return nil
	}
	if err := writeJSON(filepath.Join(s.dir, ownerFile), ownerRecord{s.owner, s.addr}); err != nil {
		return err
	}
	s.owned = true
	return nil
}

func (s *Store) load() error {
	b, err := os.ReadFile(filepath.Join(s.dir, legacyIndex))
	switch {
	case err == nil:
		return s.split(b)
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if s.idx.Pending, err = loadQueue[Progress](s, pendingFile); err != nil {
		return err
	}
	if s.reading, err = loadQueue[backend.ReadingSession](s, readingFile); err != nil {
		return err
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		var id int
		if !e.IsDir() || strings.Contains(e.Name(), trashMark) {
			continue
		}
		if _, err := fmt.Sscanf(e.Name(), "m%d", &id); err != nil || e.Name() != fmt.Sprintf("m%d", id) {
			continue
		}
		m, err := s.readManga(id)
		var damaged *IndexDecodeError
		switch {
		case errors.Is(err, os.ErrNotExist):
			continue // An incomplete c<id>.tmp alone does not count as a manifest entry.
		case errors.As(err, &damaged):
			s.skipBroken(id, err)
			continue
		case err != nil:
			return err
		}
		s.idx.Mangas = append(s.idx.Mangas, m)
	}
	slices.SortFunc(s.idx.Mangas, func(a, b *Manga) int { return a.Seq - b.Seq })
	slices.SortFunc(s.broken, func(a, b BrokenManga) int { return a.ID - b.ID })
	return nil
}

// split rewrites the legacy index as per-title files and a progress queue.
// Keep the old index until every new file is saved so Open can retry.
func (s *Store) split(b []byte) error {
	if err := json.Unmarshal(b, &s.idx); err != nil {
		return &IndexDecodeError{cause: err}
	}
	for i, m := range s.idx.Mangas {
		m.Seq = i + 1
		if err := s.saveManga(m); err != nil {
			return err
		}
	}
	if err := s.savePending(s.idx.Pending); err != nil {
		return err
	}
	return os.Remove(filepath.Join(s.dir, legacyIndex))
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return &IndexDecodeError{cause: err}
	}
	return nil
}

// dropMissingChapters stops listing chapters whose directory is gone as saved.
// Deleting moves the directory aside before saving the manifest, so an exit or
// a full disk in between leaves such entries. They would otherwise count toward
// usage, fail to open even while connected, and refuse to be saved again.
// Only memory changes here; the next manifest write records it.
func (s *Store) dropMissingChapters() {
	for _, m := range s.idx.Mangas {
		var gone []int
		for i, c := range m.Chapters {
			if c.Saved() && !s.unsettled[c.ID] && dirGone(s.chapterDir(m.ID, c.ID)) {
				gone = append(gone, i)
			}
		}
		if len(gone) == 0 {
			continue
		}
		// A volume that disappeared after loading makes every directory look gone.
		// Keep the entries then, so a later write cannot unlist copies that still exist.
		if _, err := os.Lstat(filepath.Join(s.mangaDir(m.ID), mangaFile)); err != nil {
			continue
		}
		for _, i := range gone {
			c := &m.Chapters[i]
			c.Pages, c.Bytes, c.SavedAt, c.DoneAt = 0, 0, 0, 0
		}
		s.missing += len(gone)
	}
}

// dirGone reports whether a chapter directory does not exist. Holding
// activeTmpMu excludes Writer.Commit, which registers the path before it
// briefly moves the previous copy aside.
func dirGone(path string) bool {
	activeTmpMu.Lock()
	defer activeTmpMu.Unlock()
	if activeTmp[path] > 0 {
		return false
	}
	_, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist)
}

func (s *Store) reindex() {
	s.saved = map[int]int{}
	s.chapterToManga = map[int]int{}
	s.otherListings = nil
	// Keep the first listing as the fallback, as before. The last available
	// copy in manifest order still determines the physical directory.
	for _, m := range slices.Backward(s.idx.Mangas) {
		s.updateChapterIndex(m.ID, nil, m.Chapters)
		for _, c := range m.Chapters {
			if s.available(c) && s.saved[c.ID] == 0 {
				s.saved[c.ID] = m.ID
			}
		}
	}
}

func (s *Store) updateChapterIndex(mangaID int, oldChapters, newChapters []Chapter) {
	if s.chapterToManga == nil {
		s.chapterToManga = make(map[int]int, len(newChapters))
	}
	for _, c := range oldChapters {
		others := s.otherListings[c.ID]
		if s.chapterToManga[c.ID] == mangaID {
			if len(others) == 0 {
				delete(s.chapterToManga, c.ID)
				continue
			}
			s.chapterToManga[c.ID] = others[len(others)-1]
			others = others[:len(others)-1]
		} else {
			others = slices.DeleteFunc(others, func(id int) bool { return id == mangaID })
		}
		if len(others) == 0 {
			delete(s.otherListings, c.ID)
		} else {
			s.otherListings[c.ID] = others
		}
	}
	for _, c := range newChapters {
		if prev := s.chapterToManga[c.ID]; prev != 0 && prev != mangaID {
			if s.otherListings == nil {
				s.otherListings = make(map[int][]int)
			}
			s.otherListings[c.ID] = append(s.otherListings[c.ID], prev)
		}
		s.chapterToManga[c.ID] = mangaID
	}
}

// A Shiki merge can move a chapter ID to a new listing without moving the
// device files. Prefer their manifest until the copy is removed.
func (s *Store) localManga(chapter int) int {
	return cmp.Or(s.saved[chapter], s.chapterToManga[chapter])
}

func (s *Store) mangaDir(id int) string { return filepath.Join(s.dir, fmt.Sprintf("m%d", id)) }

func (s *Store) chapterDir(manga, chapter int) string {
	return filepath.Join(s.mangaDir(manga), fmt.Sprintf("c%d", chapter))
}

func pageName(n int) string { return fmt.Sprintf("%04d", n) }

// writeFileAtomic writes to a unique temporary file before renaming it.
// Writers for the same path do not share staging files, and interruption
// during a write cannot expose a partial file at the final path.
func writeFileAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Register before creating the file so another Store's Open cannot sweep it.
	f, tmp, err := createLiveTmp(path)
	if err != nil {
		return err
	}
	defer markTmp(tmp, false)
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// createLiveTmp reserves a unique <name>.tmp-<number> path and registers it
// before creation, so cleanup recognizes the name but leaves active writes alone.
func createLiveTmp(path string) (*os.File, string, error) {
	for {
		tmp := path + tmpMark + strconv.FormatUint(tmpSeq.Add(1)+uint64(time.Now().UnixNano()), 10)
		markTmp(tmp, true)
		f, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			return f, tmp, nil
		}
		markTmp(tmp, false)
		if !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
	}
}

// mkdirLiveTmp reserves a unique <name>.tmp-<number> directory and registers it
// before creation, so cleanup recognizes the name but leaves active writes alone.
func mkdirLiveTmp(path string) (string, error) {
	for {
		tmp := path + tmpMark + strconv.FormatUint(tmpSeq.Add(1)+uint64(time.Now().UnixNano()), 10)
		markTmp(tmp, true)
		err := os.Mkdir(tmp, 0o700)
		if err == nil {
			return tmp, nil
		}
		markTmp(tmp, false)
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
}

var tmpSeq atomic.Uint64

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, b)
}

func (s *Store) saveManga(m *Manga) error {
	if err := s.own(); err != nil {
		return err
	}
	return writeJSON(filepath.Join(s.mangaDir(m.ID), mangaFile), m)
}

// beforeSavePending is a test hook invoked on each atomic pending.json write.
var beforeSavePending func()

func (s *Store) savePending(next []Progress) error {
	if err := s.own(); err != nil {
		return err
	}
	if beforeSavePending != nil {
		beforeSavePending()
	}
	return writeJSON(filepath.Join(s.dir, pendingFile), next)
}

func (s *Store) manga(id int) *Manga {
	for _, m := range s.idx.Mangas {
		if m.ID == id {
			return m
		}
	}
	return nil
}

func (s *Store) chapter(id int) (*Manga, *Chapter) {
	return s.chapterIn(s.localManga(id), id)
}

func (s *Store) chapterIn(manga, id int) (*Manga, *Chapter) {
	m := s.manga(manga)
	if m != nil {
		for i := range m.Chapters {
			if m.Chapters[i].ID == id {
				return m, &m.Chapters[i]
			}
		}
	}
	return nil, nil
}

func (s *Store) pending(chapter int) int {
	return slices.IndexFunc(s.idx.Pending, func(p Progress) bool { return p.Chapter == chapter })
}

func clone(m *Manga) Manga {
	out := *m
	out.Chapters = slices.Clone(m.Chapters)
	return out
}

// Stamp marks when a listing was taken, for PutMangaAt.
func (s *Store) Stamp() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextSeq()
}

func (s *Store) nextSeq() uint64 {
	s.seq++
	return s.seq
}

// PutMangaAt is PutManga for a listing taken earlier, when Stamp returned at. Progress recorded since then
// is newer than the listing and stays, and a listing older than the stored one is ignored. It only refreshes:
// a title deleted while the listing was on its way stays deleted.
func (s *Store) PutMangaAt(in Manga, now int64, at uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.manga(in.ID) == nil {
		return nil
	}
	return s.putMangaAt(in, now, at)
}

// PutManga refreshes a title manifest without discarding saved chapters,
// even if the server removed them. If progress is queued, keep the further
// reading position. now is local Unix time in seconds.
func (s *Store) PutManga(in Manga, now int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putMangaAt(in, now, s.nextSeq())
}

func (s *Store) putMangaAt(in Manga, now int64, at uint64) error {
	if err := s.checkManga(in.ID); err != nil {
		return err
	}
	if at < s.listed[in.ID] {
		return nil
	}
	old := s.manga(in.ID)
	next := clone(&in)
	if old != nil {
		next.Cover = old.Cover
		// Do not erase offline metadata when a server refresh returns empty fields.
		next.Title = cmp.Or(next.Title, old.Title)
		next.SourceID = cmp.Or(next.SourceID, old.SourceID)
		next.Author = cmp.Or(next.Author, old.Author)
		var pendingSet map[int]struct{}
		if len(s.idx.Pending) > 0 {
			pendingSet = make(map[int]struct{}, len(s.idx.Pending))
			for _, p := range s.idx.Pending {
				pendingSet[p.Chapter] = struct{}{}
			}
		}
		if len(old.Chapters) > 0 {
			oldByID := make(map[int]int, len(old.Chapters))
			for i, o := range old.Chapters {
				if _, exists := oldByID[o.ID]; !exists {
					oldByID[o.ID] = i
				}
			}
			seen := make(map[int]struct{}, len(next.Chapters))
			for i := range next.Chapters {
				c := &next.Chapters[i]
				seen[c.ID] = struct{}{}
				k, ok := oldByID[c.ID]
				if !ok {
					continue
				}
				o := old.Chapters[k]
				c.Pages, c.Bytes, c.SavedAt, c.DoneAt = o.Pages, o.Bytes, o.SavedAt, o.DoneAt
				if _, pending := pendingSet[c.ID]; pending && further(o, *c) || s.progressed[c.ID] > at {
					c.LastPage, c.Read, c.LastReadAt = o.LastPage, o.Read, o.LastReadAt
				}
			}
			// Even after eviction, replay needs the chapter's title until the server confirms its state.
			for _, o := range old.Chapters {
				if _, pending := pendingSet[o.ID]; o.Saved() || pending {
					if _, ok := seen[o.ID]; !ok {
						next.Chapters = append(next.Chapters, o)
					}
				}
			}
		}
		slices.SortStableFunc(next.Chapters, func(x, y Chapter) int { return x.Order - y.Order })
		if _, pending := pendingSet[old.LastRead]; pending || s.progressed[old.LastRead] > at {
			next.LastRead = old.LastRead
		}
	}
	for i := range next.Chapters {
		c := &next.Chapters[i]
		if !c.Read {
			c.DoneAt = 0
		} else if c.Saved() && c.DoneAt == 0 {
			c.DoneAt = now // A chapter completed elsewhere gets the local timestamp when that completion is learned.
		}
	}
	if old != nil {
		next.Seq = old.Seq
		if err := s.saveManga(&next); err != nil {
			return err
		}
		s.noteListed(next.ID, at)
		prevChapters := old.Chapters
		*old = next
		s.updateChapterIndex(old.ID, prevChapters, old.Chapters)
		return nil
	}
	for _, m := range s.idx.Mangas {
		next.Seq = max(next.Seq, m.Seq)
	}
	next.Seq++
	if err := s.saveManga(&next); err != nil {
		return err
	}
	s.noteListed(next.ID, at)
	s.idx.Mangas = append(s.idx.Mangas, &next)
	s.updateChapterIndex(next.ID, nil, next.Chapters)
	return nil
}

func (s *Store) noteListed(manga int, at uint64) {
	if s.listed == nil {
		s.listed = map[int]uint64{}
	}
	s.listed[manga] = at
	s.downloadRev++
}

func (s *Store) noteProgress(chapter int) {
	if s.progressed == nil {
		s.progressed = map[int]uint64{}
	}
	s.progressed[chapter] = s.nextSeq()
	s.downloadRev++
}

func further(a, b Chapter) bool {
	if a.Read != b.Read {
		return a.Read
	}
	return !a.Read && a.LastPage > b.LastPage
}

func (s *Store) SaveCover(manga int, data []byte) error {
	if err := s.CheckLocation(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.manga(manga)
	if m == nil {
		return ErrMangaNotListed
	}
	if err := os.MkdirAll(s.mangaDir(manga), 0o755); err != nil {
		return err
	}
	// Write and rename a temporary cover so a process exit cannot leave an undecodable partial file for HasCover or Cover.
	if err := writeFileAtomic(filepath.Join(s.mangaDir(manga), coverFile), data); err != nil {
		return err
	}
	next := *m
	next.Cover = true
	if err := s.saveManga(&next); err != nil {
		return err
	}
	m.Cover = true
	return nil
}

func (s *Store) Cover(manga int) ([]byte, error) {
	if err := s.CheckLocation(); err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(s.mangaDir(manga), coverFile))
}

// SetOpen records chapters held by the reader, or nil after it closes. Trim and Expire keep them
// so following pages do not disappear mid-read. Explicit Delete is unaffected.
func (s *Store) SetOpen(chapters []int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open = nil
	for _, id := range chapters {
		if s.open == nil {
			s.open = map[int]bool{}
		}
		s.open[id] = true
	}
}

func (s *Store) Has(chapter int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.saved[chapter]
	return ok
}

// SavedChapterIDs snapshots complete chapters only. A manifest can include
// many unsaved chapters as well as unavailable interrupted replacements.
func (s *Store) SavedChapterIDs() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]int, 0, len(s.saved))
	for id := range s.saved {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// SavedChapterOwners pins chapter and manga IDs to the same snapshot.
// A shelf read can still be in flight when the last file is removed.
func (s *Store) SavedChapterOwners() map[int]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.saved)
}

// SavedMangaIDs snapshots membership for library filtering without copying chapter lists.
func (s *Store) SavedMangaIDs() map[int]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make(map[int]bool)
	for _, id := range s.saved {
		ids[id] = true
	}
	return ids
}

func (s *Store) Pages(chapter int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	manga, ok := s.saved[chapter]
	if !ok {
		return 0
	}
	if _, c := s.chapterIn(manga, chapter); c != nil {
		return c.Pages
	}
	return 0
}

// Page reads a zero-based page. The reader can outlive a detached drive.
func (s *Store) Page(chapter, n int) ([]byte, error) {
	if s == nil {
		return nil, ErrLocationUnavailable
	}
	if err := s.CheckLocation(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	manga, ok := s.saved[chapter]
	s.mu.Unlock()
	if !ok {
		return nil, ErrChapterNotSaved
	}
	return os.ReadFile(filepath.Join(s.chapterDir(manga, chapter), pageName(n)))
}

// available reports whether a chapter is saved and its pages are in place. An
// overwrite that could not be settled leaves the entry saved but unavailable.
func (s *Store) available(c Chapter) bool { return c.Saved() && !s.unsettled[c.ID] }

// ShelfItem contains only the fields needed to display a title on the offline shelf.
type ShelfItem struct {
	ID            int
	Title, Author string
	Cover         bool
	Saved         int
}

// Shelf keeps manifest order and counts each title's readable copies, even
// when a chapter ID is shared by two listings after a merge.
func (s *Store) Shelf() []ShelfItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []ShelfItem
	for _, m := range s.idx.Mangas {
		saved := 0
		for _, c := range m.Chapters {
			if s.available(c) {
				saved++
			}
		}
		if saved != 0 {
			out = append(out, ShelfItem{ID: m.ID, Title: m.Title, Author: m.Author, Cover: m.Cover, Saved: saved})
		}
	}
	return out
}

// SavedManga returns the same snapshot as Mangas for one title, including
// chapters that aren't on the device so the reader can follow source order.
func (s *Store) SavedManga(id int) (Manga, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readableManga(s.manga(id))
}

func (s *Store) Mangas() []Manga {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Manga
	for _, m := range s.idx.Mangas {
		if c, ok := s.readableManga(m); ok {
			out = append(out, c)
		}
	}
	return out
}

func (s *Store) readableManga(m *Manga) (Manga, bool) {
	if m == nil || !slices.ContainsFunc(m.Chapters, s.available) {
		return Manga{}, false
	}
	c := clone(m)
	for i := range c.Chapters {
		if ch := &c.Chapters[i]; ch.Saved() && !s.available(*ch) {
			ch.Pages, ch.Bytes, ch.SavedAt, ch.DoneAt = 0, 0, 0, 0
		}
	}
	return c, true
}

// Tracks reports whether the title is in the offline manifest so callers can decide whether to sync its chapters and progress.
func (s *Store) Tracks(manga int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.manga(manga) != nil
}

// MayTrack lets the UI skip preparing a listing without waiting for disk
// writes. When busy, defer the decision to PutMangaAt, which checks again
// under the lock and never creates a missing title.
func (s *Store) MayTrack(manga int) bool {
	if !s.mu.TryLock() {
		return true
	}
	defer s.mu.Unlock()
	return s.manga(manga) != nil
}

func (s *Store) HasCover(manga int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.manga(manga)
	return m != nil && m.Cover
}

func (s *Store) MangaOf(chapter int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.localManga(chapter)
}

func (s *Store) Usage() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usage()
}

func (s *Store) usage() int64 {
	var n int64
	for _, m := range s.idx.Mangas {
		for _, c := range m.Chapters {
			n += c.Bytes
		}
	}
	return n
}

func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.saved)
}

// Writer stages the pages of one chapter. Add pages in order and call Commit
// only after all pages arrive. Abort discards an unfinished copy.
type Writer struct {
	s              *Store
	manga, chapter int
	tmp            string
	pages          int
	bytes          int64
	released       bool // unregistered from Store.writing; guarded by Store.mu
}

// Begin creates a private staging directory for this write. Multiple Writers
// can stage the same chapter without deleting one another's in-progress pages.
// Commit publishes the completed copy. PutManga must list the chapter first.
func (s *Store) Begin(manga, chapter int) (*Writer, error) {
	return s.BeginFromListing(manga, chapter, nil)
}

// BeginFromListing uses a queued listing only to supply missing chapters.
// Register the writer under the same lock so cleanup cannot prune the title in between.
func (s *Store) BeginFromListing(manga, chapter int, listing *Manga) (*Writer, error) {
	if err := s.CheckLocation(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	_, c := s.writeTarget(manga, chapter)
	if c == nil && listing != nil && listing.ID == manga && s.saved[chapter] == 0 && !s.unsettled[chapter] {
		in := *listing
		if current := s.manga(manga); current != nil {
			in = clone(current)
			for _, c := range listing.Chapters {
				if c.ID == chapter || s.chapterToManga[c.ID] == 0 {
					in.Chapters = append(in.Chapters, c)
				}
			}
		}
		// The merged listing is as old as the stored one, so a refresh already on its way still applies.
		if err := s.putMangaAt(in, time.Now().Unix(), s.listed[manga]); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		_, c = s.writeTarget(manga, chapter)
	}
	if c == nil {
		s.mu.Unlock()
		return nil, ErrChapterNotListed
	}
	// Register under the lock so cleanup cannot remove the staging directory's parent.
	if s.writing == nil {
		s.writing = map[int]int{}
	}
	s.writing[manga]++
	s.mu.Unlock()
	w := &Writer{s: s, manga: manga, chapter: chapter}
	base := s.chapterDir(manga, chapter)
	if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
		w.release()
		return nil, err
	}
	tmp, err := mkdirLiveTmp(base)
	if err != nil {
		w.release()
		return nil, err
	}
	w.tmp = tmp
	return w, nil
}

// A writer's directory and manifest must belong to the same title, even if
// a different title listed or saved the chapter while pages were in flight.
func (s *Store) writeTarget(manga, id int) (*Manga, *Chapter) {
	if owner := s.saved[id]; owner != 0 && owner != manga {
		return nil, nil
	}
	m, c := s.chapterIn(manga, id)
	if s.unsettled[id] && c != nil && !c.Saved() {
		return nil, nil
	}
	return m, c
}

func (w *Writer) release() {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	w.releaseLocked()
}

// releaseLocked unregisters this Writer once. The caller must hold Store.mu.
func (w *Writer) releaseLocked() {
	if w.released {
		return
	}
	w.released = true
	if w.s.writing[w.manga]--; w.s.writing[w.manga] <= 0 {
		delete(w.s.writing, w.manga)
	}
}

func (w *Writer) Add(data []byte) error {
	if err := w.s.CheckLocation(); err != nil {
		return err
	}
	if len(data) == 0 {
		return ErrEmptyPage
	}
	if err := os.WriteFile(filepath.Join(w.tmp, pageName(w.pages)), data, 0o644); err != nil {
		return err
	}
	w.pages++
	w.bytes += int64(len(data))
	return nil
}

func (w *Writer) Abort() {
	w.release()
	w.discard()
}

// abortLocked is Abort for callers that already hold Store.mu.
func (w *Writer) abortLocked() {
	w.releaseLocked()
	w.discard()
}

func (w *Writer) discard() {
	markTmp(w.tmp, false)
	if w.s.CheckLocation() == nil {
		os.RemoveAll(w.tmp)
	}
}

// chapterOverwriteTxn records the target metadata and strong content digests of
// an in-flight overwrite so Open can verify pre/post identity before rolling
// forward, while keeping steady-state chapters at c<id> with the unchanged
// manga.json schema.
type chapterOverwriteTxn struct {
	Chapter    int    `json:"chapter"`
	Pages      int    `json:"pages"`
	Bytes      int64  `json:"bytes"`
	SavedAt    int64  `json:"savedAt"`
	DoneAt     int64  `json:"doneAt,omitempty"`
	PreDigest  string `json:"preDigest"`
	PostDigest string `json:"postDigest"`
}

func (t chapterOverwriteTxn) valid(id int) bool {
	return t.Chapter == id && t.Pages > 0 && t.Bytes > 0 &&
		isValidDigest(t.PreDigest) && isValidDigest(t.PostDigest)
}

func isValidDigest(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// chapterDirDigest computes a strong SHA-256 fingerprint over a chapter
// directory, framing the page count and every page's index, byte length, and
// raw bytes while verifying there are no missing, extra, empty, or non-regular
// entries.
func chapterDirDigest(dir string) (string, int, int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", 0, 0, err
	}
	if len(entries) == 0 {
		return "", 0, 0, ErrNoPages
	}
	present := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		present[e.Name()] = struct{}{}
	}
	h := sha256.New()
	_, _ = io.WriteString(h, "sukimi-offline-chapter-v1\n")
	var hdr [8]byte
	binary.BigEndian.PutUint64(hdr[:], uint64(len(entries)))
	_, _ = h.Write(hdr[:])

	var totalBytes int64
	for i := range len(entries) {
		name := pageName(i)
		if _, ok := present[name]; !ok {
			return "", 0, 0, fmt.Errorf("missing or unexpected chapter page %s", name)
		}
		path := filepath.Join(dir, name)
		fi, err := os.Lstat(path)
		if err != nil {
			return "", 0, 0, err
		}
		if !fi.Mode().IsRegular() {
			return "", 0, 0, fmt.Errorf("chapter page %s is not a regular file", name)
		}
		size := fi.Size()
		if size <= 0 {
			return "", 0, 0, ErrEmptyPage
		}
		binary.BigEndian.PutUint64(hdr[:], uint64(i))
		_, _ = h.Write(hdr[:])
		binary.BigEndian.PutUint64(hdr[:], uint64(size))
		_, _ = h.Write(hdr[:])

		f, err := os.Open(path)
		if err != nil {
			return "", 0, 0, err
		}
		n, copyErr := io.Copy(h, f)
		closeErr := f.Close()
		if copyErr != nil {
			return "", 0, 0, copyErr
		}
		if closeErr != nil {
			return "", 0, 0, closeErr
		}
		if n != size {
			return "", 0, 0, fmt.Errorf("chapter page %s size changed during digest", name)
		}
		totalBytes += n
	}
	return hex.EncodeToString(h.Sum(nil)), len(entries), totalBytes, nil
}

// chapterDigest identifies the content of one chapter directory.
type chapterDigest struct {
	sum   string
	pages int
	bytes int64
}

// digestDir lets tests act while a chapter is being read.
var digestDir = chapterDirDigest

func digestChapter(dir string) (chapterDigest, error) {
	sum, pages, bytes, err := digestDir(dir)
	return chapterDigest{sum, pages, bytes}, err
}

// Commit publishes a staged chapter. now is local Unix time in seconds.
func (w *Writer) Commit(now int64) error {
	if w.pages == 0 {
		w.Abort()
		return ErrNoPages
	}
	s := w.s
	if err := s.CheckLocation(); err != nil {
		w.Abort()
		return err
	}
	final := s.chapterDir(w.manga, w.chapter)
	var trash []string
	defer func() {
		if len(trash) > 0 {
			removeTrash(trash)
		}
	}()

	// Keep final protected until the manifest records this chapter (or rollback finishes) so a concurrent
	// Open neither sweeps nor recovers it. Wait for a recovery that claimed it before that.
	markTmp(final, true)
	defer markTmp(final, false)
	recovering.Lock()
	recovering.Unlock()

	// Fingerprint both copies without holding the lock: reading two whole chapters
	// would stall page turns and progress writes. Start over if the old copy moved meanwhile.
	var pre, post chapterDigest
	fingerprinted := -1
	overwrite := false
	resumed := false // The old copy to go back to is beside the chapter, not in place.
	var m *Manga
	var c *Chapter
	s.mu.Lock()
	for {
		m, c = s.writeTarget(w.manga, w.chapter)
		if c == nil {
			w.abortLocked()
			s.mu.Unlock()
			return ErrChapterNotListed
		}
		overwrite = false
		if c.Saved() {
			if _, err := os.Lstat(final); err == nil {
				overwrite = true
			} else if errors.Is(err, os.ErrNotExist) {
				// An unsettled overwrite may still hold usable copies beside the chapter.
				_, ok, txnErr := readOverwrite(final, w.chapter)
				if txnErr != nil {
					w.abortLocked()
					s.mu.Unlock()
					return txnErr
				}
				overwrite = ok
			} else {
				w.abortLocked()
				s.mu.Unlock()
				return err
			}
		}
		change := s.changes[w.chapter]
		if !overwrite || change == fingerprinted {
			break
		}
		s.mu.Unlock()
		if post.sum == "" {
			var err error
			if post, err = digestChapter(w.tmp); err == nil && (post.pages != w.pages || post.bytes != w.bytes) {
				err = fmt.Errorf("staged chapter mismatch: got %d pages (%d bytes), want %d pages (%d bytes)", post.pages, post.bytes, w.pages, w.bytes)
			}
			if err != nil {
				w.Abort()
				return err
			}
		}
		// A damaged old copy has no fingerprint. Continue an unsettled overwrite from the copy it
		// started with, so that stays recoverable; without one, replace the damaged copy directly.
		resumed = false
		if pre, _ = digestChapter(final); pre.sum == "" {
			txn, ok, err := readOverwrite(final, w.chapter)
			if err != nil {
				w.Abort()
				return err
			}
			if ok {
				resumed = true
				if pre, _ = digestChapter(final + nextMark); pre.sum != txn.PostDigest {
					pre.sum = txn.PreDigest
				}
			}
		}
		fingerprinted = change
		s.mu.Lock()
	}
	defer s.mu.Unlock()

	wasSaved := c.Saved()
	nextManga := clone(m)
	ci := slices.IndexFunc(nextManga.Chapters, func(ch Chapter) bool { return ch.ID == w.chapter })
	nc := &nextManga.Chapters[ci]
	nc.Pages, nc.Bytes, nc.SavedAt, nc.DoneAt = w.pages, w.bytes, now, 0
	if nc.Read {
		nc.DoneAt = now
	}
	s.touch(w.chapter)

	if overwrite && pre.sum != "" {
		// Overwrite via a write-ahead transaction (c<id>.next + c<id>.txn) so the
		// committed copy stays at c<id> with zero manga.json schema changes, while
		// any mid-overwrite crash verifies pre/post digests before rolling forward.
		nextDir := final + nextMark
		txnPath := final + txnMark
		markTmp(nextDir, true)
		markTmp(txnPath, true)
		defer func() {
			markTmp(txnPath, false)
			markTmp(nextDir, false)
		}()

		// An earlier overwrite may have left its files behind. Replace its record in one step below:
		// until then it still identifies the copy to go back to.
		if resumed {
			// Its staged copy may be the only complete one. Set it aside under the name recovery searches.
			if err := os.Rename(nextDir, trashPath(final)); err != nil && !errors.Is(err, os.ErrNotExist) {
				w.abortLocked()
				return err
			}
		} else if err := s.trash(nextDir, &trash); err != nil {
			w.abortLocked()
			return err
		}
		if err := renameChapter(w.tmp, nextDir); err != nil {
			w.abortLocked()
			return err
		}
		w.releaseLocked()
		markTmp(w.tmp, false)

		txn := chapterOverwriteTxn{
			Chapter:    w.chapter,
			Pages:      nc.Pages,
			Bytes:      nc.Bytes,
			SavedAt:    nc.SavedAt,
			DoneAt:     nc.DoneAt,
			PreDigest:  pre.sum,
			PostDigest: post.sum,
		}
		if err := writeJSON(txnPath, txn); err != nil {
			_ = s.trash(nextDir, &trash)
			return err
		}
		if err := s.saveManga(&nextManga); err != nil {
			if resumed {
				return err // No complete copy is in place, so let the next Open finish this.
			}
			// If the record stays, the next Open finishes this overwrite, so report that too.
			return errors.Join(err, s.discardOverwrite(final, &trash))
		}
		if err := swapOverwrite(final, &trash); err != nil {
			if _, statErr := os.Lstat(final); statErr != nil {
				// Neither copy is in place. The next Open settles it from the files left on disk.
				delete(s.saved, w.chapter)
				s.markUnsettled(w.chapter)
				return err
			}
			if resumed {
				return err
			}
			// The old copy is still in place, for example because a page was open on Windows.
			// Revert manga.json to match it; if that fails, the next Open rolls forward.
			if saveErr := s.saveManga(m); saveErr != nil {
				return errors.Join(err, saveErr)
			}
			return errors.Join(err, s.discardOverwrite(final, &trash))
		}
		trash = append(trash, copiesAside(final)...)
		_ = removeFile(txnPath)
		*m = nextManga
		s.saved[w.chapter] = w.manga
		delete(s.unsettled, w.chapter)
		return nil
	}

	if !wasSaved {
		// Drop any leftover overwrite record before publishing a first save,
		// or a crash after saveManga could apply it to the new copy.
		if err := s.discardOverwrite(final, &trash); err != nil {
			w.abortLocked()
			return err
		}
	}
	old, err := publishDir(w.tmp, final)
	if err != nil {
		// Unregister and discard a failed stage so future cleanup will not treat it as active.
		w.abortLocked()
		return err
	}
	if old != "" {
		defer markTmp(old, false)
	}
	w.releaseLocked()
	markTmp(w.tmp, false)

	if err := s.saveManga(&nextManga); err != nil {
		// Roll back the newly published directory while final and old are still protected by markTmp.
		if s.trash(final, &trash) == nil && old != "" {
			// Try to restore the previous copy; if that fails, leave old as .del for the next Open.
			_ = os.Rename(old, final)
		}
		return err
	}
	*m = nextManga
	s.saved[w.chapter] = w.manga
	delete(s.unsettled, w.chapter)
	if wasSaved {
		_ = s.discardOverwrite(final, &trash)
	}
	trash = append(trash, copiesAside(final)...)
	return nil
}

// touch records that a chapter's directory is about to move. The caller must hold Store.mu.
func (s *Store) touch(chapter int) {
	if s.changes == nil {
		s.changes = map[int]int{}
	}
	s.changes[chapter]++
}

// discardOverwrite drops an unfinished overwrite of final. The record goes first:
// without its .next, a remaining record could no longer be rolled forward.
func (s *Store) discardOverwrite(final string, trash *[]string) error {
	if err := removeFile(final + txnMark); err != nil {
		return err
	}
	return s.trash(final+nextMark, trash)
}

// dropOverwrite also removes the copies an unfinished overwrite moved aside, for a chapter being deleted.
func (s *Store) dropOverwrite(final string, trash *[]string) error {
	var aside []string
	if _, err := os.Lstat(final + txnMark); err == nil {
		aside = copiesAside(final)
	}
	if err := s.discardOverwrite(final, trash); err != nil {
		return err
	}
	*trash = append(*trash, aside...)
	return nil
}

// readTxn reads an overwrite record; tests replace it to fail the read.
var readTxn = readJSON

// readOverwrite reports whether final has a valid overwrite record. The error is
// set only when the record could not be read, which says nothing about its contents.
func readOverwrite(final string, chapter int) (chapterOverwriteTxn, bool, error) {
	var txn chapterOverwriteTxn
	err := readTxn(final+txnMark, &txn)
	var invalid *IndexDecodeError
	if errors.As(err, &invalid) || errors.Is(err, os.ErrNotExist) {
		return txn, false, nil
	}
	return txn, err == nil && txn.valid(chapter), err
}

// renameChapter moves chapter copies during an overwrite; tests replace it to fail single steps.
var renameChapter = os.Rename

// swapOverwrite replaces final with its staged .next copy. On failure it puts the
// old copy back, or leaves it aside for the next Open, and never adds it to trash.
func swapOverwrite(final string, trash *[]string) error {
	old := trashPath(final)
	markTmp(old, true)
	defer markTmp(old, false)
	if err := renameChapter(final, old); errors.Is(err, os.ErrNotExist) {
		return renameChapter(final+nextMark, final)
	} else if err != nil {
		return err
	}
	if err := renameChapter(final+nextMark, final); err != nil {
		return errors.Join(err, renameChapter(old, final))
	}
	*trash = append(*trash, old)
	return nil
}

// publishDir moves the old copy aside on the same volume before renaming the
// new one into place. Keep the old copy registered and on disk until Commit
// persists the manifest so a failed saveManga can restore it.
func publishDir(tmp, final string) (string, error) {
	old := ""
	if _, err := os.Stat(final); err == nil {
		old = trashPath(final)
		markTmp(old, true)
		if err := os.Rename(final, old); err != nil {
			markTmp(old, false)
			return "", err
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		if old != "" {
			// Try to restore the old complete copy if publishing fails.
			_ = os.Rename(old, final)
			markTmp(old, false)
		}
		return "", err
	}
	return old, nil
}

func (s *Store) Delete(chapters ...int) error {
	s.mu.Lock()
	var trash []string
	err := s.delete(chapters, &trash)
	s.mu.Unlock()
	return errors.Join(err, removeTrash(trash))
}

// Rename and unlist chapter directories under the lock, then remove the files
// after unlocking so page-progress writes do not wait on filesystem cleanup.
// Report removal failures; Open can sweep the leftover trash.
const (
	trashMark = ".del"
	// tmpMark identifies temporary files and directories that Open may sweep once abandoned.
	tmpMark = ".tmp-"
	// nextMark identifies a staged replacement directory for an in-flight chapter overwrite (c<id>.next).
	nextMark = ".next"
	// txnMark identifies the atomic commit record for an in-flight chapter overwrite (c<id>.txn).
	txnMark = ".txn"
)

func trashPath(dir string) string {
	return dir + trashMark + strconv.FormatUint(tmpSeq.Add(1)+uint64(time.Now().UnixNano()), 10)
}

func (s *Store) trash(dir string, trash *[]string) error {
	to := trashPath(dir)
	if err := os.Rename(dir, to); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	*trash = append(*trash, to)
	return nil
}

var removeDir = os.RemoveAll

func removeTrash(dirs []string) error {
	var first error
	for _, d := range dirs {
		if err := removeDir(d); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// sweepTrash matches directory entry names, not globbed paths: the user's
// chosen directory may contain characters such as brackets. Remove only
// managed trash and abandoned temporary paths with the exact name patterns
// and numeric suffixes below, not arbitrary files containing .tmp- or .del.
func sweepTrash(dir string) {
	// Match prefix, ID, marker, and a numeric suffix. For metadata files, the
	// prefix is the entire filename, so no separate ID is required.
	markedName := func(name, prefix, mark string) bool {
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			return false
		}
		id, tail, ok := strings.Cut(rest, mark)
		return ok && ((id == "" && prefix != "") || isDigits(id)) && isDigits(tail)
	}
	// Only managed m<id> directories may contain chapter leftovers.
	mDir := func(name string) bool {
		return len(name) > 1 && name[0] == 'm' && isDigits(name[1:])
	}
	var found []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if !e.IsDir() {
			// At the account root, only these metadata files can leave temporary files.
			if (markedName(e.Name(), pendingFile, tmpMark) || markedName(e.Name(), readingFile, tmpMark) || markedName(e.Name(), downloadFile, tmpMark) || markedName(e.Name(), ownerFile, tmpMark)) && !liveTmp(path) {
				found = append(found, path)
			}
			continue
		}
		switch {
		// Trash can be removed; active stages must remain available to the Writer's Commit.
		case markedName(e.Name(), "m", trashMark):
			found = append(found, path)
			continue
		case markedName(e.Name(), "m", tmpMark):
			if !liveTmp(path) {
				found = append(found, path)
			}
			continue
		case markedName(e.Name(), "c", trashMark), markedName(e.Name(), "c", tmpMark):
			// A managed c<id> directory belongs under m<id>, not at the account root.
			continue
		}
		if !mDir(e.Name()) {
			continue
		}
		inner, _ := os.ReadDir(path)
		for _, c := range inner {
			cp := filepath.Join(path, c.Name())
			// Keep the previous copy of an overwrite that recovery could not settle.
			if base, _, ok := strings.Cut(c.Name(), trashMark); ok {
				if _, ok := parseChapterDirName(base); ok {
					if _, err := os.Lstat(filepath.Join(path, base+txnMark)); err == nil {
						continue
					}
				}
			}
			// Skip a registered staging path, even when its name matches a cleanup pattern.
			if (markedChapterTrash(c.Name()) || markedName(c.Name(), "c", tmpMark)) && !liveTmp(cp) {
				found = append(found, cp)
			}
			// Sweep manifest, cover, and overwrite transaction temporary files only when no write owns them.
			if !c.IsDir() && (markedName(c.Name(), mangaFile, tmpMark) || markedName(c.Name(), coverFile, tmpMark) || markedChapterTxnTmp(c.Name())) && !liveTmp(cp) {
				found = append(found, cp)
			}
		}
	}
	removeTrash(found)
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func markedChapterTrash(name string) bool {
	base, tail, ok := strings.Cut(name, trashMark)
	if !ok || !isDigits(tail) {
		return false
	}
	if _, ok := parseChapterDirName(base); ok {
		return true
	}
	_, ok = parseChapterMarkedName(base, nextMark)
	return ok
}

func markedChapterTxnTmp(name string) bool {
	base, tail, ok := strings.Cut(name, tmpMark)
	if !ok || !isDigits(tail) {
		return false
	}
	_, ok = parseChapterMarkedName(base, txnMark)
	return ok
}

func parseChapterDirName(name string) (int, bool) {
	rest, ok := strings.CutPrefix(name, "c")
	if !ok || !isDigits(rest) {
		return 0, false
	}
	id, err := strconv.Atoi(rest)
	if err != nil || name != fmt.Sprintf("c%d", id) {
		return 0, false
	}
	return id, true
}

func parseChapterMarkedName(name, mark string) (int, bool) {
	base, ok := strings.CutSuffix(name, mark)
	if !ok {
		return 0, false
	}
	return parseChapterDirName(base)
}

// recoverOverwriteTxns reconciles any interrupted chapter overwrite transactions
// (c<id>.next and c<id>.txn) left by a process crash, without touching active
// in-process commits, symlinks, or unrelated user files. The caller must hold recovering.
func (s *Store) recoverOverwriteTxns() {
	var trash []string
	for _, m := range s.idx.Mangas {
		dir := s.mangaDir(m.ID)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		var chapterIDs []int
		seen := map[int]struct{}{}
		for _, e := range entries {
			var (
				id int
				ok bool
			)
			if e.IsDir() {
				id, ok = parseChapterMarkedName(e.Name(), nextMark)
			} else if e.Type().IsRegular() {
				id, ok = parseChapterMarkedName(e.Name(), txnMark)
			}
			if !ok {
				continue
			}
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				chapterIDs = append(chapterIDs, id)
			}
		}
		for _, id := range chapterIDs {
			s.recoverChapterOverwriteTxn(m, id, &trash)
		}
	}
	removeTrash(trash)
}

func (s *Store) recoverChapterOverwriteTxn(m *Manga, id int, trash *[]string) {
	final := s.chapterDir(m.ID, id)
	nextDir := final + nextMark
	txnPath := final + txnMark
	if !tryClaimPaths(final, nextDir, txnPath) {
		return
	}
	defer releasePaths(final, nextDir, txnPath)

	txnInfo, txnErr := os.Lstat(txnPath)
	hasTxn := txnErr == nil && txnInfo.Mode().IsRegular()
	nextInfo, nextErr := os.Lstat(nextDir)
	hasNext := nextErr == nil && nextInfo.IsDir()
	finalInfo, finalErr := os.Lstat(final)
	hasFinal := finalErr == nil && finalInfo.IsDir()

	// No record: the overwrite never started, so only the staged copy is left over.
	if !hasTxn {
		if hasNext {
			_ = s.trash(nextDir, trash)
		}
		return
	}

	// The chapter was deleted since, by a version that does not know the record.
	ci := slices.IndexFunc(m.Chapters, func(ch Chapter) bool { return ch.ID == id })
	if ci < 0 || !m.Chapters[ci].Saved() {
		_ = s.discardOverwrite(final, trash)
		return
	}

	// Invalid record: change nothing it describes. Clean up only while c<id> exists.
	// Otherwise keep the copies beside it, which cannot be verified, until the chapter is saved again.
	txn, ok, err := readOverwrite(final, id)
	if err != nil {
		// The record may still be valid, and a copy set aside may be the only complete one.
		// Keep everything for the next Open; sweepTrash spares those copies while the record exists.
		if !hasFinal {
			s.markUnsettled(id)
		}
		return
	}
	if !ok {
		if hasFinal {
			_ = s.discardOverwrite(final, trash)
		} else {
			s.markUnsettled(id)
		}
		return
	}

	// B is the copy being published and A the one it replaces. A third content under
	// c<id> was written by an older version after the interruption and always wins.
	isB := func(d chapterDigest, err error) bool {
		return err == nil && d == chapterDigest{txn.PostDigest, txn.Pages, txn.Bytes}
	}
	nextIsB := hasNext && isB(digestChapter(nextDir))
	var cur chapterDigest
	var curErr error
	if hasFinal {
		cur, curErr = digestChapter(final)
	}
	// Whichever copy ends up under c<id>, the entry in memory must describe it even
	// if manga.json cannot be written. Keep the record then, so the next Open retries.
	settleB := func() {
		c := m.Chapters[ci]
		savedAt := txn.SavedAt
		doneAt := int64(0)
		if c.Pages == txn.Pages && c.Bytes == txn.Bytes && c.SavedAt > txn.SavedAt {
			// An older release re-downloaded the exact same content later while leaving the
			// unfamiliar transaction behind; preserve its newer timestamps.
			savedAt = c.SavedAt
			if c.Read {
				doneAt = cmp.Or(c.DoneAt, c.SavedAt)
			}
		} else if c.Read {
			doneAt = cmp.Or(txn.DoneAt, c.DoneAt, txn.SavedAt)
		}
		if s.alignChapter(m, ci, txn.Pages, txn.Bytes, savedAt, doneAt) == nil {
			_ = s.discardOverwrite(final, trash)
		}
	}
	alignA := func(a chapterDigest) error {
		c := m.Chapters[ci]
		return s.alignChapter(m, ci, a.pages, a.bytes, c.SavedAt, c.DoneAt)
	}

	switch {
	case hasFinal && isB(cur, nil):
		settleB()
	case hasFinal && cur.sum == txn.PreDigest && nextIsB:
		if swapOverwrite(final, trash) == nil {
			settleB()
		} else if _, err := os.Lstat(final); err == nil {
			_ = alignA(cur)
		} else {
			s.markUnsettled(id)
		}
	case hasFinal && cur.sum == txn.PreDigest:
		if alignA(cur) == nil {
			_ = s.discardOverwrite(final, trash)
		}
	case hasFinal:
		// Either a third content, or a damaged copy. A verified B is better than an incomplete chapter.
		if curErr != nil && nextIsB {
			if swapOverwrite(final, trash) == nil {
				settleB()
			} else if _, err := os.Lstat(final); err != nil {
				s.markUnsettled(id)
			}
			return
		}
		var asideBErr error
		if curErr != nil {
			var asideB string
			var b chapterDigest
			asideB, b, asideBErr = findAside(final, txn.PostDigest)
			if asideB != "" && isB(b, nil) {
				damaged := trashPath(final)
				if renameChapter(final, damaged) != nil {
					return
				}
				if renameChapter(asideB, final) != nil {
					if renameChapter(damaged, final) != nil {
						s.markUnsettled(id)
					}
					return
				}
				*trash = append(*trash, damaged)
				settleB()
				return
			}
		}
		// Older versions sweep copies set aside when they open. If A is still there,
		// c<id> can only be a damaged B.
		aside, a, asideErr := findAside(final, txn.PreDigest)
		if asideErr != nil || (aside == "" && asideBErr != nil) {
			// Could not verify a copy set aside; keep the record and copies for the next Open.
			return
		}
		if aside == "" {
			_ = s.discardOverwrite(final, trash)
			return
		}
		damaged := trashPath(final)
		if renameChapter(final, damaged) != nil {
			return
		}
		if renameChapter(aside, final) != nil {
			if renameChapter(damaged, final) != nil {
				s.markUnsettled(id)
			}
			return
		}
		*trash = append(*trash, damaged)
		if alignA(a) == nil {
			_ = s.discardOverwrite(final, trash)
		}
	case nextIsB:
		if renameChapter(nextDir, final) == nil {
			settleB()
		} else if a, ok := restoreAside(final, txn.PreDigest); ok {
			_ = alignA(a)
		} else {
			s.markUnsettled(id)
		}
	default:
		// B is damaged or gone, for example after a power loss, or a re-save moved
		// it aside before updating the record. Recover B or A if still aside,
		// otherwise the chapter is unavailable until it is saved again.
		asideB, b, asideBErr := findAside(final, txn.PostDigest)
		if asideB != "" && isB(b, nil) && renameChapter(asideB, final) == nil {
			settleB()
			return
		}
		aside, a, asideErr := findAside(final, txn.PreDigest)
		switch {
		case aside != "" && renameChapter(aside, final) == nil:
			if alignA(a) == nil {
				_ = s.discardOverwrite(final, trash)
			}
		case asideB != "" || asideBErr != nil || aside != "" || asideErr != nil || hasNext:
			s.markUnsettled(id)
		default:
			_ = removeFile(txnPath)
		}
	}
}

func (s *Store) markUnsettled(chapter int) {
	if s.unsettled == nil {
		s.unsettled = map[int]bool{}
	}
	s.unsettled[chapter] = true
	s.missing++
}

// restoreAside puts back the copy an interrupted overwrite moved aside.
func restoreAside(final, digest string) (chapterDigest, bool) {
	path, d, _ := findAside(final, digest)
	return d, path != "" && renameChapter(path, final) == nil
}

// findAside returns the copy moved aside that has the given content. Deleted
// chapters use the same names, so only an exact match counts. Read failures are
// returned separately so callers do not mistake an unreadable copy for absence.
func findAside(final, digest string) (string, chapterDigest, error) {
	dir, name := filepath.Split(final)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", chapterDigest{}, nil
		}
		return "", chapterDigest{}, err
	}
	var firstErr error
	for _, e := range entries {
		if tail, ok := strings.CutPrefix(e.Name(), name+trashMark); !ok || !isDigits(tail) || !e.IsDir() {
			continue
		}
		path := filepath.Join(dir, e.Name())
		d, err := digestChapter(path)
		if err == nil && d.sum == digest {
			return path, d, nil
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return "", chapterDigest{}, firstErr
}

// copiesAside lists the directories moved aside from final.
func copiesAside(final string) []string {
	dir, name := filepath.Split(final)
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if tail, ok := strings.CutPrefix(e.Name(), name+trashMark); ok && isDigits(tail) && e.IsDir() {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// alignChapter makes a chapter's entry describe the copy on disk. Memory changes
// even if saving fails, so page counts always match the pages that can be read.
func (s *Store) alignChapter(m *Manga, ci, pages int, bytes, savedAt, doneAt int64) error {
	next := clone(m)
	c := &next.Chapters[ci]
	c.Pages, c.Bytes, c.SavedAt, c.DoneAt = pages, bytes, savedAt, doneAt
	if *c == m.Chapters[ci] {
		return nil
	}
	*m = next
	return s.saveManga(m)
}

// sweepOrphanChapters removes unindexed c<id> directories under loaded m<id>
// titles, reclaiming orphans left by earlier failures without touching saved
// chapters, covers, active writes, symlinks, or unrelated user entries.
func (s *Store) sweepOrphanChapters() {
	var trash []string
	for _, m := range s.idx.Mangas {
		dir := s.mangaDir(m.ID)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		type candidate struct {
			id   int
			path string
		}
		var cands []candidate
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			id, ok := parseChapterDirName(e.Name())
			if !ok {
				continue
			}
			if mangaID, saved := s.saved[id]; saved && mangaID == m.ID {
				continue
			}
			cp := filepath.Join(dir, e.Name())
			if liveTmp(cp) {
				continue
			}
			cands = append(cands, candidate{id: id, path: cp})
		}
		if len(cands) == 0 {
			continue
		}
		// Hold activeTmpMu across the liveTmp check, manifest re-read, and rename to
		// .del so this sweep is mutually exclusive with Writer.Commit's markTmp(final).
		func() {
			activeTmpMu.Lock()
			defer activeTmpMu.Unlock()
			var fresh Manga
			if err := readJSON(filepath.Join(dir, mangaFile), &fresh); err != nil {
				return
			}
			freshSaved := map[int]bool{}
			for _, c := range fresh.Chapters {
				if c.Saved() {
					freshSaved[c.ID] = true
				}
			}
			for _, cand := range cands {
				if freshSaved[cand.id] || activeTmp[cand.path] > 0 {
					continue
				}
				_ = s.trash(cand.path, &trash)
			}
		}()
	}
	removeTrash(trash)
}

func (s *Store) delete(chapters []int, trash *[]string) error {
	if err := s.CheckLocation(); err != nil {
		return err
	}
	var first error
	var changed map[*Manga]bool
	if len(chapters) > 0 {
		targets := make(map[int]struct{}, len(chapters))
		for _, id := range chapters {
			targets[id] = struct{}{}
		}
		for _, m := range s.idx.Mangas {
			for i := range m.Chapters {
				c := &m.Chapters[i]
				if _, ok := targets[c.ID]; !ok || !c.Saved() {
					continue
				}
				s.touch(c.ID)
				final := s.chapterDir(m.ID, c.ID)
				// Drop an unfinished overwrite first, or an exit before the manifest is saved would bring the chapter back.
				err := s.dropOverwrite(final, trash)
				if err == nil {
					err = s.trash(final, trash)
				}
				if err != nil {
					if first == nil {
						first = err
					}
					continue
				}
				c.Pages, c.Bytes, c.SavedAt, c.DoneAt = 0, 0, 0, 0
				delete(s.saved, c.ID)
				s.downloadRev++
				delete(s.unsettled, c.ID)
				if changed == nil {
					changed = make(map[*Manga]bool)
				}
				changed[m] = true
			}
		}
	}
	var pendingSet map[int]struct{}
	if len(s.idx.Pending) > 0 {
		pendingSet = make(map[int]struct{}, len(s.idx.Pending))
		for _, p := range s.idx.Pending {
			pendingSet[p.Chapter] = struct{}{}
		}
	}
	s.idx.Mangas = slices.DeleteFunc(s.idx.Mangas, func(m *Manga) bool {
		if slices.ContainsFunc(m.Chapters, Chapter.Saved) || s.writing[m.ID] > 0 {
			return false
		}
		// Keep the manifest until all of its deferred progress has been reported.
		for _, c := range m.Chapters {
			if _, ok := pendingSet[c.ID]; ok {
				return false
			}
		}
		// Moving the title directory aside removes its manifest from the store.
		if s.trash(s.mangaDir(m.ID), trash) != nil {
			return false
		}
		delete(changed, m)
		s.updateChapterIndex(m.ID, m.Chapters, nil)
		return true
	})
	for m := range changed {
		if err := s.saveManga(m); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Record never changes a read chapter back to unread. With queue enabled,
// it also merges progress into the per-chapter sync queue. Otherwise the server
// already has p, so an older queued entry for the chapter no longer applies:
// keep it only while it still carries a read flag the server has not accepted.
func (s *Store) Record(p Progress, queue bool) error {
	var trash []string
	s.mu.Lock()
	err := s.record(p, queue, &trash)
	s.mu.Unlock()
	return errors.Join(err, removeTrash(trash))
}

func (s *Store) record(p Progress, queue bool, trash *[]string) error {
	m, c := s.chapter(p.Chapter)
	if c == nil {
		return nil
	}
	if p.ServerManga <= 0 || p.ServerManga == m.ID {
		p.ServerManga = 0
	}
	i, settled := s.pending(p.Chapter), false
	if queue || i >= 0 {
		nextPending := slices.Clone(s.idx.Pending)
		switch {
		case i < 0:
			nextPending = append(nextPending, p)
		case queue || nextPending[i].Read && !p.Read:
			q := &nextPending[i]
			q.Page, q.Read, q.At = p.Page, q.Read || p.Read, p.At
			q.ServerManga = cmp.Or(p.ServerManga, q.ServerManga)
		default:
			nextPending, settled = slices.Delete(nextPending, i, i+1), true
		}
		// Persist the queue before the manifest. If only one write succeeds, keep
		// the progress that still needs to reach the server.
		if err := s.savePending(nextPending); err != nil {
			return err
		}
		s.idx.Pending = nextPending
	}
	nextManga := clone(m)
	ci := slices.IndexFunc(nextManga.Chapters, func(ch Chapter) bool { return ch.ID == p.Chapter })
	nc := &nextManga.Chapters[ci]
	if !nc.Read {
		nc.LastPage = p.Page
	}
	if p.Read && !nc.Read {
		nc.Read = true
		if nc.Saved() {
			nc.DoneAt = p.At
		}
	}
	nc.LastReadAt, nextManga.LastRead = p.At, nc.ID
	if err := s.saveManga(&nextManga); err != nil {
		return err
	}
	*m = nextManga
	s.noteProgress(p.Chapter)
	if settled {
		return s.delete(nil, trash) // prune manifests retained only for deferred progress
	}
	return nil
}

// MarkChapters mirrors an explicit server mark without creating a reading event.
// Retire superseded writes first so a later manifest failure cannot replay them.
func (s *Store) MarkChapters(chapters []int, read bool, now int64) error {
	if len(chapters) == 0 {
		return nil
	}
	targets := make(map[int]bool, len(chapters))
	for _, id := range chapters {
		targets[id] = true
	}
	var trash []string
	s.mu.Lock()
	err := s.markChapters(targets, read, now, &trash)
	s.mu.Unlock()
	return errors.Join(err, removeTrash(trash))
}

func (s *Store) markChapters(targets map[int]bool, read bool, now int64, trash *[]string) error {
	next := slices.DeleteFunc(slices.Clone(s.idx.Pending), func(p Progress) bool { return targets[p.Chapter] })
	var err error
	if len(next) != len(s.idx.Pending) {
		if err := s.savePending(next); err != nil {
			return err
		}
		s.idx.Pending = next
		err = s.delete(nil, trash)
	}
	titles := make(map[int]bool)
	for id := range targets {
		titles[s.localManga(id)] = true
	}
	for _, m := range s.idx.Mangas {
		if !titles[m.ID] {
			continue
		}
		var updated Manga
		for i, c := range m.Chapters {
			if !targets[c.ID] || s.localManga(c.ID) != m.ID {
				continue
			}
			if !read {
				c.LastPage, c.DoneAt = 0, 0
			} else if c.Saved() && (!c.Read || c.DoneAt == 0) {
				c.DoneAt = now
			}
			c.Read = read
			if c == m.Chapters[i] {
				continue
			}
			if updated.Chapters == nil {
				updated = clone(m)
			}
			updated.Chapters[i] = c
		}
		if updated.Chapters != nil {
			if e := s.saveManga(&updated); e != nil {
				err = errors.Join(err, e)
				continue
			}
			*m = updated
		}
		for _, c := range m.Chapters {
			if targets[c.ID] && s.localManga(c.ID) == m.ID {
				s.noteProgress(c.ID)
			}
		}
	}
	return err
}

// Queued reports whether p is still the queued progress for its chapter.
func (s *Store) Queued(p Progress) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.pending(p.Chapter)
	return i >= 0 && s.idx.Pending[i] == p
}

func (s *Store) Pending() []Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.idx.Pending)
}

// PendingByManga returns queued progress grouped by manga ID under a single lock.
// Entries whose chapter is not in any local manifest are grouped under key 0.
func (s *Store) PendingByManga() map[int][]Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.idx.Pending) == 0 {
		return nil
	}
	byManga := make(map[int][]Progress)
	for _, p := range s.idx.Pending {
		id := s.localManga(p.Chapter)
		byManga[id] = append(byManga[id], p)
	}
	return byManga
}

// Settle removes the pending record only if it still equals p. A newer
// record stays in the queue for the next sync.
func (s *Store) Settle(p Progress) error {
	s.mu.Lock()
	i := s.pending(p.Chapter)
	if i < 0 || s.idx.Pending[i] != p {
		s.mu.Unlock()
		return nil
	}
	next := slices.Delete(slices.Clone(s.idx.Pending), i, i+1)
	var trash []string
	err := s.savePending(next)
	if err == nil {
		s.idx.Pending = next
		err = s.delete(nil, &trash) // prune manifests retained only for deferred progress
	}
	s.mu.Unlock()
	return errors.Join(err, removeTrash(trash))
}

// SettleMany removes every pending record that still matches an entry in ps,
// writing pending.json and pruning unreferenced manifests at most once.
// Newer records for the same chapters stay in the queue for the next sync.
func (s *Store) SettleMany(ps []Progress) error {
	if len(ps) == 0 {
		return nil
	}
	if len(ps) == 1 {
		return s.Settle(ps[0])
	}
	s.mu.Lock()
	if len(s.idx.Pending) == 0 {
		s.mu.Unlock()
		return nil
	}
	match := make(map[Progress]struct{}, len(ps))
	for _, p := range ps {
		match[p] = struct{}{}
	}
	var removed int
	for _, cur := range s.idx.Pending {
		if _, ok := match[cur]; ok {
			removed++
		}
	}
	if removed == 0 {
		s.mu.Unlock()
		return nil
	}
	// Allocate a non-nil empty slice when all entries are settled so pending.json
	// marshals as "[]" instead of "null", matching Settle's slices.Delete output.
	next := make([]Progress, 0, len(s.idx.Pending)-removed)
	for _, cur := range s.idx.Pending {
		if _, ok := match[cur]; ok {
			continue
		}
		next = append(next, cur)
	}
	var trash []string
	err := s.savePending(next)
	if err == nil {
		s.idx.Pending = next
		err = s.delete(nil, &trash) // prune manifests retained only for deferred progress
	}
	s.mu.Unlock()
	return errors.Join(err, removeTrash(trash))
}

// Trim removes only completed offline chapters not in keep or open in the reader. Return false if still above limit after trimming.
func (s *Store) Trim(limit int64, keep int) bool {
	var trash []string
	s.mu.Lock()
	ok := s.trim(limit, keep, &trash)
	s.mu.Unlock()
	// A failed deletion reclaims no space; do not count it toward the target.
	return removeTrash(trash) == nil && ok
}

func (s *Store) trim(limit int64, keep int, trash *[]string) bool {
	used := s.usage()
	if used <= limit {
		return true
	}
	// Walk the candidates once, from earliest completion, until usage fits the limit.
	var old []Chapter
	for _, m := range s.idx.Mangas {
		for _, c := range m.Chapters {
			if c.Saved() && c.Read && c.ID != keep && !s.open[c.ID] {
				old = append(old, c)
			}
		}
	}
	slices.SortStableFunc(old, func(a, b Chapter) int { return cmp.Compare(a.DoneAt, b.DoneAt) })
	var ids []int
	for _, c := range old {
		if used <= limit {
			break
		}
		ids = append(ids, c.ID)
		used -= c.Bytes
	}
	if len(ids) == 0 {
		return used <= limit
	}
	if s.delete(ids, trash) != nil {
		return false
	}
	return used <= limit
}

// before is a timestamp in seconds. Return the deletion count and any deletion error; an error is not the same as finding no expired chapters.
func (s *Store) Expire(before int64) (int, error) {
	var trash []string
	s.mu.Lock()
	n, err := s.expire(before, &trash)
	s.mu.Unlock()
	return n, errors.Join(err, removeTrash(trash))
}

func (s *Store) expire(before int64, trash *[]string) (int, error) {
	var ids []int
	for _, m := range s.idx.Mangas {
		for _, c := range m.Chapters {
			if c.Saved() && c.Read && c.DoneAt > 0 && c.DoneAt < before && !s.open[c.ID] {
				ids = append(ids, c.ID)
			}
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if err := s.delete(ids, trash); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// MoveRoot relocates the offline directory without replacing existing data.
// It first tries a rename. The copy fallback stages the data under to and
// publishes it only after copying; the next attempt can clean up an abandoned stage.
// Run the returned cleanup only after saving the new location in configuration,
// so an interrupted cleanup cannot leave the configuration pointing at a partial copy.
func MoveRoot(from, to string) (cleanup func() error, err error) {
	confirm, _, err := moveRoot(from, to, false)
	if err != nil || confirm == nil {
		return nil, err
	}
	return func() error {
		removeOld, err := confirm()
		if err != nil {
			return err
		}
		if removeOld != nil {
			return removeOld()
		}
		return nil
	}, nil
}

// MoveRootOwned relocates the offline directory like MoveRoot, and for
// cross-volume copies writes a unique per-migration ownership token into the
// published destination directory. Callers must pass the returned ownerToken to
// VerifyCopyOwner or RemoveOwnedCopy before discarding an unsaved destination
// copy. After saving the new path in configuration, callers invoke confirm to
// verify and clear the destination's ownership marker; only when confirm
// succeeds does it return removeOld to delete the old source directory in the
// background while the new location is already open.
func MoveRootOwned(from, to string) (confirm func() (removeOld func() error, err error), ownerToken string, err error) {
	return moveRoot(from, to, true)
}

func moveRoot(from, to string, markOwner bool) (confirm func() (removeOld func() error, err error), ownerToken string, err error) {
	src, dst := filepath.Join(from, "offline"), filepath.Join(to, "offline")
	srcInfo, err := os.Stat(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	// Only an empty target directory is safe to replace, not a file, link, or unreadable directory.
	if fi, err := os.Lstat(dst); err == nil {
		if !fi.IsDir() {
			return nil, "", ErrMoveTargetBlocked
		}
		entries, err := os.ReadDir(dst)
		if err != nil {
			return nil, "", err
		}
		if len(entries) > 0 {
			return nil, "", ErrMoveTargetOccupied
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}
	if pathWithinDir(dst, srcInfo) {
		return nil, "", ErrMoveIntoSelf
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return nil, "", err
	}
	os.Remove(dst) // an empty destination directory would block the rename
	if renameRoot(src, dst) == nil {
		// Drop any stale ownership marker carried over from an earlier interrupted cross-volume move.
		_ = os.Remove(filepath.Join(dst, copyOwnerMark))
		return nil, "", nil
	}
	stage := filepath.Join(to, movingDir)
	if err := clearStage(stage); err != nil {
		return nil, "", err
	}
	// Mark the stage before copying so a later retry can distinguish it from user data.
	if err := os.Mkdir(stage, 0o755); err != nil {
		return nil, "", err
	}
	if err := os.WriteFile(filepath.Join(stage, stageMark), nil, 0o644); err != nil {
		os.RemoveAll(stage)
		return nil, "", err
	}
	if err := copyTree(src, stage); err != nil {
		os.RemoveAll(stage)
		return nil, "", err
	}
	// Drop any stale ownership marker copied from src before writing a fresh token for this move.
	_ = os.Remove(filepath.Join(stage, copyOwnerMark))
	var token string
	if markOwner {
		token, err = newMoveToken()
		if err != nil {
			os.RemoveAll(stage)
			return nil, "", err
		}
		if err := writeCopyOwnerMark(stage, token); err != nil {
			os.RemoveAll(stage)
			return nil, "", err
		}
	}
	if err := os.Rename(stage, dst); err != nil {
		os.RemoveAll(stage)
		return nil, "", err
	}
	os.Remove(filepath.Join(dst, stageMark))
	return func() (func() error, error) {
		if token != "" {
			if err := ClearCopyOwner(to, token); err != nil {
				return nil, err
			}
		}
		return func() error { return os.RemoveAll(src) }, nil
	}, token, nil
}

// renameRoot moves the directory on one volume; tests can fail it to exercise the copy fallback.
var renameRoot = os.Rename

// pathWithinDir reports whether dst resolves to dirInfo or a descendant of it.
// Resolving symlinks first catches links pointing into dirInfo, while comparing
// existing ancestors with os.SameFile handles case-insensitive filesystems without
// falsely rejecting distinct differently-cased paths on case-sensitive disks.
func pathWithinDir(dst string, dirInfo os.FileInfo) bool {
	if dirInfo == nil || dst == "" {
		return false
	}
	cur := ResolveExistingPath(dst)
	for {
		if fi, err := os.Stat(cur); err == nil && os.SameFile(dirInfo, fi) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

// ResolveExistingPath resolves symlinks along the longest existing ancestor of path
// and reattaches any trailing components that do not exist yet.
func ResolveExistingPath(path string) string {
	if path == "" {
		return ""
	}
	cur := filepath.Clean(path)
	if abs, err := filepath.Abs(cur); err == nil {
		cur = abs
	}
	fallback := cur
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return fallback
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// movingDir is the copy stage. stageMark identifies a stage created by MoveRoot.
// copyOwnerMark identifies a published cross-volume copy as belonging to a
// specific MoveRootOwned transaction until the caller saves config or rolls back.
const (
	movingDir     = ".offline-moving"
	stageMark     = ".sukimi-moving"
	copyOwnerMark = ".sukimi-move-owner"
)

func newMoveToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func writeCopyOwnerMark(dir, token string) error {
	markPath := filepath.Join(dir, copyOwnerMark)
	_ = os.Remove(markPath)
	return os.WriteFile(markPath, []byte(token), 0o600)
}

// MarkCopyOwner generates a unique migration ownership token and writes it into
// <root>/offline so VerifyCopyOwner can later confirm the directory still
// belongs to this migration.
func MarkCopyOwner(root string) (string, error) {
	token, err := newMoveToken()
	if err != nil {
		return "", err
	}
	if err := writeCopyOwnerMark(filepath.Join(root, "offline"), token); err != nil {
		return "", err
	}
	return token, nil
}

// beforeRemoveOwnedCopy is a test hook invoked after openVerifiedCopyRoot has
// opened and verified the destination directory handle and before its contents
// are deleted.
var beforeRemoveOwnedCopy func(root string)

func openVerifiedCopyRoot(root, token string) (*os.Root, os.FileInfo, error) {
	if root == "" || token == "" {
		return nil, nil, ErrMoveOwnerMismatch
	}
	dst := filepath.Join(root, "offline")
	fi, err := os.Lstat(dst)
	if err != nil {
		return nil, nil, err
	}
	if !fi.IsDir() {
		return nil, nil, ErrMoveOwnerMismatch
	}
	dir, err := os.OpenRoot(dst)
	if err != nil {
		return nil, nil, err
	}
	dirInfo, err := dir.Stat(".")
	if err != nil {
		_ = dir.Close()
		return nil, nil, err
	}
	if !os.SameFile(fi, dirInfo) {
		_ = dir.Close()
		return nil, nil, ErrMoveOwnerMismatch
	}
	if err := verifyCopyOwnerInRoot(dir, token); err != nil {
		_ = dir.Close()
		return nil, nil, err
	}
	return dir, dirInfo, nil
}

func verifyCopyOwnerInRoot(dir *os.Root, token string) error {
	mfi, err := dir.Lstat(copyOwnerMark)
	if err != nil {
		return err
	}
	if !mfi.Mode().IsRegular() || mfi.Size() != int64(len(token)) {
		return ErrMoveOwnerMismatch
	}
	f, err := dir.Open(copyOwnerMark)
	if err != nil {
		return err
	}
	defer f.Close()
	got, err := io.ReadAll(io.LimitReader(f, int64(len(token))+1))
	if err != nil {
		return err
	}
	if string(got) != token {
		return ErrMoveOwnerMismatch
	}
	return nil
}

// VerifyCopyOwner confirms that <root>/offline is a real directory containing a
// regular copy-owner marker file whose contents match token.
func VerifyCopyOwner(root, token string) error {
	dir, _, err := openVerifiedCopyRoot(root, token)
	if err != nil {
		return err
	}
	return dir.Close()
}

// ClearCopyOwner verifies that <root>/offline still matches token via an opened
// *os.Root handle and removes the copy-owner marker through that handle.
// Missing, mismatched, symlinked, or unreadable targets return an error so
// callers do not proceed to delete the source directory.
func ClearCopyOwner(root, token string) error {
	dir, _, err := openVerifiedCopyRoot(root, token)
	if err != nil {
		return err
	}
	removeErr := dir.Remove(copyOwnerMark)
	closeErr := dir.Close()
	return errors.Join(removeErr, closeErr)
}

// RemoveOwnedCopy verifies that <root>/offline is a real directory holding a
// matching copy-owner token via an opened *os.Root handle, deletes its contents
// strictly through that handle, and finally removes the empty directory itself
// with a non-recursive os.Remove. If <root>/offline is swapped concurrently for
// another directory, handle-based removal only touches the originally verified
// directory and the final non-recursive os.Remove refuses to delete a foreign
// replacement directory.
func RemoveOwnedCopy(root, token string) error {
	dir, dirInfo, err := openVerifiedCopyRoot(root, token)
	if err != nil {
		return err
	}
	if beforeRemoveOwnedCopy != nil {
		beforeRemoveOwnedCopy(root)
	}
	cleanErr := removeRootContents(dir)
	closeErr := dir.Close()
	if cleanErr != nil || closeErr != nil {
		return errors.Join(cleanErr, closeErr)
	}
	dst := filepath.Join(root, "offline")
	fi, err := os.Lstat(dst)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || !os.SameFile(dirInfo, fi) {
		return ErrMoveOwnerMismatch
	}
	if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func removeRootContents(dir *os.Root) error {
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	entries, readErr := f.ReadDir(-1)
	closeErr := f.Close()
	if readErr != nil || closeErr != nil {
		return errors.Join(readErr, closeErr)
	}
	var firstErr error
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			info, err := dir.Lstat(name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if info.IsDir() {
				sub, err := dir.OpenRoot(name)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				subErr := removeRootContents(sub)
				subCloseErr := sub.Close()
				if err := errors.Join(subErr, subCloseErr); err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
			}
		}
		if err := dir.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// clearStage removes an abandoned marked stage, but refuses to delete an unmarked directory.
func clearStage(stage string) error {
	fi, err := os.Lstat(stage)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return ErrMoveStageBlocked
	}
	if _, err := os.Lstat(filepath.Join(stage, stageMark)); err != nil {
		return ErrMoveStageBlocked
	}
	return os.RemoveAll(stage)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}

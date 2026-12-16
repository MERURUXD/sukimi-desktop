// Package offline 管存在本机的离线副本：哪些话整话存好了、页图放在哪、离线时记下还没回传的进度。
//
// 一个账号一个目录（<根>/offline/<账号键的摘要>/，见 backend.Account），里面：
//
//	owner.json              目录属于哪个账号、在哪个地址上（目录名是摘要，看不出来）
//	pending.json            待回传的进度
//	reading.json            没报到服务端的阅读会话
//	m<作品 id>/manga.json    这部作品的清单（全部章节和进度）
//	m<作品 id>/cover         封面原图
//	m<作品 id>/c<章节 id>/0000 …   一话的页图，按页序号命名
//
// 清单按作品分文件：读本机副本时每翻一页都要记进度，整份清单一起写在大书库上要十几毫秒，
// 按作品写只写几十 KB。旧版的单个 index.json 在 Open 时拆开。
//
// 文件名只用 id 和序号，不用服务端给的路径。一话先写进 c<id>.tmp，页全到齐才改名、再记进清单，
// 所以清单里有的话一定是整话；中途断了重来一遍就行。删除只碰这里自己建的 m<id>、c<id> 目录。
package offline

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	ErrNoLocation         = errors.New("没有离线保存位置")
	ErrMangaNotListed     = errors.New("清单里没有这部作品")
	ErrChapterNotListed   = errors.New("清单里没有这一话")
	ErrChapterNotSaved    = errors.New("这一话没有存到本机")
	ErrEmptyPage          = errors.New("页面是空的")
	ErrNoPages            = errors.New("这一话没有页面")
	ErrMoveTargetOccupied = errors.New("那个文件夹里已经有离线内容了")
	ErrMoveTargetBlocked  = errors.New("那个文件夹里已有名为 offline 的文件")
	ErrMoveStageBlocked   = errors.New("那个文件夹里已有名为 .offline-moving 的文件或文件夹")
	ErrMoveIntoSelf       = errors.New("不能搬到离线目录自己里面")
)

type IndexDecodeError struct{ cause error }

func (e *IndexDecodeError) Error() string { return "离线清单读不出：" + e.cause.Error() }
func (e *IndexDecodeError) Unwrap() error { return e.cause }

// 作品需保存完整章节列表（含未离线章节），以便离线时判断换话及末话。
type Chapter struct {
	ID         int    `json:"id"`
	Order      int    `json:"order"`
	Name       string `json:"name"`
	Uploaded   int64  `json:"uploaded,omitempty"`
	LastPage   int    `json:"lastPage,omitempty"`
	Read       bool   `json:"read,omitempty"`
	LastReadAt int64  `json:"lastReadAt,omitempty"`

	Pages   int   `json:"pages,omitempty"` // > 0 表示本机有整话
	Bytes   int64 `json:"bytes,omitempty"`
	SavedAt int64 `json:"savedAt,omitempty"`
	DoneAt  int64 `json:"doneAt,omitempty"` // 本机时钟的读完时间，Trim 时优先清理最早读完的
}

func (c Chapter) Saved() bool { return c.Pages > 0 }

// Chapters 按来源顺序从旧到新。
type Manga struct {
	ID       int       `json:"id"`
	Seq      int       `json:"seq"` // 进清单的先后，离线书架按它排
	Title    string    `json:"title"`
	Author   string    `json:"author,omitempty"`
	LastRead int       `json:"lastRead,omitempty"`
	Cover    bool      `json:"cover,omitempty"`
	Chapters []Chapter `json:"chapters"`
}

type Progress struct {
	Chapter int   `json:"chapter"`
	Page    int   `json:"page"`
	Read    bool  `json:"read,omitempty"`
	At      int64 `json:"at"` // 本机时间（秒）
}

type index struct {
	Mangas  []*Manga   `json:"mangas"`
	Pending []Progress `json:"pending,omitempty"` // 待回传进度，每话一条
}

// Store 管理一个账号的离线副本，所有方法均可并发调用。
type Store struct {
	mu    sync.Mutex
	owner backend.Account
	addr  string
	dir   string
	owned bool // 目录里已记下 owner.json
	idx   index
	saved map[int]int // chapterID → mangaID，仅包含已落盘章节
	// writing 是各作品还没提交或作废的 Writer 数：头一话还在存的作品没有存好的话，
	// 删除收尾时也不能当成没用的清单收掉
	writing map[int]int
	// open 是阅读器里正开着的话（SetOpen）：页是翻到才从盘上读的，清理（Trim、Expire）不能删
	open map[int]bool
	// reading 是没报到服务端的阅读会话（reading.go）
	reading []backend.ReadingSession
}

// 本进程所有还没写完的临时目录。同一进程里可能同时开着几个 Store（另一个窗口、
// 测试里的重开），清扫残骸时凡是这里登记着的都不能删。
var (
	activeTmpMu sync.Mutex
	activeTmp   = map[string]bool{}
)

func liveTmp(path string) bool {
	activeTmpMu.Lock()
	defer activeTmpMu.Unlock()
	return activeTmp[path]
}

func markTmp(path string, live bool) {
	activeTmpMu.Lock()
	defer activeTmpMu.Unlock()
	if live {
		activeTmp[path] = true
	} else {
		delete(activeTmp, path)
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

// Open 打开 owner 在地址 addr 上的离线副本。清单不存在时不创建目录，延后到首次写入时建立。
// 没查到账号（owner 无键）时不开：不能把一个人的进度记到别人的目录里。
//
// Suwayomi 的真实账号头一次打开时认领升级前按地址存、不分账号的目录（同网页版 claimLegacyData，
// 先到先得，之后的账号从空的开始）。调用方须保证此刻没有别的 Store 开着那个目录。
func Open(root string, owner backend.Account, addr string) (*Store, error) {
	if root == "" || owner.Key() == "" {
		return nil, ErrNoLocation
	}
	s := &Store{owner: owner, addr: strings.TrimRight(addr, "/"), dir: Dir(root, owner)}
	if err := claim(root, owner); err != nil {
		return nil, err
	}
	sweepTrash(s.dir)
	if err := s.load(); err != nil {
		return nil, err
	}
	s.reindex()
	if _, err := os.Stat(s.dir); err == nil {
		s.own() // 认领来的、旧版写的目录补上归属；写不上等下次写入再记
	}
	return s, nil
}

// claim 把升级前按地址存的目录整个改名给 owner。owner 已有目录时不合并，旧目录留着。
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

// WouldClaim 判断 owner 头一次打开时会不会把 cur 开着的目录认领走：会的话 owner 这次不能开（见 Open）。
func WouldClaim(cur *Store, owner backend.Account) bool {
	legacy := owner.Instance.Unclaimed()
	return cur != nil && owner.Kind == backend.Suwayomi && owner != legacy && cur.owner == legacy
}

// Owner 是打开时给的账号，待回传的进度只能发给它。
func (s *Store) Owner() backend.Account { return s.owner }

type ownerRecord struct {
	backend.Account
	Addr string `json:"addr"`
}

// own 在目录里记下归属，供 Orphans 认出别的服务端留下的目录。须持锁或在 Open 里调用。
func (s *Store) own() error {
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
	if err := readJSON(filepath.Join(s.dir, pendingFile), &s.idx.Pending); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := s.loadReading(); err != nil {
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
		m := &Manga{}
		switch err := readJSON(filepath.Join(s.dir, e.Name(), mangaFile), m); {
		case errors.Is(err, os.ErrNotExist):
			continue // 只剩没存完的 c<id>.tmp，不算在清单里
		case err != nil:
			return err
		}
		s.idx.Mangas = append(s.idx.Mangas, m)
	}
	slices.SortFunc(s.idx.Mangas, func(a, b *Manga) int { return a.Seq - b.Seq })
	return nil
}

// split 把旧版的单个 index.json 拆成按作品的文件，都写好了才删旧文件；中途失败下次 Open 重拆。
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
	if err := s.savePending(); err != nil {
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

func (s *Store) reindex() {
	s.saved = map[int]int{}
	for _, m := range s.idx.Mangas {
		for _, c := range m.Chapters {
			if c.Saved() {
				s.saved[c.ID] = m.ID
			}
		}
	}
}

func (s *Store) mangaDir(id int) string { return filepath.Join(s.dir, fmt.Sprintf("m%d", id)) }

func (s *Store) chapterDir(manga, chapter int) string {
	return filepath.Join(s.mangaDir(manga), fmt.Sprintf("c%d", chapter))
}

func pageName(n int) string { return fmt.Sprintf("%04d", n) }

// writeFileAtomic 先写唯一临时名再改名：同一路径的两次写不会互相覆盖临时文件，
// 进程死在写的中途也只留下临时文件，正式文件要么是旧的整份、要么是新的整份。
func writeFileAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// 先登记再建文件：同进程里另一个 Store 的 Open 清扫时就不会把它当残骸删掉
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

// createLiveTmp 建 path 的唯一临时文件（<名字>.tmp-<数字>，清扫认得的形态），建之前就登记成写入中。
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

func (s *Store) savePending() error {
	if err := s.own(); err != nil {
		return err
	}
	return writeJSON(filepath.Join(s.dir, pendingFile), s.idx.Pending)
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
	for _, m := range s.idx.Mangas {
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

// PutManga 用服务端新数据更新作品清单：保留本机已离线章节（含服务端已删除的），
// 若存在待回传进度则保留更远的阅读进度；now 为本机时间（秒）。
func (s *Store) PutManga(in Manga, now int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.manga(in.ID)
	next := clone(&in)
	if old != nil {
		next.Cover = old.Cover
		// 本机副本是连不上时唯一的留底：服务端一次刷新把元数据清空（源站抽风、服务端缺陷）时不跟着清
		next.Title = cmp.Or(next.Title, old.Title)
		next.Author = cmp.Or(next.Author, old.Author)
		seen := map[int]bool{}
		for i := range next.Chapters {
			c := &next.Chapters[i]
			seen[c.ID] = true
			k := slices.IndexFunc(old.Chapters, func(o Chapter) bool { return o.ID == c.ID })
			if k < 0 {
				continue
			}
			o := old.Chapters[k]
			c.Pages, c.Bytes, c.SavedAt, c.DoneAt = o.Pages, o.Bytes, o.SavedAt, o.DoneAt
			if s.pending(c.ID) >= 0 && further(o, *c) {
				c.LastPage, c.Read, c.LastReadAt = o.LastPage, o.Read, o.LastReadAt
			}
		}
		for _, o := range old.Chapters {
			if o.Saved() && !seen[o.ID] {
				next.Chapters = append(next.Chapters, o)
			}
		}
		slices.SortStableFunc(next.Chapters, func(x, y Chapter) int { return x.Order - y.Order })
		if s.pending(old.LastRead) >= 0 {
			next.LastRead = old.LastRead
		}
	}
	for i := range next.Chapters {
		if c := &next.Chapters[i]; c.Saved() && c.Read && c.DoneAt == 0 {
			c.DoneAt = now // 在别处读完的，从知道的这一刻算
		}
	}
	if old != nil {
		next.Seq = old.Seq
		*old = next
		return s.saveManga(old)
	}
	for _, m := range s.idx.Mangas {
		next.Seq = max(next.Seq, m.Seq)
	}
	next.Seq++
	s.idx.Mangas = append(s.idx.Mangas, &next)
	return s.saveManga(&next)
}

func further(a, b Chapter) bool {
	if a.Read != b.Read {
		return a.Read
	}
	return !a.Read && a.LastPage > b.LastPage
}

func (s *Store) SaveCover(manga int, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.manga(manga)
	if m == nil {
		return ErrMangaNotListed
	}
	if err := os.MkdirAll(s.mangaDir(manga), 0o755); err != nil {
		return err
	}
	// 先写临时文件再改名：死在写封面的中途不会留下半个文件，HasCover 与 Cover 也就不会读到解不出的图
	if err := writeFileAtomic(filepath.Join(s.mangaDir(manga), coverFile), data); err != nil {
		return err
	}
	m.Cover = true
	return s.saveManga(m)
}

func (s *Store) Cover(manga int) ([]byte, error) {
	return os.ReadFile(filepath.Join(s.mangaDir(manga), coverFile))
}

// SetOpen 换上阅读器里正开着的各话，nil 表示阅读器关了。这些话在 Trim、Expire 里留着，
// 免得读到一半后面的页从盘上没了；用户亲手删除（Delete）不受影响。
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

func (s *Store) Pages(chapter int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, c := s.chapter(chapter); c != nil {
		return c.Pages
	}
	return 0
}

// n 从 0 起。
func (s *Store) Page(chapter, n int) ([]byte, error) {
	s.mu.Lock()
	manga, ok := s.saved[chapter]
	s.mu.Unlock()
	if !ok {
		return nil, ErrChapterNotSaved
	}
	return os.ReadFile(filepath.Join(s.chapterDir(manga, chapter), pageName(n)))
}

func (s *Store) Mangas() []Manga {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Manga
	for _, m := range s.idx.Mangas {
		if slices.ContainsFunc(m.Chapters, Chapter.Saved) {
			out = append(out, clone(m))
		}
	}
	return out
}

// Tracks 判断该作品是否在离线清单中，用于决定是否同步更新其章节与进度。
func (s *Store) Tracks(manga int) bool {
	s.mu.Lock()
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
	if m, _ := s.chapter(chapter); m != nil {
		return m.ID
	}
	return 0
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

// Writer 往本机写一话。Add 按顺序加页，全加完 Commit 才算数；不要了 Abort。
type Writer struct {
	s              *Store
	manga, chapter int
	tmp            string
	pages          int
	bytes          int64
	released       bool // 已从 Store.writing 里去掉登记，由 Store.mu 保护
}

// Begin 为这次写入开一个独占的临时目录：同一话可以有多个 Writer 同时写，
// 谁 Commit 谁生效，谁的页也不会被另一个删掉（旧实现共用 c<id>.tmp，后开始的会清掉先写的）。
// 调用前须已通过 PutManga 将该作品和章节记入清单。
func (s *Store) Begin(manga, chapter int) (*Writer, error) {
	s.mu.Lock()
	m, c := s.chapter(chapter)
	if c == nil || m.ID != manga {
		s.mu.Unlock()
		return nil, ErrChapterNotListed
	}
	// 在锁里登记：之后的删除收尾不会把这部作品连同要建临时目录的 m<id> 一起收掉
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
	tmp, err := os.MkdirTemp(filepath.Dir(base), filepath.Base(base)+tmpMark+"*")
	if err != nil {
		w.release()
		return nil, err
	}
	markTmp(tmp, true)
	w.tmp = tmp
	return w, nil
}

func (w *Writer) release() {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	w.releaseLocked()
}

// releaseLocked 去掉这个 Writer 的登记，只去一次。须持 Store.mu。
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

// abortLocked 同 Abort，在已持 Store.mu 时用。
func (w *Writer) abortLocked() {
	w.releaseLocked()
	w.discard()
}

func (w *Writer) discard() {
	markTmp(w.tmp, false)
	os.RemoveAll(w.tmp)
}

// now 为本机时间（秒）。
func (w *Writer) Commit(now int64) error {
	if w.pages == 0 {
		w.Abort()
		return ErrNoPages
	}
	s := w.s
	s.mu.Lock()
	defer s.mu.Unlock()
	m, c := s.chapter(w.chapter)
	if c == nil {
		w.abortLocked()
		return ErrChapterNotListed
	}
	final := s.chapterDir(w.manga, w.chapter)
	if err := publishDir(w.tmp, final); err != nil {
		// 换不上去的这份不会再用：不清掉的话它一直登记成写入中，本进程里的清扫也碰不了它
		w.abortLocked()
		return err
	}
	w.releaseLocked()
	markTmp(w.tmp, false)
	c.Pages, c.Bytes, c.SavedAt, c.DoneAt = w.pages, w.bytes, now, 0
	if c.Read {
		c.DoneAt = now
	}
	s.saved[c.ID] = w.manga
	return s.saveManga(m)
}

// publishDir 把写好的临时目录换成正式目录。同盘上先把旧的挪开再改名，
// 不用 RemoveAll 先删：删到一半失败会连旧副本一起丢。
func publishDir(tmp, final string) error {
	old := ""
	if _, err := os.Stat(final); err == nil {
		old = fmt.Sprintf("%s%s%d", final, trashMark, time.Now().UnixNano())
		if err := os.Rename(final, old); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		if old != "" {
			// 换不上去就把旧的换回来，别留下「有目录没内容」的空壳
			_ = os.Rename(old, final)
		}
		return err
	}
	if old != "" {
		removeTrash([]string{old})
	}
	return nil
}

func (s *Store) Delete(chapters ...int) error {
	s.mu.Lock()
	var trash []string
	err := s.delete(chapters, &trash)
	s.mu.Unlock()
	return errors.Join(err, removeTrash(trash))
}

// 删一话几百页要几十毫秒，界面线程也会来拿锁记进度：锁里只把目录改名成回收名并移出清单，
// 真正删文件在放锁后（removeTrash）。改名后清单立刻不再列它，不会出现列着却缺页的话；
// 删文件失败照样报给调用方；留下的回收目录和删到一半退出留下的一样，下次 Open 时再清。
const (
	trashMark = ".del"
	// tmpMark 标出写入中的临时目录与临时文件：退出时留下的这些一定是残次品，Open 时清掉
	tmpMark = ".tmp-"
)

func (s *Store) trash(dir string, trash *[]string) error {
	to := fmt.Sprintf("%s%s%d", dir, trashMark, time.Now().UnixNano())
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

// 保存位置是用户选的，可能带 [ ] 这类通配符，只按目录项名字匹配，不拿路径拼 Glob。
// 顺带清掉写入中留下的临时目录与临时文件（c<id>.tmp-xxxx、pending.json / manga.json / cover 的 .tmp-xxxx）：
// 它们要么是上次写到一半退出，要么是 Commit/rename 失败后的残骸，正式副本不依赖它们。
//
// 只认本包自己写出的形态：<前缀><标记><数字尾巴>，尾巴只由数字组成。用户自己放进离线目录的
// 文件、目录名里恰好带 .tmp- / .del 的也不能动，所以不按「名字含标记」泛匹配。
func sweepTrash(dir string) {
	// markedName 判断名字是不是 <前缀><id><标记><数字>：标记后面是回收 / 临时名的纳秒时间戳。
	// 清单的临时文件没有 id，标记紧跟在 manga.json 后面，所以前缀写成空串时也认
	markedName := func(name, prefix, mark string) bool {
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			return false
		}
		id, tail, ok := strings.Cut(rest, mark)
		return ok && ((id == "" && prefix != "") || isDigits(id)) && isDigits(tail)
	}
	// mDir 判断名字是不是本包的 m<id> 目录：只有它里面的 c<id> 残骸才归这里管
	mDir := func(name string) bool {
		return len(name) > 1 && name[0] == 'm' && isDigits(name[1:])
	}
	var found []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if !e.IsDir() {
			// 根目录下只有待回传进度、阅读会话与归属的临时文件，不会和 m<id> 目录重名
			if (markedName(e.Name(), pendingFile, tmpMark) || markedName(e.Name(), readingFile, tmpMark) || markedName(e.Name(), ownerFile, tmpMark)) && !liveTmp(path) {
				found = append(found, path)
			}
			continue
		}
		switch {
		// 回收名整片可删；临时目录本进程还在写的时候不能动，否则另一个 Store 的 Commit 会找不到源目录
		case markedName(e.Name(), "m", trashMark):
			found = append(found, path)
			continue
		case markedName(e.Name(), "m", tmpMark):
			if !liveTmp(path) {
				found = append(found, path)
			}
			continue
		case markedName(e.Name(), "c", trashMark), markedName(e.Name(), "c", tmpMark):
			// c<id> 目录只可能长在 m<id> 里面，根目录下的同名目录不是本包的
			continue
		}
		if !mDir(e.Name()) {
			continue
		}
		inner, _ := os.ReadDir(path)
		for _, c := range inner {
			cp := filepath.Join(path, c.Name())
			// 正在写的临时目录登记的是它自己，下面这两个名字都可能是它
			if (markedName(c.Name(), "c", trashMark) || markedName(c.Name(), "c", tmpMark)) && !liveTmp(cp) {
				found = append(found, cp)
			}
			// 清单与封面的临时文件：没登记成写入中的是上次写到一半退出的残骸
			if !c.IsDir() && (markedName(c.Name(), mangaFile, tmpMark) || markedName(c.Name(), coverFile, tmpMark)) && !liveTmp(cp) {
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

func (s *Store) delete(chapters []int, trash *[]string) error {
	var first error
	changed := map[*Manga]bool{}
	for _, id := range chapters {
		m, c := s.chapter(id)
		if c == nil || !c.Saved() {
			continue
		}
		if err := s.trash(s.chapterDir(m.ID, id), trash); err != nil && first == nil {
			first = err
			continue
		}
		c.Pages, c.Bytes, c.SavedAt, c.DoneAt = 0, 0, 0, 0
		delete(s.saved, id)
		changed[m] = true
	}
	s.idx.Mangas = slices.DeleteFunc(s.idx.Mangas, func(m *Manga) bool {
		if slices.ContainsFunc(m.Chapters, Chapter.Saved) || s.writing[m.ID] > 0 {
			return false
		}
		// 还有没回传的进度时清单先留着：回传要靠它知道读到了哪
		for _, c := range m.Chapters {
			if s.pending(c.ID) >= 0 {
				return false
			}
		}
		// 整个目录连同 manga.json 一起改名，清单里就没有它了
		if s.trash(s.mangaDir(m.ID), trash) != nil {
			return false
		}
		delete(changed, m)
		return true
	})
	for m := range changed {
		if err := s.saveManga(m); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Record 仅单向推进已读状态（已读不退回未读）；queue 为真时按章节合并写入待回传队列。
func (s *Store) Record(p Progress, queue bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, c := s.chapter(p.Chapter)
	if c == nil {
		return nil
	}
	if !c.Read {
		c.LastPage = p.Page
	}
	if p.Read && !c.Read {
		c.Read = true
		if c.Saved() {
			c.DoneAt = p.At
		}
	}
	c.LastReadAt, m.LastRead = p.At, c.ID
	if queue {
		if i := s.pending(p.Chapter); i >= 0 {
			q := &s.idx.Pending[i]
			q.Page, q.Read, q.At = p.Page, q.Read || p.Read, p.At
		} else {
			s.idx.Pending = append(s.idx.Pending, p)
		}
		// 先写待回传：只写上这一份时回传照样带着读到的页；只写上作品清单就会漏回传
		if err := s.savePending(); err != nil {
			return err
		}
	}
	return s.saveManga(m)
}

func (s *Store) Pending() []Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.idx.Pending)
}

// Settle 仅当队列中的记录仍等于 p 时移除，期间有新记录则保留待下次同步。
func (s *Store) Settle(p Progress) error {
	s.mu.Lock()
	i := s.pending(p.Chapter)
	if i < 0 || s.idx.Pending[i] != p {
		s.mu.Unlock()
		return nil
	}
	s.idx.Pending = slices.Delete(s.idx.Pending, i, i+1)
	var trash []string
	err := s.savePending()
	if err == nil {
		err = s.delete(nil, &trash) // 顺手收掉只为等回传才留着的作品
	}
	s.mu.Unlock()
	return errors.Join(err, removeTrash(trash))
}

// Trim 仅清理已读离线话且不删 keep 与阅读器开着的话（SetOpen）；删尽后仍超 limit 时返回 false。
func (s *Store) Trim(limit int64, keep int) bool {
	var trash []string
	s.mu.Lock()
	ok := s.trim(limit, keep, &trash)
	s.mu.Unlock()
	// 文件没删掉就没腾出空间，不能当作够了
	return removeTrash(trash) == nil && ok
}

func (s *Store) trim(limit int64, keep int, trash *[]string) bool {
	used := s.usage()
	if used <= limit {
		return true
	}
	// 只扫一遍：读完的按读完时间从早到晚删，删到不超上限为止
	var old []Chapter
	for _, m := range s.idx.Mangas {
		for _, c := range m.Chapters {
			if c.Saved() && c.Read && c.ID != keep && !s.open[c.ID] {
				old = append(old, c)
			}
		}
	}
	slices.SortStableFunc(old, func(a, b Chapter) int { return cmp.Compare(a.DoneAt, b.DoneAt) })
	for _, c := range old {
		if used <= limit {
			return true
		}
		if s.delete([]int{c.ID}, trash) != nil {
			return false
		}
		used -= c.Bytes
	}
	return used <= limit
}

// before 为时间戳（秒），返回删除的章节数与删除时的错误：没删掉不能当作「没有过期章节」。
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

// MoveRoot 将 offline 目录迁至 to，目标已有内容时拒绝覆盖。同卷直接改名；跨卷先复制到
// to 下的暂存目录再改名，复制中途退出或崩溃只留下暂存目录，下次迁移时清掉，不会挡住重试。
// 跨卷时旧目录不在这里删：返回的 cleanup 由调用方在配置改指新位置之后再跑，
// 免得删到一半退出时配置还指着残缺的旧目录。
func MoveRoot(from, to string) (cleanup func() error, err error) {
	src, dst := filepath.Join(from, "offline"), filepath.Join(to, "offline")
	if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	// 目标里已有 offline 时只接管空目录：文件、链接是用户的，读不出的目录也不当成空的
	if fi, err := os.Lstat(dst); err == nil {
		if !fi.IsDir() {
			return nil, ErrMoveTargetBlocked
		}
		entries, err := os.ReadDir(dst)
		if err != nil {
			return nil, err
		}
		if len(entries) > 0 {
			return nil, ErrMoveTargetOccupied
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if rel, err := filepath.Rel(src, dst); err == nil && !strings.HasPrefix(rel, "..") {
		return nil, ErrMoveIntoSelf
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return nil, err
	}
	os.Remove(dst) // 空目录挡着改名
	if renameRoot(src, dst) == nil {
		return nil, nil
	}
	stage := filepath.Join(to, movingDir)
	if err := clearStage(stage); err != nil {
		return nil, err
	}
	// 先放上标记再复制：之后见到带标记的暂存目录才认作自己上次没搬完的，不带的是用户的
	if err := os.Mkdir(stage, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(stage, stageMark), nil, 0o644); err != nil {
		os.RemoveAll(stage)
		return nil, err
	}
	if err := copyTree(src, stage); err != nil {
		os.RemoveAll(stage)
		return nil, err
	}
	if err := os.Rename(stage, dst); err != nil {
		os.RemoveAll(stage)
		return nil, err
	}
	os.Remove(filepath.Join(dst, stageMark))
	return func() error { return os.RemoveAll(src) }, nil
}

// renameRoot 是同卷整目录改名，测试里换成失败以走跨卷的复制。
var renameRoot = os.Rename

// movingDir 是跨卷迁移时的暂存目录名；里面的 stageMark 说明它是 MoveRoot 建的。
const (
	movingDir = ".offline-moving"
	stageMark = ".sukimi-moving"
)

// clearStage 清掉上次没搬完的暂存目录；同名却不带标记的是用户的东西，拒绝而不删。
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

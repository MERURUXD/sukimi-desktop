// Package offline 管存在本机的离线副本：哪些话整话存好了、页图放在哪、离线时记下还没回传的进度。
//
// 一台服务端一个目录（<根>/offline/<服务端地址的摘要>/），里面：
//
//	pending.json            待回传的进度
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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	ErrNoLocation         = errors.New("没有离线保存位置")
	ErrMangaNotListed     = errors.New("清单里没有这部作品")
	ErrChapterNotListed   = errors.New("清单里没有这一话")
	ErrChapterNotSaved    = errors.New("这一话没有存到本机")
	ErrEmptyPage          = errors.New("页面是空的")
	ErrNoPages            = errors.New("这一话没有页面")
	ErrMoveTargetOccupied = errors.New("那个文件夹里已经有离线内容了")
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

// Store 管理单台服务端的离线副本，所有方法均可并发调用。
type Store struct {
	mu    sync.Mutex
	dir   string
	idx   index
	saved map[int]int // chapterID → mangaID，仅包含已落盘章节
}

func Dir(root, server string) string {
	sum := sha256.Sum256([]byte(strings.TrimRight(server, "/")))
	return filepath.Join(root, "offline", hex.EncodeToString(sum[:8]))
}

const (
	legacyIndex = "index.json"
	pendingFile = "pending.json"
	mangaFile   = "manga.json"
)

// Open 在清单不存在时不创建目录，延后到首次写入时建立。
func Open(root, server string) (*Store, error) {
	if root == "" || server == "" {
		return nil, ErrNoLocation
	}
	s := &Store{dir: Dir(root, server)}
	sweepTrash(s.dir)
	if err := s.load(); err != nil {
		return nil, err
	}
	s.reindex()
	return s, nil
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

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) saveManga(m *Manga) error {
	return writeJSON(filepath.Join(s.mangaDir(m.ID), mangaFile), m)
}

func (s *Store) savePending() error {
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
	if err := os.WriteFile(filepath.Join(s.mangaDir(manga), "cover"), data, 0o644); err != nil {
		return err
	}
	m.Cover = true
	return s.saveManga(m)
}

func (s *Store) Cover(manga int) ([]byte, error) {
	return os.ReadFile(filepath.Join(s.mangaDir(manga), "cover"))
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
}

// 调用前须已通过 PutManga 将该作品和章节记入清单。
func (s *Store) Begin(manga, chapter int) (*Writer, error) {
	s.mu.Lock()
	m, c := s.chapter(chapter)
	s.mu.Unlock()
	if c == nil || m.ID != manga {
		return nil, ErrChapterNotListed
	}
	w := &Writer{s: s, manga: manga, chapter: chapter, tmp: s.chapterDir(manga, chapter) + ".tmp"}
	if err := os.RemoveAll(w.tmp); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(w.tmp, 0o755); err != nil {
		return nil, err
	}
	return w, nil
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

func (w *Writer) Abort() { os.RemoveAll(w.tmp) }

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
		w.Abort()
		return ErrChapterNotListed
	}
	final := s.chapterDir(w.manga, w.chapter)
	if err := os.RemoveAll(final); err != nil {
		return err
	}
	if err := os.Rename(w.tmp, final); err != nil {
		return err
	}
	c.Pages, c.Bytes, c.SavedAt, c.DoneAt = w.pages, w.bytes, now, 0
	if c.Read {
		c.DoneAt = now
	}
	s.saved[c.ID] = w.manga
	return s.saveManga(m)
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
const trashMark = ".del"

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
func sweepTrash(dir string) {
	var found []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if strings.Contains(e.Name(), trashMark) {
			found = append(found, path)
			continue
		}
		if !strings.HasPrefix(e.Name(), "m") {
			continue
		}
		inner, _ := os.ReadDir(path)
		for _, c := range inner {
			if c.IsDir() && strings.Contains(c.Name(), trashMark) {
				found = append(found, filepath.Join(path, c.Name()))
			}
		}
	}
	removeTrash(found)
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
		if slices.ContainsFunc(m.Chapters, Chapter.Saved) {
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

// Trim 仅清理已读离线话且不删 keep；删尽后仍超 limit 时返回 false。
func (s *Store) Trim(limit int64, keep int) bool {
	var trash []string
	s.mu.Lock()
	ok := s.trim(limit, keep, &trash)
	s.mu.Unlock()
	// 文件没删掉就没腾出空间，不能当作够了
	return removeTrash(trash) == nil && ok
}

func (s *Store) trim(limit int64, keep int, trash *[]string) bool {
	for s.usage() > limit {
		oldest := Chapter{}
		for _, m := range s.idx.Mangas {
			for _, c := range m.Chapters {
				if c.Saved() && c.Read && c.ID != keep && (oldest.ID == 0 || c.DoneAt < oldest.DoneAt) {
					oldest = c
				}
			}
		}
		if oldest.ID == 0 || s.delete([]int{oldest.ID}, trash) != nil {
			return false
		}
	}
	return true
}

// before 为时间戳（秒），返回删除的章节数。
func (s *Store) Expire(before int64) int {
	var trash []string
	s.mu.Lock()
	n := s.expire(before, &trash)
	s.mu.Unlock()
	if removeTrash(trash) != nil {
		return 0
	}
	return n
}

func (s *Store) expire(before int64, trash *[]string) int {
	var ids []int
	for _, m := range s.idx.Mangas {
		for _, c := range m.Chapters {
			if c.Saved() && c.Read && c.DoneAt > 0 && c.DoneAt < before {
				ids = append(ids, c.ID)
			}
		}
	}
	if len(ids) == 0 || s.delete(ids, trash) != nil {
		return 0
	}
	return len(ids)
}

// MoveRoot 将 offline 目录迁至 to（跨卷时回退为复制后删除），目标已有内容时拒绝覆盖。
func MoveRoot(from, to string) error {
	src, dst := filepath.Join(from, "offline"), filepath.Join(to, "offline")
	if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if entries, _ := os.ReadDir(dst); len(entries) > 0 {
		return ErrMoveTargetOccupied
	}
	if rel, err := filepath.Rel(src, dst); err == nil && !strings.HasPrefix(rel, "..") {
		return ErrMoveIntoSelf
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	os.Remove(dst) // 空目录挡着改名
	if os.Rename(src, dst) == nil {
		return nil
	}
	if err := copyTree(src, dst); err != nil {
		os.RemoveAll(dst)
		return err
	}
	return os.RemoveAll(src)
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

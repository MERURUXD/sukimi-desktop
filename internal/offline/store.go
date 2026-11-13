// Package offline 管存在本机的离线副本：哪些话整话存好了、页图放在哪、离线时记下还没回传的进度。
//
// 一台服务端一个目录（<根>/offline/<服务端地址的摘要>/），里面：
//
//	index.json        清单
//	m<作品 id>/cover   封面原图
//	m<作品 id>/c<章节 id>/0000 …   一话的页图，按页序号命名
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
)

// Chapter 是清单里的一话。作品的章节整份都记着（不只是存了的），离线时换话、判断最后一话才对。
type Chapter struct {
	ID         int    `json:"id"`
	Order      int    `json:"order"`
	Name       string `json:"name"`
	Uploaded   int64  `json:"uploaded,omitempty"`
	LastPage   int    `json:"lastPage,omitempty"`
	Read       bool   `json:"read,omitempty"`
	LastReadAt int64  `json:"lastReadAt,omitempty"`

	Pages   int   `json:"pages,omitempty"` // 大于 0 表示本机有整话
	Bytes   int64 `json:"bytes,omitempty"`
	SavedAt int64 `json:"savedAt,omitempty"`
	DoneAt  int64 `json:"doneAt,omitempty"` // 读完的时间（本机的钟），占用超了先删最早读完的
}

// Saved：本机有这一话。
func (c Chapter) Saved() bool { return c.Pages > 0 }

// Manga 是清单里的一部作品，Chapters 按来源顺序从旧到新。
type Manga struct {
	ID       int       `json:"id"`
	Title    string    `json:"title"`
	Author   string    `json:"author,omitempty"`
	LastRead int       `json:"lastRead,omitempty"` // 最近读的那一话的 id
	Cover    bool      `json:"cover,omitempty"`
	Chapters []Chapter `json:"chapters"`
}

// Progress 是一次阅读进度，At 是本机记下的时间（秒）。
type Progress struct {
	Chapter int   `json:"chapter"`
	Page    int   `json:"page"`
	Read    bool  `json:"read,omitempty"`
	At      int64 `json:"at"`
}

type index struct {
	Mangas  []*Manga   `json:"mangas"`
	Pending []Progress `json:"pending,omitempty"` // 还没回传给服务端的进度，一话一条
}

// Store 是一台服务端的离线副本。方法可以在任何 goroutine 里调用。
type Store struct {
	mu    sync.Mutex
	dir   string
	idx   index
	saved map[int]int // 章节 id → 所在作品 id，只含本机有的
}

// Dir 是 root 下放 server 这台服务端离线副本的目录。
func Dir(root, server string) string {
	sum := sha256.Sum256([]byte(strings.TrimRight(server, "/")))
	return filepath.Join(root, "offline", hex.EncodeToString(sum[:8]))
}

// Open 打开（没有就等第一次写时再建）root 下 server 的离线副本。
func Open(root, server string) (*Store, error) {
	if root == "" || server == "" {
		return nil, errors.New("没有离线保存位置")
	}
	s := &Store{dir: Dir(root, server)}
	b, err := os.ReadFile(filepath.Join(s.dir, "index.json"))
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &s.idx); err != nil {
			return nil, fmt.Errorf("离线清单读不出：%w", err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	s.reindex()
	return s, nil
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

// save 先写临时文件再改名，写到一半断电也不会留下半份清单。
func (s *Store) save() error {
	b, err := json.Marshal(&s.idx)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, "index.json.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, "index.json"))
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

// PutManga 记下作品和它整份的章节（服务端刚给的）。本机副本按章节 id 接着留；
// 服务端已经没有、本机还存着的话也留着，按来源顺序插回去。进度取读得更远的：
// 有没回传的离线进度时本机的可能更新。now 是本机时间（秒）。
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
		*old = next
	} else {
		s.idx.Mangas = append(s.idx.Mangas, &next)
	}
	return s.save()
}

// further：a 比 b 读得更远。已读比未读远，都没读完比页码。
func further(a, b Chapter) bool {
	if a.Read != b.Read {
		return a.Read
	}
	return !a.Read && a.LastPage > b.LastPage
}

// SaveCover 存作品的封面原图，离线书架用。
func (s *Store) SaveCover(manga int, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.manga(manga)
	if m == nil {
		return errors.New("清单里没有这部作品")
	}
	if err := os.MkdirAll(s.mangaDir(manga), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(s.mangaDir(manga), "cover"), data, 0o644); err != nil {
		return err
	}
	m.Cover = true
	return s.save()
}

// Cover 读作品的封面原图。
func (s *Store) Cover(manga int) ([]byte, error) {
	return os.ReadFile(filepath.Join(s.mangaDir(manga), "cover"))
}

// Has：本机有这一话的整话。
func (s *Store) Has(chapter int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.saved[chapter]
	return ok
}

// Pages 是本机这一话的页数，没有是 0。
func (s *Store) Pages(chapter int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, c := s.chapter(chapter); c != nil {
		return c.Pages
	}
	return 0
}

// Page 读本机这一话的第 n 页（从 0 起）。
func (s *Store) Page(chapter, n int) ([]byte, error) {
	s.mu.Lock()
	manga, ok := s.saved[chapter]
	s.mu.Unlock()
	if !ok {
		return nil, errors.New("这一话没有存到本机")
	}
	return os.ReadFile(filepath.Join(s.chapterDir(manga, chapter), pageName(n)))
}

// Mangas 是有本机副本的作品，各带整份章节。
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

// Tracks：清单里有这部作品，它的章节和进度变了要跟着记（PutManga、Record）。
func (s *Store) Tracks(manga int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.manga(manga) != nil
}

// HasCover：这部作品的封面存过了。
func (s *Store) HasCover(manga int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.manga(manga)
	return m != nil && m.Cover
}

// MangaOf 是清单里这一话所在作品的 id，没有是 0。
func (s *Store) MangaOf(chapter int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, _ := s.chapter(chapter); m != nil {
		return m.ID
	}
	return 0
}

// Usage 是本机副本一共占多少字节（只算页图）。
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

// Count 是本机一共存了几话。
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

// Begin 开始存一话；作品和这一话要先用 PutManga 记进清单。上次没写完的残留先清掉。
func (s *Store) Begin(manga, chapter int) (*Writer, error) {
	s.mu.Lock()
	m, c := s.chapter(chapter)
	s.mu.Unlock()
	if c == nil || m.ID != manga {
		return nil, errors.New("清单里没有这一话")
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

// Add 写下一页。
func (w *Writer) Add(data []byte) error {
	if len(data) == 0 {
		return errors.New("页面是空的")
	}
	if err := os.WriteFile(filepath.Join(w.tmp, pageName(w.pages)), data, 0o644); err != nil {
		return err
	}
	w.pages++
	w.bytes += int64(len(data))
	return nil
}

// Abort 丢掉写了一半的。
func (w *Writer) Abort() { os.RemoveAll(w.tmp) }

// Commit 把写好的一话换上去并记进清单；now 是本机时间（秒）。
func (w *Writer) Commit(now int64) error {
	if w.pages == 0 {
		w.Abort()
		return errors.New("这一话没有页面")
	}
	s := w.s
	s.mu.Lock()
	defer s.mu.Unlock()
	_, c := s.chapter(w.chapter)
	if c == nil {
		w.Abort()
		return errors.New("清单里没有这一话")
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
	return s.save()
}

// Delete 删掉这些话的本机副本。一部作品的副本删光了，封面和它在清单里的记录也一起删。
func (s *Store) Delete(chapters ...int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.delete(chapters)
}

func (s *Store) delete(chapters []int) error {
	var first error
	for _, id := range chapters {
		m, c := s.chapter(id)
		if c == nil || !c.Saved() {
			continue
		}
		if err := os.RemoveAll(s.chapterDir(m.ID, id)); err != nil && first == nil {
			first = err
			continue
		}
		c.Pages, c.Bytes, c.SavedAt, c.DoneAt = 0, 0, 0, 0
		delete(s.saved, id)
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
		os.RemoveAll(s.mangaDir(m.ID))
		return true
	})
	if err := s.save(); err != nil && first == nil {
		first = err
	}
	return first
}

// Record 记下读到了哪：清单里的进度只往前走（已读不会改回未读）。queue 为真时还排进待回传的，
// 同一话只留一条。清单里没有的话不管。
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
	}
	return s.save()
}

// Pending 是还没回传给服务端的进度。
func (s *Store) Pending() []Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.idx.Pending)
}

// Settle 在 p 回传完（或用不着回传）后把它划掉；这期间又记了新的就留着下次传。
func (s *Store) Settle(p Progress) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.pending(p.Chapter)
	if i < 0 || s.idx.Pending[i] != p {
		return nil
	}
	s.idx.Pending = slices.Delete(s.idx.Pending, i, i+1)
	return s.delete(nil) // 顺手收掉只为等回传才留着的作品
}

// Trim 让占用不超过 limit：从最早读完的删起，keep 那一话不删。读完的删光了还超就返回 false。
func (s *Store) Trim(limit int64, keep int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.usage() > limit {
		oldest := Chapter{}
		for _, m := range s.idx.Mangas {
			for _, c := range m.Chapters {
				if c.Saved() && c.Read && c.ID != keep && (oldest.ID == 0 || c.DoneAt < oldest.DoneAt) {
					oldest = c
				}
			}
		}
		if oldest.ID == 0 || s.delete([]int{oldest.ID}) != nil {
			return false
		}
	}
	return true
}

// Expire 删掉在 before（秒）之前读完的副本，返回删了几话。
func (s *Store) Expire(before int64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []int
	for _, m := range s.idx.Mangas {
		for _, c := range m.Chapters {
			if c.Saved() && c.Read && c.DoneAt > 0 && c.DoneAt < before {
				ids = append(ids, c.ID)
			}
		}
	}
	if len(ids) == 0 || s.delete(ids) != nil {
		return 0
	}
	return len(ids)
}

// MoveRoot 把 from 下所有服务端的离线副本搬到 to 下。to 里已经有离线副本时不搬，免得盖掉。
// 同一个盘上是改名；跨盘改不了名，就逐个文件复制过去再删原来的。
func MoveRoot(from, to string) error {
	src, dst := filepath.Join(from, "offline"), filepath.Join(to, "offline")
	if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if entries, _ := os.ReadDir(dst); len(entries) > 0 {
		return errors.New("那个文件夹里已经有离线内容了")
	}
	if rel, err := filepath.Rel(src, dst); err == nil && !strings.HasPrefix(rel, "..") {
		return errors.New("不能搬到离线目录自己里面")
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	os.Remove(dst) // 空目录挡着改名
	if os.Rename(src, dst) == nil {
		return nil
	}
	if err := copyTree(src, dst); err != nil {
		os.RemoveAll(dst) // 复制到一半的是刚建的，原来的还在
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

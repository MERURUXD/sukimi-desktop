package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// librarySnap 把上次取到的书库存成一个文件：下次带着已存的令牌连上服务端后先显示它，
// 不用等书库查询回来；最新的取回后整份替换。只存一份，记着是哪台服务端、哪版查询存的，对不上就不用。
// 登录、退出登录、换服务端时删掉，不会把上一个账号的书库显示给下一个人。
//
// 存和删在后台进行，用 epoch 排序：删的时候 epoch 加一，删之前发出的存在落盘前发现 epoch 变了就作罢，
// 不会把刚删掉的书库写回去。
type librarySnap struct {
	path  string
	mu    sync.Mutex
	epoch int
}

type librarySnapFile struct {
	Server string               `json:"server"`
	Query  string               `json:"query"`
	Data   *api.LibraryResponse `json:"data"`
}

func newLibrarySnap(root string) *librarySnap {
	if root == "" {
		return nil
	}
	return &librarySnap{path: filepath.Join(root, "library.json")}
}

// 书库查询改了字段，旧快照缺新字段，解出来是零值：查询文本的摘要对不上就不用
func libraryQueryKey() string {
	sum := sha256.Sum256([]byte(api.Library_Operation))
	return hex.EncodeToString(sum[:8])
}

func (s *librarySnap) current() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

func (s *librarySnap) load(server string) *api.LibraryResponse {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(s.path)
	if err != nil {
		return nil
	}
	var f librarySnapFile
	if json.Unmarshal(b, &f) != nil || f.Server != server || f.Query != libraryQueryKey() ||
		f.Data == nil || f.Data.Categories.Nodes == nil || f.Data.Mangas.Nodes == nil {
		return nil
	}
	return f.Data
}

// save 在后台跑；epoch 是排队时（界面线程上）取的 current()。
func (s *librarySnap) save(epoch int, server string, r *api.LibraryResponse) {
	if s == nil {
		return
	}
	b, err := json.Marshal(librarySnapFile{Server: server, Query: libraryQueryKey(), Data: r})
	if err != nil {
		log.Printf("书库快照存不了：%v", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch != s.epoch {
		return
	}
	if err := writeFileAtomic(s.path, b); err != nil {
		log.Printf("书库快照存不了：%v", err)
	}
}

func (s *librarySnap) drop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.epoch++
	if err := os.Remove(s.path); err != nil && !os.IsNotExist(err) {
		log.Printf("书库快照删不掉：%v", err)
	}
}

func writeFileAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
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

// saveLibrarySnap 只在最新书库确实被采用后调用。
func (a *app) saveLibrarySnap(r *api.LibraryResponse) {
	if a.libSnap == nil {
		return
	}
	snap, epoch, server := a.libSnap, a.libSnap.current(), a.server
	go snap.save(epoch, server, r)
}

// showLibrarySnap 在带着已存的令牌恢复会话后调用：先显示上次的书库，最新的由同时发出的 loadLibrary 取回后替换。
func (a *app) showLibrarySnap() {
	if a.libSnap == nil {
		return
	}
	snap, server, query := a.libSnap, a.server, a.libraryQuery
	downloadRevision, progressRevision := a.downloadSnapshot(), a.progressSnapshot()
	a.later(func() func() {
		r := snap.load(server)
		if r == nil {
			return nil
		}
		cats := libraryCategories(r)
		mangas := make([]*manga, len(r.Mangas.Nodes))
		for i, n := range r.Mangas.Nodes {
			mangas[i] = libraryManga(n.LibraryMangaFields)
		}
		return func() {
			// 最新的已经到了，或者期间改过书库、重新载入过：快照都不再用
			if query != a.libraryQuery || a.libraryLoaded {
				return
			}
			a.acceptLibrarySnapshot(mangas, cats, downloadRevision, progressRevision)
			a.libraryLoaded, a.libraryStale = true, true
			a.libraryRev++
			a.startCoverWorkers()
			a.loadLibraryMarks(false)
		}
	})
}

// loadLibraryMarks 读书库要用的几种标记。afterSnap：快照那时已经发起过的，最新书库到了不再重读。
func (a *app) loadLibraryMarks(afterSnap bool) {
	for _, f := range []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags} {
		if afterSnap {
			if l := a.marks.loads[f]; a.marks.asking || l != nil && (l.ok || l.busy) {
				continue
			}
		}
		a.loadMarks(f)
	}
}

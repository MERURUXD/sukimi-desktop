package main

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/localsnap"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// 书库快照：每次取到最新书库后整份存一份，下次带着已存的令牌连上服务端后先显示它，
// 不用等书库查询回来；最新的取回后整份替换。
const (
	librarySnapName = "library"
	// librarySnapFormat 在 backend.Library 的字段改了时加一
	librarySnapFormat = "3"
)

// kind 是当前连着的后端种类，没连上（离线书架）时为空，对不上任何已存的快照。
func (a *app) kind() backend.Kind {
	if a.conn == nil {
		return ""
	}
	return a.conn.Kind()
}

// snapVersion 是按领域类型存的快照的版本：后端种类不同的快照不用，同一地址换了后端也读不到另一种的。
func snapVersion(kind backend.Kind, format string) string { return string(kind) + "." + format }

// queryVersion 取查询文本的摘要当快照的版本：查询改了字段，旧快照缺新字段，解出来是零值，对不上就不用。
func queryVersion(op string) string {
	sum := sha256.Sum256([]byte(op))
	return hex.EncodeToString(sum[:8])
}

// openSnaps 打开 root 下的快照目录。之前的书库快照单独存在 root\library.json，换了位置，顺手删掉。
func openSnaps(root string) *localsnap.Store {
	if root == "" {
		return nil
	}
	os.Remove(filepath.Join(root, "library.json"))
	return localsnap.Open(filepath.Join(root, "snap"))
}

func loadLibrarySnap(snaps *localsnap.Store, owner backend.Account, kind backend.Kind) (backend.Library, bool) {
	var lib backend.Library
	if !snaps.Load(librarySnapName, owner, snapVersion(kind, librarySnapFormat), &lib) ||
		lib.Categories == nil || lib.Manga == nil {
		return backend.Library{}, false
	}
	return lib, true
}

// saveSnap 在界面线程上领票，排进后台队列落盘。v 交出去以后界面线程不能再改它（含里面的 map 和切片）。
func (a *app) saveSnap(name, version string, v any) {
	if a.snaps == nil {
		return
	}
	snaps, t, server := a.snaps, a.snaps.Ticket(), a.account
	snaps.Go(func() {
		if err := snaps.Save(t, name, server, version, v); err != nil {
			log.Printf("本机快照 %s 存不了：%v", name, err)
		}
	})
}

// dropSnaps 在登录、退出登录、换服务端时删掉所有本机快照，不会把上一个账号的数据显示给下一个人。
func (a *app) dropSnaps() {
	if err := a.snaps.Drop(); err != nil {
		log.Printf("本机快照删不掉：%v", err)
	}
	a.clearWidgets()
}

// saveLibrarySnap 只在最新书库确实被采用后调用。
func (a *app) saveLibrarySnap(lib backend.Library) {
	a.saveSnap(librarySnapName, snapVersion(a.kind(), librarySnapFormat), lib)
}

// showLibrarySnap 在带着已存的令牌恢复会话后调用：先显示上次的书库，最新的由同时发出的 loadLibrary 取回后替换。
func (a *app) showLibrarySnap() {
	if a.snaps == nil {
		return
	}
	snaps, server, kind, query := a.snaps, a.account, a.kind(), a.libraryQuery
	downloadRevision, progressRevision := a.downloadSnapshot(), a.progressSnapshot()
	a.later(func() func() {
		lib, ok := loadLibrarySnap(snaps, server, kind)
		if !ok {
			return nil
		}
		cats, mangas := libraryOf(lib)
		return func() {
			// 最新的已经到了，或者期间改过书库、重新载入过：快照都不再用
			if query != a.libraryQuery || a.libraryLoaded {
				return
			}
			a.acceptLibrarySnapshot(mangas, cats, lib.AdultSources, downloadRevision, progressRevision)
			a.libraryLoaded, a.libraryStale = true, true
			a.libraryRev++
			a.startCoverWorkers()
			a.loadLibraryMarks(false)
		}
	})
}

// loadLibraryMarks 读书库要用的几种标记。afterSnap：快照那时已经发起过的，最新书库到了不再重读。
func (a *app) loadLibraryMarks(afterSnap bool) {
	if afterSnap && a.marks.personal.ready || a.loadPersonalMarks() {
		return
	}
	for _, f := range []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags} {
		if afterSnap {
			if l := a.marks.loads[f]; a.marks.asking || l != nil && (l.ok || l.busy) {
				continue
			}
		}
		a.loadMarks(f)
	}
}

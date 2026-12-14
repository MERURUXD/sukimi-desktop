package offline

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Orphan 是同一地址换了后端（或重装成另一台）后再也打不开的离线目录。
type Orphan struct {
	Owner    backend.Account
	Chapters int
	Bytes    int64
	Pending  int // 回传不了的进度条数
}

// Orphans 列出地址 addr 上不属于 current 这台服务端的离线目录：按 owner.json 认；
// 没有 owner.json 的只认升级前 Suwayomi 按地址存的那个（目录名就是地址的摘要）。
// 地址上现在还是那台 Suwayomi 时，它等着被认领，不算。没内容的不列。打不开的跳过，错误一并返回。
func Orphans(root, addr string, current backend.Instance) ([]Orphan, error) {
	if root == "" || current.Key() == "" {
		return nil, nil
	}
	addr = strings.TrimRight(addr, "/")
	base := filepath.Join(root, "offline")
	entries, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	legacy := backend.SuwayomiAt(addr).Unclaimed()
	var out []Orphan
	var bad error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var rec ownerRecord
		switch err := readJSON(filepath.Join(base, e.Name(), ownerFile), &rec); {
		case err == nil:
			if rec.Addr != addr || rec.Instance == current || !rec.Resolved() || e.Name() != backend.DirName(rec.Key()) {
				continue
			}
		case errors.Is(err, os.ErrNotExist) && e.Name() == backend.DirName(legacy.Key()) && legacy.Instance != current:
			rec.Account = legacy
		default:
			continue
		}
		st, err := Open(root, rec.Account, addr)
		if err != nil {
			bad = errors.Join(bad, err) // 一个打不开不挡着列别的
			continue
		}
		o := Orphan{Owner: rec.Account, Chapters: st.Count(), Bytes: st.Usage(), Pending: len(st.Pending())}
		if o.Chapters > 0 || o.Pending > 0 {
			out = append(out, o)
		}
	}
	return out, bad
}

// Discard 删掉 owner 的整个离线目录。只删本包写出的东西，用户放进去的文件留着（所在目录也就留着）。
// 先删页图、再删清单，owner.json 最后删：中途失败时剩下的照样认得出、列得出，可以再删一次。
// 调用方须保证此刻没有别的 Store 开着它。
func Discard(root string, owner backend.Account, addr string) error {
	s, err := Open(root, owner, addr)
	if err != nil {
		return err
	}
	var trash []string
	var bad error
	for _, m := range s.idx.Mangas {
		for _, c := range m.Chapters {
			if c.Saved() {
				bad = errors.Join(bad, s.trash(s.chapterDir(m.ID, c.ID), &trash))
			}
		}
	}
	if err := errors.Join(bad, removeTrash(trash)); err != nil {
		return err
	}
	for _, m := range s.idx.Mangas {
		dir := s.mangaDir(m.ID)
		bad = errors.Join(bad, removeFile(filepath.Join(dir, coverFile)), removeFile(filepath.Join(dir, mangaFile)))
		os.Remove(dir) // 里面还有用户的文件时删不掉，留着
	}
	if err := errors.Join(bad, removeFile(filepath.Join(s.dir, pendingFile)), removeFile(filepath.Join(s.dir, readingFile))); err != nil {
		return err
	}
	if err := removeFile(filepath.Join(s.dir, ownerFile)); err != nil {
		return err
	}
	os.Remove(s.dir)
	return nil
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

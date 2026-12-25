// Package rewind keeps, per account and manga, where the reader was before
// looking back at earlier chapters, so leaving and returning can offer to
// continue the look-back or go back to that place. Each change is written
// at once by replacing the file; a file that cannot be decoded is renamed
// aside, and one that cannot be read is left alone while the store keeps
// working in memory.
package rewind

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

// FileName is the store's file in the config directory.
const FileName = "rewind.json"

const version = 1

// Spot is a chapter and zero-based page, with the chapter's name for display.
// Manga names the source the chapter belongs to, which for a work with
// several sources may differ from the manga the entry is kept under.
type Spot struct {
	Manga   int    `json:"manga,omitempty"`
	Chapter int    `json:"chapter"`
	Page    int    `json:"page"`
	Name    string `json:"name"`
}

// Entry is one look-back: the original place and how far it has got.
type Entry struct {
	Origin Spot `json:"origin"`
	At     Spot `json:"at"`
}

type data struct {
	Version  int                      `json:"version"`
	Accounts map[string]map[int]Entry `json:"accounts,omitempty"`
}

type Store struct {
	path string // empty keeps the store in memory only
	d    data
}

// Open loads dir/FileName. An empty dir keeps everything in memory.
func Open(dir string) *Store {
	s := &Store{d: data{Version: version}}
	if dir == "" {
		return s
	}
	path := filepath.Join(dir, FileName)
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.path = path
		return s
	case err != nil:
		log.Printf("look-back places unreadable, keeping them in memory: %v", err)
		return s
	}
	var d data
	if err := json.Unmarshal(b, &d); err != nil || d.Version > version {
		aside := fmt.Sprintf("%s.bad-%d", path, time.Now().Unix())
		if err := os.Rename(path, aside); err != nil {
			log.Printf("look-back places undecodable and not moved aside, keeping them in memory: %v", err)
			return s
		}
		log.Printf("look-back places undecodable, moved aside")
		s.path = path
		return s
	}
	d.Version = version
	s.path, s.d = path, d
	return s
}

// Get returns the look-back saved for manga under account.
func (s *Store) Get(account string, manga int) (Entry, bool) {
	if s == nil || account == "" {
		return Entry{}, false
	}
	e, ok := s.d.Accounts[account][manga]
	return e, ok
}

// Put saves a look-back. An empty account key is never saved.
func (s *Store) Put(account string, manga int, e Entry) error {
	if s == nil || account == "" {
		return nil
	}
	if s.d.Accounts == nil {
		s.d.Accounts = map[string]map[int]Entry{}
	}
	if s.d.Accounts[account] == nil {
		s.d.Accounts[account] = map[int]Entry{}
	}
	if old, ok := s.d.Accounts[account][manga]; ok && old == e {
		return nil
	}
	s.d.Accounts[account][manga] = e
	return s.save()
}

// Drop forgets the look-back for manga.
func (s *Store) Drop(account string, manga int) error {
	if s == nil {
		return nil
	}
	if _, ok := s.d.Accounts[account][manga]; !ok {
		return nil
	}
	delete(s.d.Accounts[account], manga)
	if len(s.d.Accounts[account]) == 0 {
		delete(s.d.Accounts, account)
	}
	return s.save()
}

func (s *Store) save() error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.d, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), FileName+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(b)
	if err == nil {
		err = storage.SyncFile(tmp)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, s.path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

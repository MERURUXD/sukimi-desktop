package offline

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 没报到服务端的阅读会话（reading.json），同待回传的进度一样按账号存、读不出来时不打开整个目录，
// 不会被覆盖掉：服务端上可能还没有它们的副本。

const readingFile = "reading.json"

func (s *Store) loadReading() error {
	if err := readJSON(filepath.Join(s.dir, readingFile), &s.reading); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Store) saveReading() error {
	if len(s.reading) == 0 {
		return removeFile(filepath.Join(s.dir, readingFile))
	}
	if err := s.own(); err != nil {
		return err
	}
	return writeJSON(filepath.Join(s.dir, readingFile), s.reading)
}

// Reading 是还没报到服务端的阅读会话，按记下的先后。
func (s *Store) Reading() []backend.ReadingSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reading)
}

// KeepReading 记下一次阅读的最新累计；同一次（ID 相同）的替换掉旧的。
func (s *Store) KeepReading(r backend.ReadingSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.readingAt(r.ID); i >= 0 {
		s.reading[i] = r
	} else {
		s.reading = append(s.reading, r)
	}
	return s.saveReading()
}

// SettleReading 在 r 报上去（或服务端不收）后删掉它；期间同一次又记了新的累计就留着。
func (s *Store) SettleReading(r backend.ReadingSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.readingAt(r.ID)
	if i < 0 || !SameReading(s.reading[i], r) {
		return nil
	}
	s.reading = slices.Delete(s.reading, i, i+1)
	return s.saveReading()
}

// ClearReading 删掉全部没报的阅读会话：服务端不支持时用。
func (s *Store) ClearReading() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.reading) == 0 {
		return nil
	}
	s.reading = nil
	return s.saveReading()
}

func (s *Store) readingAt(id string) int {
	return slices.IndexFunc(s.reading, func(r backend.ReadingSession) bool { return r.ID == id })
}

// SameReading 判断两份是不是同一次阅读的同一份累计。
func SameReading(a, b backend.ReadingSession) bool {
	return a.ID == b.ID && a.Chapter == b.Chapter && a.Started.Equal(b.Started) && a.Active == b.Active &&
		a.Ended.Equal(b.Ended) && a.Completed.Equal(b.Completed) && a.PageCount == b.PageCount && slices.Equal(a.Pages, b.Pages)
}

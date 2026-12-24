package offline

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Unreported reading sessions are stored per account, like pending progress.
// If this file cannot be decoded, refuse to open the store rather than overwrite
// data that the server may not yet have.

const readingFile = "reading.json"

func (s *Store) loadReading() error {
	if err := readJSON(filepath.Join(s.dir, readingFile), &s.reading); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Store) saveReading(next []backend.ReadingSession) error {
	if len(next) == 0 {
		return removeFile(filepath.Join(s.dir, readingFile))
	}
	if err := s.own(); err != nil {
		return err
	}
	return writeJSON(filepath.Join(s.dir, readingFile), next)
}

// Reading returns unreported sessions in the order they were first recorded.
func (s *Store) Reading() []backend.ReadingSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reading)
}

// KeepReading saves the latest cumulative report, replacing a report with the same ID.
func (s *Store) KeepReading(r backend.ReadingSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.reading)
	if i := s.readingAt(r.ID); i >= 0 {
		next[i] = r
	} else {
		next = append(next, r)
	}
	if err := s.saveReading(next); err != nil {
		return err
	}
	s.reading = next
	return nil
}

// SettleReading removes a report after the server accepts or rejects it.
// A newer cumulative report for the same session remains queued.
func (s *Store) SettleReading(r backend.ReadingSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.readingAt(r.ID)
	if i < 0 || !SameReading(s.reading[i], r) {
		return nil
	}
	next := slices.Delete(slices.Clone(s.reading), i, i+1)
	if err := s.saveReading(next); err != nil {
		return err
	}
	s.reading = next
	return nil
}

// ClearReading drops all unreported sessions when the server does not support them.
func (s *Store) ClearReading() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.reading) == 0 {
		return nil
	}
	if err := s.saveReading(nil); err != nil {
		return err
	}
	s.reading = nil
	return nil
}

func (s *Store) readingAt(id string) int {
	return slices.IndexFunc(s.reading, func(r backend.ReadingSession) bool { return r.ID == id })
}

// SameReading reports whether two cumulative reports describe the same state of a session.
func SameReading(a, b backend.ReadingSession) bool {
	return a.ID == b.ID && a.Chapter == b.Chapter && a.Started.Equal(b.Started) && a.Active == b.Active &&
		a.Ended.Equal(b.Ended) && a.Completed.Equal(b.Completed) && a.PageCount == b.PageCount && slices.Equal(a.Pages, b.Pages)
}

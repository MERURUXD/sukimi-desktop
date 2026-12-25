package bangumi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/internal/storage"
)

var ErrPersistence = errors.New("Bangumi cache read or write failed")

const maxStoreBytes = 8 << 20

type savedMatch struct {
	Key   MatchKey
	Match Match
}
type savedStore struct {
	Version  int
	Subjects map[int64]cachedSubject
	Matches  []savedMatch
}

func validSubject(s Subject) bool {
	if s.ID <= 0 || math.IsNaN(s.Rating.Score) || math.IsInf(s.Rating.Score, 0) ||
		s.Rating.Score < 0 || s.Rating.Score > 10 || s.Rating.Total < 0 || s.Rating.Rank < 0 || len(s.Tags) > 8 {
		return false
	}
	for _, count := range s.Rating.Counts {
		if count < 0 {
			return false
		}
	}
	for _, tag := range s.Tags {
		if tag.Name == "" {
			return false
		}
	}
	return true
}

func (s *Store) load() error {
	if s.path == "" {
		return nil
	}
	file, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrPersistence, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxStoreBytes+1))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrPersistence, err)
	}
	var saved savedStore
	if len(data) > maxStoreBytes || !utf8.Valid(data) || json.Unmarshal(data, &saved) != nil || saved.Version != 1 {
		return fmt.Errorf("%w: invalid snapshot format", ErrPersistence)
	}
	for id, item := range saved.Subjects {
		if id != item.Subject.ID || !validSubject(item.Subject) {
			return fmt.Errorf("%w: invalid subject format", ErrPersistence)
		}
	}
	for _, item := range saved.Matches {
		if !item.Key.valid() || item.Match.SubjectID < 0 {
			return fmt.Errorf("%w: invalid match format", ErrPersistence)
		}
		if _, exists := s.matches[item.Key]; exists {
			return fmt.Errorf("%w: duplicate match key", ErrPersistence)
		}
		s.matches[item.Key] = item.Match
	}
	if saved.Subjects != nil {
		s.subjects = saved.Subjects
	}
	return nil
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	saved := savedStore{Version: 1, Subjects: s.subjects, Matches: make([]savedMatch, 0, len(s.matches))}
	for key, match := range s.matches {
		saved.Matches = append(saved.Matches, savedMatch{Key: key, Match: match})
	}
	sort.Slice(saved.Matches, func(i, j int) bool {
		a, b := saved.Matches[i].Key, saved.Matches[j].Key
		if a.ServerID != b.ServerID {
			return a.ServerID < b.ServerID
		}
		if a.AccountID != b.AccountID {
			return a.AccountID < b.AccountID
		}
		return a.MangaID < b.MangaID
	})
	data, err := json.Marshal(saved)
	if err != nil || len(data)+1 > maxStoreBytes {
		return fmt.Errorf("%w: snapshot encoding failed or exceeded the size limit", ErrPersistence)
	}
	data = append(data, '\n')
	if err := replaceFile(s.path, data); err != nil {
		return fmt.Errorf("%w: %w", ErrPersistence, err)
	}
	return nil
}

func replaceFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".bangumi-*.tmp")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := storage.SyncFile(file); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	// Replace from a temporary file in the same directory so there is no cross-volume copy or early deletion of the previous snapshot.
	return os.Rename(name, path)
}

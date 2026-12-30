package bangumi

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// Ratings change slowly and bgm.tv can be unreliable. Refresh weekly and retain the old rating if refresh fails.
	SubjectTTL = 7 * 24 * time.Hour
	// Retry an automatic miss after one day; a newer title may have gained a listing.
	MissRetry   = 24 * time.Hour
	MaxSubjects = 300
)

type State string

const (
	StateIdle    State = "idle"
	StateLoading State = "loading"
	StateOK      State = "ok"
	StateMissing State = "missing"
	StateError   State = "error"
)

// Use stable server and account IDs in MatchKey, never tokens, passwords, or a URL carrying credentials.
// Public subjects can share a cache; manga IDs are meaningful only within the server and account.
type MatchKey struct {
	ServerID  string
	AccountID string
	MangaID   int64
}

func (k MatchKey) valid() bool {
	return strings.TrimSpace(k.ServerID) != "" && strings.TrimSpace(k.AccountID) != "" && k.MangaID > 0
}

type Match struct {
	SubjectID int64
	Sure      bool
	At        time.Time
}

type SubjectView struct {
	Subject   *Subject
	FetchedAt time.Time
	State     State
	Err       error
}

type MatchView struct {
	SubjectView
	Match *Match
}

type StoreOptions struct {
	// An empty Path is memory-only. Otherwise, the caller must create its parent directory first.
	Path string
	Now  func() time.Time
}

type cachedSubject struct {
	Subject   Subject
	FetchedAt time.Time
}

type requestState struct {
	state State
	err   error
}
type requestKey struct {
	subjectID int64
	match     MatchKey
}
type flight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	err     error
}

// Store serializes persistence within one instance; use only one Store for each file.
// Returned views are copies, so callers can observe loading and the old rating while a request runs.
type Store struct {
	mu            sync.Mutex
	client        *Client
	path          string
	now           func() time.Time
	subjects      map[int64]cachedSubject
	matches       map[MatchKey]Match
	subjectStates map[int64]requestState
	guessStates   map[MatchKey]requestState
	flights       map[requestKey]*flight
}

func NewStore(client *Client, options StoreOptions) (*Store, error) {
	if client == nil {
		return nil, ErrInvalidInput
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	s := &Store{client: client, path: options.Path, now: options.Now,
		subjects: make(map[int64]cachedSubject), matches: make(map[MatchKey]Match),
		subjectStates: make(map[int64]requestState), guessStates: make(map[MatchKey]requestState),
		flights: make(map[requestKey]*flight)}
	if err := s.load(); err != nil {
		return nil, err
	}
	s.pruneLocked()
	return s, nil
}

// IsFresh treats clock rollback and exactly reaching ttl as expiration.
func IsFresh(at, now time.Time, ttl time.Duration) bool {
	return !at.IsZero() && at.UnixMilli() > 0 && !now.Before(at) && now.Sub(at) < ttl
}

func cloneSubject(s Subject) Subject {
	s.Tags = append([]Tag(nil), s.Tags...)
	s.Aliases = append([]string(nil), s.Aliases...)
	return s
}

func (s *Store) subjectLocked(id int64) SubjectView {
	view := SubjectView{State: StateIdle}
	if hit, ok := s.subjects[id]; ok {
		copy := cloneSubject(hit.Subject)
		view.Subject, view.FetchedAt, view.State = &copy, hit.FetchedAt, StateOK
	}
	if state, ok := s.subjectStates[id]; ok {
		view.State, view.Err = state.state, state.err
	}
	return view
}

func (s *Store) Subject(id int64) SubjectView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.subjectLocked(id)
}

func (s *Store) View(key MatchKey) MatchView {
	s.mu.Lock()
	defer s.mu.Unlock()
	view := MatchView{SubjectView: SubjectView{State: StateIdle}}
	if match, ok := s.matches[key]; ok {
		view.Match = &match
		if match.SubjectID > 0 {
			view.SubjectView = s.subjectLocked(match.SubjectID)
			return view
		}
		view.State = StateMissing
	}
	if state, ok := s.guessStates[key]; ok {
		view.State, view.Err = state.state, state.err
		if view.Match != nil && state.state == StateOK {
			view.State = StateMissing
		}
	}
	return view
}

// Search warms the subject cache but does not associate results with a manga.
func (s *Store) Search(ctx context.Context, keyword string) (SearchResult, error) {
	results, err := s.client.Search(ctx, keyword)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	at := s.now()
	for _, subject := range results {
		s.subjects[subject.ID] = cachedSubject{Subject: cloneSubject(subject), FetchedAt: at}
		if s.subjectStates[subject.ID].state != StateLoading {
			delete(s.subjectStates, subject.ID)
		}
	}
	s.pruneLocked()
	return results, s.saveLocked()
}

// GetSubject coalesces in-flight lookups per ID. A failed refresh retains old data and reports the error explicitly.
func (s *Store) GetSubject(ctx context.Context, id int64, force bool) (SubjectView, error) {
	if id <= 0 {
		return SubjectView{}, ErrInvalidInput
	}
	err := s.run(ctx, requestKey{subjectID: id}, func() bool {
		if hit, ok := s.subjects[id]; !force && ok && IsFresh(hit.FetchedAt, s.now(), SubjectTTL) {
			return false
		}
		// Do not retry a 404 during this run; reopening a detail should not keep fetching the same missing subject.
		if !force && s.subjectStates[id].state == StateMissing {
			return false
		}
		s.subjectStates[id] = requestState{state: StateLoading}
		return true
	}, func(ctx context.Context) (func() error, error) {
		subject, err := s.client.GetSubject(ctx, id)
		if errors.Is(err, ErrMissing) {
			return func() error {
				delete(s.subjects, id)
				return errors.Join(ErrMissing, s.saveLocked())
			}, nil
		}
		return func() error {
			s.subjects[id] = cachedSubject{Subject: subject, FetchedAt: s.now()}
			s.pruneLocked()
			return s.saveLocked()
		}, err
	}, func(err error) {
		state := StateOK
		if errors.Is(err, ErrMissing) {
			state = StateMissing
		} else if err != nil {
			state = StateError
		}
		s.subjectStates[id] = requestState{state: state, err: err}
	})
	return s.Subject(id), err
}

// Guess refreshes an existing match without searching. ClearMatch allows a fresh title search.
// Manual rejection never retries automatically. An automatic miss retries after a day, or sooner when forced.
func (s *Store) Guess(ctx context.Context, key MatchKey, title string, force bool) (MatchView, error) {
	if !key.valid() {
		return MatchView{}, ErrInvalidInput
	}
	forceSubject := false
	err := s.run(ctx, requestKey{match: key}, func() bool {
		if match, ok := s.matches[key]; ok && match.SubjectID > 0 {
			forceSubject = force
		}
		if match, ok := s.matches[key]; ok && (match.SubjectID > 0 || match.Sure || (!force && IsFresh(match.At, s.now(), MissRetry))) {
			return false
		}
		s.guessStates[key] = requestState{state: StateLoading}
		return true
	}, func(ctx context.Context) (func() error, error) {
		results, err := s.Search(ctx, title)
		best, _ := results.BestMatch()
		return func() error {
			s.matches[key] = Match{SubjectID: best.ID, At: s.now()}
			return s.saveLocked()
		}, err
	}, func(err error) {
		state := StateOK
		if err != nil {
			state = StateError
		}
		s.guessStates[key] = requestState{state: state, err: err}
	})
	view := s.View(key)
	if err == nil && view.Match != nil && view.Match.SubjectID > 0 {
		_, err = s.GetSubject(ctx, view.Match.SubjectID, forceSubject)
		view = s.View(key)
	}
	return view, err
}

// A zero SetMatch ID records an explicit rejection. Failure to save leaves the existing match intact.
func (s *Store) SetMatch(key MatchKey, subjectID int64) error {
	if !key.valid() || subjectID < 0 {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.matches[key]
	s.matches[key] = Match{SubjectID: subjectID, Sure: true, At: s.now()}
	if err := s.saveLocked(); err != nil {
		if exists {
			s.matches[key] = old
		} else {
			delete(s.matches, key)
		}
		return err
	}
	s.cancelGuessLocked(key)
	delete(s.guessStates, key)
	return nil
}

func (s *Store) ClearMatch(key MatchKey) error {
	if !key.valid() {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.matches[key]
	delete(s.matches, key)
	if err := s.saveLocked(); err != nil {
		if exists {
			s.matches[key] = old
		}
		return err
	}
	s.cancelGuessLocked(key)
	delete(s.guessStates, key)
	return nil
}

func (s *Store) cancelGuessLocked(key MatchKey) {
	request := requestKey{match: key}
	if f := s.flights[request]; f != nil {
		delete(s.flights, request)
		f.cancel()
	}
}

func (s *Store) pruneLocked() {
	if len(s.subjects) <= MaxSubjects {
		return
	}
	ids := make([]int64, 0, len(s.subjects))
	for id := range s.subjects {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := s.subjects[ids[i]].FetchedAt, s.subjects[ids[j]].FetchedAt
		if a.Equal(b) {
			return ids[i] < ids[j]
		}
		return a.Before(b)
	})
	for _, id := range ids[:len(ids)-MaxSubjects] {
		delete(s.subjects, id)
		if s.subjectStates[id].state != StateLoading {
			delete(s.subjectStates, id)
		}
	}
}

func (s *Store) run(ctx context.Context, key requestKey, begin func() bool,
	fetch func(context.Context) (func() error, error), finish func(error)) error {
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return err
	}
	f := s.flights[key]
	if f == nil {
		if !begin() {
			s.mu.Unlock()
			return nil
		}
		shared, cancel := context.WithCancel(context.Background())
		f = &flight{done: make(chan struct{}), cancel: cancel}
		s.flights[key] = f
		go func() {
			defer cancel()
			commit, err := fetch(shared)
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.flights[key] == f {
				if err == nil {
					err = commit()
				}
				finish(err)
				delete(s.flights, key)
			} else {
				err = shared.Err()
			}
			f.err = err
			close(f.done)
		}()
	}
	f.waiters++
	s.mu.Unlock()
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		s.mu.Lock()
		if s.flights[key] == f {
			f.waiters--
			if f.waiters == 0 {
				delete(s.flights, key)
				f.cancel()
				finish(ctx.Err())
			}
		}
		s.mu.Unlock()
		return ctx.Err()
	}
}

package suwayomi

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Suwayomi chapter metadata is shared across accounts. Scope the web client's history-removal key and Sukimi's
// page-bookmark key by account: suwayomi-web.historyHiddenAt.<account> and sukimi.pageBookmarks.<account>.
// Backend types expose only the current account's values; the adapter keeps key names identical to the website.
const (
	hiddenKey       = "suwayomi-web.historyHiddenAt"
	pageBookmarkKey = backend.PageBookmarksKey
)

func accountKey(key string, user int) string { return key + "." + strconv.Itoa(user) }

// CurrentUser caches a successful lookup until this session ends. A failed lookup is retried next time.
// A server without the account query uses single-user ID 0, matching the website.
func (s *Session) CurrentUser(ctx context.Context) (int, error) {
	return s.currentUserAt(ctx, s.currentEpoch())
}

func (s *Session) currentUserAt(ctx context.Context, epoch int) (int, error) {
	s.mu.Lock()
	if s.epoch != epoch {
		s.mu.Unlock()
		return 0, backend.ErrNoToken
	}
	id, known := s.user, s.userKnown && s.userEpoch == epoch
	s.mu.Unlock()
	if known {
		return id, nil
	}
	r, err := CurrentUser(ctx, s.clientAt(epoch))
	switch {
	case err != nil && legacyServer(err):
		id = 0
	case err != nil:
		return 0, err
	case r == nil || r.User.Id == nil || *r.User.Id < 0:
		return 0, backend.ErrAccountUnknown
	default:
		id = *r.User.Id
	}
	s.mu.Lock()
	if s.epoch != epoch {
		s.mu.Unlock()
		return 0, backend.ErrNoToken
	}
	s.user, s.userEpoch, s.userKnown = id, epoch, true
	s.mu.Unlock()
	return id, nil
}

// Follow auth.ts isMissingField to recognize older servers without the user query.
func legacyServer(err error) bool {
	return missingField.MatchString(err.Error())
}

var missingField = regexp.MustCompile(`(?i)FieldUndefined|Cannot query field|is undefined`)

// account resolves the account at most once per response, and only if account-scoped keys need it.
type account struct {
	s      *Session
	ctx    context.Context
	epoch  int
	looked bool
	id     int
	err    error
}

func (s *Session) account(ctx context.Context) *account {
	return s.accountAt(ctx, s.currentEpoch())
}

func (s *Session) accountAt(ctx context.Context, epoch int) *account {
	return &account{s: s, ctx: ctx, epoch: epoch}
}

func (a *account) user() (int, error) {
	if !a.looked {
		a.looked = true
		a.id, a.err = a.s.currentUserAt(a.ctx, a.epoch)
	}
	return a.id, a.err
}

func (a *account) sessionChanged() bool {
	if errors.Is(a.err, backend.ErrNoToken) {
		return true
	}
	return a.s != nil && a.s.currentEpoch() != a.epoch
}

func hasAccountKey(meta map[string]string, key string) bool {
	for k := range meta {
		if k == key || strings.HasPrefix(k, key+".") {
			return true
		}
	}
	return false
}

// hiddenAt uses the current account's removal timestamp. If lookup fails, do not hide content based on another account's data.
// For legacy account 0, also accept the website's unsuffixed key and use the later timestamp if both exist.
func (a *account) hiddenAt(meta map[string]string) int64 {
	if !hasAccountKey(meta, hiddenKey) {
		return 0
	}
	user, err := a.user()
	if err != nil {
		return 0
	}
	var at int64
	for k, v := range meta {
		if k == accountKey(hiddenKey, user) || user == 0 && k == hiddenKey {
			at = max(at, seconds(v))
		}
	}
	return at
}

// pageBookmarks returns the current account's bookmarks. If bookmark metadata exists and account lookup fails, return an error.
// Keep the detail visible but mark the list untrusted: a full-list replacement from an empty fallback would erase existing bookmarks.
func (a *account) pageBookmarks(meta map[string]string) ([]int, error) {
	if !hasAccountKey(meta, pageBookmarkKey) {
		return nil, nil
	}
	user, err := a.user()
	if err != nil {
		return nil, err
	}
	return backend.ParsePageBookmarks(meta[accountKey(pageBookmarkKey, user)]), nil
}

func (s *Session) HideHistory(ctx context.Context, chapters []int, at int64) error {
	epoch := s.currentEpoch()
	user, err := s.currentUserAt(ctx, epoch)
	if err != nil {
		return err
	}
	_, err = HideHistory(ctx, s.clientAt(epoch), chapters, accountKey(hiddenKey, user), strconv.FormatInt(at, 10))
	return err
}

func (s *Session) SetBookmarks(ctx context.Context, ids []int, bookmarked bool) error {
	r, err := SetBookmarks(ctx, s, ids, bookmarked)
	if err != nil {
		return err
	}
	seen := map[int]bool{}
	if r.UpdateChapters != nil {
		for _, ch := range r.UpdateChapters.Chapters {
			if slices.Contains(ids, ch.Id) && ch.User.IsBookmarked == bookmarked {
				seen[ch.Id] = true
			}
		}
	}
	for _, id := range ids {
		if !seen[id] {
			return backend.ErrBookmarkUnconfirmed
		}
	}
	return nil
}

func (s *Session) SetPageBookmarks(ctx context.Context, chapter int, pages []int) error {
	epoch := s.currentEpoch()
	user, err := s.currentUserAt(ctx, epoch)
	if err != nil {
		return err
	}
	key, value := accountKey(pageBookmarkKey, user), backend.FormatPageBookmarks(pages)
	r, err := SetPageBookmarks(ctx, s.clientAt(epoch), chapter, key, value)
	if err != nil {
		return err
	}
	if r.SetChapterMetas != nil {
		for _, m := range r.SetChapterMetas.Metas {
			if m.ChapterId == chapter && m.Key == key && m.Value == value {
				return nil
			}
		}
	}
	return backend.ErrBookmarkUnconfirmed
}

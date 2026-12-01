package api

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Suwayomi 的章节元数据所有账号共用，网页版把账号号拼在键尾：「从历史移除」是
// suwayomi-web.historyHiddenAt.<账号>，页书签是 sukimi.pageBookmarks.<账号>。
// 领域类型里只有当前账号的值；键名与网页版逐字一致由这里管。
const (
	hiddenKey       = "suwayomi-web.historyHiddenAt"
	pageBookmarkKey = "sukimi.pageBookmarks"
)

func accountKey(key string, user int) string { return key + "." + strconv.Itoa(user) }

// CurrentUser 查当前账号，查到的记到这次登录结束；查不到的不记，下次再查。
// 旧版服务端没有账号查询，同网页版当作单用户 0。
func (s *Session) CurrentUser(ctx context.Context) (int, error) {
	s.mu.Lock()
	epoch, id, known := s.epoch, s.user, s.userKnown && s.userEpoch == s.epoch
	s.mu.Unlock()
	if known {
		return id, nil
	}
	r, err := CurrentUser(ctx, s)
	switch {
	case err != nil && legacyServer(err):
		id = 0
	case err != nil:
		return 0, err
	case r == nil || r.User.Id < 0:
		return 0, backend.ErrAccountUnknown
	default:
		id = r.User.Id
	}
	s.mu.Lock()
	if s.epoch == epoch {
		s.user, s.userEpoch, s.userKnown = id, epoch, true
	}
	s.mu.Unlock()
	return id, nil
}

// 对齐网页版 auth.ts 的 isMissingField，识别没有 user 查询的旧版服务端。
func legacyServer(err error) bool {
	return missingField.MatchString(err.Error())
}

var missingField = regexp.MustCompile(`(?i)FieldUndefined|Cannot query field|is undefined`)

// account 在一次响应里按需查当前账号：没有按账号分的键就不查，查也只查一次。
type account struct {
	s      *Session
	ctx    context.Context
	looked bool
	id     int
	err    error
}

func (s *Session) account(ctx context.Context) *account { return &account{s: s, ctx: ctx} }

func (a *account) user() (int, error) {
	if !a.looked {
		a.looked = true
		a.id, a.err = a.s.CurrentUser(a.ctx)
	}
	return a.id, a.err
}

func hasAccountKey(meta map[string]string, key string) bool {
	for k := range meta {
		if k == key || strings.HasPrefix(k, key+".") {
			return true
		}
	}
	return false
}

// hiddenAt 是当前账号的移除时刻。查不到账号时不藏：不能按别人的记录藏。
// 单用户（账号 0）还认网页版早先不带账号号的键，两个都在时取晚的。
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

// pageBookmarks 是当前账号的页书签。有人记过却查不到当前账号时报错，详情照常给，
// 只标上页书签不可信：页书签整份覆盖写回，按空列表改会把已有的冲掉。
func (a *account) pageBookmarks(meta map[string]string) ([]int, error) {
	if !hasAccountKey(meta, pageBookmarkKey) {
		return nil, nil
	}
	user, err := a.user()
	if err != nil {
		return nil, err
	}
	return parsePageBookmarks(meta[accountKey(pageBookmarkKey, user)]), nil
}

// 同网页版：逗号分隔的页号，容忍空格、重复与混进来的非数字。
func parsePageBookmarks(value string) []int {
	var pages []int
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" || strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			continue
		}
		if page, err := strconv.Atoi(part); err == nil && !slices.Contains(pages, page) {
			pages = append(pages, page)
		}
	}
	slices.Sort(pages)
	return pages
}

func formatPageBookmarks(pages []int) string {
	values := make([]string, len(pages))
	for i, page := range pages {
		values[i] = strconv.Itoa(page)
	}
	return strings.Join(values, ",")
}

func (s *Session) HideHistory(ctx context.Context, chapters []int, at int64) error {
	user, err := s.CurrentUser(ctx)
	if err != nil {
		return backend.ErrAccountUnknown
	}
	_, err = HideHistory(ctx, s, chapters, accountKey(hiddenKey, user), strconv.FormatInt(at, 10))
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
	user, err := s.CurrentUser(ctx)
	if err != nil {
		return backend.ErrAccountUnknown
	}
	key, value := accountKey(pageBookmarkKey, user), formatPageBookmarks(pages)
	r, err := SetPageBookmarks(ctx, s, chapter, key, value)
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

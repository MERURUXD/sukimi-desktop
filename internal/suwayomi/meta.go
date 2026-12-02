package suwayomi

import (
	"context"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

var _ backend.Meta = (*Session)(nil)

// 作品标记在 Suwayomi 的全局元数据里各账号共用一张表，网页版在功能后面拼账号号：
// 领域的 sukimi.<功能>.<对象> 在线上是 sukimi.<功能>.<账号>.<对象>。别的键原样。
var accountFeatures = []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags}

// WireMarkKey 是领域键在线上的样子；前缀也一样换。
func WireMarkKey(user int, key string) string {
	for _, f := range accountFeatures {
		if rest, ok := strings.CutPrefix(key, marks.Prefix(f)); ok {
			return marks.Prefix(f) + strconv.Itoa(user) + "." + rest
		}
	}
	return key
}

// MarkKeyOf 把线上的键换回领域键；别的账号的标记不认。
func MarkKeyOf(user int, wire string) (string, bool) {
	for _, f := range accountFeatures {
		if rest, ok := strings.CutPrefix(wire, marks.Prefix(f)); ok {
			rest, ok = strings.CutPrefix(rest, strconv.Itoa(user)+".")
			return marks.Prefix(f) + rest, ok
		}
	}
	return wire, true
}

func wireMarkKeys(user int, keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = WireMarkKey(user, k)
	}
	return out
}

func (s *Session) GlobalMeta(ctx context.Context, prefix string) (map[string]string, error) {
	user, err := s.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	wire := WireMarkKey(user, prefix)
	r, err := GlobalMetas(ctx, s, wire)
	if err != nil {
		return nil, err
	}
	if r == nil || r.Metas.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out := map[string]string{}
	for _, n := range r.Metas.Nodes {
		if key, ok := MarkKeyOf(user, n.Key); ok && strings.HasPrefix(n.Key, wire) {
			out[key] = n.Value
		}
	}
	return out, nil
}

func (s *Session) GlobalMetaKeys(ctx context.Context, keys []string) (map[string]string, error) {
	user, err := s.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	r, err := GlobalMetasByKeys(ctx, s, wireMarkKeys(user, keys))
	if err != nil {
		return nil, err
	}
	if r == nil || r.Metas.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out := map[string]string{}
	for _, n := range r.Metas.Nodes {
		if key, ok := MarkKeyOf(user, n.Key); ok {
			out[key] = n.Value
		}
	}
	return out, nil
}

// SetGlobalMeta 要服务端带回写下的每个键与值，不然报 ErrMetaUnconfirmed。
func (s *Session) SetGlobalMeta(ctx context.Context, entries []backend.MetaEntry) error {
	user, err := s.CurrentUser(ctx)
	if err != nil {
		return err
	}
	got := map[string]string{}
	if len(entries) == 1 {
		r, err := SetGlobalMeta(ctx, s, WireMarkKey(user, entries[0].Key), entries[0].Value)
		if err != nil {
			return err
		}
		if r.SetGlobalMeta != nil {
			got[r.SetGlobalMeta.Meta.Key] = r.SetGlobalMeta.Meta.Value
		}
	} else {
		metas := make([]MetaInput, len(entries))
		for i, e := range entries {
			metas[i] = MetaInput{Key: WireMarkKey(user, e.Key), Value: e.Value}
		}
		r, err := SetGlobalMetas(ctx, s, metas)
		if err != nil {
			return err
		}
		if r.SetGlobalMetas != nil {
			for _, m := range r.SetGlobalMetas.Metas {
				got[m.Key] = m.Value
			}
		}
	}
	for _, e := range entries {
		if v, ok := got[WireMarkKey(user, e.Key)]; !ok || v != e.Value {
			return backend.ErrMetaUnconfirmed
		}
	}
	return nil
}

// DeleteGlobalMeta：Suwayomi 只带回真删掉的键，没带回的再读一次，确认已经不在了。
func (s *Session) DeleteGlobalMeta(ctx context.Context, keys []string) error {
	user, err := s.CurrentUser(ctx)
	if err != nil {
		return err
	}
	wire := wireMarkKeys(user, keys)
	r, err := DeleteGlobalMetas(ctx, s, wire)
	if err != nil {
		return err
	}
	deleted := map[string]bool{}
	if r.DeleteGlobalMetas != nil {
		for _, m := range r.DeleteGlobalMetas.Metas {
			deleted[m.Key] = true
		}
	}
	var unechoed []string
	for _, k := range wire {
		if !deleted[k] {
			unechoed = append(unechoed, k)
		}
	}
	if len(unechoed) == 0 {
		return nil
	}
	left, err := GlobalMetasByKeys(ctx, s, unechoed)
	if err != nil {
		return err
	}
	if left == nil || left.Metas.Nodes == nil || len(left.Metas.Nodes) > 0 {
		return backend.ErrMetaUnconfirmed
	}
	return nil
}

// 作品元数据（阅读设置）在 Suwayomi 上不分账号，键原样。

func (s *Session) MangaMeta(ctx context.Context, manga int) (map[string]string, error) {
	r, err := ReaderMangaMeta(ctx, s, manga)
	if err != nil {
		return nil, err
	}
	meta := map[string]string{}
	for _, m := range r.Manga.Meta {
		meta[m.Key] = m.Value
	}
	return meta, nil
}

func (s *Session) SetMangaMeta(ctx context.Context, manga int, entries []backend.MetaEntry) error {
	metas := make([]MetaInput, len(entries))
	for i, e := range entries {
		metas[i] = MetaInput(e)
	}
	r, err := SetReaderMeta(ctx, s, manga, metas)
	if err != nil {
		return err
	}
	got := map[string]string{}
	if r.SetMangaMetas != nil {
		for _, m := range r.SetMangaMetas.Metas {
			if m.MangaId == manga {
				got[m.Key] = m.Value
			}
		}
	}
	for _, e := range entries {
		if got[e.Key] != e.Value {
			return backend.ErrMetaUnconfirmed
		}
	}
	return nil
}

// 服务端不能按元数据筛，只好全取回来本地数（同网页版）。
func (s *Session) MangasWithMeta(ctx context.Context, prefix string) ([]int, error) {
	r, err := ReaderMetaIndex(ctx, s)
	if err != nil {
		return nil, err
	}
	var ids []int
	for _, m := range r.Mangas.Nodes {
		for _, kv := range m.Meta {
			if strings.HasPrefix(kv.Key, prefix) {
				ids = append(ids, m.Id)
				break
			}
		}
	}
	return ids, nil
}

func (s *Session) DeleteMangaMeta(ctx context.Context, manga []int, prefix string) error {
	_, err := ClearReaderMeta(ctx, s, manga, []string{prefix})
	return err
}

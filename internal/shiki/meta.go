package shiki

import (
	"context"
	"slices"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Shiki metadata is already scoped by user. Use the backend key without appending an account ID.
const (
	scopeGlobal   = "global"
	scopeManga    = "manga"
	scopeChapter  = "chapter"
	scopeCategory = "category"
)

var _ backend.Meta = (*Session)(nil)

func (s *Session) GlobalMeta(ctx context.Context, prefix string) (map[string]string, error) {
	return s.metaMap(ctx, client.MetaQuery{Prefix: prefix})
}

func (s *Session) GlobalMetaKeys(ctx context.Context, keys []string) (map[string]string, error) {
	if len(keys) == 0 {
		return map[string]string{}, nil
	}
	c, epoch := s.conn()
	out := map[string]string{}
	// Batch keys by encoded query length to keep URLs within limits.
	for chunk := range queryBatches("key", keys, func(k string) string { return k }) {
		m, err := s.metaMapOn(ctx, c, epoch, client.MetaQuery{Keys: chunk})
		if err != nil {
			return nil, err
		}
		for k, v := range m {
			out[k] = v
		}
	}
	return out, nil
}

func (s *Session) SetGlobalMeta(ctx context.Context, entries []backend.MetaEntry) error {
	out := make([]api.MetaEntry, len(entries))
	for i, e := range entries {
		out[i] = api.MetaEntry{MetaKey: api.MetaKey{Scope: scopeGlobal, Key: e.Key}, Value: e.Value}
	}
	return s.setMeta(ctx, out)
}

func (s *Session) DeleteGlobalMeta(ctx context.Context, keys []string) error {
	out := make([]api.MetaKey, len(keys))
	for i, k := range keys {
		out[i] = api.MetaKey{Scope: scopeGlobal, Key: k}
	}
	return s.deleteMeta(ctx, out)
}

func (s *Session) MangaMeta(ctx context.Context, manga int) (map[string]string, error) {
	target := int64(manga)
	return s.metaMap(ctx, client.MetaQuery{Scope: scopeManga, Target: &target})
}

func (s *Session) SetMangaMeta(ctx context.Context, manga int, entries []backend.MetaEntry) error {
	out := make([]api.MetaEntry, len(entries))
	for i, e := range entries {
		out[i] = api.MetaEntry{MetaKey: api.MetaKey{Scope: scopeManga, Target: int64(manga), Key: e.Key}, Value: e.Value}
	}
	return s.setMeta(ctx, out)
}

func (s *Session) MangasWithMeta(ctx context.Context, prefix string) ([]int, error) {
	entries, err := s.meta(ctx, client.MetaQuery{Scope: scopeManga, Prefix: prefix})
	if err != nil {
		return nil, err
	}
	var out []int
	for _, e := range entries {
		if !slices.Contains(out, int(e.Target)) {
			out = append(out, int(e.Target))
		}
	}
	return out, nil
}

func (s *Session) DeleteMangaMeta(ctx context.Context, manga []int, prefix string) error {
	if len(manga) == 0 {
		return nil
	}
	c, epoch := s.conn()
	entries, err := s.metaOn(ctx, c, epoch, client.MetaQuery{Scope: scopeManga, Prefix: prefix})
	if err != nil {
		return err
	}
	var keys []api.MetaKey
	for _, e := range entries {
		if slices.Contains(manga, int(e.Target)) {
			keys = append(keys, e.MetaKey)
		}
	}
	return s.deleteMetaOn(ctx, c, epoch, keys)
}

func (s *Session) meta(ctx context.Context, q client.MetaQuery) ([]api.MetaEntry, error) {
	c, epoch := s.conn()
	return s.metaOn(ctx, c, epoch, q)
}

func (s *Session) metaOn(ctx context.Context, c *client.Client, epoch int, q client.MetaQuery) ([]api.MetaEntry, error) {
	return callOn(s, c, epoch, func(c *client.Client) ([]api.MetaEntry, error) { return c.Meta(ctx, q) })
}

func (s *Session) metaMap(ctx context.Context, q client.MetaQuery) (map[string]string, error) {
	c, epoch := s.conn()
	return s.metaMapOn(ctx, c, epoch, q)
}

func (s *Session) metaMapOn(ctx context.Context, c *client.Client, epoch int, q client.MetaQuery) (map[string]string, error) {
	entries, err := s.metaOn(ctx, c, epoch, q)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(entries))
	for _, e := range entries {
		out[e.Key] = e.Value
	}
	return out, nil
}

// Skip empty setMeta and deleteMeta requests. A success response confirms the write.
func (s *Session) setMeta(ctx context.Context, entries []api.MetaEntry) error {
	c, epoch := s.conn()
	for chunk := range bodyBatches(entries) {
		if err := doOn(s, c, epoch, func(c *client.Client) error { return c.SetMeta(ctx, chunk...) }); err != nil {
			return err
		}
	}
	return nil
}

func (s *Session) deleteMeta(ctx context.Context, keys []api.MetaKey) error {
	c, epoch := s.conn()
	return s.deleteMetaOn(ctx, c, epoch, keys)
}

func (s *Session) deleteMetaOn(ctx context.Context, c *client.Client, epoch int, keys []api.MetaKey) error {
	for chunk := range bodyBatches(keys) {
		if err := doOn(s, c, epoch, func(c *client.Client) error { return c.DeleteMeta(ctx, chunk...) }); err != nil {
			return err
		}
	}
	return nil
}

// byTarget groups metadata in one scope by target object.
func byTarget(entries []api.MetaEntry) map[int64]map[string]string {
	out := map[int64]map[string]string{}
	for _, e := range entries {
		if out[e.Target] == nil {
			out[e.Target] = map[string]string{}
		}
		out[e.Target][e.Key] = e.Value
	}
	return out
}

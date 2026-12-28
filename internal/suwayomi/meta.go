package suwayomi

import (
	"context"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

var _ backend.Meta = (*Session)(nil)

// Work marks share one global metadata table. The website inserts the account ID immediately after the feature.
// sukimi.<feature>.<object> becomes sukimi.<feature>.<account>.<object>. Other keys are unchanged.
var accountFeatures = []string{marks.Later, marks.Favorite, marks.NSFW, marks.Tags}

// WireMarkKey converts a domain key to its wire form; prefixes use the same mapping.
func WireMarkKey(user int, key string) string {
	for _, f := range accountFeatures {
		if rest, ok := strings.CutPrefix(key, marks.Prefix(f)); ok {
			return marks.Prefix(f) + strconv.Itoa(user) + "." + rest
		}
	}
	return key
}

// MarkKeyOf converts wire keys back and drops marks belonging to other accounts.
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
	epoch := s.currentEpoch()
	user, err := s.currentUserAt(ctx, epoch)
	if err != nil {
		return nil, err
	}
	wire := WireMarkKey(user, prefix)
	r, err := GlobalMetas(ctx, s.clientAt(epoch), wire)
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
	epoch := s.currentEpoch()
	user, err := s.currentUserAt(ctx, epoch)
	if err != nil {
		return nil, err
	}
	r, err := GlobalMetasByKeys(ctx, s.clientAt(epoch), wireMarkKeys(user, keys))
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

// SetGlobalMeta requires the response to echo every written key and value or returns ErrMetaUnconfirmed.
func (s *Session) SetGlobalMeta(ctx context.Context, entries []backend.MetaEntry) error {
	epoch := s.currentEpoch()
	user, err := s.currentUserAt(ctx, epoch)
	if err != nil {
		return err
	}
	c := s.clientAt(epoch)
	got := map[string]string{}
	if len(entries) == 1 {
		r, err := SetGlobalMeta(ctx, c, WireMarkKey(user, entries[0].Key), entries[0].Value)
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
		r, err := SetGlobalMetas(ctx, c, metas)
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

// DeleteGlobalMeta rereads keys missing from Suwayomi's deletion response to confirm that they are now absent.
func (s *Session) DeleteGlobalMeta(ctx context.Context, keys []string) error {
	epoch := s.currentEpoch()
	user, err := s.currentUserAt(ctx, epoch)
	if err != nil {
		return err
	}
	c := s.clientAt(epoch)
	wire := wireMarkKeys(user, keys)
	r, err := DeleteGlobalMetas(ctx, c, wire)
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
	left, err := GlobalMetasByKeys(ctx, c, unechoed)
	if err != nil {
		return err
	}
	if left == nil || left.Metas.Nodes == nil || len(left.Metas.Nodes) > 0 {
		return backend.ErrMetaUnconfirmed
	}
	return nil
}

// Per-title reading metadata is not account-scoped on Suwayomi. Use the keys as-is.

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

// The server does not filter by metadata, so fetch and count locally as the website does.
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

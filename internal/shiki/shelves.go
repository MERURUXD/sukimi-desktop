package shiki

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Minimum Shiki API levels for each smart shelf feature.
const (
	smartShelvesAPILevel   = 15
	shelfOverridesAPILevel = 21
	shelfPolicyAPILevel    = 23
	shelfIconsAPILevel     = 24
	shelfPreviewAPILevel   = 25
	shelfDeviceAPILevel    = 29
)

var (
	_ backend.SmartShelves       = (*Session)(nil)
	_ backend.SmartShelfPreviews = (*Session)(nil)
	_ backend.DeviceSmartShelves = (*Session)(nil)
)

func (s *Session) SmartShelvesSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= smartShelvesAPILevel, err
}

func (s *Session) SmartShelves(ctx context.Context) ([]backend.SmartShelfResult, error) {
	return s.SmartShelvesForDevice(ctx, nil)
}

func (s *Session) SmartShelfDeviceLimit(ctx context.Context) (int, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil || level < shelfDeviceAPILevel {
		return 0, err
	}
	return api.MaxBatch, nil
}

func (s *Session) SmartShelvesForDevice(ctx context.Context, chapterIDs []int) ([]backend.SmartShelfResult, error) {
	if len(chapterIDs) > api.MaxBatch {
		return nil, backend.ErrRejected
	}
	level := smartShelvesAPILevel
	if len(chapterIDs) != 0 {
		level = shelfDeviceAPILevel
	}
	got, err := callAtAPILevel(ctx, s, level, func(c *client.Client) ([]api.ShelfResult, error) {
		return c.ShelvesForDevice(ctx, ids64(chapterIDs))
	})
	if err != nil {
		return nil, shelfError(err)
	}
	out := make([]backend.SmartShelfResult, len(got))
	for i, r := range got {
		out[i] = smartShelfResultOf(r)
	}
	return out, nil
}

func (s *Session) SmartShelfPreviewSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= shelfPreviewAPILevel, err
}

func (s *Session) PreviewSmartShelf(ctx context.Context, id int64, match string, rules []backend.SmartShelfRule) (backend.SmartShelfPreview, error) {
	return s.PreviewSmartShelfForDevice(ctx, id, match, rules, nil)
}

func (s *Session) PreviewSmartShelfForDevice(ctx context.Context, id int64, match string, rules []backend.SmartShelfRule, chapterIDs []int) (backend.SmartShelfPreview, error) {
	if len(chapterIDs) > api.MaxBatch {
		return backend.SmartShelfPreview{}, backend.ErrRejected
	}
	level := shelfPreviewAPILevel
	if len(chapterIDs) != 0 {
		level = shelfDeviceAPILevel
	}
	got, err := callAtAPILevel(ctx, s, level, func(c *client.Client) (api.ShelfPreview, error) {
		return c.PreviewShelf(ctx, api.PreviewShelf{ID: id, Match: match, Rules: apiShelfRules(rules), DeviceChapterIDs: ids64(chapterIDs)})
	})
	if err != nil {
		return backend.SmartShelfPreview{}, shelfError(err)
	}
	if len(got.Rules) != len(rules) {
		return backend.SmartShelfPreview{}, backend.ErrIncomplete
	}
	out := backend.SmartShelfPreview{
		Matched: ints(got.Matched), Unknown: ints(got.Unknown),
		UnverifiedDownloads: unverifiedDownloads(got.UnverifiedDownloads),
		Rules:               make([]backend.SmartShelfRulePreview, len(rules)),
	}
	for i, r := range got.Rules {
		out.Rules[i] = backend.SmartShelfRulePreview{Matched: r.Matched, Unknown: r.Unknown, Without: -1, Missing: r.Missing}
		if r.Without != nil {
			out.Rules[i].Without = *r.Without
		}
	}
	return out, nil
}

func (s *Session) CreateSmartShelf(ctx context.Context, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
	return s.writeSmartShelf(ctx, 0, 0, def)
}

func (s *Session) UpdateSmartShelf(ctx context.Context, id, revision int64, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
	if id <= 0 || revision <= 0 {
		return backend.SmartShelf{}, backend.ErrRejected
	}
	return s.writeSmartShelf(ctx, id, revision, def)
}

func (s *Session) writeSmartShelf(ctx context.Context, id, revision int64, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return backend.SmartShelf{}, err
	}
	if level < smartShelvesAPILevel || level < shelfPolicyAPILevel && def.Policy != nil {
		return backend.SmartShelf{}, backend.ErrNotSupported
	}
	req := saveSmartShelf(def, revision)
	// Older servers reject unknown JSON fields and policy keys.
	if level < shelfIconsAPILevel {
		if def.Icon != "" || def.Policy[backend.ShelfPolicyQuickButton] || def.Policy[backend.ShelfPolicyPinFirst] {
			return backend.SmartShelf{}, backend.ErrNotSupported
		}
		req.Icon = nil
		delete(req.Policy, backend.ShelfPolicyQuickButton)
		delete(req.Policy, backend.ShelfPolicyPinFirst)
	}
	got, err := callOn(s, c, epoch, func(c *client.Client) (api.Shelf, error) {
		if id == 0 {
			return c.CreateShelf(ctx, req)
		}
		return c.ReplaceShelf(ctx, id, req)
	})
	if err != nil {
		return backend.SmartShelf{}, shelfError(err)
	}
	out := smartShelfOf(got)
	if out.ID <= 0 || id != 0 && out.ID != id || out.Revision <= revision ||
		out.Icon != def.Icon || !echoesPolicy(out.Policy, req.Policy) {
		return backend.SmartShelf{}, backend.ErrIncomplete
	}
	return out, nil
}

func (s *Session) SetSmartShelfOverrides(ctx context.Context, id int64, mangaIDs []int, mode string) error {
	if id <= 0 {
		return backend.ErrRejected
	}
	_, err := callAtAPILevel(ctx, s, shelfOverridesAPILevel, func(c *client.Client) (struct{}, error) {
		return struct{}{}, c.SetShelfOverrides(ctx, id, api.ShelfOverrides{MangaIDs: ids64(mangaIDs), Mode: mode})
	})
	return shelfError(err)
}

func (s *Session) DeleteSmartShelf(ctx context.Context, id, revision int64) error {
	if id <= 0 || revision <= 0 {
		return backend.ErrRejected
	}
	_, err := callAtAPILevel(ctx, s, smartShelvesAPILevel, func(c *client.Client) (struct{}, error) {
		return struct{}{}, c.DeleteShelf(ctx, id, revision)
	})
	return shelfError(err)
}

// ReorderSmartShelves has no atomic batch endpoint in Shiki. It fetches the
// current shelf definitions, verifies every target exists and matches Revision
// before mutating, and sequentially replaces only shelves whose Position changed.
// Already-succeeded updates are preserved and returned on mid-sequence failure.
func (s *Session) ReorderSmartShelves(ctx context.Context, items []backend.SmartShelfOrder) ([]backend.SmartShelf, error) {
	seen := make(map[int64]struct{}, len(items))
	for _, item := range items {
		if item.ID <= 0 || item.Revision <= 0 || item.Position < 0 {
			return nil, backend.ErrRejected
		}
		if _, dup := seen[item.ID]; dup {
			return nil, backend.ErrRejected
		}
		seen[item.ID] = struct{}{}
	}
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return nil, err
	}
	if level < smartShelvesAPILevel {
		return nil, backend.ErrNotSupported
	}
	if len(items) == 0 {
		return nil, nil
	}
	current, err := callOn(s, c, epoch, func(c *client.Client) ([]api.ShelfResult, error) {
		return c.Shelves(ctx)
	})
	if err != nil {
		return nil, shelfError(err)
	}
	byID := make(map[int64]api.Shelf, len(current))
	for _, r := range current {
		byID[r.ID] = r.Shelf
	}
	type pendingUpdate struct {
		id  int64
		req api.SaveShelf
	}
	var pending []pendingUpdate
	for _, item := range items {
		cur, ok := byID[item.ID]
		if !ok {
			return nil, fmt.Errorf("%w: smart shelf %d", backend.ErrNotFound, item.ID)
		}
		if cur.Revision != item.Revision {
			return nil, fmt.Errorf("%w: smart shelf %d", backend.ErrShelfConflict, item.ID)
		}
		if cur.Position == item.Position {
			continue
		}
		req := cur.SaveShelf
		req.Policy = nil
		req.Revision = item.Revision
		req.Position = item.Position
		pending = append(pending, pendingUpdate{id: item.ID, req: req})
	}
	if s.current() != epoch {
		return nil, backend.ErrNoToken
	}
	var updated []backend.SmartShelf
	for _, p := range pending {
		if s.current() != epoch {
			return nil, backend.ErrNoToken
		}
		got, err := callOn(s, c, epoch, func(c *client.Client) (api.Shelf, error) {
			return c.ReplaceShelf(ctx, p.id, p.req)
		})
		if err != nil {
			if s.current() != epoch || errors.Is(err, backend.ErrNoToken) {
				return nil, backend.ErrNoToken
			}
			return updated, shelfError(err)
		}
		updated = append(updated, smartShelfOf(got))
	}
	return updated, nil
}

// shelfError maps Shiki optimistic concurrency conflicts (api.CodeConflict) to
// backend.ErrShelfConflict so callers can distinguish them from invalid rules
// (backend.ErrRejected). Wrapping ce directly avoids matching ErrRejected too.
func shelfError(err error) error {
	if err == nil {
		return nil
	}
	var ce *client.Error
	if errors.As(err, &ce) && ce.Code == api.CodeConflict {
		return &backend.ServerError{Kind: backend.ErrShelfConflict, Detail: ce.Message, Err: ce}
	}
	return err
}

func apiShelfRules(in []backend.SmartShelfRule) []api.ShelfRule {
	rules := make([]api.ShelfRule, len(in))
	for i, r := range in {
		rules[i] = api.ShelfRule(r)
	}
	return rules
}

func saveSmartShelf(def backend.SmartShelfDefinition, revision int64) api.SaveShelf {
	return api.SaveShelf{
		Icon:     &def.Icon,
		Policy:   replacementPolicy(def.Policy),
		Revision: revision,
		Name:     def.Name,
		Position: def.Position,
		Match:    def.Match,
		Rules:    apiShelfRules(def.Rules),
	}
}

func smartShelfOf(s api.Shelf) backend.SmartShelf {
	var icon string
	if s.Icon != nil {
		icon = *s.Icon
	}
	rules := make([]backend.SmartShelfRule, len(s.Rules))
	for i, r := range s.Rules {
		rules[i] = backend.SmartShelfRule{
			Field:  r.Field,
			Op:     r.Op,
			Number: r.Number,
			Text:   r.Text,
		}
	}
	return backend.SmartShelf{
		System:   s.System,
		ID:       s.ID,
		Revision: s.Revision,
		SmartShelfDefinition: backend.SmartShelfDefinition{
			Name:     s.Name,
			Icon:     icon,
			Policy:   s.Policy,
			Position: s.Position,
			Match:    s.Match,
			Rules:    rules,
		},
		BackgroundBlock: s.BackgroundBlock,
	}
}

// Preserve absence on older servers. An explicit [] is a positive
// statement that the drive caused none of the unknown memberships.
func unverifiedDownloads(ids []int64) []int {
	if ids == nil {
		return nil
	}
	return ints(ids)
}

func smartShelfResultOf(r api.ShelfResult) backend.SmartShelfResult {
	return backend.SmartShelfResult{
		SmartShelf:          smartShelfOf(r.Shelf),
		Matched:             ints(r.Matched),
		Included:            ints(r.Included),
		Excluded:            ints(r.Excluded),
		Unknown:             ints(r.Unknown),
		UnverifiedDownloads: unverifiedDownloads(r.UnverifiedDownloads),
	}
}

// Explicit false values keep an empty replacement from disappearing under omitempty.
func replacementPolicy(policy map[string]bool) map[string]bool {
	if policy == nil {
		return nil
	}
	out := maps.Clone(policy)
	for _, key := range []string{
		backend.ShelfPolicyUpdateNotification, backend.ShelfPolicyShowOnHome,
		backend.ShelfPolicyBlurCovers, backend.ShelfPolicyHideFromHome,
		backend.ShelfPolicyQuickButton, backend.ShelfPolicyPinFirst,
	} {
		out[key] = policy[key]
	}
	return out
}

func echoesPolicy(got, want map[string]bool) bool {
	for key, value := range want {
		if v, ok := got[key]; !ok || v != value {
			return false
		}
	}
	return true
}

package shiki

import (
	"context"
	"errors"
	"fmt"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Smart shelves are available starting at this API level.
const smartShelvesAPILevel = 15

var _ backend.SmartShelves = (*Session)(nil)

func (s *Session) SmartShelvesSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= smartShelvesAPILevel, err
}

func (s *Session) SmartShelves(ctx context.Context) ([]backend.SmartShelfResult, error) {
	got, err := callAtAPILevel(ctx, s, smartShelvesAPILevel, func(c *client.Client) ([]api.ShelfResult, error) {
		return c.Shelves(ctx)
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

func (s *Session) CreateSmartShelf(ctx context.Context, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
	req := saveSmartShelf(def, 0)
	got, err := callAtAPILevel(ctx, s, smartShelvesAPILevel, func(c *client.Client) (api.Shelf, error) {
		return c.CreateShelf(ctx, req)
	})
	if err != nil {
		return backend.SmartShelf{}, shelfError(err)
	}
	return smartShelfOf(got), nil
}

func (s *Session) UpdateSmartShelf(ctx context.Context, id, revision int64, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
	if id <= 0 || revision <= 0 {
		return backend.SmartShelf{}, backend.ErrRejected
	}
	req := saveSmartShelf(def, revision)
	got, err := callAtAPILevel(ctx, s, smartShelvesAPILevel, func(c *client.Client) (api.Shelf, error) {
		return c.ReplaceShelf(ctx, id, req)
	})
	if err != nil {
		return backend.SmartShelf{}, shelfError(err)
	}
	return smartShelfOf(got), nil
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

func saveSmartShelf(def backend.SmartShelfDefinition, revision int64) api.SaveShelf {
	rules := make([]api.ShelfRule, len(def.Rules))
	for i, r := range def.Rules {
		rules[i] = api.ShelfRule{
			Field:  r.Field,
			Op:     r.Op,
			Number: r.Number,
			Text:   r.Text,
		}
	}
	return api.SaveShelf{
		Revision: revision,
		Name:     def.Name,
		Position: def.Position,
		Match:    def.Match,
		Rules:    rules,
	}
}

func smartShelfOf(s api.Shelf) backend.SmartShelf {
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
		ID:       s.ID,
		Revision: s.Revision,
		SmartShelfDefinition: backend.SmartShelfDefinition{
			Name:     s.Name,
			Position: s.Position,
			Match:    s.Match,
			Rules:    rules,
		},
		BackgroundBlock: s.BackgroundBlock,
	}
}

func smartShelfResultOf(r api.ShelfResult) backend.SmartShelfResult {
	return backend.SmartShelfResult{
		SmartShelf: smartShelfOf(r.Shelf),
		Matched:    ints(r.Matched),
		Unknown:    ints(r.Unknown),
	}
}

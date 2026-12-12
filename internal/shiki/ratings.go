package shiki

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 固定的 level 8 SDK 会丢掉分级字段。沿用 SDK 的会话与刷新逻辑读取同一份响应。
func ratedResponse[T any](ctx context.Context, c *client.Client, path string) (T, error) {
	var result T
	res, err := c.Open(ctx, path, "")
	if err != nil {
		return result, err
	}
	defer res.Body.Close()
	err = json.NewDecoder(res.Body).Decode(&result)
	return result, err
}

type ratedSource struct {
	api.Source
	Rating string `json:"contentRating"`
}

type ratedPlugin struct {
	ID, Version, Latest string
	IconURL             string `json:"iconUrl"`
	Sources             []ratedSource
}

type ratedRepo struct {
	Plugins []ratedPlugin
}

type ratedMarks struct {
	api.WorkMarks
	SourceRatings map[string]string `json:"sourceRatings"`
}

func contentRating(value string, legacy bool) backend.ContentRating {
	switch strings.ToLower(value) {
	case "adult":
		return backend.Adult
	case "mixed":
		return backend.Mixed
	case "safe":
		return backend.Safe
	}
	if legacy {
		return backend.Mixed
	}
	return backend.Safe
}

func (s *Session) ratedSources(ctx context.Context) ([]ratedSource, error) {
	return call(ctx, s, func(c *client.Client) ([]ratedSource, error) {
		return ratedResponse[[]ratedSource](ctx, c, "/api/v1/sources")
	})
}

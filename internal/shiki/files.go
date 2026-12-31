package shiki

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Fetch reads server-local cover, page, or icon paths. Never send the session token to another host.
func (s *Session) Fetch(ctx context.Context, path string) ([]byte, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return nil, backend.ErrInvalidFilePath
	}
	return call(ctx, s, func(c *client.Client) ([]byte, error) {
		res, err := c.Open(ctx, path, "")
		if err != nil && strings.HasPrefix(path, "/api/v1/downloads/completed/") {
			if problem := downloadTransferProblem(err); problem != nil {
				return nil, problem
			}
		}
		var ce *client.Error
		if errors.As(err, &ce) && ce.Code != api.CodeUnauthorized {
			return nil, &backend.FileStatusError{Path: path, Status: fmt.Sprintf("%d %s", ce.Status, http.StatusText(ce.Status))}
		}
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, &backend.FileStatusError{Path: path, Status: res.Status}
		}
		return backend.ReadFile(res.Body)
	})
}
